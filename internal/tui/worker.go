package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// WorkerAction is one thing the operator can do to a row of the /worker
// screen (design §12.9). Screen keys are the operator's input, out of
// the model's reach.
type WorkerAction struct {
	// Key is the single key that starts it.
	Key   string
	Label string
	// Command, when set, closes the screen and runs this slash command as
	// a turn: viewing prints into the conversation, and what widens
	// power ("enable", restoring) renders and asks on the same path as
	// /runbook (G12).
	Command string
	// Confirm passes the action through a yes/no row in the screen first,
	// defaulting to "no": every writing action does.
	Confirm bool
	// ID names the action to WorkerScreen.Do.
	ID string
}

// WorkerRow is one line of the screen.
type WorkerRow struct {
	Section string
	// Key names what the row is about: a runbook, a ledger entry, or
	// the worker.
	Key string
	// Seen is the fingerprint of the entry's runbook as the screen showed
	// it: an approval holds only for that one (design §31.10).
	Seen    string
	Text    string
	Actions []WorkerAction
	// Detail is shown under the rows while this one is selected, wrapped
	// at the screen's width; where the screen is too short for all of it,
	// a last line says so.
	Detail []string
}

// WorkerData is the screen's content. The TUI holds none of its own: it
// renders what it is given.
type WorkerData struct {
	Rows []WorkerRow
	// Note is a line above the rows (the set does not load, say).
	Note string
}

// WorkerScreen fills the /worker screen. Both run as tea.Cmd, outside
// the event loop: loading the set resolves directories and may wait on
// a macOS dialog (G7).
type WorkerScreen struct {
	Load func() WorkerData
	// Do runs an action and returns the refreshed screen and a line to
	// print into the conversation.
	Do func(row WorkerRow, action WorkerAction) (WorkerData, string)
}

// minWorkerRows is the fewest lines of the list kept beside a row's
// detail: below it the detail is left out.
const minWorkerRows = 4

// workerLoaded carries the screen's content back to the event loop.
type workerLoaded struct {
	// Exported, so the ingress makes them inert (inert.go reaches only
	// the fields it can set).
	Data WorkerData
	Line string
}

// workerPending is an action waiting on its confirmation row.
type workerPending struct {
	row    WorkerRow
	action WorkerAction
}

func (m Model) openWorker() (tea.Model, tea.Cmd) {
	if m.workerScreen.Load == nil {
		return m, m.emit(m.st.errS.Render(m.msgs.WorkerUnavailable))
	}
	m.phase = phaseWorker
	m.worker = nil
	m.workerCursor = 0
	m.workerConfirm = nil
	m.settingsTotal = m.settingsPlan()
	load := m.workerScreen.Load
	return m, func() tea.Msg { return workerLoaded{Data: load()} }
}

func (m Model) closeWorker() (tea.Model, tea.Cmd) {
	m.phase = phaseInput
	m.worker = nil
	m.workerConfirm = nil
	m.ta.Focus()
	return m, textarea.Blink
}

func (m Model) workerRows() []WorkerRow {
	if m.worker == nil {
		return nil
	}
	return m.worker.Rows
}

func (m Model) updateWorker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.workerConfirm != nil {
		// Only "y" says yes; any other key — Enter included — is no.
		p := m.workerConfirm
		m.workerConfirm = nil
		if strings.ToLower(msg.String()) != "y" {
			return m, nil
		}
		return m, m.workerDo(p.row, p.action)
	}
	rows := m.workerRows()
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		return m.closeWorker()
	case tea.KeyUp:
		m.workerCursor = wrapCursor(m.workerCursor-1, len(rows))
		return m, nil
	case tea.KeyDown, tea.KeyTab:
		m.workerCursor = wrapCursor(m.workerCursor+1, len(rows))
		return m, nil
	}
	key := strings.ToLower(msg.String())
	if key == "q" {
		return m.closeWorker()
	}
	if m.workerCursor >= len(rows) {
		return m, nil
	}
	row := rows[m.workerCursor]
	for _, a := range row.Actions {
		if a.Key != key {
			continue
		}
		switch {
		case a.Command != "":
			next, cmd := m.closeWorker()
			nm := next.(Model)
			if nm.slashTurn.Run == nil {
				return nm, cmd
			}
			return nm.startSlashTurn(a.Command)
		case a.Confirm:
			m.workerConfirm = &workerPending{row: row, action: a}
			return m, nil
		default:
			return m, m.workerDo(row, a)
		}
	}
	return m, nil
}

func (m Model) workerDo(row WorkerRow, a WorkerAction) tea.Cmd {
	do := m.workerScreen.Do
	if do == nil {
		return nil
	}
	return func() tea.Msg {
		data, line := do(row, a)
		return workerLoaded{Data: data, Line: line}
	}
}

// workerViewIn renders the screen within height rows, as the settings
// panel is (settingsViewIn): the same chrome and the same window.
func (m Model) workerViewIn(height int) string {
	if height > 0 && height < minSettingsHeight {
		return m.st.user.Render(m.msgs.WorkerTitle) + "\n" + m.st.hint.Render(m.msgs.SettingsTooShort)
	}
	var b strings.Builder
	b.WriteString(m.st.user.Render(m.msgs.WorkerTitle) + m.st.hint.Render(m.msgs.WorkerHint))
	if m.worker == nil {
		b.WriteString("\n" + m.st.hint.Render(m.msgs.WorkerLoading))
		return b.String()
	}
	if m.worker.Note != "" {
		b.WriteString("\n" + m.st.hint.Render(m.worker.Note))
	}
	rows := m.worker.Rows
	budget := height - 6
	// The most any row has is kept free, so the list does not move as the
	// cursor does, and the list keeps its fewest lines.
	detail := 0
	for _, row := range rows {
		detail = max(detail, len(m.detailLines(row)))
	}
	detail = max(min(detail, budget-minWorkerRows), 0)
	budget = max(budget-detail, 1)
	start, end := windowAround(m.workerCursor, len(rows), budget, func(i int) bool {
		return i == 0 || rows[i].Section != rows[i-1].Section
	})
	if start > 0 {
		b.WriteString("\n" + m.st.hint.Render(fmt.Sprintf(m.msgs.SettingsMoreAboveFmt, start)))
	}
	section := ""
	for i := start; i < end; i++ {
		row := rows[i]
		if row.Section != section || i == start {
			section = row.Section
			b.WriteString("\n" + m.st.status.Render(section))
		}
		marker, text := "  ", row.Text
		if i == m.workerCursor {
			marker, text = m.st.selected.Render("▶ "), m.st.selected.Render(text)
		}
		b.WriteString("\n" + marker + text)
	}
	if end < len(rows) {
		b.WriteString("\n" + m.st.hint.Render(fmt.Sprintf(m.msgs.SettingsMoreBelowFmt, len(rows)-end)))
	}
	if detail > 0 && m.workerCursor < len(rows) {
		lines := m.detailLines(rows[m.workerCursor])
		if len(lines) > detail {
			// A call line cut short would still look like one to copy.
			lines = append(lines[:detail-1:detail-1], m.msgs.WorkerDetailCut)
		}
		for _, l := range lines {
			b.WriteString("\n" + m.st.hint.Render(workerDetailIndent+l))
		}
	}
	switch {
	case m.workerConfirm != nil:
		b.WriteString("\n" + m.st.tool.Render(fmt.Sprintf(m.msgs.WorkerConfirmFmt, m.workerConfirm.action.Label, m.workerConfirm.row.Key)))
	case m.workerCursor < len(rows) && len(rows[m.workerCursor].Actions) > 0:
		var keys []string
		for _, a := range rows[m.workerCursor].Actions {
			keys = append(keys, a.Key+" "+a.Label)
		}
		b.WriteString("\n" + m.st.hint.Render(strings.Join(keys, " · ")))
	default:
		b.WriteString("\n")
	}
	return b.String()
}

const workerDetailIndent = "    "

// detailLines are a row's detail at the screen's width, wrapped between
// words: the frame cuts a longer line and leaves no mark.
func (m Model) detailLines(row WorkerRow) []string {
	inner := m.width - 1 - len(workerDetailIndent)
	if m.width <= 0 || inner < 1 {
		return row.Detail
	}
	var out []string
	for _, l := range row.Detail {
		out = append(out, wrapAtSpaces(l, inner)...)
	}
	return out
}

// wrapAtSpaces breaks a line at its spaces, and inside a word only when
// the word is wider than the line. ansi.Wrap breaks after a hyphen too,
// which would split the flags of a call line.
func wrapAtSpaces(s string, width int) []string {
	var out []string
	line := ""
	for _, word := range strings.Split(s, " ") {
		switch {
		case line == "":
			line = word
		case ansi.StringWidth(line)+1+ansi.StringWidth(word) <= width:
			line += " " + word
			continue
		default:
			out, line = append(out, line), word
		}
		if ansi.StringWidth(line) > width {
			parts := strings.Split(ansi.Hardwrap(line, width, true), "\n")
			out, line = append(out, parts[:len(parts)-1]...), parts[len(parts)-1]
		}
	}
	return append(out, line)
}

// windowAround picks rows[start:end] holding the cursor within budget
// lines, a row that opens a section costing one more (settingsWindow's
// rule, for any list).
func windowAround(cursor, n, budget int, opens func(i int) bool) (int, int) {
	if n == 0 {
		return 0, 0
	}
	if budget < 1 {
		budget = 1
	}
	lines := func(s, e int) int {
		c := e - s
		for i := s; i < e; i++ {
			if i == s || opens(i) {
				c++
			}
		}
		return c
	}
	cursor = wrapCursor(cursor, n)
	start, end := cursor, cursor+1
	for {
		grew := false
		if end < n && lines(start, end+1) <= budget {
			end++
			grew = true
		}
		if start > 0 && lines(start-1, end) <= budget {
			start--
			grew = true
		}
		if !grew {
			return start, end
		}
	}
}
