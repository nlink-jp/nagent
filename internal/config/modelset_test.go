package config

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Placeholders only: no real project or host.
const setBase = `
[backend.cloud]
kind = "vertex"
project = "file-project"
bucket = "file-bucket"

[backend.local]
kind = "openai"
base_url = "http://localhost:1234/v1"

[model.main]
backend = "cloud"
name = "cloud-model"
`

// A named set resolves by design §2.2's rules and is complete in itself
// (design §14.2).
func TestModelSetResolvesOnItsOwn(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(writeConfig(t, setBase+`
[models.local.main]
backend = "local"
name = "local-model"

[models.mixed.main]
backend = "local"
name = "local-model"
[models.mixed.risk]
backend = "cloud"
name = "judge"
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.ModelSetNames(); strings.Join(got, ",") != "local,mixed" {
		t.Fatalf("%v", got)
	}
	a, ok := cfg.ModelSet("local")
	if !ok {
		t.Fatal("no set")
	}
	for _, u := range a.Uses() {
		if u.Profile.Name != "local" || u.Model != "local-model" {
			t.Errorf("%s rides %s %s, want the set's main", u.Purpose, u.Profile.Name, u.Model)
		}
	}
	m, _ := cfg.ModelSet("mixed")
	if m.Risk.Profile.Name != "cloud" || m.Librarian.Profile.Name != "cloud" || m.Summary.Profile.Name != "local" {
		t.Fatalf("%+v", m)
	}
	if d, _ := cfg.ModelSet(DefaultModelSet); d.Main.Profile.Name != "cloud" {
		t.Fatalf("default is not [model.*]: %+v", d.Main)
	}
	if _, ok := cfg.ModelSet("other"); ok {
		t.Fatal("an unknown set resolved")
	}
	if err := cfg.UseModelSet("local"); err != nil || cfg.Uses.Main.Profile.Name != "local" {
		t.Fatalf("%v %+v", err, cfg.Uses.Main)
	}
	if err := cfg.UseModelSet("other"); err == nil {
		t.Fatal("an unknown set was applied")
	}
}

// A set that does not resolve is a configuration error naming the set and
// the use (decision Q14-3, D8).
func TestModelSetErrorsNameTheSet(t *testing.T) {
	clearEnv(t)
	for _, tc := range []struct{ body, want string }{
		{"[models.x.risk]\nbackend = \"local\"\nname = \"m\"\n", "[models.x] has no main"},
		{"[models.x.main]\nbackend = \"local\"\n", "[models.x.main].name"},
		{"[models.x.main]\nbackend = \"nowhere\"\nname = \"m\"\n", "[models.x.main].backend = \"nowhere\""},
		{"[models.x.main]\nbackend = \"local\"\nname = \"m\"\n[models.x.risk]\nbackend = \"cloud\"\n", "[models.x.risk]"},
		{"[models.x.main]\nbackend = \"local\"\nname = \"m\"\nthinking = \"lots\"\n", "[models.x.main].thinking"},
		{"[models.default.main]\nbackend = \"local\"\nname = \"m\"\n", "reserved"},
		{"[models.Local.main]\nbackend = \"local\"\nname = \"m\"\n", "lowercase letters"},
		{"[models.abcdefghijabcdefghijabcdefghijabc.main]\nbackend = \"local\"\nname = \"m\"\n", "at most 32"},
	} {
		_, err := Load(writeConfig(t, setBase+tc.body))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config\n%s\nerr = %v, want it to contain %q", tc.body, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "NAGENT_MODEL") {
			t.Errorf("a set's error names the environment: %v", err)
		}
	}
	// Exactly 32 is a name.
	if _, err := Load(writeConfig(t, setBase+"[models.abcdefghijabcdefghijabcdefghijab.main]\nbackend = \"local\"\nname = \"m\"\n")); err != nil {
		t.Fatal(err)
	}
}

// validateUses's rule holds each set (D4).
func TestModelSetContextWindowRule(t *testing.T) {
	clearEnv(t)
	body := setBase + `
[backend.plain]
kind = "openai"
provider = "openai"
base_url = "http://localhost:8000/v1"

[models.p.main]
backend = "plain"
name = "m"
`
	if _, err := Load(writeConfig(t, body)); err == nil || !strings.Contains(err.Error(), "[models.p.main].context_window is required") {
		t.Fatalf("%v", err)
	}
	if _, err := Load(writeConfig(t, body+"context_window = 8192\n")); err != nil {
		t.Fatal(err)
	}
}

// The environment variables change [model.*] and its profile, and never
// a set, even one naming main's profile (D2); Cloud Logging's project
// is the written one, which neither the environment nor a set moves
// (design §23.6).
func TestEnvironmentNeverReachesASet(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_MODEL", "env-model")
	t.Setenv("NAGENT_PROJECT", "env-project")
	t.Setenv("GOOGLE_CLOUD_LOCATION", "env-location")
	cfg, err := Load(writeConfig(t, setBase+`
[models.same.main]
backend = "cloud"
name = "set-model"

[telemetry.cloud_logging]
enabled = true
project = "log-project"
`))
	if err != nil {
		t.Fatal(err)
	}
	if m := cfg.Uses.Main; m.Model != "env-model" || m.Profile.Project != "env-project" || m.Profile.Location != "env-location" {
		t.Fatalf("[model.*] did not take the environment: %+v", m)
	}
	s, _ := cfg.ModelSet("same")
	if s.Main.Model != "set-model" || s.Main.Profile.Project != "file-project" || s.Main.Profile.Location != "global" {
		t.Fatalf("the environment reached the set: %+v", s.Main)
	}
	if err := cfg.UseModelSet("same"); err != nil {
		t.Fatal(err)
	}
	if got := cfg.Telemetry.CloudLogging.Project; got != "log-project" {
		t.Fatalf("Cloud Logging's project %q is not the written one", got)
	}
}

// LoadAsWorker resolves as if the shell's variables were unset, and
// leaves the process's environment as it was, also for a goroutine
// reading it meanwhile (design §14.3).
func TestLoadAsWorkerIgnoresTheShell(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_MODEL", "env-model")
	t.Setenv("NAGENT_PROJECT", "env-project")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gcloud-project")
	path := writeConfig(t, setBase)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var lost atomic.Bool
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if os.Getenv("NAGENT_MODEL") != "env-model" || os.Getenv("GOOGLE_CLOUD_PROJECT") != "gcloud-project" {
				lost.Store(true)
			}
		}
	}()
	var cfg *Config
	var err error
	for i := 0; i < 50; i++ {
		if cfg, err = LoadAsWorker(path); err != nil {
			break
		}
	}
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if lost.Load() {
		t.Fatal("the process's environment changed while loading")
	}
	if m := cfg.Uses.Main; m.Model != "cloud-model" || m.Profile.Project != "file-project" {
		t.Fatalf("the shell's variables applied: %+v", m)
	}
	if c, _ := Load(path); c.Uses.Main.Model != "env-model" {
		t.Fatal("Load lost the environment")
	}
}

func TestWorkerGetenv(t *testing.T) {
	env := map[string]string{"NAGENT_X": "a", "GOOGLE_CLOUD_Y": "b", "HOME": "c", "GOOGLE_VERTEX_BASE_URL": "d"}
	g := WorkerGetenv(func(k string) string { return env[k] })
	for k, want := range map[string]string{"NAGENT_X": "", "GOOGLE_CLOUD_Y": "", "HOME": "c", "GOOGLE_VERTEX_BASE_URL": "d"} {
		if got := g(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

// CheckText, which reads no environment, resolves the sets too.
func TestCheckTextResolvesSets(t *testing.T) {
	if err := CheckText(setBase+"[models.x.main]\nbackend = \"nowhere\"\nname = \"m\"\n", "c"); err == nil || !strings.Contains(err.Error(), "[models.x.main]") {
		t.Fatalf("%v", err)
	}
}

// A base_url refused is quoted without its user name, password or query.
func TestBaseURLErrorHidesSecrets(t *testing.T) {
	clearEnv(t)
	_, err := Load(writeConfig(t, "[backend.l]\nkind = \"openai\"\nbase_url = \"ftp://me:pw-secret@host/v1?key=k-secret\"\n[model.main]\nname = \"m\"\n"))
	if err == nil || !strings.Contains(err.Error(), `got "ftp://host/v1"`) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("%v", err)
	}
}

// With no profile in the file, a set says it needs one there, not to set
// NAGENT_PROJECT, which makes a profile for [model.*] only.
func TestSetWithoutAProfileInTheFile(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "env-project")
	_, err := Load(writeConfig(t, "[model.main]\nname = \"m\"\n[models.s.main]\nname = \"m2\"\n"))
	if err == nil || !strings.Contains(err.Error(), "[models.s.main]: a model set needs a [backend.<name>] table in the file") {
		t.Fatalf("%v", err)
	}
}
