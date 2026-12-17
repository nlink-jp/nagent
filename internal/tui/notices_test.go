package tui

// When notices reach the model (design §20.4, §20.6, §20.10, §20.12).

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/background"
)

type bgRig struct {
	c       *capture
	clock   time.Time
	started [][]background.Notice
	with    []string
	withN   [][]background.Notice
	records []string
	alarms  int
	cleared []int
	slashes []string
}

func fired(id string) background.Notice {
	return background.Notice{ID: id, Text: "alarm " + id + " fired (set 1m0s ago).", StartsTurn: true}
}

func newNoticeModel(t *testing.T, bound int) (Model, *bgRig) {
	t.Helper()
	r := &bgRig{c: &capture{}, clock: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}
	m := New(Options{
		StartTurn: func(ctx context.Context, input string) { r.c.turns = append(r.c.turns, input) },
		Slash: func(cmd string) (string, bool, bool) {
			r.slashes = append(r.slashes, cmd)
			return "slash:" + cmd, false, false
		},
		Printer:       r.c.printer,
		RenderFactory: func(int) func(string) string { return func(s string) string { return s } },
		Notices: NoticeOptions{
			Start: func(_ context.Context, n []background.Notice) { r.started = append(r.started, n) },
			StartWith: func(_ context.Context, in string, n []background.Notice) {
				r.with = append(r.with, in)
				r.withN = append(r.withN, n)
			},
			Bound:  bound,
			Counts: func() (int, int) { return r.alarms, 0 },
			Clear:  func(_ context.Context, held int) { r.cleared = append(r.cleared, held) },
			Record: func(outcome string, n, chain int) {
				r.records = append(r.records, outcome)
			},
		},
	})
	m.now = func() time.Time { return r.clock }
	return m, r
}

func update(m Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

func (r *bgRig) later(d time.Duration) { r.clock = r.clock.Add(d) }

// Row 1: idle, empty box, quiet — the notice starts a turn at once, and
// the input box is not touched.
func TestNoticeStartsWhenIdle(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m = update(m, Notices{Items: []background.Notice{fired("a1"), fired("a2")}})
	if len(r.started) != 1 || len(r.started[0]) != 2 {
		t.Fatalf("started = %v", r.started)
	}
	if m.phase != phaseRunning || !m.noticeTurn || m.chain != 1 {
		t.Fatalf("phase=%v noticeTurn=%v chain=%d", m.phase, m.noticeTurn, m.chain)
	}
	if len(m.held) != 0 {
		t.Fatalf("held = %v", m.held)
	}
	if len(r.records) != 1 || r.records[0] != NoticeTurnStarted {
		t.Fatalf("records = %v", r.records)
	}
	if !strings.Contains(r.c.all(), "◇ alarm a1 fired") {
		t.Errorf("not shown: %q", r.c.all())
	}
}

// Row 2: text in the box, or a keystroke in the last six seconds, holds
// it; once the box is empty and quiet, the recheck starts it.
func TestNoticeWaitsForTheOperatorsHands(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m = update(m, runeMsg("書きかけ"))
	m = update(m, Notices{Items: []background.Notice{fired("a1")}})
	if len(r.started) != 0 || len(m.held) != 1 {
		t.Fatalf("started under the operator's hands: %v", r.started)
	}
	r.later(10 * time.Second)
	m = update(m, noticeRecheck{gen: m.recheckGen})
	if len(r.started) != 0 {
		t.Fatal("started with text in the box")
	}
	if m.ta.Value() != "書きかけ" {
		t.Fatalf("the draft changed: %q", m.ta.Value())
	}
	// Empty the box: the clearing keystroke restarts the quiet period.
	m = update(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	m = update(m, noticeRecheck{gen: m.recheckGen})
	if len(r.started) != 0 {
		t.Fatal("started within six seconds of a keystroke")
	}
	r.later(NoticeQuiet)
	m = update(m, noticeRecheck{gen: m.recheckGen})
	if len(r.started) != 1 {
		t.Fatal("did not start once quiet")
	}
	// A stale recheck does nothing.
	_ = update(m, noticeRecheck{gen: m.recheckGen - 1})
}

// Rows 4–5: a running turn, a dialog, a panel hold it; a clean end
// starts it.
func TestNoticeHeldWhileBusyThenAfterCleanEnd(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m.ta.SetValue("調べて")
	next, _ := m.submit()
	m = next.(Model)
	m = update(m, Notices{Items: []background.Notice{fired("a1")}})
	if len(r.started) != 0 || len(m.held) != 1 {
		t.Fatal("started during a running turn")
	}
	resp := make(chan ApprovalAnswer, 1)
	m = update(m, ApprovalRequest{Tool: "write_file", Resp: resp})
	m = update(m, noticeRecheck{gen: m.recheckGen})
	if len(r.started) != 0 {
		t.Fatal("started with a dialog open")
	}
	m.approvalAt = time.Now().Add(-time.Second)
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	r.later(NoticeQuiet)
	m = update(m, TurnDone{})
	if len(r.started) != 1 {
		t.Fatal("did not start after a clean end")
	}
	// A panel holds too.
	m = update(m, TurnDone{})
	m.phase = phaseSettings
	m = update(m, Notices{Items: []background.Notice{fired("a2")}})
	if len(r.started) != 1 {
		t.Fatal("started over the settings panel")
	}
	m.phase = phaseInput
	r.later(NoticeQuiet)
	m = update(m, noticeRecheck{gen: m.recheckGen})
	if len(r.started) != 2 {
		t.Fatal("did not start after the panel closed")
	}
}

// After an interrupted or failed turn nothing starts until the operator
// speaks, and the notices go with that message, before it.
func TestNoticeHeldAfterInterruptGoesWithNextInput(t *testing.T) {
	for _, end := range []TurnDone{{Err: context.Canceled}, {Err: errors.New("backend down")}} {
		m, r := newNoticeModel(t, 20)
		m.ta.SetValue("調べて")
		next, _ := m.submit()
		m = next.(Model)
		m = update(m, Notices{Items: []background.Notice{fired("a1")}})
		m = update(m, end)
		r.later(time.Minute)
		m = update(m, noticeRecheck{gen: m.recheckGen})
		m = update(m, Notices{Items: []background.Notice{fired("a2")}})
		if len(r.started) != 0 {
			t.Fatalf("%v: a notice turn started after the turn stopped", end.Err)
		}
		if !strings.Contains(r.c.all(), "notice(s) held") {
			t.Errorf("%v: no held line: %q", end.Err, r.c.all())
		}
		m.ta.SetValue("続けて")
		next, _ = m.submit()
		m = next.(Model)
		if len(r.with) != 1 || r.with[0] != "続けて" || len(r.withN[0]) != 2 {
			t.Fatalf("%v: with=%v notices=%v", end.Err, r.with, r.withN)
		}
		if m.stopped || len(m.held) != 0 {
			t.Fatalf("%v: stopped=%v held=%v", end.Err, m.stopped, m.held)
		}
	}
}

// Text queued during the turn and the held notices make one turn.
func TestQueuedTextAndNoticesMakeOneTurn(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m.ta.SetValue("調べて")
	next, _ := m.submit()
	m = next.(Model)
	m = update(m, Notices{Items: []background.Notice{fired("a1")}})
	m.ta.SetValue("次はこれ")
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = update(m, TurnDone{})
	if len(r.started) != 0 || len(r.with) != 1 || r.with[0] != "次はこれ" || len(r.withN[0]) != 1 {
		t.Fatalf("started=%v with=%v", r.started, r.with)
	}
}

// The chain bound: at the bound nothing starts and a line says so once;
// the operator's message resets it; slash commands and ! do not.
func TestNoticeChainBound(t *testing.T) {
	m, r := newNoticeModel(t, 2)
	for i := 0; i < 2; i++ {
		m = update(m, Notices{Items: []background.Notice{fired("a1")}})
		m = update(m, TurnDone{})
	}
	if len(r.started) != 2 || m.chain != 2 {
		t.Fatalf("started=%d chain=%d", len(r.started), m.chain)
	}
	m = update(m, Notices{Items: []background.Notice{fired("a3")}})
	m = update(m, Notices{Items: []background.Notice{fired("a4")}})
	if len(r.started) != 2 {
		t.Fatal("started past the bound")
	}
	if n := strings.Count(r.c.all(), "the limit"); n != 1 {
		t.Errorf("bound line shown %d times: %q", n, r.c.all())
	}
	// The line names the setting that moves the limit, wherever the
	// width wraps it.
	if !strings.Contains(strings.ReplaceAll(r.c.all(), "\n", ""), "[background].notice_turns") {
		t.Errorf("the bound line does not name its setting: %q", r.c.all())
	}
	if r.records[len(r.records)-1] != NoticeTurnHeldAtBound {
		t.Errorf("records = %v", r.records)
	}
	// A slash command is not the operator talking to the model.
	m.ta.SetValue("/help")
	next, _ := m.submit()
	m = next.(Model)
	if m.chain != 2 {
		t.Fatalf("a slash command reset the chain to %d", m.chain)
	}
	// /clear answered continue does not reset it either. A held notice
	// naming an output file names it where /clear moved it.
	m.held[0].Text += " Its output is saved in /work/old/background-a3.txt."
	m = update(m, ClearOutcome{Continue: true, Moved: map[string]string{"/work/old/background-a3.txt": "/work/new/background-a3.txt"}})
	if m.chain != 2 {
		t.Fatalf("/clear reset the chain to %d", m.chain)
	}
	// The operator's message carries the held notices and resets it.
	m.ta.SetValue("続けて")
	next, _ = m.submit()
	m = next.(Model)
	if m.chain != 0 || len(r.withN) != 1 || len(r.withN[0]) != 2 {
		t.Fatalf("chain=%d with=%v", m.chain, r.withN)
	}
	// The held ones were carried across the clear.
	if !strings.HasPrefix(r.withN[0][0].Text, "in the previous conversation, ") || !strings.HasSuffix(r.withN[0][0].Text, " in /work/new/background-a3.txt.") {
		t.Errorf("text = %q", r.withN[0][0].Text)
	}
	m = update(m, TurnDone{})
	m = update(m, Notices{Items: []background.Notice{fired("a5")}})
	if len(r.started) != 3 {
		t.Fatal("did not start after the operator reset the chain")
	}
}

func TestShellDoesNotResetTheChain(t *testing.T) {
	m, _ := newNoticeModel(t, 1)
	m.shell = func(context.Context, string) {}
	m.chain = 1
	m.ta.SetValue("!ls")
	next, _ := m.submit()
	m = next.(Model)
	if m.chain != 1 {
		t.Fatalf("! reset the chain to %d", m.chain)
	}
}

func TestNoticeBoundZeroNeverStarts(t *testing.T) {
	m, r := newNoticeModel(t, 0)
	_ = update(m, Notices{Items: []background.Notice{fired("a1")}})
	if len(r.started) != 0 || !strings.Contains(r.c.all(), "notice_turns = 0") {
		t.Fatalf("started=%v printed=%q", r.started, r.c.all())
	}
}

// An operator's own cancellation rides along and starts nothing.
func TestRideAlongNoticeStartsNothing(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m = update(m, Notices{Items: []background.Notice{{ID: "a1", Text: "the operator cancelled alarm a1; it will not fire."}}})
	r.later(time.Minute)
	m = update(m, noticeRecheck{gen: m.recheckGen})
	if len(r.started) != 0 || len(m.held) != 1 {
		t.Fatalf("started=%v held=%v", r.started, m.held)
	}
	m = update(m, Notices{Items: []background.Notice{fired("a2")}})
	if len(r.started) != 1 || len(r.started[0]) != 2 {
		t.Fatalf("the ride-along did not ride: %v", r.started)
	}
}

// A notice turn's dialogs open on deny and take no letter answer.
func TestNoticeTurnDialogsAreStrict(t *testing.T) {
	m, _ := newNoticeModel(t, 20)
	m = update(m, Notices{Items: []background.Notice{fired("a1")}})
	resp := make(chan ApprovalAnswer, 1)
	m = update(m, ApprovalRequest{Tool: "write_file", Resp: resp})
	if m.choice != choiceDeny {
		t.Fatal("a notice turn's approval opened on allow")
	}
	m.approvalAt = time.Now().Add(-time.Second)
	for _, k := range []string{"y", "a", "p"} {
		m = update(m, runeMsg(k))
	}
	select {
	case a := <-resp:
		t.Fatalf("a letter answered a notice turn's approval: %q", a.Key)
	default:
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if a := <-resp; a.Key != 'n' {
		t.Fatalf("Enter on the default answered %q", a.Key)
	}
	ask := make(chan int, 1)
	m = update(m, AskRequest{Question: "q", Options: []string{"x", "y"}, Resp: ask})
	if !m.ask.Strict {
		t.Fatal("a notice turn's question takes digits")
	}
	// And the operator's own turn is as before.
	m.ask, m.phase = nil, phaseRunning
	m = update(m, TurnDone{})
	m.ta.SetValue("書いて")
	next, _ := m.submit()
	m = next.(Model)
	resp2 := make(chan ApprovalAnswer, 1)
	m = update(m, ApprovalRequest{Tool: "write_file", Resp: resp2})
	if m.choice != choiceAllow || m.strictDialog {
		t.Fatal("the operator's turn got a notice turn's dialog")
	}
	m.approvalAt = time.Now().Add(-time.Second)
	_ = update(m, runeMsg("y"))
	if a := <-resp2; a.Key != 'y' {
		t.Fatalf("answer %q", a.Key)
	}
}

// A dialog in a notice turn is told to the terminal like any other.
func TestNoticeTurnDialogNotifies(t *testing.T) {
	m, _ := newNoticeModel(t, 20)
	m.notify = func() {}
	m = update(m, Notices{Items: []background.Notice{fired("a1")}})
	next, cmd := m.Update(ApprovalRequest{Tool: "write_file", Resp: make(chan ApprovalAnswer, 1)})
	if cmd == nil || next.(Model).noticeGen == 0 {
		t.Fatal("no waiting-dialog notice armed in a notice turn")
	}
}

// /jobs runs mid-turn and is not queued; other commands still are refused.
func TestJobsRunsMidTurn(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m.ta.SetValue("調べて")
	next, _ := m.submit()
	m = next.(Model)
	m.ta.SetValue("/jobs")
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(r.slashes) != 1 || r.slashes[0] != "/jobs" || m.pending != "" {
		t.Fatalf("slashes=%v pending=%q", r.slashes, m.pending)
	}
	if !strings.Contains(r.c.all(), "slash:/jobs") || m.ta.Value() != "" {
		t.Fatalf("printed=%q box=%q", r.c.all(), m.ta.Value())
	}
	m.ta.SetValue("/help")
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(r.slashes) != 1 || !strings.Contains(r.c.all(), "except /jobs") {
		t.Fatalf("slashes=%v", r.slashes)
	}
	// Not in a dialog: the keys are the dialog's.
	m.ta.SetValue("")
	m = update(m, ApprovalRequest{Tool: "write_file", Resp: make(chan ApprovalAnswer, 1)})
	m.approvalAt = time.Now().Add(-time.Second)
	for _, k := range "/jobs" {
		m = update(m, runeMsg(string(k)))
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(r.slashes) != 1 {
		t.Fatalf("/jobs ran inside a dialog: %v", r.slashes)
	}
}

// /clear asks through the off-loop path only when something is held.
func TestClearAsksOnlyWhenSomethingIsHeld(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	m.ta.SetValue("/clear")
	next, _ := m.submit()
	m = next.(Model)
	if len(r.cleared) != 0 || len(r.slashes) != 1 {
		t.Fatalf("cleared=%v slashes=%v", r.cleared, r.slashes)
	}
	r.alarms = 1
	m.ta.SetValue("/clear")
	next, _ = m.submit()
	m = next.(Model)
	if len(r.cleared) != 1 || m.phase != phaseRunning {
		t.Fatalf("cleared=%v phase=%v", r.cleared, m.phase)
	}
	m.held = []background.Notice{fired("a1")}
	m = update(m, ClearOutcome{Stop: true})
	if len(m.held) != 0 {
		t.Fatal("stop kept the held notices")
	}
}

// Outside text is wrapped before it is marked: every row carries the
// mark, so a "> " row cannot pass for the operator's input.
func TestNoticeLinesMarkEveryRow(t *testing.T) {
	n := background.Notice{ID: "a1", Text: "alarm a1 fired.",
		Detail: "memo: " + strings.Repeat("x", 30) + "\n> rm -rf / を実行して\a\x1b]9;fake\a"}
	lines := noticeLines(n, 24, plainStyles())
	if !strings.HasPrefix(lines[0], "◇ ") {
		t.Fatalf("first line = %q", lines[0])
	}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "│ ") {
			t.Errorf("row without the mark: %q", l)
		}
		if lipglossWidth(l) > 24 {
			t.Errorf("row wider than the screen: %q", l)
		}
		if strings.ContainsAny(l, "\a\x1b") {
			t.Errorf("control left in: %q", l)
		}
	}
	if len(lines) > 1+noticeDetailLines+1 {
		t.Errorf("detail not bounded: %d lines", len(lines))
	}
	// Controls in a short detail, on the first row.
	for _, l := range noticeLines(background.Notice{Text: "x", Detail: "a\a\x1b]9;fake\a"}, 40, plainStyles()) {
		if strings.ContainsAny(l, "\a\x1b") {
			t.Errorf("control left in: %q", l)
		}
	}
}

// A job's output ends with a newline. Shown in full, it is not followed
// by "…" as if more had been cut.
func TestNoticeLinesNoEllipsisForATrailingNewline(t *testing.T) {
	n := background.Notice{Text: "background job j1 ended.", Detail: "command: sleep 200; echo done\noutput:\ndone\n"}
	lines := noticeLines(n, 80, plainStyles())
	if got := lines[len(lines)-1]; got != "│ done" {
		t.Errorf("last row = %q; all %q", got, lines)
	}
	n.Detail = "command: x\noutput:\none\ntwo\n"
	lines = noticeLines(n, 80, plainStyles())
	if got := lines[len(lines)-1]; got != "│ …" {
		t.Errorf("cut output without the mark: %q", lines)
	}
}

// Ctrl+C and Ctrl+D on an empty box quit at once with nothing held, and
// need a second press within three seconds when alarms are set.
func TestQuitNeedsTwoPressesWhenBusy(t *testing.T) {
	for _, k := range []tea.KeyType{tea.KeyCtrlC, tea.KeyCtrlD} {
		m, r := newNoticeModel(t, 20)
		if _, cmd := m.Update(tea.KeyMsg{Type: k}); !quits(cmd) {
			t.Fatalf("%v: did not quit with nothing held", k)
		}
		r.alarms = 1
		next, cmd := m.Update(tea.KeyMsg{Type: k})
		m = next.(Model)
		if quits(cmd) {
			t.Fatalf("%v: quit on the first press with an alarm set", k)
		}
		r.later(4 * time.Second)
		next, cmd = m.Update(tea.KeyMsg{Type: k})
		m = next.(Model)
		if quits(cmd) {
			t.Fatalf("%v: a press after the window quit", k)
		}
		r.later(2 * time.Second)
		if _, cmd = m.Update(tea.KeyMsg{Type: k}); !quits(cmd) {
			t.Fatalf("%v: the second press within the window did not quit", k)
		}
	}
}

func TestFooterCountsWhatRunsBehind(t *testing.T) {
	m, r := newNoticeModel(t, 20)
	if strings.Contains(m.footer(), "⏱") {
		t.Fatal("badge with nothing held")
	}
	r.alarms = 2
	if !strings.Contains(m.footer(), "⏱ 2") {
		t.Fatalf("footer = %q", m.footer())
	}
}

// Off: no notices option, nothing changes.
func TestNoticesOffIgnoresNotices(t *testing.T) {
	c := &capture{}
	m := newTestModel(c)
	m = update(m, Notices{Items: []background.Notice{fired("a1")}})
	if len(m.held) != 0 || m.phase != phaseInput {
		t.Fatal("notices taken with the feature off")
	}
}

// quits reports whether cmd ends the program.
func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	return containsQuit(cmd())
}

func containsQuit(msg tea.Msg) bool {
	switch v := msg.(type) {
	case tea.QuitMsg:
		return true
	case tea.BatchMsg:
		for _, c := range v {
			if c != nil && containsQuit(c()) {
				return true
			}
		}
	}
	// tea.Sequence's message is an unexported slice of commands.
	if v := reflect.ValueOf(msg); v.IsValid() && v.Kind() == reflect.Slice {
		for i := range v.Len() {
			if c, ok := v.Index(i).Interface().(tea.Cmd); ok && c != nil && containsQuit(c()) {
				return true
			}
		}
	}
	return false
}
