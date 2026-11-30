package config

import (
	"strings"
	"testing"
)

// What lagent 8c9ad65's config tests checked and nagent's did not
// (development plan step 7; docs/en/work/test-reconciliation.md).

// From lagent TestContextHooksLoadAndValidate: a session_end hook with a
// negative timeout is a startup error naming the entry.
func TestASessionEndHookWithANegativeTimeoutIsRefused(t *testing.T) {
	clearEnv(t)
	body := cfgBase + "[[hooks.session_end]]\ncommand = \"/x/end.sh\"\ntimeout_sec = -1\n"
	if _, err := Load(writeCfg(t, body)); err == nil || !strings.Contains(err.Error(), "hooks.session_end[0]: timeout_sec must be >= 0") {
		t.Errorf("err = %v", err)
	}
}

// From lagent TestReadOnlyOverrideRunsBothWays: the ceiling override
// raises the ceiling as well as lowering it, with the flag's provenance.
func TestTheReadOnlyOverrideRaisesTheCeiling(t *testing.T) {
	clearEnv(t)
	cfg, err := LoadWithOverrides(writeCfg(t, cfgBase), Overrides{ReadOnly: "on"})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Agent.ReadOnly || cfg.Sources["agent.read_only"] != FromFlag {
		t.Errorf("read_only = %v from %q, want on from the flag", cfg.Agent.ReadOnly, cfg.Sources["agent.read_only"])
	}
}

// From lagent TestCompactThresholdIsRangeChecked: with nothing written,
// automatic compaction is on at 80% of the window.
func TestCompactionDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(writeCfg(t, cfgBase))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Agent.AutoCompact || cfg.Agent.CompactAtPct != 80 {
		t.Errorf("auto_compact = %v, compact_at_pct = %d; want on and 80", cfg.Agent.AutoCompact, cfg.Agent.CompactAtPct)
	}
}

// From lagent TestEnvPrecedence: an OpenAI-compatible server's variable
// beats the file on a kind=openai main, and says where it came from.
func TestOpenAIEnvBeatsTheFile(t *testing.T) {
	clearEnv(t)
	body := "[backend.l]\nkind = \"openai\"\nbase_url = \"http://file:1/v1\"\nprovider = \"lmstudio\"\n[model.main]\nname = \"m\"\n"
	t.Setenv("NAGENT_BASE_URL", "http://env:2/v1")
	t.Setenv("NAGENT_PROVIDER", "ollama")
	cfg, err := Load(writeCfg(t, body))
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Uses.Main.Profile
	if p.BaseURL != "http://env:2/v1" || p.Provider != "ollama" {
		t.Errorf("profile = %+v, want the environment's base_url and provider", p)
	}
	if got := cfg.Source("backend.l.base_url"); got != FromEnv+":NAGENT_BASE_URL" {
		t.Errorf("Source(backend.l.base_url) = %q", got)
	}
	if len(cfg.Notes) != 0 {
		t.Errorf("notes = %q, want none: the variables apply", cfg.Notes)
	}
}
