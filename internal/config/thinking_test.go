package config

import (
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/configtest"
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
	configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"turbo\"\n")
	if _, err := LoadWithOverrides(path, Overrides{}); err == nil || !strings.Contains(err.Error(), "thinking") {
		t.Errorf("invalid thinking loaded without error: %v", err)
	}
	configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"high\"\n")
	cfg, err := LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.Uses.Main.Thinking != "high" {
		t.Errorf("valid thinking: cfg=%v err=%v", cfg.Uses.Main.Thinking, err)
	}
	if cfg.Source("model.main.thinking") != ModelSetSource(configtest.Main) {
		t.Errorf("provenance = %v, want the model settings file", cfg.Source("model.main.thinking"))
	}
}

// --thinking flag (operator request): overrides the model settings file, and the
// literal "default" clears a configured level — the empty string
// already means "flag not given".
func TestThinkingFlagOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"low\"\n")

	cfg, err := LoadWithOverrides(path, Overrides{Thinking: "high"})
	if err != nil || cfg.Uses.Main.Thinking != "high" {
		t.Fatalf("flag override: thinking=%q err=%v", cfg.Uses.Main.Thinking, err)
	}
	if cfg.Source("model.main.thinking") != FromFlag {
		t.Errorf("provenance = %q, want %q", cfg.Source("model.main.thinking"), FromFlag)
	}

	cfg, err = LoadWithOverrides(path, Overrides{Thinking: "default"})
	if err != nil || cfg.Uses.Main.Thinking != "" {
		t.Fatalf("default sentinel: thinking=%q err=%v", cfg.Uses.Main.Thinking, err)
	}

	if _, err := LoadWithOverrides(path, Overrides{Thinking: "turbo"}); err == nil ||
		!strings.Contains(err.Error(), "thinking") {
		t.Errorf("invalid flag value must fail naming the knob: %v", err)
	}

	// Flag absent: the file value stands.
	cfg, err = LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.Uses.Main.Thinking != "low" {
		t.Errorf("no flag: thinking=%q err=%v", cfg.Uses.Main.Thinking, err)
	}
}

// gem-agent ADR-0118 §1: xhigh is one vocabulary — every key that names a level
// and the flag take it, and the error for an unknown word lists it.
func TestXHighIsAcceptedWhereverALevelIsNamed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"xhigh\"\n[model.risk]\nthinking = \"xhigh\"\n[model.librarian]\nthinking = \"xhigh\"\n")
	cfg, err := LoadWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatalf("xhigh in the file: %v", err)
	}
	if cfg.Uses.Main.Thinking != "xhigh" || cfg.Uses.Risk.Thinking != "xhigh" || cfg.Uses.Librarian.Thinking != "xhigh" {
		t.Errorf("loaded thinking=%q risk_thinking=%q librarian_thinking=%q", cfg.Uses.Main.Thinking, cfg.Uses.Risk.Thinking, cfg.Uses.Librarian.Thinking)
	}

	configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n")
	cfg, err = LoadWithOverrides(path, Overrides{Thinking: "xhigh"})
	if err != nil || cfg.Uses.Main.Thinking != "xhigh" {
		t.Errorf("--thinking xhigh: thinking=%q err=%v", cfg.Uses.Main.Thinking, err)
	}

	for _, table := range []string{"", "[model.risk]\n", "[model.librarian]\n"} {
		key := table
		configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"+table+"thinking = \"turbo\"\n")
		if _, err := LoadWithOverrides(path, Overrides{}); err == nil || !strings.Contains(err.Error(), "xhigh") {
			t.Errorf("%s = turbo: the error does not list xhigh: %v", key, err)
		}
	}
}
