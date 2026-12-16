package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func runeKey(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

// loadedFrom runs a command (a batch too) and returns the screen's
// content it carries.
func loadedFrom(t *testing.T, cmd tea.Cmd) (workerLoaded, bool) {
	t.Helper()
	if cmd == nil {
		return workerLoaded{}, false
	}
	switch msg := cmd().(type) {
	case workerLoaded:
		return msg, true
	case tea.BatchMsg:
		for _, c := range msg {
			if l, ok := loadedFrom(t, c); ok {
				return l, true
			}
		}
	}
	return workerLoaded{}, false
}

type screenRec struct {
	loads int
	done  []string
	turns []string
}

func workerModel(t *testing.T, rows int) (Model, *screenRec) {
	t.Helper()
	rec := &screenRec{}
	m := newTestModel(&capture{})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)
	data := WorkerData{Rows: []WorkerRow{
		{Section: "Runbooks", Key: "label", Text: "label — task\x1b[2J", Actions: []WorkerAction{
			{Key: "v", Label: "view", Command: "/runbook show label"},
			{Key: "d", Label: "disable", Confirm: true, ID: "disable"},
		}},
	}}
	for i := 0; i < rows; i++ {
		data.Rows = append(data.Rows, WorkerRow{Section: "Ledger", Key: fmt.Sprint("e", i), Text: fmt.Sprint("entry ", i)})
	}
	m.workerScreen = WorkerScreen{
		Load: func() WorkerData { rec.loads++; return data },
		Do: func(row WorkerRow, a WorkerAction) (WorkerData, string) {
			rec.done = append(rec.done, a.ID+" "+row.Key)
			return data, "did " + a.ID
		},
	}
	m.slashTurn = SlashTurn{Match: func(string) bool { return false }, Run: func(_ context.Context, in string) { rec.turns = append(rec.turns, in) }}
	return m, rec
}

// /worker opens the screen and loads it off the event loop (G7).
func TestWorkerScreenLoadsAsACommand(t *testing.T) {
	m, rec := workerModel(t, 0)
	m.ta.SetValue("/worker")
	next, cmd := m.Update(enter())
	m = next.(Model)
	if m.phase != phaseWorker || m.worker != nil || rec.loads != 0 {
		t.Fatalf("phase %v, loaded %d inline", m.phase, rec.loads)
	}
	if !strings.Contains(m.View(), m.msgs.WorkerLoading) {
		t.Fatal("no loading line")
	}
	l, ok := loadedFrom(t, cmd)
	if !ok || rec.loads != 1 {
		t.Fatal("the load did not run as a command")
	}
	next, _ = m.Update(l)
	m = next.(Model)
	view := m.View()
	if m.worker == nil || !strings.Contains(view, "label — task[2J") || strings.Contains(view, "\x1b[2J") {
		t.Fatalf("%q", view)
	}
}

// A writing action passes a confirmation row that defaults to no, then
// runs as a command; a viewing one closes the screen and runs its slash
// command as a turn (G12).
func TestWorkerScreenActions(t *testing.T) {
	m, rec := workerModel(t, 0)
	m.ta.SetValue("/worker")
	next, cmd := m.Update(enter())
	m = next.(Model)
	l, _ := loadedFrom(t, cmd)
	next, _ = m.Update(l)
	m = next.(Model)

	m = press(m, runeKey('d'))
	if m.workerConfirm == nil || !strings.Contains(m.View(), "disable label") {
		t.Fatal("no confirmation row")
	}
	next, cmd = m.Update(enter()) // Enter is no
	m = next.(Model)
	if cmd != nil || m.workerConfirm != nil || len(rec.done) != 0 {
		t.Fatal("Enter confirmed")
	}
	m = press(m, runeKey('d'))
	next, cmd = m.Update(runeKey('y'))
	m = next.(Model)
	if len(rec.done) != 0 {
		t.Fatal("the action ran on the event loop")
	}
	if l, ok := loadedFrom(t, cmd); !ok || l.Line != "did disable" || rec.done[0] != "disable label" {
		t.Fatalf("%+v %v", l, rec.done)
	}

	m = press(m, runeKey('v'))
	if m.phase != phaseRunning || len(rec.turns) != 1 || rec.turns[0] != "/runbook show label" {
		t.Fatalf("phase %v, turns %q", m.phase, rec.turns)
	}
}

func TestWorkerScreenCloses(t *testing.T) {
	for _, k := range []tea.KeyMsg{{Type: tea.KeyEsc}, runeKey('q')} {
		m, _ := workerModel(t, 0)
		next, _ := m.openWorker()
		m = press(next.(Model), k)
		if m.phase != phaseInput || m.worker != nil {
			t.Fatalf("%v did not close", k)
		}
	}
}

// Many rows stay within the frame, the cursor's row shown (the settings
// panel's window).
func TestWorkerScreenFitsTheFrame(t *testing.T) {
	m, _ := workerModel(t, 200)
	next, cmd := m.openWorker()
	m = next.(Model)
	l, _ := loadedFrom(t, cmd)
	next, _ = m.Update(l)
	m = next.(Model)
	for i := 0; i < 150; i++ {
		m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	view := m.View()
	if n := strings.Count(view, "\n") + 1; n > m.height {
		t.Fatalf("%d lines in a %d-row terminal", n, m.height)
	}
	if !strings.Contains(view, "entry 149") {
		t.Fatalf("the cursor's row is not shown:\n%s", view)
	}
}

// A selected row's detail is shown whole under the list, wrapped within
// the frame; a terminal too short for it says so; and the list does not
// move as the cursor leaves it (design §29.10).
func TestWorkerScreenDetail(t *testing.T) {
	callLine := "to call it: nagent worker fire label-issue --input issue=<integer> [--input-file comment=<path, or - for standard input>]"
	for _, height := range []int{30, 12} {
		m, _ := workerModel(t, 200)
		next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: height})
		m = next.(Model)
		m.resizing = false // the window has settled
		next, cmd := m.openWorker()
		m = next.(Model)
		l, _ := loadedFrom(t, cmd)
		l.Data.Rows[0].Detail = []string{"issue — integer\x1b[2J", callLine, "呼び方：" + strings.Repeat("長", 60) + "終"}
		next, _ = m.Update(l)
		m = next.(Model)
		view := m.View()
		if strings.Contains(view, "\x1b[2J") || strings.Contains(view, m.msgs.WorkerDetailCut) != (height != 30) {
			t.Fatalf("height %d:\n%s", height, view)
		}
		if height == 30 {
			flat := strings.Join(strings.Fields(view), " ")
			if !strings.Contains(flat, callLine) || !strings.Contains(flat, "終") {
				t.Fatalf("the detail is cut:\n%s", view)
			}
		}
		if n := strings.Count(view, "\n") + 1; n > height {
			t.Fatalf("%d lines in a %d-row terminal", n, height)
		}
		for _, line := range strings.Split(view, "\n") {
			if lipgloss.Width(line) > 60 {
				t.Fatalf("a line of %d cells", lipgloss.Width(line))
			}
		}
		rows := strings.Count(view, "entry ")
		view = press(m, tea.KeyMsg{Type: tea.KeyDown}).View()
		if strings.Contains(view, "to call it") || height == 30 && strings.Count(view, "entry ") != rows {
			t.Fatalf("height %d: %d rows, then\n%s", height, rows, view)
		}
	}
}
