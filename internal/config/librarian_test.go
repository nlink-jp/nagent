package config

import (
	"github.com/nlink-jp/nagent/internal/configtest"
	"path/filepath"
	"strings"
	"testing"
)

func writeLibCfg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	configtest.WriteAt(t, path, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"+body)
	return path
}

// gem-agent ADR-0083 §1: the feature is an opt-in. Nothing set means every tool
// is advertised, exactly as before the record.
func TestAdvertiseDefaultsToAll(t *testing.T) {
	cfg, err := LoadWithOverrides(writeLibCfg(t, ""), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MCP.Advertise != "all" || cfg.MCP.OnRequest() {
		t.Errorf("default advertise = %q, OnRequest = %v; want all / false", cfg.MCP.Advertise, cfg.MCP.OnRequest())
	}
	if cfg.Source("mcp.advertise") != FromDefault {
		t.Errorf("provenance = %v, want default", cfg.Source("mcp.advertise"))
	}
}

func TestAdvertiseOnRequestAndPreloadLoad(t *testing.T) {
	cfg, err := LoadWithOverrides(writeLibCfg(t, "[mcp]\nadvertise = \"on-request\"\npreload = [\"tor-exit-lookup\", \"asn-lookup\"]\n"), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.MCP.OnRequest() {
		t.Error("on-request not recognised")
	}
	if len(cfg.MCP.Preload) != 2 || cfg.MCP.Preload[0] != "tor-exit-lookup" {
		t.Errorf("preload = %v", cfg.MCP.Preload)
	}
	for _, key := range []string{"mcp.advertise", "mcp.preload"} {
		if cfg.Source(key) != FromFile {
			t.Errorf("provenance of %s = %v, want file", key, cfg.Source(key))
		}
	}
}

// Strict config: an unknown value names the key and the accepted
// values, rather than silently falling back to "all".
func TestAdvertiseRejectsUnknownValue(t *testing.T) {
	_, err := LoadWithOverrides(writeLibCfg(t, "[mcp]\nadvertise = \"lazy\"\n"), Overrides{})
	if err == nil || !strings.Contains(err.Error(), "advertise") || !strings.Contains(err.Error(), "on-request") {
		t.Errorf("unknown advertise value loaded without a naming error: %v", err)
	}
}

// gem-agent ADR-0083 §2: the librarian slot follows gem-agent ADR-0082's
// table, and an unwritten librarian rides the model tier.
func TestLibrarianSlotSemantics(t *testing.T) {
	cases := []struct {
		name, body string
		slot       bool
		model      string
	}{
		{"unset rides the tier", "", false, "m"},
		{"unset rides a tier slot", "[model.risk]\nname = \"tier\"\n", false, "tier"},
		{"model only", "[model.librarian]\nname = \"judge\"\n", true, "judge"},
		{"model and level", "[model.librarian]\nname = \"judge\"\nthinking = \"low\"\n", true, "judge"},
		{"level only puts the main name on a slot", "[model.risk]\nname = \"tier\"\n[model.librarian]\nthinking = \"low\"\n", true, "m"},
	}
	for _, c := range cases {
		cfg, err := LoadWithOverrides(writeLibCfg(t, c.body), Overrides{})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := cfg.Uses.Librarian.Own; got != c.slot {
			t.Errorf("%s: librarian Own = %v, want %v", c.name, got, c.slot)
		}
		if got := cfg.Uses.Librarian.Model; got != c.model {
			t.Errorf("%s: librarian model = %q, want %q", c.name, got, c.model)
		}
	}
}

func TestLibrarianKeysLoadAndValidate(t *testing.T) {
	cfg, err := LoadWithOverrides(writeLibCfg(t, "[model.librarian]\nname = \"judge\"\nthinking = \"low\"\n"), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Librarian.Model != "judge" || cfg.Uses.Librarian.Thinking != "low" {
		t.Errorf("loaded librarian=%+v", cfg.Uses.Librarian)
	}
	for _, key := range []string{"model.librarian.name", "model.librarian.thinking"} {
		if cfg.Source(key) != ModelSetSource(configtest.Main) {
			t.Errorf("provenance of %s = %v, want the model settings file", key, cfg.Source(key))
		}
	}
	if _, err := LoadWithOverrides(writeLibCfg(t, "[model.librarian]\nthinking = \"turbo\"\n"), Overrides{}); err == nil || !strings.Contains(err.Error(), "[model.librarian].thinking") {
		t.Errorf("invalid [model.librarian].thinking loaded without a naming error: %v", err)
	}
}
