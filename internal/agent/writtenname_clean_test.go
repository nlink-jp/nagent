package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// The written name is cleaned before it is judged: ".claude/settings.json/"
// names that file, and the approval screen must not call it an ordinary
// edit (design §12.7, upstream reconciliation; gem-agent a0af520).
func TestDecideCleansTheWrittenName(t *testing.T) {
	a, reg := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	p := reg.ProjectDir()
	for _, d := range []string{"docs", ".claude"} {
		if err := os.MkdirAll(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p, "docs", "x.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../docs/x.json", filepath.Join(p, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".claude/settings.json/", ".claude/settings.json/."} {
		d := a.decide(llm.ToolCall{ID: "x", Name: "write_file", Args: map[string]any{"path": path, "content": "x"}})
		if guardRank(d.Verdict) == 0 {
			t.Errorf("%s: %+v, want it guarded", path, d.Verdict)
		}
	}
}
