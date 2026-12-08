package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

// exampleFiles are the shipped templates: the configuration file, and the
// model settings files it is used with.
var exampleFiles = map[string]string{
	"config.toml":        filepath.Join("..", "..", "config.example.toml"),
	"models/gemini.toml": filepath.Join("..", "..", "examples", "models", "gemini.toml"),
	"models/local.toml":  filepath.Join("..", "..", "examples", "models", "local.toml"),
}

// installExamples puts the templates where their comments say to copy
// them, and returns the configuration file's path.
func installExamples(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for to, from := range exampleFiles {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatalf("a shipped template is missing: %v", err)
		}
		dst := filepath.Join(dir, to)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "config.toml")
}

// TestExampleConfigLoads pins the shipped templates against the loader:
// copied where their comments say, they load together (design §23.11).
// A template that drifted from the schema would fail only in a user's
// hands — and the strict decode makes any stale key a hard error, so
// this must be checked mechanically, not by reading.
func TestExampleConfigLoads(t *testing.T) {
	clearEnv(t)
	path := installExamples(t)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("shipped templates do not load: %v", err)
	}

	// The templates must be complete enough to start from: every field a
	// user is expected to fill has a value, and the documented defaults
	// match the built-in ones.
	if cfg.SetName != "gemini" || cfg.Uses.Main.Profile.Project == "" || cfg.Uses.Main.Model == "" {
		t.Errorf("templates should carry placeholder project/model: %+v", cfg)
	}
	if cfg.Uses.Main.Profile.Location != "global" {
		t.Errorf("template location = %q, want global (the Gemini 3 default; single regions 404 it)", cfg.Uses.Main.Profile.Location)
	}
	def := defaults()
	if cfg.Sandbox.Enabled != def.Sandbox.Enabled ||
		cfg.Agent.MaxTurns != def.Agent.MaxTurns ||
		cfg.Agent.ShellTimeoutSec != def.Agent.ShellTimeoutSec ||
		cfg.Agent.AutoApprove != def.Agent.AutoApprove ||
		cfg.Agent.AutoCompact != def.Agent.AutoCompact ||
		cfg.Agent.CompactAtPct != def.Agent.CompactAtPct ||
		cfg.MCP.Enabled != def.MCP.Enabled ||
		cfg.MCP.CallTimeoutSec != def.MCP.CallTimeoutSec ||
		cfg.TUI.Theme != def.TUI.Theme ||
		cfg.TUI.Notify != def.TUI.Notify ||
		cfg.Background.NoticeTurns != def.Background.NoticeTurns {
		t.Errorf("template values drifted from the built-in defaults:\ntemplate %+v\ndefaults %+v", cfg, def)
	}
	// The other model settings file loads beside it, by its name.
	if got := strings.Join(cfg.ModelSetNames(), ","); got != "gemini,local" {
		t.Errorf("names = %s", got)
	}
	local, err := cfg.ModelSet("local")
	if err != nil {
		t.Fatalf("examples/models/local.toml does not load: %v", err)
	}
	if local.Main.Profile.Kind != backend.OpenAI || local.Main.Model == "" || local.Risk.Model != local.Main.Model {
		t.Errorf("local = %+v", local)
	}
}

// TestExampleConfigHasNoRealProject guards the org rule that
// environment-specific values never land in a repository.
func TestExampleConfigHasNoRealProject(t *testing.T) {
	for _, from := range exampleFiles {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"gemini-ai-", "news-collector-", "@", "AIza"} {
			if containsToken(string(data), forbidden) {
				t.Errorf("%s contains an environment-specific value or credential-looking token: %q", from, forbidden)
			}
		}
	}
}

func containsToken(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		func() bool {
			for i := 0; i+len(needle) <= len(haystack); i++ {
				if haystack[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		}()
}

// TestExampleProjectConfigLoads pins the shipped project template the
// same way: strict decode makes a drifted template a hard error in a
// user's hands, so it is checked mechanically.
func TestExampleProjectConfigLoads(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "nagent.example.project.toml"))
	if err != nil {
		t.Fatalf("project template is missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ProjectFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadProject(dir)
	if err != nil {
		t.Fatalf("shipped project template does not load: %v", err)
	}
	if cfg.Approval.Tools["write_file"] != "always" {
		t.Errorf("template policy = %v", cfg.Approval.Tools)
	}
}
