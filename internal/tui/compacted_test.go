package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// From lagent 8c9ad65 internal/tui/model_test.go (design B-tui-03): a
// /compact that replaced history clears the gauge as /clear does — the
// last round's count describes the conversation it replaced. The total
// is the process's and stays.
func TestCompactedResetsContextGauge(t *testing.T) {
	m := New(Options{
		StartTurn: func(ctx context.Context, input string) {},
		Printer:   (&capture{}).printer,
		ModelName: "gemma",
	})
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = next.(Model)
	next, _ = m.Update(ContextWindow{Tokens: 1_048_576})
	m = next.(Model)
	next, _ = m.Update(Usage{Prompt: 11800, Output: 500, Cached: 5900})
	m = next.(Model)
	before := m.footer()
	next, _ = m.Update(Compacted{})
	m = next.(Model)
	v := m.footer()
	if !strings.Contains(v, "–/1.0M") || strings.Contains(v, "cache") || !strings.Contains(v, "12.3k") {
		t.Errorf("after a compaction: %q (before: %q)", v, before)
	}
}
