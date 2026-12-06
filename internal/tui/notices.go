package tui

// Notices from behind the conversation — alarms now, background jobs
// later — and when they reach the model (design §20.4, §20.6, §20.10,
// §20.12). The front end decides, because only it knows whether the
// operator is typing, a dialog is open, or the operator has spoken since
// the last notice turn.

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/background"
)

// Notices is a batch the background manager delivered: what happened in
// one tick, or one operator action. Requeue marks notices handed back
// by a turn that never recorded them (a blocked prompt): they are held
// again, not shown again.
//
// The items are not made inert at the ingress the way the other
// messages are (inertMsg): they are the text of a turn, and rewriting
// them would change what the model is sent. Their display goes through
// noticeLines, which makes it inert.
type Notices struct {
	Items   []background.Notice
	Requeue bool
}

// ClearOutcome is /clear's answer about what ran behind the
// conversation (design §20.11): Continue carries the held notices into
// the new conversation, Stop drops them. Neither: the clear was
// cancelled and nothing changed. Moved is what each moved output file's
// old path became, for the notices that name one.
type ClearOutcome struct {
	Continue, Stop bool
	Moved          map[string]string
}

// NoticeOptions wires the notices. Start nil turns all of it off: no
// notice is held, started or shown, and /jobs and the footer counts
// are absent (the plain REPL, -p, worker children).
type NoticeOptions struct {
	// Start launches a turn the notices start; completion arrives as
	// TurnDone. It must not block.
	Start func(ctx context.Context, notices []background.Notice)
	// StartWith launches the operator's turn with held notices put
	// before it; completion arrives as TurnDone. It must not block.
	StartWith func(ctx context.Context, input string, notices []background.Notice)
	// Bound is [background].notice_turns: the turns notices may start
	// between two of the operator's own. 0 never starts one.
	Bound int
	// Counts reports the alarms set and jobs running, for the footer
	// and the quit keys.
	Counts func() (alarms, jobs int)
	// Clear runs /clear when something runs behind or notices are held:
	// it asks, and sends ClearOutcome and TurnDone. It must not block.
	Clear func(ctx context.Context, held int)
	// Record writes a notice_turn record and event: outcome started or
	// held_at_bound, the notices it carried, the chain so far.
	Record func(outcome string, notices, chain int)
}

const (
	// noticeRecheckEvery is how often held notices are looked at again
	// while something keeps them from starting a turn.
	noticeRecheckEvery = time.Second
	// quitWindow is how long the first Ctrl+C or Ctrl+D on an empty box
	// waits for the second while something is held (design §20.12).
	quitWindow = 3 * time.Second
	// noticeDetailLines bounds a notice's outside text on screen.
	noticeDetailLines = 3
)

// Outcomes of the notice_turn record (design §20.15).
const (
	NoticeTurnStarted     = "started"
	NoticeTurnHeldAtBound = "held_at_bound"
)

// noticeRecheck is one scheduled look at the held notices.
type noticeRecheck struct{ gen int }

func (m *Model) noticesOn() bool { return m.notices.Start != nil }

// startable reports whether a held notice may start a turn: an
// operator's own cancellation only rides along (design §20.10).
func (m *Model) startable() bool {
	for _, n := range m.held {
		if n.StartsTurn {
			return true
		}
	}
	return false
}

// busy reports whether alarms are set or jobs run.
func (m *Model) busy() bool {
	if m.notices.Counts == nil {
		return false
	}
	a, j := m.notices.Counts()
	return a+j > 0
}

// receiveNotices holds what arrived, shows it, and decides whether it
// starts a turn now.
func (m *Model) receiveNotices(n Notices) tea.Cmd {
	if !m.noticesOn() || len(n.Items) == 0 {
		return nil
	}
	if n.Requeue {
		m.held = append(append([]background.Notice(nil), n.Items...), m.held...)
		return nil
	}
	m.held = append(m.held, n.Items...)
	var lines []string
	for _, it := range n.Items {
		lines = append(lines, noticeLines(it, m.width, m.st)...)
	}
	cmds := []tea.Cmd{m.emitJoined(lines...)}
	if m.stopped && m.startable() {
		cmds = append(cmds, m.emit(m.st.hint.Render(fmt.Sprintf(m.msgs.NoticeHeldFmt, len(m.held)))))
	}
	cmds = append(cmds, m.tryNotices())
	return tea.Batch(cmds...)
}

// tryNotices starts a turn with the held notices when the §20.4 table
// says now, and otherwise leaves them held: looking again shortly while
// only time or the box stands in the way, and not at all where only
// the operator's next message releases them.
func (m *Model) tryNotices() tea.Cmd {
	if !m.noticesOn() || !m.startable() || m.stopped {
		return nil
	}
	if m.phase != phaseInput {
		// A turn ends through TurnDone, which decides again; a panel
		// closes into the input phase, which the recheck sees.
		return m.armRecheck()
	}
	if m.chain >= m.notices.Bound {
		if m.boundShown {
			return nil
		}
		m.boundShown = true
		if m.notices.Record != nil {
			m.notices.Record(NoticeTurnHeldAtBound, len(m.held), m.chain)
		}
		line := fmt.Sprintf(m.msgs.NoticeBoundFmt, m.notices.Bound)
		if m.notices.Bound == 0 {
			line = m.msgs.NoticeNeverStarts
		}
		return m.emit(m.st.hint.Render(line))
	}
	// Not under the operator's hands: what they type could answer the
	// turn's first dialog (design §20.4).
	if strings.TrimSpace(m.ta.Value()) != "" || (!m.lastKeyAt.IsZero() && m.clock().Sub(m.lastKeyAt) < NoticeQuiet) {
		return m.armRecheck()
	}
	return m.startNoticeTurn()
}

func (m *Model) armRecheck() tea.Cmd {
	if m.recheckArmed {
		return nil
	}
	m.recheckArmed = true
	m.recheckGen++
	gen := m.recheckGen
	return tea.Tick(noticeRecheckEvery, func(time.Time) tea.Msg { return noticeRecheck{gen: gen} })
}

func (m *Model) recheck(r noticeRecheck) tea.Cmd {
	if r.gen != m.recheckGen {
		return nil
	}
	m.recheckArmed = false
	return m.tryNotices()
}

// startNoticeTurn sends every held notice in one turn. The input box is
// left alone: it is empty, and stays the operator's.
func (m *Model) startNoticeTurn() tea.Cmd {
	items := m.takeHeld()
	m.chain++
	m.noticeTurn = true
	if m.notices.Record != nil {
		m.notices.Record(NoticeTurnStarted, len(items), m.chain)
	}
	m.phase = phaseRunning
	m.status = m.msgs.StatusNotice
	m.beginTurnStats()
	m.live.Reset()
	ctx, cancel := context.WithCancel(m.baseCtx)
	m.cancelTurn = cancel
	m.notices.Start(ctx, items)
	return m.spin.Tick
}

func (m *Model) takeHeld() []background.Notice {
	items := m.held
	m.held = nil
	return items
}

// operatorTurn starts the operator's own model turn, with any held
// notices before it, and resets the chain: the operator has spoken
// (design §20.6).
func (m *Model) operatorTurn(ctx context.Context, input string) {
	m.chain = 0
	m.boundShown = false
	m.stopped = false
	m.noticeTurn = false
	if m.noticesOn() && len(m.held) > 0 && m.notices.StartWith != nil {
		m.notices.StartWith(ctx, input, m.takeHeld())
		return
	}
	if m.startTurn != nil {
		m.startTurn(ctx, input)
	}
}

// afterTurn is the notices' part of a turn's end: a clean end decides
// again; an interrupted or failed one holds them for the operator's
// next message (design §20.4) and says so.
func (m *Model) afterTurn(clean bool) tea.Cmd {
	m.noticeTurn = false
	if !m.noticesOn() {
		return nil
	}
	if !clean {
		m.stopped = true
		if len(m.held) > 0 {
			return m.emit(m.st.hint.Render(fmt.Sprintf(m.msgs.NoticeHeldFmt, len(m.held))))
		}
		return nil
	}
	return m.tryNotices()
}

// clearOutcome applies /clear's answer to the held notices.
func (m *Model) clearOutcome(c ClearOutcome) {
	switch {
	case c.Stop:
		m.held = nil
		m.resetContextGauge()
	case c.Continue:
		for i := range m.held {
			m.held[i] = m.held[i].FromPrevious().Relocated(c.Moved)
		}
		m.resetContextGauge()
	}
}

// startClear runs /clear through the off-loop path when it has to ask
// (design §20.11).
func (m Model) startClear(input string) (tea.Model, tea.Cmd) {
	m.phase = phaseRunning
	m.status = m.msgs.StatusClearing
	m.beginTurnStats()
	m.toolRunning = true
	ctx, cancel := context.WithCancel(m.baseCtx)
	m.cancelTurn = cancel
	m.notices.Clear(ctx, len(m.held))
	return m, tea.Batch(m.emit(m.echoLine(">", input)), m.spin.Tick)
}

// quitBusy decides an empty-box Ctrl+C or Ctrl+D while alarms or jobs
// are held: the first warns, a second within quitWindow quits.
func (m *Model) quitBusy(key string) (quit bool, cmd tea.Cmd) {
	if !m.busy() {
		return true, nil
	}
	now := m.clock()
	if !m.quitArmedAt.IsZero() && now.Sub(m.quitArmedAt) <= quitWindow {
		return true, nil
	}
	m.quitArmedAt = now
	return false, m.emit(m.st.warn.Render(fmt.Sprintf(m.msgs.QuitBusyFmt, key)))
}

// backgroundBadge is the footer's count of what runs behind: ⏱ alarms,
// ⚙ running jobs (design §20.10). Empty when nothing does.
func (m Model) backgroundBadge() string {
	if m.notices.Counts == nil {
		return ""
	}
	a, j := m.notices.Counts()
	var parts []string
	if a > 0 {
		parts = append(parts, fmt.Sprintf("⏱ %d", a))
	}
	if j > 0 {
		parts = append(parts, fmt.Sprintf("⚙ %d", j))
	}
	return strings.Join(parts, " · ")
}

// isJobsCommand reports a /jobs line: the one command that runs in the
// middle of a turn, since it touches neither the conversation nor the
// queued text (design §20.10).
func isJobsCommand(text string) bool {
	f := strings.Fields(text)
	return len(f) > 0 && f[0] == "/jobs"
}
