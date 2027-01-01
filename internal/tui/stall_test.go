package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/uitext"
)

// A kind=openai session keeps lagent's warning after stallSeconds of
// silence (design §3.3, J-tui-1): its transport does not name a dead
// connection as the Vertex one does. The tests are lagent 8c9ad65's
// (internal/tui/observability_test.go, review3_test.go), on a model with
// StallWarning set.

func stallingModel(t *testing.T) Model {
	t.Helper()
	m, _ := runningModel(t)
	m.stallWarning = true
	return m
}

func TestStallWarningAfterSilence(t *testing.T) {
	m := stallingModel(t)
	m.turnStart = time.Now().Add(-(stallSeconds + 5) * time.Second)
	if v := m.View(); !strings.Contains(v, "stalled") {
		t.Errorf("no stall warning after %ds silence:\n%s", stallSeconds, v)
	}
	next, _ := m.Update(StreamUpdate{Kind: "chunk"})
	m = next.(Model)
	if strings.Contains(m.View(), "stalled") {
		t.Error("stall warning survived fresh data")
	}
}

// A long tool argument or a long prompt read is legitimate silence: no
// warning before stallSeconds, and the age still shows.
func TestLongSilenceUnderTheThresholdIsNotWarned(t *testing.T) {
	m := stallingModel(t)
	next, _ := m.Update(StreamUpdate{Kind: "chunk"})
	m = next.(Model)
	m.lastChunk = time.Now().Add(-40 * time.Second)
	v := m.View()
	if strings.Contains(v, "stalled") || !strings.Contains(v, "last 40s") {
		t.Errorf("40s of silence:\n%s", v)
	}
}

// During a tool the model stream is silent by design; a side call's
// chunk does not re-arm the detector, and ToolDone does.
func TestNoStallWarningWhileAToolRuns(t *testing.T) {
	m := stallingModel(t)
	next, _ := m.Update(StreamUpdate{Kind: "chunk"})
	m = next.(Model)
	next, _ = m.Update(ToolCall{Name: "shell_exec", Detail: "make build"})
	m = next.(Model)
	m.lastChunk = time.Now().Add(-(stallSeconds + 5) * time.Second)
	if strings.Contains(m.View(), "stalled") {
		t.Errorf("false stall warning during tool execution:\n%s", m.View())
	}
	next, _ = m.Update(StreamUpdate{Kind: "chunk"})
	m = next.(Model)
	m.lastChunk = time.Now().Add(-(stallSeconds + 5) * time.Second)
	if strings.Contains(m.View(), "stalled") {
		t.Errorf("side-call chunk re-armed the stall detector:\n%s", m.View())
	}
	next, _ = m.Update(ToolDone{Name: "shell_exec"})
	m = next.(Model)
	m.lastChunk = time.Now().Add(-(stallSeconds + 5) * time.Second)
	if !strings.Contains(m.View(), "stalled") {
		t.Errorf("real stall after the tool returned not warned:\n%s", m.View())
	}
}

// An interrupted tool must not disarm the next turn's detector.
func TestStallWarningRearmsOnTheNextTurn(t *testing.T) {
	m := stallingModel(t)
	next, _ := m.Update(ToolCall{Name: "shell_exec", Detail: "make"})
	m = next.(Model)
	next, _ = m.Update(TurnDone{})
	m = next.(Model)
	m.ta.SetValue("again")
	m = press(m, enter())
	m.lastChunk = time.Now().Add(-(stallSeconds + 5) * time.Second)
	if !strings.Contains(m.View(), "stalled") {
		t.Error("next turn's stall detector disarmed by the previous turn's tool")
	}
}

// A `!command` has no model stream: no warning.
func TestShellCommandNeverStallWarns(t *testing.T) {
	m := newTestModel(&capture{})
	m.stallWarning = true
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)
	m.shell = func(context.Context, string) {}
	m.ta.SetValue("!sleep 60")
	m = press(m, enter())
	m.lastChunk = time.Now().Add(-(stallSeconds + 5) * time.Second)
	if strings.Contains(m.View(), "stalled") {
		t.Errorf("stall warning for a shell command with no connection:\n%s", m.View())
	}
}

// The warning leaves the Ctrl+C hint on screen at 80 columns, in both
// languages: it is the way out of a stalled turn.
func TestStallWarningKeepsTheCtrlCHintAt80Columns(t *testing.T) {
	for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
		m := newTestModel(&capture{})
		m.stallWarning = true
		m.msgs = uitext.For(lang)
		next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
		m = next.(Model)
		m.ta.SetValue("go")
		m = press(m, enter())
		m.lastChunk = time.Now().Add(-(stallSeconds + 5) * time.Second)
		found := false
		for _, line := range strings.Split(m.View(), "\n") {
			if !strings.Contains(line, "stalled") && !strings.Contains(line, "データなし") {
				continue
			}
			found = true
			if hint := strings.TrimSpace(m.msgs.CtrlCHint); !strings.Contains(line, hint) {
				t.Errorf("%s: the warning line lost %q:\n%q", lang, hint, line)
			}
		}
		if !found {
			t.Errorf("%s: no warning line:\n%s", lang, m.View())
		}
	}
}
