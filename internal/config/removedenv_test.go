package config

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

const removedEnvConfig = `
[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "example-model"
`

// Each of the eight removed variables stops a load, the whole one and the
// system part alike: the error names the variable and the key that takes
// its place, and never the value — one of them held an API key (design
// §23.5).
func TestARemovedVariableStopsTheLoad(t *testing.T) {
	names := RemovedEnvNames()
	if len(names) != 8 {
		t.Fatalf("removed variables: %v", names)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			path := writeConfig(t, removedEnvConfig)
			t.Setenv(name, "value-that-must-not-show")
			for what, load := range map[string]func() error{
				"Load":       func() error { _, err := Load(path); return err },
				"LoadSystem": func() error { _, err := LoadSystemWithOverrides(path, Overrides{}); return err },
			} {
				err := load()
				if err == nil {
					t.Fatalf("%s: loaded with %s set", what, name)
				}
				msg := err.Error()
				if !strings.Contains(msg, name+" (write [") || !strings.Contains(msg, "unset the variable") {
					t.Errorf("%s: %s", what, msg)
				}
				if strings.Contains(msg, "value-that-must-not-show") {
					t.Errorf("%s: the value is in the error: %s", what, msg)
				}
				for _, other := range names {
					if other != name && strings.Contains(msg, other+" ") {
						t.Errorf("%s: %s is named and is not set: %s", what, other, msg)
					}
				}
			}
		})
	}
}

// Every variable that is set is named, in one error.
func TestEveryRemovedVariableThatIsSetIsNamed(t *testing.T) {
	env := map[string]string{"NAGENT_MODEL": "m", "NAGENT_API_KEY": "sk-secret", "NAGENT_STATE_DIR": "/s", "OTHER": "x"}
	err := CheckRemovedEnv(func(k string) string { return env[k] })
	if err == nil {
		t.Fatal("no error")
	}
	msg := err.Error()
	for _, want := range []string{"NAGENT_MODEL (write [model.main].name)", "NAGENT_API_KEY (write [backend.<name>].api_key_file"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in: %s", want, msg)
		}
	}
	for _, not := range []string{"sk-secret", "NAGENT_STATE_DIR", "OTHER", "NAGENT_PROJECT"} {
		if strings.Contains(msg, not) {
			t.Errorf("%q in: %s", not, msg)
		}
	}
	if err := CheckRemovedEnv(func(string) string { return "" }); err != nil {
		t.Fatalf("nothing set: %v", err)
	}
}

// GOOGLE_CLOUD_PROJECT and GOOGLE_CLOUD_LOCATION are left for the tools
// that own them: nagent does not stop on them and does not read them —
// the assignment is the file's, with them or without (design §23.5).
func TestGoogleCloudVariablesAreNeitherRefusedNorRead(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, removedEnvConfig)
	without, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "another-project")
	t.Setenv("GOOGLE_CLOUD_LOCATION", "another-location")
	with, err := Load(path)
	if err != nil {
		t.Fatalf("stopped on GOOGLE_CLOUD_*: %v", err)
	}
	if a, b := fmt.Sprintf("%+v", without.Uses), fmt.Sprintf("%+v", with.Uses); a != b {
		t.Fatalf("the assignment moved:\n%s\n%s", a, b)
	}
	if p := with.Uses.Get(backend.Main).Profile; p.Project != "example-project" || p.Location == "another-location" {
		t.Fatalf("main's profile: %+v", p)
	}
}

// A fault in config.toml is said before the variables: the file is what
// the operator is editing.
func TestTheFilesOwnFaultComesFirst(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, "[agent]\nno_such_key = 1\n")
	t.Setenv("NAGENT_MODEL", "m")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("err = %v", err)
	}
}
