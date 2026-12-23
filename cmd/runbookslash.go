package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/nlink-jp/nagent/internal/mcp"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// opShow renders a runbook as it is, asking nothing.
const opShow = "show"

// runbookSlashTurn reports whether input is a /runbook, /ledger or
// /worker <action> command. Each may ask, write or load the set — which
// resolves directories and may wait on a macOS dialog — so the TUI runs
// it as a turn, off its event loop, matched by prefix since they take
// arguments (design §12.4, §12.8, G7). /worker alone opens the screen.
func runbookSlashTurn(input string) bool {
	f := strings.Fields(input)
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "/runbook":
		// /runbook new is a turn of the model's, not a command: it is
		// expanded before this is asked (expandRunbookNew, §28.6).
		return len(f) < 2 || f[1] != "new"
	case "/ledger":
		return true
	case "/worker":
		return len(f) > 1
	}
	return false
}

// runbookSlash runs the /runbook, /ledger and /worker commands (design
// §12.8). Everything it says goes through emit, the screen's flow.
type runbookSlash struct {
	msgs *uitext.Messages
	// desk is nil where the session is not at a terminal on both ends:
	// then nothing that writes runs (G8).
	desk       *runbookDesk
	atTerminal bool
	target     func() (t runbookTarget, otherCfg, otherDir string, err error)
	render     runbookRenderer
	emit       func([]string)
}

func (r runbookSlash) say(format string, a ...any) {
	r.emit(strings.Split(strings.TrimRight(fmt.Sprintf(format, a...), "\n"), "\n"))
}

// captured runs one of the worker commands' functions into the flow.
func (r runbookSlash) captured(f func(out *bytes.Buffer) error) {
	var b bytes.Buffer
	err := f(&b)
	if s := strings.TrimRight(b.String(), "\n"); s != "" {
		r.emit(strings.Split(s, "\n"))
	}
	if err != nil {
		r.say(r.msgs.ErrorPrefix+"%v", err)
	}
}

// writes refuses an operation that writes when the session is not at a
// terminal: piped text could type both the command and the answer to its
// question (G8).
func (r runbookSlash) writes() bool {
	if r.desk == nil || !r.atTerminal {
		r.say("%s", r.msgs.RbNotAtTerminal)
		return false
	}
	return true
}

func (r runbookSlash) run(ctx context.Context, input string) {
	f := strings.Fields(input)
	if len(f) == 0 {
		return
	}
	switch f[0] {
	case "/runbook":
		r.runbook(ctx, f[1:])
	case "/ledger":
		r.ledger(ctx, f[1:])
	case "/worker":
		r.worker(f[1:])
	}
}

func (r runbookSlash) runbook(ctx context.Context, args []string) {
	m := r.msgs
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	need := func(n int) bool {
		if len(args) != n {
			r.say("%s", m.RbUsage)
			return false
		}
		return true
	}
	t, otherCfg, otherDir, err := r.target()
	if err != nil {
		r.say(m.ErrorPrefix+"%v", err)
		return
	}
	if otherCfg != "" {
		r.say(m.RbOtherConfigFmt, otherCfg, otherDir, t.Dir)
	}
	switch sub {
	case "", "list":
		r.list(t)
	case "show":
		if need(2) {
			r.show(t, args[1])
		}
	case "drafts":
		r.drafts()
	case "save":
		if need(2) && r.writes() {
			n, ok := draftNumber(args[1])
			if !ok {
				r.say("%s", m.RbUsage)
				return
			}
			r.say("%s", r.desk.save(ctx, n, false))
		}
	case "disable", "enable", "remove":
		if need(2) && r.writes() {
			var p *runbookPlan
			switch sub {
			case "remove":
				p, err = t.planRemove(args[1])
			default:
				p, err = t.planEnabled(args[1], sub == "enable")
			}
			r.change(ctx, p, err)
		}
	case "history":
		if need(2) {
			r.history(t, args[1])
		}
	case "confirm":
		if (len(args) == 1 || need(2)) && r.writes() {
			r.confirm(ctx, t, args[1:])
		}
	case "restore":
		if need(3) && r.writes() {
			n, convErr := strconv.Atoi(args[2])
			if convErr != nil {
				r.say("%s", m.RbUsage)
				return
			}
			// The mark is made from the bytes the plan read, not read again:
			// a save between two reads would name another version
			// (pre-release pass 2, #6).
			p, err := t.planRestore(args[1], n)
			if err == nil {
				r.say(m.RbRestoringFmt, n, runbook.Fingerprint(runbook.RawHash(p.New)), args[1])
			}
			r.change(ctx, p, err)
		}
	case "budget":
		if need(3) && r.writes() {
			tokens, e1 := strconv.ParseInt(args[1], 10, 64)
			runs, e2 := strconv.Atoi(args[2])
			if e1 != nil || e2 != nil {
				r.say("%s", m.RbUsage)
				return
			}
			p, err := t.planBudget(tokens, runs)
			r.change(ctx, p, err)
		}
	default:
		r.say("%s", m.RbUsage)
	}
}

func draftNumber(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(s, "#"))
	return n, err == nil && n > 0
}

// confirm confirms the named runbook, or each unconfirmed one in turn,
// rendered and asked on its own (design §14.13.5): no answer confirms
// several.
func (r runbookSlash) confirm(ctx context.Context, t runbookTarget, names []string) {
	m := r.msgs
	if len(names) == 0 {
		set, err := runbook.Load(t.Dir, t.Env)
		if err != nil {
			r.say(m.ErrorPrefix+"%v", err)
			return
		}
		for _, rb := range set.Unconfirmed() {
			names = append(names, rb.Name)
		}
		if len(names) == 0 {
			r.say("%s", m.RbNothingToConfirm)
			return
		}
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		p, err := t.planConfirm(name)
		switch {
		case errors.Is(err, errAlreadyConfirmed):
			r.say(m.RbAlreadyConfirmedFmt, name)
			continue
		case errors.Is(err, errDisabled):
			r.say(m.RbConfirmDisabledFmt, name, name)
			continue
		case err != nil:
			r.say(m.RbNotWrittenFmt, err)
			return
		}
		if _, err := r.desk.confirm(ctx, p); err != nil {
			return
		}
	}
}

func (r runbookSlash) change(ctx context.Context, p *runbookPlan, err error) {
	if err != nil {
		r.say(r.msgs.RbNotWrittenFmt, err)
		return
	}
	_, _ = r.desk.change(ctx, p)
}

func (r runbookSlash) list(t runbookTarget) {
	m := r.msgs
	if runbookSetMissing(t) {
		r.say(m.RbNoSetFmt, t.Dir)
		return
	}
	set, err := runbook.Load(t.Dir, t.Env)
	var inv *runbook.Invalid
	if errors.As(err, &inv) {
		r.say(m.RbSetInvalidFmt, inv.Dir)
		for _, p := range inv.Problems {
			r.say("  - %s", whole(p))
		}
		return
	}
	if err != nil {
		r.say(m.ErrorPrefix+"%v", err)
		return
	}
	r.say(m.RbSetFmt, set.Dir, len(set.Runbooks), set.Decl.Budget.DailyTokens, set.Decl.Budget.DailyRuns)
	for _, rb := range set.Runbooks {
		state := ""
		switch {
		case rb.Disabled:
			state = " — " + m.RbDisabledMark
		case !set.IsConfirmed(rb):
			state = " — " + unconfirmedMark(m, rb)
		}
		r.say(m.RbListLineFmt, rb.Name, r.render.kindText(rb.Head.Kind), r.render.setName(rb.ModelSet), r.render.whenText(rb), runbook.Fingerprint(rb.Hash), state)
	}
}

// show renders a runbook as it is on disk, or a draft by its number.
func (r runbookSlash) show(t runbookTarget, which string) {
	m := r.msgs
	if n, ok := draftNumber(which); ok && strings.HasPrefix(which, "#") {
		if r.desk == nil {
			r.say("%s", m.RbNotAtTerminal)
			return
		}
		dr, ok := r.desk.draft(n)
		if !ok {
			r.say(m.RbNoDraftFmt, n)
			return
		}
		// With the drafts it was proposed with, so a discovery can be
		// read before its task is saved (design §28.17).
		p, err := r.desk.plan(t, dr)
		if err != nil {
			r.say(r.msgs.ErrorPrefix+"%v", err)
			return
		}
		r.emit(strings.Split(strings.TrimRight(r.render.render(p), "\n"), "\n"))
		return
	}
	set, err := runbook.Load(t.Dir, t.Env)
	if err != nil {
		r.say(m.ErrorPrefix+"%v", err)
		return
	}
	rb, ok := set.Find(which)
	if !ok {
		r.say(m.RbNoRunbookFmt, which)
		return
	}
	p := &runbookPlan{Op: opShow, Name: rb.Name, New: rb.Raw, Before: set, After: set}
	r.emit(strings.Split(strings.TrimRight(r.render.render(p), "\n"), "\n"))
}

func (r runbookSlash) drafts() {
	m := r.msgs
	if r.desk == nil || len(r.desk.Drafts()) == 0 {
		r.say("%s", m.RbNoDrafts)
		return
	}
	for _, d := range r.desk.Drafts() {
		r.say(m.RbDraftLineFmt, d.Number, d.Name, len(d.Raw))
	}
}

func (r runbookSlash) history(t runbookTarget, name string) {
	m := r.msgs
	vs, err := runbook.History(t.Dir, t.Env.Home, name)
	if err != nil {
		r.say(m.ErrorPrefix+"%v", err)
		return
	}
	if len(vs) == 0 {
		r.say(m.RbNoHistoryFmt, name)
		return
	}
	// Each with the head of its bytes' hash: a listing's number can come
	// to name another version after a save (pre-release pass 1, #7), and
	// restore names the version it puts back the same way.
	for _, v := range vs {
		r.say(m.RbHistoryLineFmt, v.Number, v.At.Local().Format(time.DateTime), r.versionMark(t, name, v.Number))
	}
	r.say(m.RbRestoreHintFmt, name)
}

func (r runbookSlash) ledger(ctx context.Context, args []string) {
	m := r.msgs
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch {
	case sub == "":
		r.captured(func(b *bytes.Buffer) error { return ledgerList(b) })
	case sub == "show" && len(args) == 2:
		r.captured(func(b *bytes.Buffer) error { return ledgerShow(b, args[1]) })
	case (sub == "approve" || sub == "cancel" || sub == "retry") && len(args) == 2,
		sub == "reject" && len(args) >= 2:
		if !r.writes() {
			return
		}
		overrule := false
		var seen *string
		if sub == "approve" {
			if s, _, err := workerLedger(); err == nil {
				if e, err := s.Get(args[1]); err == nil && intakeRejected(e) {
					// What the evaluators found, then the question, "Do not
					// overturn" first and the default (design §15.5, I20).
					// The approval is for the runbook as it is before the
					// question: one changed while it is asked is refused
					// (design §31.10).
					h := runbookHashNow(e.Runbook)
					seen = &h
					r.say(m.LedgerRejectedByIntakeFmt, e.ID, e.LastReason)
					for _, l := range rejectingLines(s, e.ID) {
						r.say("%s", l)
					}
					idx, err := r.desk.ask(ctx, m.LedgerAskOverrule, []string{m.LedgerDontOverrule, m.LedgerOverrule})
					if err != nil || idx != 1 {
						return
					}
					overrule = true
				}
			}
		}
		r.captured(func(b *bytes.Buffer) error {
			switch sub {
			case "approve":
				return ledgerDecide(b, args[1], decision{approve: true, overrule: overrule, expect: seen})
			case "reject":
				return ledgerDecide(b, args[1], decision{reason: strings.Join(args[2:], " ")})
			case "cancel":
				return ledgerCancel(b, args[1])
			}
			return ledgerRetry(b, args[1])
		})
	default:
		r.say("%s", m.LedgerUsage)
	}
}

func (r runbookSlash) worker(args []string) {
	m := r.msgs
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "":
		r.captured(func(b *bytes.Buffer) error { return workerStatus(b) })
	case "pause", "resume", "reload":
		if !r.writes() {
			return
		}
		r.captured(func(b *bytes.Buffer) error {
			if sub == "reload" {
				return workerReload(b, b)
			}
			dir, err := workerDir()
			if err != nil {
				return err
			}
			c := workerController(dir)
			pause := c.Pause
			if sub == "resume" {
				pause = c.Resume
			}
			rep, err := pause()
			fmt.Fprintln(b, rep.String())
			return err
		})
	default:
		r.say("%s", m.WorkerUsage)
	}
}

// runbookCommands is the session's runner for these commands.
func (sess *liveSession) runbookCommands(cfgPath string) runbookSlash {
	return runbookSlash{
		msgs: sess.msgs, desk: sess.runbooks, atTerminal: sess.atTerminal,
		target: func() (runbookTarget, string, string, error) { return defaultRunbookTarget(cfgPath) },
		render: runbookRenderer{msgs: sess.msgs, mcp: sessionMCPView{
			globalPath: mcp.GlobalConfigPath(), sessionProject: sess.projectDir,
			sessionReadsProject: sess.grant.mcp(), registry: sess.registry},
			width: terminalWidth},
		emit: sess.surf.output,
	}
}

// terminalWidth is standard output's width in cells, 0 when it is not a
// terminal.
func terminalWidth() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil {
		return 0
	}
	return w
}

// versionMark is the head of an earlier version's hash, or why it cannot
// be read.
func (r runbookSlash) versionMark(t runbookTarget, name string, n int) string {
	raw, err := runbook.ReadVersion(t.Dir, t.Env.Home, name, n, t.Env.UID)
	if err != nil {
		return whole(err.Error())
	}
	return runbook.Fingerprint(runbook.RawHash(raw))
}
