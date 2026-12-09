package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/nlink-jp/nagent/internal/sandbox"
)

// titleModel is a model whose title, auto mode and ceiling the test sets.
func titleModel(t *testing.T, title *string) Model {
	t.Helper()
	m := New(Options{Theme: "notty", ModelName: "the-model",
		AutoState:     func() bool { return true },
		ReadOnlyState: func() sandbox.Ceiling { return sandbox.Ceiling{ReadOnly: true} },
		Title:         func() string { return *title }})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	return next.(Model)
}

// The title sits after the marks and ahead of the model (design §26.7).
func TestFooterTitleAfterTheMarks(t *testing.T) {
	title := "the parser fix"
	m := titleModel(t, &title)
	f := ansi.Strip(m.footer())
	ti, auto, ro, model := strings.Index(f, title), strings.Index(f, "⚡auto"), strings.Index(f, "read-only"), strings.Index(f, "the-model")
	if ti < 0 || auto < 0 || ro < 0 || model < 0 || ti < auto || ti < ro || model < ti {
		t.Errorf("footer order: %q", f)
	}
}

func TestFooterWithoutATitleIsUnchanged(t *testing.T) {
	title := ""
	m := titleModel(t, &title)
	without := m.footer()
	m2 := New(Options{Theme: "notty", ModelName: "the-model",
		AutoState:     func() bool { return true },
		ReadOnlyState: func() sandbox.Ceiling { return sandbox.Ceiling{ReadOnly: true} }})
	next, _ := m2.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	if want := next.(Model).footer(); without != want {
		t.Errorf("an empty title changed the footer:\n%q\n%q", without, want)
	}
}

// Cut at 32 cells with "…", full-width characters counting two.
func TestFooterTitleIsCut(t *testing.T) {
	for _, title := range []string{strings.Repeat("a", 50), strings.Repeat("題", 30), "exactly-thirty-two-cells-long-ok"} {
		m := titleModel(t, &title)
		f := ansi.Strip(m.footer())
		head := f[strings.Index(f, "read-only · ")+len("read-only · "):]
		head = head[:strings.Index(head, " · the-model")]
		if w := ansi.StringWidth(head); w > footerTitleCells {
			t.Errorf("%q shows as %q, %d cells", title, head, w)
		}
		if ansi.StringWidth(title) > footerTitleCells && !strings.HasSuffix(head, "…") {
			t.Errorf("%q was cut without a mark: %q", title, head)
		}
		if ansi.StringWidth(title) <= footerTitleCells && head != title {
			t.Errorf("%q fits and was changed: %q", title, head)
		}
	}
}

// The footer follows the title as it changes, and TitleChanged asks for
// a drawing with nothing else.
func TestFooterFollowsTheTitle(t *testing.T) {
	title := "first"
	m := titleModel(t, &title)
	title = "second"
	next, cmd := m.Update(TitleChanged{})
	if cmd != nil {
		t.Error("TitleChanged returned a command")
	}
	if f := ansi.Strip(next.(Model).View()); !strings.Contains(f, "second") || strings.Contains(f, "first ·") {
		t.Errorf("footer did not follow the title: %q", f)
	}
}

// The documents say 32 cells; written as a number here.
func TestFooterTitleCutsAtThirtyTwoCells(t *testing.T) {
	title := strings.Repeat("a", 50)
	m := titleModel(t, &title)
	f := ansi.Strip(m.footer())
	head := f[strings.Index(f, "read-only · ")+len("read-only · "):]
	head = head[:strings.Index(head, " · the-model")]
	if w := ansi.StringWidth(head); w != 32 {
		t.Errorf("the title takes %d cells, want 32: %q", w, head)
	}
}
