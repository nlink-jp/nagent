package config

import (
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

func writeProfileCfg(t *testing.T, body string) string {
	t.Helper()
	return writeConfig(t, body)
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

// TestCloudLoggingNeedsAProject pins design §23.6: with no project
// written, enabling Cloud Logging is an error at load rather than an
// empty project at runtime.
func TestCloudLoggingNeedsAProject(t *testing.T) {
	clearEnv(t)
	_, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\nbase_url = \"http://x\"\n[model.main]\nname = \"m\"\n[telemetry.cloud_logging]\nenabled = true\n"))
	if err == nil || !strings.Contains(err.Error(), "Cloud Logging") && !strings.Contains(err.Error(), "cloud_logging") {
		t.Fatalf("err = %v", err)
	}
}

// TestOpenAIMainTakesItsOwnWords pins design §21.3: "max" is a kind=openai
// word like "none", and a word the level does not take lists the kind's.
func TestOpenAIMainTakesItsOwnWords(t *testing.T) {
	clearEnv(t)
	openai := func(level string) string {
		return "[backend.l]\nkind = \"openai\"\nbase_url = \"http://x\"\n[model.main]\nname = \"gemma\"\nthinking = \"" + level + "\"\n"
	}
	cfg, err := Load(writeProfileCfg(t, openai("max")))
	if err != nil || cfg.Uses.Main.Thinking != "max" {
		t.Errorf("max on an openai main: thinking %q, err %v", cfg.Uses.Main.Thinking, err)
	}
	_, err = Load(writeProfileCfg(t, openai("turbo")))
	if err == nil || !strings.Contains(err.Error(), "[model.main].thinking") {
		t.Fatalf("an unknown level: err = %v, want it to name the key", err)
	}
	// One of the texts that read the kind's list.
	if !strings.Contains(err.Error(), "must be one of none, minimal, low, medium, high, xhigh, max on a kind=openai profile") {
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

// A second vertex profile without a project is told to write it, and no
// variable is offered in its place: none is read (design §23.5).
func TestAProjectlessSecondProfileIsToldToWriteIt(t *testing.T) {
	clearEnv(t)
	_, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\n[backend.g]\nkind = \"vertex\"\n[model.main]\nbackend = \"l\"\nname = \"m\"\n"))
	if err == nil || strings.Contains(err.Error(), "NAGENT_") || strings.Contains(err.Error(), "GOOGLE_") || !strings.Contains(err.Error(), "missing required config: [backend.g].project") {
		t.Errorf("err = %v", err)
	}
}
