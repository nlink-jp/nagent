package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/configtest"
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

// A model settings file holds the four uses, and config.toml names it
// (design §23.2). Two configuration files can name the same one.
func TestSetNamesAModelSettingsFile(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[model]\nset = \"gemini\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := configtest.WriteModels(t, path, "gemini", `
[backend.gemini]
kind = "vertex"
project = "p"

[model.main]
name = "m"
thinking = "high"

[model.risk]
name = "judge"
thinking = "low"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SetName != "gemini" || cfg.SetPath != file || cfg.Model.Set != "gemini" {
		t.Errorf("in use: %q %q", cfg.SetName, cfg.SetPath)
	}
	u := cfg.Uses
	if u.Main.Model != "m" || u.Main.Thinking != "high" || u.Risk.Model != "judge" || u.Risk.Thinking != "low" ||
		u.Summary.Model != "m" || u.Librarian.Model != "judge" || u.Main.Profile.Project != "p" {
		t.Errorf("uses = %+v", u)
	}
	if cfg.Backend["gemini"].Location != "global" {
		t.Errorf("the profile's default was not filled: %+v", cfg.Backend["gemini"])
	}
	// Another configuration file beside it names the same file.
	other := filepath.Join(dir, "other.toml")
	if err := os.WriteFile(other, []byte("[model]\nset = \"gemini\"\n\n[agent]\nmax_turns = 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg2, err := Load(other)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.Uses != cfg.Uses || cfg2.Agent.MaxTurns != 7 || cfg2.SetPath != file {
		t.Errorf("the second file: %+v", cfg2.Uses)
	}
}

// [model].set must be a name, and one a file may have. Nothing is used in
// its place: not the only file there, not a file called default.
func TestSetMustNameAFile(t *testing.T) {
	clearEnv(t)
	good := "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"
	for _, tc := range []struct {
		name, config string
		want         []string
	}{
		{"not written", "[agent]\nmax_turns = 5\n", []string{"names no model settings file", `[model] set = "<name>"`, "now: only"}},
		{"an empty table", "[model]\n", []string{"names no model settings file"}},
		{"default", "[model]\nset = \"default\"\n", []string{`"default" is reserved`}},
		{"upper case", "[model]\nset = \"Only\"\n", []string{"lowercase letters"}},
		{"a path", "[model]\nset = \"../only\"\n", []string{"lowercase letters"}},
		{"too long", "[model]\nset = \"abcdefghijabcdefghijabcdefghijabc\"\n", []string{"at most 32"}},
		{"another key", "[model]\nset = \"only\"\nname = \"m\"\n", []string{"unknown key", "model.name"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			// One good file is there, and one called default: neither is
			// taken for the name that was not given.
			configtest.WriteModels(t, path, "only", good)
			configtest.WriteModels(t, path, "default", good)
			_, err := Load(path)
			if err == nil {
				t.Fatal("loaded")
			}
			for _, want := range append(tc.want, path) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to say %q", err, want)
				}
			}
		})
	}
	// Exactly 32 is a name.
	long := "abcdefghijabcdefghijabcdefghijab"
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[model]\nset = \""+long+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configtest.WriteModels(t, path, long, good)
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
}

// The names are the files a name can reach; default.toml is not one, and
// an error that lists the names says it is not read.
func TestModelSetNames(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if got := ModelSetNames(path); len(got) != 0 {
		t.Errorf("no directory: %v", got)
	}
	good := "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"
	for _, name := range []string{"local", "gemini", "default", "Upper", "with space"} {
		configtest.WriteModels(t, path, name, good)
	}
	dir := ModelsDir(path)
	for _, other := range []string{"notes.txt", "gemini.toml.bak"} {
		if err := os.WriteFile(filepath.Join(dir, other), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.toml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ModelSetNames(path), ","); got != "gemini,local" {
		t.Errorf("names = %s", got)
	}
	// A link is listed when it leads to a file, as it is read; not when
	// it leads nowhere or to a directory.
	elsewhere := filepath.Join(t.TempDir(), "shared.toml")
	if err := os.WriteFile(elsewhere, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"linked.toml":   elsewhere,
		"dangling.toml": filepath.Join(t.TempDir(), "gone.toml"),
		"todir.toml":    t.TempDir(),
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(ModelSetNames(path), ","); got != "gemini,linked,local" {
		t.Errorf("names with links = %s", got)
	}
	if err := os.WriteFile(path, []byte("[model]\nset = \"dangling\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "now: gemini, linked, local") {
		t.Errorf("a link that leads nowhere is listed as there: %v", err)
	}
	for _, link := range []string{"linked.toml", "dangling.toml", "todir.toml"} {
		if err := os.Remove(filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "now: gemini, local") ||
		!strings.Contains(err.Error(), filepath.Join(dir, "default.toml")+" is there and is not read") {
		t.Errorf("err = %v", err)
	}
	// With no file at all, the error says where to put one and where the
	// examples are.
	empty := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Load(empty)
	if err == nil || !strings.Contains(err.Error(), "no model settings file is in "+ModelsDir(empty)+" yet") || !strings.Contains(err.Error(), "examples/models/") {
		t.Errorf("err = %v", err)
	}
}

// The file [model].set names: not there, not readable, not TOML, holding
// a key it does not take, or not resolving. Each error names the file,
// and no other file is read for it.
func TestTheNamedFileMustLoad(t *testing.T) {
	clearEnv(t)
	good := "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"
	newConfig := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("[model]\nset = \"mine\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		configtest.WriteModels(t, path, "other", good)
		return path
	}
	t.Run("not there", func(t *testing.T) {
		path := newConfig(t)
		_, err := Load(path)
		var none *NoModelSetError
		if !errors.As(err, &none) || none.Name != "mine" || strings.Join(none.Names, ",") != "other" {
			t.Fatalf("err = %v", err)
		}
		for _, want := range []string{ModelSetPath(path, "mine") + " does not exist", "now: other"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want it to say %q", err, want)
			}
		}
	})
	t.Run("a link to itself", func(t *testing.T) {
		path := newConfig(t)
		file := ModelSetPath(path, "mine")
		if err := os.Symlink(file, file); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "read "+file) {
			t.Fatalf("err = %v", err)
		}
	})
	for name, tc := range map[string]struct{ text, want string }{
		"not TOML":            {"[backend.g\n", "parse "},
		"an unknown key":      {good + "locaton = \"x\"\n", "unknown key(s) in "},
		"a system table":      {good + "[agent]\nmax_turns = 5\n", "takes the tables [backend.<name>] and [model.<use>] only"},
		"set":                 {good + "[model]\nset = \"mine\"\n", "`set` is config.toml's key"},
		"a set of the old":    {good + "[models.x.main]\nname = \"m\"\n", "unknown key(s) in "},
		"no profile":          {"[model.main]\nname = \"m\"\n", "[backend.<name>]"},
		"no project":          {"[backend.g]\nkind = \"vertex\"\n[model.main]\nname = \"m\"\n", "[backend.g].project"},
		"no main":             {"[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n", "[model.main].name"},
		"a use on no profile": {good + "[model.risk]\nbackend = \"nowhere\"\nname = \"r\"\n", "[model.risk].backend = \"nowhere\""},
		"a level":             {good + "thinking = \"lots\"\n", "[model.main].thinking"},
		"a negative window":   {good + "context_window = -1\n", "[model.main].context_window"},
	} {
		t.Run(name, func(t *testing.T) {
			path := newConfig(t)
			file := configtest.WriteModels(t, path, "mine", tc.text)
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), file) {
				t.Fatalf("err = %v, want it to say %q and name %s", err, tc.want, file)
			}
		})
	}
}

// A model settings file config.toml does not name is not read at load
// (design §23.3): broken, it stops nothing until something names it.
func TestAnUnnamedFileIsNotReadAtLoad(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, setBase)
	broken := configtest.WriteModels(t, path, "broken", "[backend.g\n")
	configtest.WriteModels(t, path, "unresolved", "[model.main]\nname = \"m\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("a file nothing names stopped the load: %v", err)
	}
	if got := strings.Join(cfg.ModelSetNames(), ","); got != "broken,main,unresolved" {
		t.Errorf("names = %s", got)
	}
	if _, err := cfg.ModelSet("broken"); err == nil || !strings.Contains(err.Error(), "parse "+broken) {
		t.Errorf("named, it must say why: %v", err)
	}
	if _, err := cfg.ModelSet("unresolved"); err == nil || !strings.Contains(err.Error(), ModelSetPath(path, "unresolved")) {
		t.Errorf("named, it must say why: %v", err)
	}
	// What is in use did not move.
	if cfg.SetName != configtest.Main || cfg.Uses.Main.Model != "cloud-model" {
		t.Errorf("in use: %s %+v", cfg.SetName, cfg.Uses.Main)
	}
}

// A name resolves by design §2.2's rules, from its own file alone
// (design §23.4); "default" is the file [model].set names.
func TestModelSetResolvesOnItsOwn(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, setBase+`
[models.local.main]
backend = "local"
name = "local-model"

[models.mixed.main]
backend = "local"
name = "local-model"
[models.mixed.risk]
backend = "cloud"
name = "judge"

[telemetry.cloud_logging]
enabled = true
project = "log-project"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := cfg.ModelSet("local")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range a.Uses() {
		if u.Profile.Name != "local" || u.Model != "local-model" {
			t.Errorf("%s rides %s %s, want the file's main", u.Purpose, u.Profile.Name, u.Model)
		}
	}
	m, _ := cfg.ModelSet("mixed")
	if m.Risk.Profile.Name != "cloud" || m.Librarian.Profile.Name != "cloud" || m.Summary.Profile.Name != "local" {
		t.Fatalf("%+v", m)
	}
	d, err := cfg.ModelSet(DefaultModelSet)
	if err != nil || d != cfg.Uses || d.Main.Profile.Name != "cloud" {
		t.Fatalf("default is not the file [model].set names: %+v, %v", d.Main, err)
	}
	var none *NoModelSetError
	if _, err := cfg.ModelSet("other"); !errors.As(err, &none) || !strings.Contains(err.Error(), "now: local, main, mixed") {
		t.Fatalf("a name with no file: %v", err)
	}
	for _, bad := range []string{"Local", "../main", ""} {
		if _, err := cfg.ModelSet(bad); err == nil || !strings.Contains(err.Error(), "cannot name a model settings file") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	before := cfg.Uses
	if err := cfg.UseModelSet("other"); err == nil || cfg.Uses != before {
		t.Fatalf("a name with no file was put in use: %v", err)
	}
	if err := cfg.UseModelSet("local"); err != nil || cfg.Uses.Main.Profile.Name != "local" || cfg.SetName != "local" || cfg.SetPath != ModelSetPath(path, "local") {
		t.Fatalf("%v %+v", err, cfg.Uses.Main)
	}
	// The sources follow the file in use, and nothing else of the
	// configuration does: Cloud Logging's project is the written one
	// (design §23.6).
	if got := cfg.Source("model.main.name"); got != ModelSetSource("local") {
		t.Errorf("Source(model.main.name) = %q", got)
	}
	if got := cfg.Source("backend.cloud.bucket"); got != ModelSetSource("local") {
		t.Errorf("Source(backend.cloud.bucket) = %q", got)
	}
	if got := cfg.Telemetry.CloudLogging.Project; got != "log-project" {
		t.Errorf("Cloud Logging's project %q followed the model settings file", got)
	}
}

// main's context window rule holds every file (D4).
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
	path := writeConfig(t, body)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.ModelSet("p"); err == nil || !strings.Contains(err.Error(), "[model.main].context_window is required") || !strings.Contains(err.Error(), ModelSetPath(path, "p")) {
		t.Fatalf("%v", err)
	}
	cfg, err = Load(writeConfig(t, body+"context_window = 8192\n"))
	if err != nil {
		t.Fatal(err)
	}
	if a, err := cfg.ModelSet("p"); err != nil || a.Main.ContextWindow != 8192 {
		t.Fatalf("%v", err)
	}
}

// The system part alone reads no model settings file — not even the one
// [model].set names — and putting a name in use reads that one file
// (design §23.3, §23.4). This is how a worker's child loads.
func TestLoadSystemReadsNoModelSettingsFile(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, setBase+"[models.local.main]\nbackend = \"local\"\nname = \"local-model\"\n[agent]\nmax_turns = 9\n")
	whole, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// The file [model].set names is broken from here on.
	main := configtest.WriteModels(t, path, configtest.Main, "[backend.g\n")
	if _, err := Load(path); err == nil {
		t.Fatal("the whole load took a broken file")
	}
	cfg, err := LoadSystemWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatalf("the system part read the model settings file: %v", err)
	}
	if cfg.Agent.MaxTurns != 9 || cfg.SetName != "" || cfg.Uses.Main.Model != "" || len(cfg.Backend) != 0 {
		t.Errorf("the system part: %+v %q", cfg.Uses.Main, cfg.SetName)
	}
	// A run on another file is not stopped by it.
	if err := cfg.UseModelSet("local"); err != nil || cfg.Uses.Main.Model != "local-model" {
		t.Fatalf("a run on another file: %v", err)
	}
	// A run on the default one is, and is told which file.
	cfg, _ = LoadSystemWithOverrides(path, Overrides{})
	if err := cfg.UseModelSet(DefaultModelSet); err == nil || !strings.Contains(err.Error(), main) {
		t.Fatalf("a run on the broken file: %v", err)
	}
	// Whole again, the two ways of loading give the same configuration.
	configtest.WriteAt(t, path, setBase+"[agent]\nmax_turns = 9\n")
	cfg, err = LoadSystemWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.UseModelSet(DefaultModelSet); err != nil {
		t.Fatal(err)
	}
	if cfg.Uses != whole.Uses || !reflect.DeepEqual(cfg.Backend, whole.Backend) || !reflect.DeepEqual(cfg.Sources, whole.Sources) || cfg.SetPath != whole.SetPath {
		t.Errorf("the two ways of loading differ:\n%+v\n%+v", cfg.Uses, whole.Uses)
	}
	// The system part still checks config.toml, [model].set included.
	bad := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(bad, []byte("[agent]\nmax_turns = 9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSystemWithOverrides(bad, Overrides{}); err == nil || !strings.Contains(err.Error(), "names no model settings file") {
		t.Errorf("err = %v", err)
	}
}

// --thinking goes in before the uses are resolved (design §23.3, step 7):
// its word is checked against main's kind, and a use that follows main
// takes the level. What a name resolves to for anyone else stays as
// written.
func TestThinkingFlagIsAppliedBeforeResolving(t *testing.T) {
	clearEnv(t)
	vertex := writeConfig(t, "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"low\"\n")
	cfg, err := LoadWithOverrides(vertex, Overrides{Thinking: "high"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range cfg.Uses.Uses() {
		if u.Thinking != "high" {
			t.Errorf("%s: thinking = %q, want the flag's on a use that follows main", u.Purpose, u.Thinking)
		}
	}
	if len(backend.GroupLines(cfg.Uses)) != 1 {
		t.Errorf("the uses no longer share a line: %q", backend.GroupLines(cfg.Uses))
	}
	if written, err := cfg.ModelSet(DefaultModelSet); err != nil || written.Main.Thinking != "low" {
		t.Errorf("as written: %+v, %v", written.Main, err)
	}
	// "none" is a word of kind=openai only: on a Vertex main the flag is
	// refused, naming the flag first — the word was typed, not written in
	// the file — and then the key and the file, for the profile's kind.
	if _, err := LoadWithOverrides(vertex, Overrides{Thinking: "none"}); err == nil || !strings.HasPrefix(err.Error(), "--thinking none: ") || !strings.Contains(err.Error(), "[model.main].thinking") {
		t.Errorf("--thinking none on vertex: %v", err)
	}
	// A file that does not resolve as written is the file's fault, with
	// or without the flag.
	broken := writeConfig(t, "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\nthinking = \"none\"\n")
	for _, ov := range []Overrides{{}, {Thinking: "max"}} {
		if _, err := LoadWithOverrides(broken, ov); err == nil || strings.Contains(err.Error(), "--thinking") || !strings.Contains(err.Error(), `[model.main].thinking`) || !strings.Contains(err.Error(), `got "none"`) {
			t.Errorf("a file refused as written, with %+v: %v", ov, err)
		}
	}
	openai := writeConfig(t, "[backend.l]\nkind = \"openai\"\n[model.main]\nname = \"m\"\n")
	if cfg, err := LoadWithOverrides(openai, Overrides{Thinking: "none"}); err != nil || cfg.Uses.Risk.Thinking != "none" {
		t.Errorf("--thinking none on openai: %v", err)
	}
}

// A config.toml of the shape before the model settings had their own file
// stops with what to do about it (design §23.10), whichever of the three
// kinds of table it holds.
func TestOldShapeConfigNamesMigrate(t *testing.T) {
	clearEnv(t)
	for name, text := range map[string]string{
		"a backend":     "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n",
		"an empty one":  "[backend.g]\n",
		"a use":         "[model.main]\nname = \"m\"\n",
		"another use":   "[model.librarian]\nthinking = \"low\"\n",
		"a set":         "[models.local.main]\nname = \"m\"\n",
		"with the new":  "[model]\nset = \"main\"\n[model.risk]\nname = \"r\"\n",
		"dotted":        "model.main.name = \"m\"\n",
		"an inline one": "backend = { g = { kind = \"vertex\" } }\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil {
				t.Fatal("loaded")
			}
			for _, want := range []string{"unknown key(s) in " + path, "nagent migrate", "--dry-run", "models/<name>.toml"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to say %q", err, want)
				}
			}
		})
	}
	// A typo that only resembles one is an unknown key and nothing more.
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[model]\nset = \"main\"\nmain_name = \"m\"\n\n[backends]\nx = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || strings.Contains(err.Error(), "nagent migrate") {
		t.Errorf("err = %v", err)
	}
}

// CheckText is Load for two texts: a config.toml and the model settings
// file it names.
func TestCheckTextTakesBothFiles(t *testing.T) {
	config, models := configtest.Split(setBase)
	if err := CheckText(config, "c.toml", models[configtest.Main], "m.toml"); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ config, model, want string }{
		"an unresolved use":   {config, models[configtest.Main] + "[model.risk]\nbackend = \"nowhere\"\nname = \"r\"\n", "m.toml: [model.risk]"},
		"an unknown key":      {config, models[configtest.Main] + "[modle]\nx = 1\n", "unknown key(s) in m.toml"},
		"no name":             {"[agent]\nmax_turns = 5\n", models[configtest.Main], "c.toml names no model settings file"},
		"a bad system value":  {config + "[tui]\ntheme = \"x\"\n", models[configtest.Main], "[tui].theme"},
		"the old shape":       {setBase, models[configtest.Main], "nagent migrate"},
		"model settings here": {config, config, "unknown key(s) in m.toml"},
	} {
		if err := CheckText(tc.config, "c.toml", tc.model, "m.toml"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to say %q", name, err, tc.want)
		}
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

// A model settings file that does not parse is named with the place, and
// what is written there is not repeated: the decoder quotes a value it
// cannot read as a number or a date, which here can be a key written
// without its quotes, and the error of a named file is shown where a model
// reads it (the runbook desk's list, a runbook's notes). Placeholders
// only: nothing here is a key.
func TestASyntaxErrorInAModelSettingsFileGivesThePlaceOnly(t *testing.T) {
	clearEnv(t)
	for name, line := range map[string]string{
		"an unquoted value that starts with a digit": `api_key = 9PLACEHOLDERnotakey0123`,
		"a number too large":                         `api_key = 12345678901234567890123`,
		"a date that is not one":                     `api_key = 2026-13-45T99PLACEHOLDER`,
		"a string left open":                         `api_key = "PLACEHOLDERnotakey`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, []byte("[model]\nset = \"other\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			configtest.WriteModels(t, path, "other", setBase)
			file := ModelSetPath(path, "local")
			text := "[backend.local]\nkind = \"openai\"\nbase_url = \"http://localhost:1234/v1\"\n" + line + "\n\n[model.main]\nbackend = \"local\"\nname = \"m\"\n"
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = cfg.ModelSet("local")
			if err == nil {
				t.Fatal("the file loaded")
			}
			msg := err.Error()
			if !strings.Contains(msg, file) || !strings.Contains(msg, "line 4, column ") {
				t.Errorf("the place is not given: %s", msg)
			}
			for _, written := range []string{"PLACEHOLDER", "1234567890", "2026-13"} {
				if strings.Contains(msg, written) {
					t.Errorf("what is written in the file is repeated (%q): %s", written, msg)
				}
			}
			// The same when it is the file config.toml names.
			if err := os.WriteFile(path, []byte("[model]\nset = \"local\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || strings.Contains(err.Error(), "PLACEHOLDER") || !strings.Contains(err.Error(), "line 4, column ") {
				t.Errorf("as the named file: %v", err)
			}
		})
	}
}

// A model settings file with no profile says to write one there.
func TestAFileWithoutAProfile(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, "[model.main]\nname = \"m\"\n[models.s.main]\nname = \"m2\"\n")
	cfg, err := LoadSystemWithOverrides(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.ModelSet("s"); err == nil || !strings.Contains(err.Error(), "write a [backend.<name>] table") || !strings.Contains(err.Error(), ModelSetPath(path, "s")) {
		t.Fatalf("%v", err)
	}
}
