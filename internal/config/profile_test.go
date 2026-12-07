package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

func writeProfileCfg(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestProfileItemsBelongToTheirKind pins design §2.1: an item of the other
// kind, a missing kind and an unknown kind are startup errors naming the key.
func TestProfileItemsBelongToTheirKind(t *testing.T) {
	clearEnv(t)
	for _, tc := range []struct{ body, want string }{
		{"[backend.g]\nkind = \"vertex\"\nproject = \"p\"\nbase_url = \"http://x\"\n[model.main]\nname = \"m\"\n", "[backend.g].base_url does not apply to a kind=vertex profile"},
		{"[backend.l]\nkind = \"openai\"\nbucket = \"b\"\n[model.main]\nname = \"m\"\n", "[backend.l].bucket does not apply to a kind=openai profile"},
		// Written empty is written (pre-release review).
		{"[backend.l]\nkind = \"openai\"\nbucket = \"\"\n[model.main]\nname = \"m\"\n", "[backend.l].bucket does not apply to a kind=openai profile"},
		{"[backend.x]\nproject = \"p\"\n[model.main]\nname = \"m\"\n", "[backend.x].kind is required"},
		{"[backend.x]\nkind = \"claude\"\n[model.main]\nname = \"m\"\n", "[backend.x].kind must be vertex or openai"},
		{"[backend.g]\nkind = \"vertex\"\nproject = \"p\"\nlocation = \"\"\n[model.main]\nname = \"m\"\n", "[backend.g].location must not be empty"},
		{"[backend.g]\nkind = \"vertex\"\nproject = \"p\"\nsafety = \"loose\"\n[model.main]\nname = \"m\"\n", "[backend.g].safety must be"},
	} {
		_, err := Load(writeProfileCfg(t, tc.body))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config\n%s\nerr = %v, want it to contain %q", tc.body, err, tc.want)
		}
	}
}

// TestVertexDefaults pins the profile defaults: location global, safety
// default (gem-agent's [gcp] and [model] defaults, now per profile).
func TestVertexDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(writeProfileCfg(t, "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Uses.Main.Profile; p.Location != "global" || p.Safety != "default" {
		t.Fatalf("profile = %+v", p)
	}
}

// TestEnvironmentOnlyMakesAnImplicitVertexProfile keeps gem-agent's
// environment-only start working (design §2.2).
func TestEnvironmentOnlyMakesAnImplicitVertexProfile(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "env-project")
	t.Setenv("NAGENT_MODEL", "env-model")
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.toml"))
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Uses.Main
	if m.Profile.Name != "default" || m.Profile.Kind != backend.Vertex || m.Profile.Project != "env-project" || m.Profile.Location != "global" || m.Model != "env-model" {
		t.Fatalf("main = %+v", m)
	}
}

// TestBackendEnvSetsMainsProfileOfItsKind pins design §2.4: the backend
// variables set main's profile, only when its kind is theirs, and a
// variable that does not apply is reported rather than dropped silently.
func TestBackendEnvSetsMainsProfileOfItsKind(t *testing.T) {
	clearEnv(t)
	body := "[backend.g]\nkind = \"vertex\"\nproject = \"file\"\n[backend.l]\nkind = \"openai\"\nbase_url = \"http://file\"\n[model.main]\nbackend = \"g\"\nname = \"m\"\n"
	t.Setenv("NAGENT_PROJECT", "env-project")
	t.Setenv("NAGENT_BASE_URL", "http://env")
	cfg, err := Load(writeProfileCfg(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Backend["g"].Project; got != "env-project" {
		t.Errorf("vertex project = %q, want env-project", got)
	}
	if got := cfg.Backend["l"].BaseURL; got != "http://file" {
		t.Errorf("openai base_url = %q: NAGENT_BASE_URL reached a profile main does not run on", got)
	}
	if len(cfg.Notes) != 1 || !strings.Contains(cfg.Notes[0], "NAGENT_BASE_URL is set but not used") {
		t.Errorf("notes = %q, want one saying NAGENT_BASE_URL was not used", cfg.Notes)
	}
	if got := cfg.Source("backend.g.project"); got != FromEnv+":NAGENT_PROJECT" {
		t.Errorf("Source(backend.g.project) = %q", got)
	}
}

// TestOpenAIProfileTakesNone pins design §2.3: "none" is accepted on
// kind=openai and refused on kind=vertex, naming the key.
func TestOpenAIProfileTakesNone(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\nbase_url = \"http://x\"\n[model.main]\nname = \"gemma\"\nthinking = \"none\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Thinking != "none" || cfg.Uses.Main.Profile.Kind != backend.OpenAI {
		t.Fatalf("main = %+v", cfg.Uses.Main)
	}
	_, err = Load(writeProfileCfg(t, "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n[model.risk]\nthinking = \"none\"\n"))
	if err == nil || !strings.Contains(err.Error(), "[model.risk].thinking") {
		t.Fatalf("none on vertex: err = %v", err)
	}
}

// TestCloudLoggingNeedsAProject pins design §6.1: with no project
// written and no vertex profile to take one from, enabling Cloud Logging
// is an error at load rather than an empty project at runtime.
func TestCloudLoggingNeedsAProject(t *testing.T) {
	clearEnv(t)
	_, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\nbase_url = \"http://x\"\n[model.main]\nname = \"m\"\n[telemetry.cloud_logging]\nenabled = true\n"))
	if err == nil || !strings.Contains(err.Error(), "Cloud Logging") && !strings.Contains(err.Error(), "cloud_logging") {
		t.Fatalf("err = %v", err)
	}
}

// TestReasoningEffortEnvSetsAnOpenAIMain pins design §2.4: lagent's
// variable sets main's level on a kind=openai main, below --thinking;
// on a kind=vertex main it is reported, not applied; and a word the level
// does not take names the variable.
func TestReasoningEffortEnvSetsAnOpenAIMain(t *testing.T) {
	clearEnv(t)
	openai := writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\nbase_url = \"http://x\"\n[model.main]\nname = \"gemma\"\nthinking = \"low\"\n")
	t.Setenv("NAGENT_REASONING_EFFORT", "none")
	cfg, err := Load(openai)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Thinking != "none" || cfg.Source("model.main.thinking") != FromEnv+":NAGENT_REASONING_EFFORT" {
		t.Errorf("main thinking = %q from %q", cfg.Uses.Main.Thinking, cfg.Source("model.main.thinking"))
	}
	cfg, err = LoadWithOverrides(openai, Overrides{Thinking: "high"})
	if err != nil || cfg.Uses.Main.Thinking != "high" {
		t.Errorf("--thinking under the variable: %q, %v", cfg.Uses.Main.Thinking, err)
	}

	cfg, err = Load(writeProfileCfg(t, vertexBase))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Thinking != "" || len(cfg.Notes) != 1 || !strings.Contains(cfg.Notes[0], "NAGENT_REASONING_EFFORT is set but not used") {
		t.Errorf("vertex main: thinking %q notes %q", cfg.Uses.Main.Thinking, cfg.Notes)
	}

	// "max" is a kind=openai word like "none" (design §21.3).
	t.Setenv("NAGENT_REASONING_EFFORT", "max")
	cfg, err = Load(openai)
	if err != nil || cfg.Uses.Main.Thinking != "max" {
		t.Errorf("max on an openai main: thinking %q, err %v", cfg.Uses.Main.Thinking, err)
	}

	t.Setenv("NAGENT_REASONING_EFFORT", "turbo")
	_, err = Load(openai)
	if err == nil || !strings.Contains(err.Error(), "NAGENT_REASONING_EFFORT") {
		t.Fatalf("an unknown level: err = %v, want it to name the variable", err)
	}
	// One of the four texts that read the kind's list.
	if !strings.Contains(err.Error(), "must be one of none, minimal, low, medium, high, xhigh, max, or unset") {
		t.Errorf("the error does not list kind=openai's words: %v", err)
	}
}

// TestOpenAIDefaultsAndChecks pins lagent's [llm] defaults and checks,
// now per kind=openai profile: LM Studio on localhost:1234 when nothing
// is written; a provider outside the four, a base_url that is not an
// absolute http(s) URL, and a plain "openai" provider for main without a
// written window are startup errors naming the key.
func TestOpenAIDefaultsAndChecks(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\n[model.main]\nname = \"gemma\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Uses.Main.Profile; p.Provider != "lmstudio" || p.BaseURL != "http://localhost:1234/v1" {
		t.Errorf("defaults: %+v", p)
	}
	for _, tc := range []struct{ body, want string }{
		{"[backend.l]\nkind = \"openai\"\nprovider = \"vllm\"\n[model.main]\nname = \"m\"\n", "[backend.l].provider must be lmstudio, mlxserve, ollama, or openai"},
		{"[backend.l]\nkind = \"openai\"\nbase_url = \"\"\n[model.main]\nname = \"m\"\n", "[backend.l].base_url must be an absolute http(s) URL"},
		{"[backend.l]\nkind = \"openai\"\nbase_url = \"localhost:1234\"\n[model.main]\nname = \"m\"\n", "[backend.l].base_url must be an absolute http(s) URL"},
		{"[backend.l]\nkind = \"openai\"\nprovider = \"openai\"\n[model.main]\nname = \"m\"\n", "[model.main].context_window is required"},
	} {
		if _, err := Load(writeProfileCfg(t, tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config\n%s\nerr = %v, want %q", tc.body, err, tc.want)
		}
	}
	if _, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\nprovider = \"openai\"\n[model.main]\nname = \"m\"\ncontext_window = 8192\n")); err != nil {
		t.Errorf("provider openai with a window: %v", err)
	}
}

// A second vertex profile without a project is told to write it; the
// variables, which set main's profile alone, are not offered
// (pre-release review, second pass).
func TestAProjectlessSecondProfileIsNotSentToTheVariables(t *testing.T) {
	clearEnv(t)
	_, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\n[backend.g]\nkind = \"vertex\"\n[model.main]\nbackend = \"l\"\nname = \"m\"\n"))
	if err == nil || strings.Contains(err.Error(), "NAGENT_PROJECT") || !strings.Contains(err.Error(), "main's profile only") {
		t.Errorf("err = %v", err)
	}
}
