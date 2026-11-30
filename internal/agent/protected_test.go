package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// Design §12.7, G1: decide applies the registry's protected places after
// Classify, so a write into nagent's own places inside the project is
// the operator's alone — neither auto-approval, a policy nor the model
// tier answers it.
func TestDecideKeepsWritesOutOfTheProtectedPlaces(t *testing.T) {
	a, reg := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	place := filepath.Join(reg.ProjectDir(), "nagent")
	reg.SetProtected([]string{place})
	d := a.decide(llm.ToolCall{ID: "x", Name: "write_file", Args: map[string]any{"path": "nagent/runbooks/plant.md", "content": "x"}})
	if !d.Verdict.OperatorOnly {
		t.Errorf("a write into a protected place = %+v, want operator-only", d.Verdict)
	}
	d = a.decide(llm.ToolCall{ID: "y", Name: "write_file", Args: map[string]any{"path": "notes.md", "content": "x"}})
	if d.Verdict.OperatorOnly {
		t.Errorf("an ordinary write = %+v, want it unchanged", d.Verdict)
	}
	reg.SetProtected(nil)
	d = a.decide(llm.ToolCall{ID: "z", Name: "write_file", Args: map[string]any{"path": "nagent/runbooks/plant.md", "content": "x"}})
	if d.Verdict.OperatorOnly {
		t.Errorf("no places, yet %+v", d.Verdict)
	}
}

// A link in the project that leads into a place is judged by where it
// leads (withRealPaths before Protect; pre-release review, #8).
func TestDecideFollowsALinkIntoAProtectedPlace(t *testing.T) {
	a, reg := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	place := filepath.Join(reg.ProjectDir(), "guarded")
	if err := os.Mkdir(place, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(place, filepath.Join(reg.ProjectDir(), "innocent")); err != nil {
		t.Fatal(err)
	}
	reg.SetProtected([]string{place})
	d := a.decide(llm.ToolCall{ID: "x", Name: "write_file", Args: map[string]any{"path": "innocent/config.toml", "content": "x"}})
	if !d.Verdict.OperatorOnly {
		t.Errorf("a write through a link into a place = %+v, want operator-only", d.Verdict)
	}
}
