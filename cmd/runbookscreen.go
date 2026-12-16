package cmd

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tui"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
)

// maxScreenFinished bounds the finished ledger entries the screen offers
// to retry: the most recent ones.
const maxScreenFinished = 20

// The screen's action ids.
const (
	actDisable = "disable"
	actApprove = "approve"
	actReject  = "reject"
	actCancel  = "cancel"
	actRetry   = "retry"
	actPause   = "pause"
	actResume  = "resume"
	actReload  = "reload"
)

// workerScreen fills the TUI's /worker screen (design §12.9): the
// runbooks, the ledger and the worker, each row with its actions.
type workerScreen struct {
	msgs   *uitext.Messages
	target func() (runbookTarget, string, string, error)
	render runbookRenderer
	// written follows a write, as after a save (G10).
	written func(p *runbookPlan, set *runbook.Set) []string
	now     func() time.Time
}

func (w workerScreen) load() tui.WorkerData {
	m := w.msgs
	var d tui.WorkerData
	var set *runbook.Set
	t, _, _, err := w.target()
	switch {
	case err != nil:
		d.Note = m.ErrorPrefix + err.Error()
	case runbookSetMissing(t):
		d.Note = fmt.Sprintf(m.RbNoSetFmt, t.Dir)
	default:
		if set, err = runbook.Load(t.Dir, t.Env); err != nil {
			d.Note = whole(fmt.Sprintf(m.RbSetInvalidFmt, t.Dir) + " " + err.Error())
		}
	}
	if set != nil {
		for _, rb := range set.Runbooks {
			d.Rows = append(d.Rows, w.runbookRow(set, rb))
		}
	}
	d.Rows = append(d.Rows, w.ledgerRows()...)
	d.Rows = append(d.Rows, w.workerRow(set))
	return d
}

func (w workerScreen) runbookRow(set *runbook.Set, rb runbook.Runbook) tui.WorkerRow {
	m := w.msgs
	state := m.WorkerEnabled
	if !set.IsConfirmed(rb) {
		state = unconfirmedMark(m, rb)
	}
	toggle := tui.WorkerAction{Key: "d", Label: m.WorkerActDisable, Confirm: true, ID: actDisable}
	if rb.Disabled {
		state = m.WorkerDisabled
		// Enabling gives the power back: rendered and asked on the
		// /runbook path, not by a key here (G12).
		toggle = tui.WorkerAction{Key: "e", Label: m.WorkerActEnable, Command: "/runbook enable " + rb.Name}
	}
	return tui.WorkerRow{
		Section: m.WorkerSecRunbooks, Key: rb.Name,
		// Whether it is in use first: the line is cut at the screen's
		// width, and the state at its end was cut away (measured on the
		// real machine, step 2b).
		Text:    whole(fmt.Sprintf("%s — %s — %s — %s — %s", rb.Name, state, rb.Head.Kind, w.render.setName(rb.ModelSet), w.render.whenText(rb))),
		Detail:  w.render.inputLines(rb),
		Actions: w.runbookActions(set, rb, toggle),
	}
}

// runbookActions: view, the toggle, earlier versions, and confirming
// one not confirmed as it is — through /runbook confirm, which renders
// and asks (design §14.13.6).
func (w workerScreen) runbookActions(set *runbook.Set, rb runbook.Runbook, toggle tui.WorkerAction) []tui.WorkerAction {
	m := w.msgs
	acts := []tui.WorkerAction{
		{Key: "v", Label: m.WorkerActView, Command: "/runbook show " + rb.Name},
		toggle,
		{Key: "h", Label: m.WorkerActHistory, Command: "/runbook history " + rb.Name},
	}
	if !rb.Disabled && !set.IsConfirmed(rb) {
		acts = append(acts, tui.WorkerAction{Key: "c", Label: m.WorkerActConfirm, Command: "/runbook confirm " + rb.Name})
	}
	return acts
}

// ledgerRows are the entries not yet finished, then the latest finished
// ones a retry may take up.
func (w workerScreen) ledgerRows() []tui.WorkerRow {
	m := w.msgs
	s, _, err := workerLedger()
	if err != nil {
		return nil
	}
	all, _, err := s.List()
	if err != nil {
		return nil
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	var open, done []ledger.Entry
	for _, e := range all {
		if e.Terminal() {
			// The evaluators' rejection is shown too: the operator may
			// overturn it (design §15.5; pre-release pass 1 of step 3, #1).
			if e.State == ledger.Failed || e.State == ledger.Stopped || intakeRejected(e) {
				done = append(done, e)
			}
			continue
		}
		open = append(open, e)
	}
	if len(done) > maxScreenFinished {
		done = done[len(done)-maxScreenFinished:]
	}
	var rows []tui.WorkerRow
	for _, e := range append(open, done...) {
		title := e.Title
		if title == "" {
			title = "(" + e.Source + ")"
		}
		acts := []tui.WorkerAction{{Key: "v", Label: m.WorkerActView, Command: "/ledger show " + e.ID}}
		switch {
		case e.State == ledger.Review:
			acts = append(acts,
				tui.WorkerAction{Key: "a", Label: m.WorkerActApprove, Confirm: true, ID: actApprove},
				tui.WorkerAction{Key: "r", Label: m.WorkerActReject, Confirm: true, ID: actReject})
		case intakeRejected(e):
			// Asked on the /ledger path, with what the evaluators found.
			acts = append(acts, tui.WorkerAction{Key: "o", Label: m.WorkerActOverrule, Command: "/ledger approve " + e.ID})
		case e.Terminal():
			acts = append(acts, tui.WorkerAction{Key: "t", Label: m.WorkerActRetry, Confirm: true, ID: actRetry})
		}
		if !e.Terminal() {
			acts = append(acts, tui.WorkerAction{Key: "c", Label: m.WorkerActCancel, Confirm: true, ID: actCancel})
		}
		rows = append(rows, tui.WorkerRow{Section: m.WorkerSecLedger, Key: e.ID,
			Text:    whole(fmt.Sprintf("%s  %-8s %s  %s", e.ID, e.State, e.Runbook, title)),
			Actions: acts})
	}
	return rows
}

// workerRow is the worker's state, what it is asked to be, its next
// schedule, and whether the set it runs is the one on disk (G10).
func (w workerScreen) workerRow(set *runbook.Set) tui.WorkerRow {
	m := w.msgs
	row := tui.WorkerRow{Section: m.WorkerSecWorker, Key: "worker", Actions: []tui.WorkerAction{
		{Key: "p", Label: m.WorkerActPause, Confirm: true, ID: actPause},
		{Key: "u", Label: m.WorkerActResume, Confirm: true, ID: actResume},
		{Key: "l", Label: m.WorkerActReload, Confirm: true, ID: actReload},
	}}
	dir, err := workerDir()
	if err != nil {
		row.Text = m.ErrorPrefix + err.Error()
		return row
	}
	state := ""
	lines := workerController(dir).Status().Lines
	if len(lines) > 0 {
		state = lines[0]
	}
	hb, hbErr := worker.ReadHeartbeat(dir)
	next := m.RbNone
	var soonest time.Time
	for _, at := range hb.Next {
		if soonest.IsZero() || at.Before(soonest) {
			soonest = at
		}
	}
	if !soonest.IsZero() {
		next = soonest.Local().Format(time.DateTime)
	}
	match := m.WorkerSetUnknown
	switch {
	case hbErr != nil || set == nil:
	case hb.SetFingerprint == set.Fingerprint:
		match = m.WorkerSetMatches
	default:
		match = m.WorkerSetDiffers
	}
	row.Text = whole(fmt.Sprintf(m.WorkerRowFmt, state, worker.ReadDesired(dir).State, next, match))
	// The breaker first, then the day's tokens (design §16.6).
	if b := worker.ReadBreaker(dir); b.Tripped() {
		row.Text = fmt.Sprintf(m.WorkerBreakerFmt, b.TrippedBy) + " — " + row.Text
	}
	if set != nil {
		tok, _, _ := worker.ReadDayCounts(dir, w.now())
		if tok.Unreadable {
			// Read as used up, as the worker reads it (K9).
			tok.N = set.Decl.Budget.DailyTokens
		}
		row.Text += " — " + fmt.Sprintf(m.WorkerTokensFmt, tok.N, set.Decl.Budget.DailyTokens)
	}
	if set != nil {
		if n := len(set.Unconfirmed()); n > 0 {
			row.Text += " — " + fmt.Sprintf(m.RbUnconfirmedCountFmt, n)
		}
	}
	if h := heldCalls(lines); len(h) > 0 {
		row.Text += " — " + whole(fmt.Sprintf(m.WorkerHeldFmt, strings.Join(h, "; ")))
	}
	// Under the row, not at its end: the row is cut at the screen's width.
	for _, l := range lines {
		if u, ok := strings.CutPrefix(l, worker.UndonePrefix); ok {
			row.Detail = append(row.Detail, whole(fmt.Sprintf(m.WorkerUndoneFmt, u)))
		}
	}
	return row
}

// heldCalls are the calls from outside the running worker holds, from
// status's lines: status gives them only from the running worker's own
// heartbeat, never an earlier process's (design §27.9).
func heldCalls(status []string) []string {
	var held []string
	for _, l := range status {
		if h, ok := strings.CutPrefix(l, "held: "); ok {
			held = append(held, h)
		}
	}
	return held
}

// do runs an action, and returns the refreshed screen and what to print.
func (w workerScreen) do(row tui.WorkerRow, a tui.WorkerAction) (tui.WorkerData, string) {
	var b bytes.Buffer
	var err error
	switch a.ID {
	case actDisable:
		var t runbookTarget
		var p *runbookPlan
		if t, _, _, err = w.target(); err == nil {
			if p, err = t.planEnabled(row.Key, false); err == nil {
				var set *runbook.Set
				if set, err = t.apply(p, w.now()); err == nil && w.written != nil {
					b.WriteString(strings.Join(w.written(p, set), "\n"))
				}
			}
		}
	case actApprove, actReject:
		err = ledgerDecide(&b, row.Key, a.ID == actApprove, "", false)
	case actCancel:
		err = ledgerCancel(&b, row.Key)
	case actRetry:
		err = ledgerRetry(&b, row.Key)
	case actReload:
		err = workerReload(&b, &b)
	case actPause, actResume:
		var dir string
		if dir, err = workerDir(); err == nil {
			c := workerController(dir)
			act := c.Pause
			if a.ID == actResume {
				act = c.Resume
			}
			var rep worker.Report
			rep, err = act()
			b.WriteString(rep.String())
		}
	}
	line := strings.TrimRight(b.String(), "\n")
	if err != nil {
		line = strings.TrimSpace(line + "\n" + w.msgs.ErrorPrefix + err.Error())
	}
	return w.load(), line
}

// workerScreenFor is the session's screen.
func (sess *liveSession) workerScreenFor(cfgPath string) tui.WorkerScreen {
	w := workerScreen{
		msgs: sess.msgs, render: sess.runbookCommands(cfgPath).render, now: time.Now,
		target: func() (runbookTarget, string, string, error) { return defaultRunbookTarget(cfgPath) },
		written: func(p *runbookPlan, set *runbook.Set) []string {
			return runbookWritten(sess.msgs, p, set, appVersion, sess.runbookEvent)
		},
	}
	return tui.WorkerScreen{Load: w.load, Do: w.do}
}
