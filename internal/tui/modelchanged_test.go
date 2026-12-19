package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/nlink-jp/nagent/internal/uitext"
)

// /model tells the footer the new model (nagent design §30.6).
func TestTheFooterFollowsAModelSwitch(t *testing.T) {
	m := New(Options{Msgs: uitext.For(uitext.EN), Theme: "notty", ModelName: "neon-model"})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	next, _ = next.(Model).Update(ModelChanged{Name: "inkling\x1b[2Jmodel", StallWarning: true})
	m = next.(Model)
	if f := m.footer(); !strings.Contains(f, "inkling") || strings.Contains(f, "neon-model") || strings.Contains(f, "\x1b[2J") {
		t.Errorf("footer = %q", f)
	}
	if !m.stallWarning {
		t.Error("the stall warning did not follow")
	}
}
