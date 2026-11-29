package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

const vertexBase = "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"

// gem-agent ADR-0082 §2: the slot exists as soon as a key is set, and its
// model is the named one or the main one. The rule itself is
// internal/backend's (its tests pin the table); this pins that the
// [model.risk] table reaches it.
func TestRiskSlotSemantics(t *testing.T) {
	cases := []struct {
		name, body string
		slot       bool
		model      string
	}{
		{"unset rides the main backend", "", false, "m"},
		{"model only", "[model.risk]\nname = \"judge\"\n", true, "judge"},
		{"model and level", "[model.risk]\nname = \"judge\"\nthinking = \"low\"\n", true, "judge"},
		{"level only puts the main name on a slot", "[model.risk]\nthinking = \"low\"\n", true, "m"},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(vertexBase+c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadWithOverrides(path, Overrides{})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := cfg.Uses.Risk.Own; got != c.slot {
			t.Errorf("%s: risk Own = %v, want %v", c.name, got, c.slot)
		}
		if got := cfg.Uses.Risk.Model; got != c.model {
			t.Errorf("%s: risk model = %q, want %q", c.name, got, c.model)
		}
	}
}

// The keys load from the file with provenance, and the level is
// validated with [model.main].thinking's vocabulary (gem-agent ADR-0025 §1).
func TestRiskSlotLoadsAndValidates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(vertexBase+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("[model.risk]\nname = \"judge\"\nthinking = \"low\"\n")
	cfg, err := LoadWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Model.Risk.Name != "judge" || cfg.Model.Risk.Thinking != "low" {
		t.Errorf("loaded risk=%+v", cfg.Model.Risk)
	}
	for _, key := range []string{"model.risk.name", "model.risk.thinking"} {
		if cfg.Source(key) != FromFile {
			t.Errorf("provenance of %s = %v, want file", key, cfg.Source(key))
		}
	}

	write("[model.risk]\nthinking = \"turbo\"\n")
	if _, err := LoadWithOverrides(path, Overrides{}); err == nil || !strings.Contains(err.Error(), "[model.risk].thinking") {
		t.Errorf("invalid [model.risk].thinking loaded without a naming error: %v", err)
	}

	// Unset keys are unset — not the main model's values copied in —
	// so /settings can say "same as main" and the agent can tell the two
	// cases apart.
	write("")
	cfg, err = LoadWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Risk.Own || cfg.Uses.Risk.Follows != backend.Main {
		t.Errorf("no keys set, but risk = %+v", cfg.Uses.Risk)
	}
	if cfg.Source("model.risk.name") != FromDefault {
		t.Errorf("provenance of unset model.risk.name = %v", cfg.Source("model.risk.name"))
	}
}

// --model moves the main name, and an unset slot follows it (gem-agent
// ADR-0082 §2): the tier keeps judging on the model the operator chose for
// the run, without a second flag.
func TestRiskModelFollowsModelOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(vertexBase), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadWithOverrides(path, Overrides{Model: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Uses.Risk.Model; got != "other" {
		t.Errorf("risk model = %q after --model other", got)
	}
}
