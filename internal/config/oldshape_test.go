package config

import (
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

const oldShapeText = `[sandbox]
enabled = true

[backend.gemini]
kind = "vertex"
project = "example-project"

[backend.local]
kind = "openai"

[model.main]
backend = "gemini"
name = "gemini-x"
thinking = "high"

[model.risk]
backend = "local"
name = "small"

[models.offline.main]
backend = "local"
name = "small"
context_window = 8192

[models.offline.summary]
name = "smaller"
`

// An old-shape text resolves by the rules of a model settings file:
// [model.*] against the profiles with their defaults, a use that is not
// written riding main, and each set against the same profiles, complete
// in itself.
func TestResolveOldShape(t *testing.T) {
	o, err := ResolveOldShape(oldShapeText, "config.toml")
	if err != nil {
		t.Fatal(err)
	}
	if m := o.Main.Main; m.Profile.Name != "gemini" || m.Profile.Location != "global" || m.Model != "gemini-x" || m.Thinking != "high" {
		t.Errorf("main = %+v", m)
	}
	if r := o.Main.Risk; r.Profile.Name != "local" || r.Profile.BaseURL != "http://localhost:1234/v1" || r.Model != "small" || !r.Own {
		t.Errorf("risk = %+v", r)
	}
	if s := o.Main.Summary; s.Profile.Name != "gemini" || s.Model != "gemini-x" || s.Own {
		t.Errorf("summary = %+v", s)
	}
	if got := strings.Join(o.SetNames(), " "); got != "offline" {
		t.Fatalf("sets = %q", got)
	}
	off := o.Sets["offline"]
	if m := off.Main; m.Profile.Name != "local" || m.Model != "small" || m.ContextWindow != 8192 || m.Thinking != "" {
		t.Errorf("offline main = %+v", m)
	}
	// Nothing of [model.*] reaches a set: risk rides the set's main.
	if r := off.Risk; r.Profile.Name != "local" || r.Model != "small" || r.Own {
		t.Errorf("offline risk = %+v", r)
	}
	if s := off.Summary; s.Profile.Name != "local" || s.Model != "smaller" || !s.Own {
		t.Errorf("offline summary = %+v", s)
	}
	if o.CloudLoggingProject != "" {
		t.Errorf("a Cloud Logging project with the table not enabled: %q", o.CloudLoggingProject)
	}

	// The same tables as a model settings file resolve alike.
	asFile := oldShapeText[strings.Index(oldShapeText, "[backend.gemini]"):strings.Index(oldShapeText, "[models.offline.main]")]
	got, err := ResolveModelText(asFile, "models/gemini.toml", "gemini")
	if err != nil {
		t.Fatal(err)
	}
	if got != o.Main {
		t.Errorf("as a model settings file:\n%+v\nas the old shape:\n%+v", got, o.Main)
	}
}

// What does not resolve says the key, as the model settings file's own
// reader does, and a set is held to what a set was.
func TestResolveOldShapeErrors(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"no project":       {"[backend.gemini]\nkind = \"vertex\"\n\n[model.main]\nname = \"m\"\n", "[backend.gemini].project"},
		"no main":          {"[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n", "[model.main].name"},
		"unknown profile":  {"[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nbackend = \"other\"\nname = \"m\"\n", "names no [backend.other]"},
		"set without main": {oldShapeText + "\n[models.half.risk]\nname = \"r\"\n", "[models.half] has no main"},
		"set unresolved":   {oldShapeText + "\n[models.far.main]\nbackend = \"nowhere\"\nname = \"m\"\n", "[models.far]"},
		"reserved set":     {oldShapeText + "\n[models.default.main]\nname = \"m\"\n", "reserved"},
		"set name":         {oldShapeText + "\n[models.Big_One.main]\nname = \"m\"\n", "lowercase letters"},
		"does not parse":   {"[backend.gemini\n", "parse config.toml"},
		"negative window":  {"[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\ncontext_window = -1\n", "context_window must not be negative"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ResolveOldShape(tc.text, "config.toml")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to hold %q", err, tc.want)
			}
		})
	}
}

// The project Cloud Logging wrote to when its table named none (design
// §6.1 before §23.6): main's profile's when it is kind=vertex, else the
// one Vertex AI profile's; with neither there was none.
func TestOldCloudLoggingProject(t *testing.T) {
	const (
		gemini = "[backend.gemini]\nkind = \"vertex\"\nproject = \"main-project\"\n\n"
		second = "[backend.second]\nkind = \"vertex\"\nproject = \"second-project\"\n\n"
		local  = "[backend.local]\nkind = \"openai\"\n\n"
		on     = "[telemetry.cloud_logging]\nenabled = true\n"
	)
	for name, tc := range map[string]struct{ text, want, err string }{
		"main on vertex":          {gemini + second + "[model.main]\nbackend = \"second\"\nname = \"m\"\n\n" + on, "second-project", ""},
		"the one vertex profile":  {gemini + local + "[model.main]\nbackend = \"local\"\nname = \"m\"\n\n" + on, "main-project", ""},
		"two, main on neither":    {gemini + second + local + "[model.main]\nbackend = \"local\"\nname = \"m\"\n\n" + on, "", "names no project, and none followed from the profiles"},
		"no vertex profile":       {local + "[model.main]\nname = \"m\"\n\n" + on, "", "names no project"},
		"named":                   {gemini + "[model.main]\nname = \"m\"\n\n" + on + "project = \"logs-project\"\n", "", ""},
		"not enabled":             {gemini + "[model.main]\nname = \"m\"\n\n[telemetry.cloud_logging]\nenabled = false\n", "", ""},
		"written empty":           {gemini + "[model.main]\nname = \"m\"\n\n" + on + "project = \"\"\n", "", "written empty"},
		"no table":                {gemini + "[model.main]\nname = \"m\"\n", "", ""},
		"enabled without a table": {gemini + "[model.main]\nname = \"m\"\n\n[telemetry]\ncloud_logging.enabled = true\n", "main-project", ""},
	} {
		t.Run(name, func(t *testing.T) {
			o, err := ResolveOldShape(tc.text, "config.toml")
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Errorf("err = %v, want it to hold %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if o.CloudLoggingProject != tc.want {
				t.Errorf("project = %q, want %q", o.CloudLoggingProject, tc.want)
			}
		})
	}
}

// A text that is not a model settings file does not resolve as one.
func TestResolveModelTextIsStrict(t *testing.T) {
	_, err := ResolveModelText("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[sandbox]\nenabled = true\n", "models/x.toml", "x")
	if err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Errorf("err = %v", err)
	}
	a, err := ResolveModelText("[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n", "models/x.toml", "x")
	if err != nil || a.Main.Profile.Kind != backend.Vertex || a.Main.Model != "m" {
		t.Errorf("a = %+v, %v", a, err)
	}
}

func TestCheckModelSetName(t *testing.T) {
	for _, ok := range []string{"gemini", "local-2", "a"} {
		if err := CheckModelSetName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "default", "Gemini", "a_b", "a.b", strings.Repeat("a", 33), "../x"} {
		if err := CheckModelSetName(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
}
