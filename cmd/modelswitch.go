package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// Moving a conversation to another model (design §30, nagent ADR-0009):
// what the resume confirmation and /model share.

// startPrompt is where the start stage asks (design §30.4): the terminal,
// read one unbuffered line at a time, before the TUI or the REPL takes
// stdin. interactive is admitProject's judgment — not -p, stdin a
// terminal.
type startPrompt struct {
	interactive bool
	in          io.Reader
	out         io.Writer
}

// destLines says, one line per destination unit, which uses would send
// the conversation where it has not been (design §30.4): an
// OpenAI-compatible server by its origin, which carries no user name,
// path or query.
func destLines(msgs *uitext.Messages, a backend.Assignment, notSent []string) string {
	want := map[string]bool{}
	for _, k := range notSent {
		want[k] = true
	}
	type line struct {
		uses []string
		text string
	}
	var order []string
	lines := map[string]*line{}
	for _, u := range a.Uses() {
		d := backend.DestOf(u, u.Purpose == backend.Main)
		sd := sessionDest(d)
		for _, k := range sd.Units() {
			if !want[k] {
				continue
			}
			l, ok := lines[k]
			if !ok {
				l = &line{text: destText(msgs, k, sd)}
				lines[k] = l
				order = append(order, k)
			}
			if p := string(u.Purpose); p != "" && !contains(l.uses, p) {
				l.uses = append(l.uses, p)
			}
		}
	}
	var b strings.Builder
	for _, k := range order {
		fmt.Fprintf(&b, msgs.SwitchDestLineFmt, strings.Join(lines[k].uses, ", "), lines[k].text)
	}
	return b.String()
}

func destText(msgs *uitext.Messages, unit string, d *session.Dest) string {
	switch {
	case strings.HasPrefix(unit, "bucket "):
		return fmt.Sprintf(msgs.SwitchDestBucketFmt, d.Bucket, d.Project)
	case d.Kind == "vertex":
		return fmt.Sprintf(msgs.SwitchDestVertexFmt, d.Project, d.Location)
	case d.Kind == "openai":
		return fmt.Sprintf(msgs.SwitchDestOpenAIFmt, d.Origin)
	}
	return unit
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// resumeSwitch is what a resume found about the model (design §30.4,
// §30.11): it is told after the telemetry sink exists, since the
// confirmation comes before it.
type resumeSwitch struct {
	before, now  string // main's model
	newDests     int
	switched     bool // a model_switch record was written
	assignmentOf backend.Assignment
	set          string
	// pending is the switch record to write after the resume marker.
	pending *session.ModelSwitch
	// fitTold: the first turn said whether the conversation fits.
	fitTold bool
}

// resumeFitNotice is the notice for a resumed conversation that may not go
// on at the new model's length (design §30.7): over it with automatic
// compaction off, or over it with compaction unable to bring it under.
// "" when it fits, or when the length is not known yet.
func resumeFitNotice(ag *agent.Agent, model string, msgs *uitext.Messages) string {
	window := ag.Usage().Window
	switch f := ag.FitWindow(window); f.Verdict {
	case agent.FitCompactOff:
		return fmt.Sprintf(msgs.ResumeNoRoomFmt, f.Request, model, window)
	case agent.FitCannot:
		// Compacting cannot help: say which part is in the way.
		if f.FixedOver {
			return fmt.Sprintf(msgs.ResumeCannotFitFmt, model, window, f.Fixed*100/window)
		}
		return fmt.Sprintf(msgs.ResumeRecentFmt, f.Request, model, window)
	}
	return ""
}

// record writes the switch the confirmation found, after the resume
// marker (design §30.4, step 6). Nothing to write is no error.
func (rs *resumeSwitch) record(lg *session.Logger) error {
	if rs == nil || rs.pending == nil {
		return nil
	}
	if err := lg.Log(session.KindModelSwitch, *rs.pending); err != nil {
		return err
	}
	rs.pending, rs.switched = nil, true
	return nil
}

// confirmResume runs under the lock Reopen took, before the resume
// marker (design §30.4): it reads the transcript once, lists the current
// destinations the conversation has not been sent to, and asks for them
// at the terminal — or refuses, where nobody can be asked. With the
// assignment changed, or a destination confirmed, it leaves the switch
// record for record to write.
func confirmResume(lg *session.Logger, id string, cfgSet string, a backend.Assignment, version string, sp startPrompt, msgs *uitext.Messages) (*resumeSwitch, error) {
	tr, err := session.ReadTrail(lg.Path())
	if err != nil {
		return nil, fmt.Errorf("cannot read session %s: %w", id, err)
	}
	cur := sessionUses(a)
	notSent := tr.NotSentTo(cur)
	if len(notSent) > 0 {
		if !sp.interactive {
			return nil, fmt.Errorf(msgs.ResumeSwitchRefusedFmt, id, strings.Join(notSent, "; "))
		}
		fmt.Fprintf(sp.out, msgs.SwitchNewDestsFmt, cfgSet)
		fmt.Fprint(sp.out, destLines(msgs, a, notSent))
		fmt.Fprint(sp.out, msgs.ResumeSwitchPrompt)
		answer := strings.TrimSpace(readLineUnbuffered(sp.in))
		if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
			if prev := trailSet(tr); prev != "" {
				return nil, fmt.Errorf(msgs.ResumeSwitchAbortFmt, id, prev)
			}
			return nil, fmt.Errorf(msgs.ResumeSwitchAbortBareFmt, id)
		}
	}
	rs := &resumeSwitch{before: tr.LatestModel(), now: a.Main.Model, newDests: len(notSent), assignmentOf: a, set: cfgSet}
	// A destination the operator confirmed is recorded even when the uses
	// are those of the header — an old header without dest, or a damaged
	// file — or the next resume would ask again (design §30.3).
	if tr.HasHeader && (tr.Changed(cur) || len(notSent) > 0) {
		rs.pending = &session.ModelSwitch{Cause: session.ResumeCause, Set: cfgSet, Uses: cur, Version: version}
	}
	return rs, nil
}

// trailSet is the model settings file the transcript was last on, ""
// when it does not say.
func trailSet(tr session.Trail) string {
	for i := len(tr.Switches) - 1; i >= 0; i-- {
		if tr.Switches[i].Set != "" {
			return tr.Switches[i].Set
		}
	}
	return tr.Header.Set
}

// defaultStartPrompt is the terminal of a start.
func defaultStartPrompt(interactive bool, out io.Writer) startPrompt {
	return startPrompt{interactive: interactive, in: os.Stdin, out: out}
}

// modelSlashTurn reports whether input is /model: it runs as a turn in
// the TUI, since it may ask and may wait for the server's context length
// (design §30.5; the path of /runbook, §12.4 G7).
func modelSlashTurn(input string) bool {
	f := strings.Fields(input)
	return len(f) > 0 && f[0] == "/model"
}

// modelCommand is /model: bare, it shows the file in use and the names
// there are; with a name, it switches (design §30.5). The output is the
// lines to show.
func (sess *liveSession) modelCommand(ctx context.Context, input string) []string {
	f := strings.Fields(input)
	switch len(f) {
	case 1:
		return sess.modelListing()
	case 2:
		return sess.switchModel(ctx, f[1])
	}
	return []string{sess.msgs.ModelUsage}
}

func (sess *liveSession) modelListing() []string {
	out := []string{fmt.Sprintf(sess.msgs.ModelShowFmt, sess.cfg.SetName, abbreviateHome(sess.cfg.SetPath))}
	for _, l := range backend.GroupLines(sess.liveAssignment()) {
		out = append(out, "  "+l)
	}
	if names := sess.cfg.ModelSetNames(); len(names) > 0 {
		out = append(out, fmt.Sprintf(sess.msgs.ModelAvailableFmt, strings.Join(names, ", ")))
	}
	return out
}

// liveAssignment is the assignment in use with main's thinking as the
// dial has it: /thinking and /settings turn the client, not the
// configuration.
func (sess *liveSession) liveAssignment() backend.Assignment {
	a := sess.cfg.Uses
	if sess.backend != nil {
		live := sess.backend.Thinking()
		for _, u := range []*backend.Use{&a.Main, &a.Risk, &a.Summary, &a.Librarian} {
			if u.Purpose == backend.Main || (!u.Own && u.Follows == backend.Main) {
				u.Thinking = live
			}
		}
	}
	return a
}

// switchModel moves the conversation to the model settings file name
// names (design §30.5): read it fresh, do nothing when it is the same
// assignment, ask for the destinations the conversation has not been sent
// to, build every client, check the conversation fits, and only then
// replace — so every refusal leaves the session as it was.
func (sess *liveSession) switchModel(ctx context.Context, name string) []string {
	msgs := sess.msgs
	ch, err := sess.cfg.ReadModelChoice(name)
	if err != nil {
		return []string{fmt.Sprintf(msgs.ModelSwitchFailedFmt, err)}
	}
	next := ch.Uses()
	if next == sess.liveAssignment() {
		return []string{fmt.Sprintf(msgs.ModelSameFmt, ch.Name())}
	}

	// --- the destinations (design §30.3, §30.5 step 3) ---
	refs := sessionUses(next)
	notSent := sess.sentTrail().NotSentTo(refs)
	if len(notSent) > 0 {
		q := fmt.Sprintf(msgs.SwitchNewDestsFmt, ch.Name()) + destLines(msgs, next, notSent) + msgs.ModelSwitchQuestion
		idx, err := sess.surf.ask(ctx, strings.TrimLeft(q, "\n"), []string{msgs.ModelSwitchNo, msgs.ModelSwitchYes})
		if err != nil || idx != 1 {
			sess.sink.ModelSwitch(session.SwitchCause, telemetry.SwitchDeclined, ch.Name(), len(notSent), telemetryUses(next))
			return []string{fmt.Sprintf(msgs.ModelSwitchDeclinedFmt, sess.cfg.SetName)}
		}
	}

	// --- build everything, change nothing (step 4) ---
	b, err := buildModelBundle(ctx, sess, next, sess.models.sideLog, sess.models.tally)
	if ctx.Err() != nil {
		return []string{fmt.Sprintf(msgs.ModelSwitchInterruptedFmt, sess.cfg.SetName)}
	}
	if err != nil {
		return []string{fmt.Sprintf(msgs.ModelSwitchFailedFmt, err)}
	}
	// The tools are registered once on a trial copy, so a failure refuses
	// here rather than after the earlier ones are removed.
	if err := sess.trialRegister(b, next.Main); err != nil {
		return []string{fmt.Sprintf(msgs.ModelSwitchFailedFmt, err)}
	}

	// --- does the conversation fit (step 5, §30.7) ---
	window, assumed := next.Main.ContextWindow, false
	if window <= 0 {
		window, assumed = lookUpWindow(ctx, b.main, next.Main)
	}
	// Ctrl+C during the lookup stops the switch: an assumed or unknown
	// length is no ground to switch on (design §30.5).
	if ctx.Err() != nil {
		return []string{fmt.Sprintf(msgs.ModelSwitchInterruptedFmt, sess.cfg.SetName)}
	}
	var notes []string
	switch fit := sess.ag.FitWindow(window); fit.Verdict {
	case agent.FitCompactOff:
		return []string{fmt.Sprintf(msgs.ModelRefusedOffFmt, fit.Request, next.Main.Model, window)}
	case agent.FitCannot:
		if !fit.FixedOver {
			return []string{fmt.Sprintf(msgs.ModelRefusedRecentFmt, fit.Request, next.Main.Model, window)}
		}
		return []string{fmt.Sprintf(msgs.ModelRefusedCannotFmt, next.Main.Model, window, fit.Fixed*100/window)}
	case agent.FitUnknown:
		notes = append(notes, fmt.Sprintf(msgs.ModelWindowUnknownFmt, next.Main.Model))
	}

	// --- replace (step 6): nothing below refuses ---
	// A level the operator turned — with /thinking or /settings, or with
	// --thinking at the start — is not carried over (design §30.8).
	liveThinking := sess.liveAssignment().Main.Thinking
	turned := liveThinking != sess.cfg.Uses.Main.Thinking || sess.cfg.Source("model.main.thinking") == config.FromFlag
	toolsBefore := sess.toolNames()
	sess.modelMu.Lock()
	sess.cfg.UseModelChoice(ch)
	sess.backend, sess.models = b.main, b
	sess.modelMu.Unlock()
	b.main.SetObserver(sess.surf.stream)
	sess.registry.Remove(modelToolNames...)
	if err := registerBundleTools(sess.registry, sess, b, next.Main); err != nil {
		// The trial passed; only another registration between the two
		// could make this fail, and the switch has already happened.
		notes = append(notes, fmt.Sprintf(msgs.ModelSwitchFailedFmt, err))
	}
	sess.ag.RefreshTools(agent.CauseModelSwitch)
	sess.recompose(agent.CauseModelSwitch)
	sess.windowMu.Lock()
	sess.ag.SetModel(switchModelSpec(next, b, window))
	sess.surf.contextWindow(window, assumed)
	sess.windowMu.Unlock()
	sess.surf.modelChanged(next.Main.Model, next.Main.Profile.Kind == backend.OpenAI)
	if sess.curLog != nil {
		sess.curLog.SetUses(refs)
	}
	if sess.settings != nil {
		sess.settings.thinking = b.main
	}
	if sess.rbRunner != nil {
		sess.rbRunner.backend, sess.rbRunner.modelName = b.summaryBackend, b.summaryModel
	}
	sess.mainModels = appendModel(sess.mainModels, next.Main.Model)

	// --- record (step 7) ---
	_ = sess.log(session.KindModelSwitch, session.ModelSwitch{Cause: session.SwitchCause, Set: ch.Name(), Uses: refs, Version: sess.version})
	sess.sink.ModelSwitch(session.SwitchCause, telemetry.SwitchSwitched, ch.Name(), len(notSent), telemetryUses(next))

	// --- say (step 8) ---
	out := []string{fmt.Sprintf(msgs.ModelSwitchedFmt, ch.Name())}
	for _, l := range backend.GroupLines(next) {
		out = append(out, "  "+l)
	}
	gone, added := diffNames(toolsBefore, sess.toolNames())
	if len(gone) > 0 {
		out = append(out, fmt.Sprintf(msgs.ModelToolsGoneFmt, strings.Join(gone, ", ")))
	}
	if len(added) > 0 {
		out = append(out, fmt.Sprintf(msgs.ModelToolsAddedFmt, strings.Join(added, ", ")))
	}
	if turned && liveThinking != next.Main.Thinking {
		out = append(out, fmt.Sprintf(msgs.ModelThinkingResetFmt, "main", levelWord(liveThinking), levelWord(next.Main.Thinking)))
	}
	if n := backend.RiskOnOpenAINote(next); n != "" {
		out = append(out, "note: "+n)
	}
	for _, n := range b.webNotes {
		out = append(out, "note: "+n)
	}
	return append(out, notes...)
}

// switchModelSpec is agentModelSpec for /model: the length was looked up
// already, so the agent waits for no lookup — an unknown length stays
// unknown rather than holding the first round for the lookup's time.
func switchModelSpec(uses backend.Assignment, b *models, window int) agent.ModelSpec {
	spec := agentModelSpec(uses, b, window)
	spec.WindowLookup = false
	return spec
}

// trialRegister registers b's tools on a copy of the session's registry
// without them, leaving the session's untouched.
func (sess *liveSession) trialRegister(b *models, main backend.Use) error {
	var keep []string
	for _, n := range sess.toolNames() {
		if !contains(modelToolNames, n) {
			keep = append(keep, n)
		}
	}
	trial, err := sess.registry.Subset(keep...)
	if err != nil {
		return err
	}
	return registerBundleTools(trial, sess, b, main)
}

// sentTrail is what the conversation has been sent to (design §30.3):
// the transcript in use, read once; without one, the assignment in use.
func (sess *liveSession) sentTrail() session.Trail {
	if sess.curLog != nil {
		if tr, err := session.ReadTrail(sess.curLog.Path()); err == nil {
			return tr
		}
	}
	return session.Trail{HasHeader: true, Header: session.Header{Uses: sessionUses(sess.cfg.Uses)}}
}

// lookUpWindow asks main's server for its context length, as startup's
// resolveWindow does (design B-cmd-22): Vertex assumes Gemini's window
// when the metadata has none; an OpenAI-compatible server's stays unknown.
func lookUpWindow(ctx context.Context, c modelClient, main backend.Use) (int, bool) {
	mctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if w, err := c.ContextWindow(mctx); err == nil && w > 0 {
		return w, false
	}
	if main.Profile.Kind == backend.OpenAI {
		return 0, false
	}
	return 1_048_576, true
}

func (sess *liveSession) toolNames() []string {
	var out []string
	for _, t := range sess.registry.List() {
		out = append(out, t.Name)
	}
	return out
}

// diffNames is what left and what came, sorted.
func diffNames(before, after []string) (gone, added []string) {
	b, a := map[string]bool{}, map[string]bool{}
	for _, n := range before {
		b[n] = true
	}
	for _, n := range after {
		a[n] = true
		if !b[n] {
			added = append(added, n)
		}
	}
	for _, n := range before {
		if !a[n] {
			gone = append(gone, n)
		}
	}
	sort.Strings(gone)
	sort.Strings(added)
	return gone, added
}

func appendModel(models []string, m string) []string {
	if n := len(models); n > 0 && models[n-1] == m {
		return models
	}
	return append(models, m)
}

func levelWord(level string) string {
	if level == "" {
		return "default"
	}
	return level
}
