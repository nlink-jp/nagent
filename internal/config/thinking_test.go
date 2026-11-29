package config

import (
	"github.com/nlink-jp/nagent/internal/backend"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gem-agent ADR-0025, gem-agent ADR-0118: [model].thinking accepts the five levels or empty;
// an unknown value is a startup error, never a silent fallback.
func TestThinkingValidation(t *testing.T) {
	for _, ok := range []string{"", "minimal", "low", "medium", "high", "xhigh"} {
		if !ValidThinking(backend.Vertex, ok) {
			t.Errorf("ValidThinking(%q) = false", ok)
		}
	}
	if ValidThinking(backend.Vertex, "ultra") {
		t.Error("unknown thinking level accepted")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	_ = os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"turbo\"\n"), 0o644)
	if _, err := LoadWithOverrides(path, Overrides{}); err == nil || !strings.Contains(err.Error(), "thinking") {
		t.Errorf("invalid thinking loaded without error: %v", err)
	}
	_ = os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"high\"\n"), 0o644)
	cfg, err := LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.Model.Main.Thinking != "high" {
		t.Errorf("valid thinking: cfg=%v err=%v", cfg.Model.Main.Thinking, err)
	}
	if cfg.Source("model.main.thinking") != FromFile {
		t.Errorf("provenance = %v, want file", cfg.Source("model.main.thinking"))
	}
}

// --thinking flag (operator request): overrides the file, and the
// literal "default" clears a configured level — the empty string
// already means "flag not given".
func TestThinkingFlagOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	_ = os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"low\"\n"), 0o644)

	cfg, err := LoadWithOverrides(path, Overrides{Thinking: "high"})
	if err != nil || cfg.Model.Main.Thinking != "high" {
		t.Fatalf("flag override: thinking=%q err=%v", cfg.Model.Main.Thinking, err)
	}
	if cfg.Source("model.main.thinking") != FromFlag {
		t.Errorf("provenance = %q, want %q", cfg.Source("model.main.thinking"), FromFlag)
	}

	cfg, err = LoadWithOverrides(path, Overrides{Thinking: "default"})
	if err != nil || cfg.Model.Main.Thinking != "" {
		t.Fatalf("default sentinel: thinking=%q err=%v", cfg.Model.Main.Thinking, err)
	}

	if _, err := LoadWithOverrides(path, Overrides{Thinking: "turbo"}); err == nil ||
		!strings.Contains(err.Error(), "thinking") {
		t.Errorf("invalid flag value must fail naming the knob: %v", err)
	}

	// Flag absent: the file value stands.
	cfg, err = LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.Model.Main.Thinking != "low" {
		t.Errorf("no flag: thinking=%q err=%v", cfg.Model.Main.Thinking, err)
	}
}

// gem-agent ADR-0118 §1: xhigh is one vocabulary — every key that names a level
// and the flag take it, and the error for an unknown word lists it.
func TestXHighIsAcceptedWhereverALevelIsNamed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	_ = os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"xhigh\"\n[model.risk]\nthinking = \"xhigh\"\n[model.librarian]\nthinking = \"xhigh\"\n"), 0o644)
	cfg, err := LoadWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatalf("xhigh in the file: %v", err)
	}
	if cfg.Model.Main.Thinking != "xhigh" || cfg.Model.Risk.Thinking != "xhigh" || cfg.Model.Librarian.Thinking != "xhigh" {
		t.Errorf("loaded thinking=%q risk_thinking=%q librarian_thinking=%q", cfg.Model.Main.Thinking, cfg.Model.Risk.Thinking, cfg.Model.Librarian.Thinking)
	}

	_ = os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"), 0o644)
	cfg, err = LoadWithOverrides(path, Overrides{Thinking: "xhigh"})
	if err != nil || cfg.Model.Main.Thinking != "xhigh" {
		t.Errorf("--thinking xhigh: thinking=%q err=%v", cfg.Model.Main.Thinking, err)
	}

	for _, table := range []string{"", "[model.risk]\n", "[model.librarian]\n"} {
		key := table
		_ = os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"+table+"thinking = \"turbo\"\n"), 0o644)
		if _, err := LoadWithOverrides(path, Overrides{}); err == nil || !strings.Contains(err.Error(), "xhigh") {
			t.Errorf("%s = turbo: the error does not list xhigh: %v", key, err)
		}
	}
}
