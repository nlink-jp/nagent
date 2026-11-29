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

// TestCloudLoggingNeedsAVertexMain pins validateUses: the gcp telemetry
// backend sends to main's Vertex AI project, so a kind=openai main with it
// enabled is an error rather than an empty project at runtime.
func TestCloudLoggingNeedsAVertexMain(t *testing.T) {
	clearEnv(t)
	_, err := Load(writeProfileCfg(t, "[backend.l]\nkind = \"openai\"\nbase_url = \"http://x\"\n[model.main]\nname = \"m\"\n[telemetry]\nenabled = true\n"))
	if err == nil || !strings.Contains(err.Error(), "Cloud Logging") {
		t.Fatalf("err = %v", err)
	}
}
