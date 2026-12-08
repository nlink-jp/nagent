package migrate

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
)

// The three inputs of design §23.12: one backend and its uses; two
// backends and the four uses, among the tables a real file has; two named
// sets.
const (
	oneBackend = `# nagent
[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "gemini-x"
thinking = "high"

[sandbox]
enabled = true
`

	twoBackends = `# nagent — the system settings and, still, the models.

[tui]
theme = "dark"   # stays

# Vertex AI, for the work itself.
[backend.gemini]
kind = "vertex"
project = "example-project"
location = "us"

# A local server, for what need not leave the machine.
[backend.local]
kind = "openai"
base_url = "http://localhost:8080/v1"

[agent]
max_turns = 30
# the last line of [agent]

[model.main]
backend = "gemini"
name = "gemini-x"
context_window = 100000

[model.risk]
backend = "local"
name = "small"
thinking = "none"
[model.summary]
name = "gemini-y"

[model.librarian]
backend = "local"
name = "small"

[[hooks.pre_tool_use]]
matcher = "shell"
command = "/usr/bin/true"

[mcp]
enabled = false

# the end
`

	twoSets = `[backend.gemini]
kind = "vertex"
project = "example-project"

[backend.local]
kind = "openai"

[backend.spare]
kind = "openai"
base_url = "http://localhost:9090/v1"

[model.main]
backend = "gemini"
name = "gemini-x"

# Everything on the machine.
[models.offline.main]
backend = "local"
name = "small"

[models.offline.risk]
name = "smaller"

[sandbox]
enabled = true

[models.deep.main]
backend = "gemini"
name = "gemini-big"
thinking = "high"
[models.deep.risk]
backend = "local"
name = "small"
`
)

// cleanEnv keeps the variables nagent refuses out of a test that loads a
// configuration.
func cleanEnv(t *testing.T) {
	t.Helper()
	for _, name := range append(config.RemovedEnvNames(), googleEnv...) {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

// put writes text as config.toml in a new directory.
func put(t *testing.T, text string) string {
	t.Helper()
	cleanEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

func noEnv(string) string { return "" }

func build(t *testing.T, path string) *Plan {
	t.Helper()
	p, err := Build(path, "", noEnv)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return p
}

// tree is every file under dir: its path from dir, and for a link where
// it leads, for a file what it holds.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			to, err := os.Readlink(path)
			out[rel] = "-> " + to
			return err
		case d.IsDir():
			out[rel+"/"] = ""
		default:
			data, err := os.ReadFile(path)
			out[rel] = string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// refused builds a plan that must not be made, and holds that nothing in
// the directory changed.
func refused(t *testing.T, text string, getenv func(string) string) error {
	t.Helper()
	path := put(t, text)
	before := tree(t, filepath.Dir(path))
	_, err := Build(path, "", getenv)
	if err == nil {
		t.Fatalf("Build made a plan for:\n%s", text)
	}
	if after := tree(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused migration wrote something:\n%v", after)
	}
	return err
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// What is written loads, and gives every use the profile, model, thinking
// level and window the old file gave it — main and each set — and what
// stays in config.toml is the old text without the tables that left.
func TestMigratedFilesResolveAsTheOldFileDid(t *testing.T) {
	for _, tc := range []struct {
		name, text, set string
		files           []string
	}{
		{"one backend", oneBackend, "gemini", []string{"gemini"}},
		{"two backends", twoBackends, "gemini", []string{"gemini"}},
		{"two sets", twoSets, "gemini", []string{"deep", "gemini", "offline"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := put(t, tc.text)
			old, err := config.ResolveOldShape(tc.text, path)
			if err != nil {
				t.Fatal(err)
			}
			p := build(t, path)
			if p.Set != tc.set {
				t.Errorf("set = %q, want %q", p.Set, tc.set)
			}
			if err := p.Apply(); err != nil {
				t.Fatalf("Apply: %v", err)
			}

			cfg, err := config.Load(path)
			if err != nil {
				t.Fatalf("the migrated configuration does not load: %v\n%s", err, read(t, path))
			}
			if cfg.SetName != tc.set {
				t.Errorf("runs on %q, want %q", cfg.SetName, tc.set)
			}
			if !reflect.DeepEqual(cfg.Uses, old.Main) {
				t.Errorf("main resolves to\n%+v\nwas\n%+v", cfg.Uses, old.Main)
			}
			if got := cfg.ModelSetNames(); !reflect.DeepEqual(got, tc.files) {
				t.Errorf("model settings files = %v, want %v", got, tc.files)
			}
			for set, want := range old.Sets {
				got, err := cfg.ModelSet(set)
				if err != nil {
					t.Fatalf("set %s: %v", set, err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("set %s resolves to\n%+v\nwas\n%+v", set, got, want)
				}
			}

			// The copy is the old file, and the mode is the old file's.
			if got := read(t, path+BackupSuffix); got != tc.text {
				t.Errorf("the copy is not the file as it was:\n%s", got)
			}
			for _, f := range append([]string{path, path + BackupSuffix}, filesOf(p)...) {
				fi, err := os.Stat(f)
				if err != nil {
					t.Fatal(err)
				}
				if fi.Mode().Perm() != 0o640 {
					t.Errorf("%s has mode %v, want the old file's 0640", f, fi.Mode().Perm())
				}
			}
			// Nothing else is left behind.
			want := []string{"config.toml", "config.toml" + BackupSuffix, "models/"}
			for _, f := range tc.files {
				want = append(want, "models/"+f+".toml")
			}
			got := tree(t, filepath.Dir(path))
			delete(got, "./")
			if len(got) != len(want) {
				t.Errorf("the directory holds %v, want %v", keys(got), want)
			}

			// Run again: nothing to move.
			if _, err := Build(path, "", noEnv); !errors.Is(err, ErrNothingToMove) {
				t.Errorf("a second run: %v, want ErrNothingToMove", err)
			}
		})
	}
}

func filesOf(p *Plan) []string {
	var out []string
	for _, f := range p.Files {
		out = append(out, f.Path)
	}
	return out
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// The text of the two-backend file after the move, written out: the
// comments, the blank lines and the order of what stays do not change by
// a byte, a comment goes with the table the blank line gives it, and the
// array table after the tables that left stays.
func TestMigratedTextIsTheOldTextMoved(t *testing.T) {
	path := put(t, twoBackends)
	p := build(t, path)
	wantConfig := `# nagent — the system settings and, still, the models.

[tui]
theme = "dark"   # stays

[model]
set = "gemini"

[agent]
max_turns = 30
# the last line of [agent]

[[hooks.pre_tool_use]]
matcher = "shell"
command = "/usr/bin/true"

[mcp]
enabled = false

# the end
`
	if p.New != wantConfig {
		t.Errorf("config.toml:\n%s\nwant:\n%s", p.New, wantConfig)
	}
	wantModels := `# Vertex AI, for the work itself.
[backend.gemini]
kind = "vertex"
project = "example-project"
location = "us"

# A local server, for what need not leave the machine.
[backend.local]
kind = "openai"
base_url = "http://localhost:8080/v1"

[model.main]
backend = "gemini"
name = "gemini-x"
context_window = 100000

[model.risk]
backend = "local"
name = "small"
thinking = "none"
[model.summary]
name = "gemini-y"

[model.librarian]
backend = "local"
name = "small"
`
	if got := p.Files[0].Text; got != wantModels {
		t.Errorf("models/gemini.toml:\n%s\nwant:\n%s", got, wantModels)
	}
	if got, want := strings.Join(p.Files[0].Tables, " "), "[backend.gemini] [backend.local] [model.main] [model.risk] [model.summary] [model.librarian]"; got != want {
		t.Errorf("tables = %s, want %s", got, want)
	}
	// Without [model], config.toml is the old text without the tables.
	doc, err := Split(twoBackends)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Replace(p.New, p.Inserted, "", 1); got != doc.Kept() {
		t.Errorf("what stays changed:\n%q\nwant\n%q", got, doc.Kept())
	}
}

// A set's file holds the profiles its uses run on and no other, and the
// set's tables as [model.<use>], comments with them.
func TestASetBecomesAFileOfItsOwn(t *testing.T) {
	p := build(t, put(t, twoSets))
	if len(p.Files) != 3 || p.Files[1].Name != "deep" || p.Files[2].Name != "offline" {
		t.Fatalf("files = %v", filesOf(p))
	}
	wantDeep := `[backend.gemini]
kind = "vertex"
project = "example-project"

[backend.local]
kind = "openai"

[model.main]
backend = "gemini"
name = "gemini-big"
thinking = "high"
[model.risk]
backend = "local"
name = "small"
`
	if got := p.Files[1].Text; got != wantDeep {
		t.Errorf("models/deep.toml:\n%s\nwant:\n%s", got, wantDeep)
	}
	wantOffline := `[backend.local]
kind = "openai"

# Everything on the machine.
[model.main]
backend = "local"
name = "small"

[model.risk]
name = "smaller"
`
	if got := p.Files[2].Text; got != wantOffline {
		t.Errorf("models/offline.toml:\n%s\nwant:\n%s", got, wantOffline)
	}
	if p.Files[2].From != "[models.offline]" {
		t.Errorf("from = %q", p.Files[2].From)
	}
	// The file config.toml names holds every profile and [model.*] only.
	if got, want := strings.Join(p.Files[0].Tables, " "), "[backend.gemini] [backend.local] [backend.spare] [model.main]"; got != want {
		t.Errorf("tables = %s, want %s", got, want)
	}
	wantConfig := "[model]\nset = \"gemini\"\n\n[sandbox]\nenabled = true\n"
	if p.New != wantConfig {
		t.Errorf("config.toml:\n%q\nwant\n%q", p.New, wantConfig)
	}
}

// A comment directly above a table that moves goes with it, even where no
// blank line parts it from the last key of the table that stays; the
// comment at the end of the file stays.
func TestCommentsGoWithTheirTable(t *testing.T) {
	text := `[sandbox]
enabled = true
# for the model
[backend.gemini]
kind = "vertex"
project = "example-project"
# gemini's own

# about main
[model.main]
name = "gemini-x"

# the end of the file
`
	p := build(t, put(t, text))
	wantModels := `# for the model
[backend.gemini]
kind = "vertex"
project = "example-project"
# gemini's own

# about main
[model.main]
name = "gemini-x"
`
	if got := p.Files[0].Text; got != wantModels {
		t.Errorf("models:\n%s\nwant:\n%s", got, wantModels)
	}
	wantConfig := "[sandbox]\nenabled = true\n\n[model]\nset = \"gemini\"\n\n# the end of the file\n"
	if p.New != wantConfig {
		t.Errorf("config.toml:\n%q\nwant\n%q", p.New, wantConfig)
	}
}

// A line of a string over several lines that looks like a header is not
// one: the table it is in stays whole, and nothing of it moves.
func TestAHeaderInsideAStringIsNotMoved(t *testing.T) {
	text := `[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "gemini-x"

[worker.env]
NOTE = """
[backend.fake]
kind = "openai"
"""
`
	p := build(t, put(t, text))
	if got, want := strings.Join(p.Files[0].Tables, " "), "[backend.gemini] [model.main]"; got != want {
		t.Errorf("tables = %s, want %s", got, want)
	}
	if !strings.Contains(p.New, "[worker.env]\nNOTE = \"\"\"\n[backend.fake]\nkind = \"openai\"\n\"\"\"\n") {
		t.Errorf("the string did not stay whole:\n%s", p.New)
	}
}

// A file whose last line has no newline: the table it ends is followed by
// another in the model settings file, and the lines do not run together.
func TestTheLastLineWithoutANewline(t *testing.T) {
	text := "[model.main]\nname = \"gemini-x\"\n\n[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\""
	path := put(t, text)
	p := build(t, path)
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if got, want := read(t, p.Files[0].Path), "[model.main]\nname = \"gemini-x\"\n\n[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n"; got != want {
		t.Errorf("models:\n%q\nwant\n%q", got, want)
	}
	if got, want := read(t, path), "[model]\nset = \"gemini\"\n"; got != want {
		t.Errorf("config.toml:\n%q\nwant\n%q", got, want)
	}
}

// A file written with CRLF line endings keeps them: the lines this
// command writes itself end as the file's do, and the model settings
// file does not open on an empty line.
func TestAFileWithCRLFKeepsItsLineEndings(t *testing.T) {
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	onlyCRLF := func(t *testing.T, what, text string) {
		t.Helper()
		if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
			t.Errorf("%s has a line that ends without CR:\n%q", what, text)
		}
	}
	for name, text := range map[string]string{
		"the tables first":      cloudLogging,
		"the tables last":       "[sandbox]\nenabled = true\n\n[telemetry.cloud_logging]\nenabled = true\n\n" + oneBackendTables,
		"no newline at the end": "[sandbox]\nenabled = true\n\n[telemetry.cloud_logging]\nenabled = true\n\n" + strings.TrimSuffix(oneBackendTables, "\n"),
		"sets":                  twoBackends,
	} {
		t.Run(name, func(t *testing.T) {
			path := put(t, crlf(text))
			p := build(t, path)
			onlyCRLF(t, "config.toml", p.New)
			if strings.Contains(p.New, "\r\n\r\n\r\n[model]") {
				t.Errorf("[model] is set apart by two empty lines:\n%q", p.New)
			}
			for _, f := range p.Files {
				onlyCRLF(t, f.Path, f.Text)
				if strings.HasPrefix(f.Text, "\r") || strings.HasPrefix(f.Text, "\n") {
					t.Errorf("%s opens on an empty line:\n%q", f.Path, f.Text)
				}
			}
			if err := p.Apply(); err != nil {
				t.Fatal(err)
			}
			if _, err := config.Load(path); err != nil {
				t.Errorf("the moved configuration does not load: %v", err)
			}
		})
	}
}

// The lines this command writes end as most of the file's lines do: one
// CRLF line in an LF file, or the other way round, does not decide it.
func TestTheLineEndingIsTheOneMostLinesHave(t *testing.T) {
	for text, want := range map[string]string{
		"":                          "\n",
		"a = 1":                     "\n",
		"a = 1\nb = 2\n":            "\n",
		"a = 1\r\nb = 2\r\n":        "\r\n",
		"a = 1\r\nb = 2\nc = 3\n":   "\n",
		"a = 1\r\nb = 2\r\nc = 3\n": "\r\n",
		"a = 1\r\nb = 2\n":          "\n",
	} {
		if got := lineEnding(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	// An LF file with one CRLF line is moved as an LF file.
	mixed := strings.Replace(oneBackend, "\n", "\r\n", 1)
	p := build(t, put(t, mixed))
	if strings.Contains(p.Inserted, "\r") {
		t.Errorf("the lines added to an LF file end with CR: %q", p.Inserted)
	}
}

// What is before [model] and already ends with an empty line is not given
// a second, whichever way its lines end.
func TestTheInsertionIsSetApartByOneEmptyLine(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		table := "[model]" + nl + "set = \"x\"" + nl
		for before, want := range map[string]string{
			"":                     table,
			"a = 1":                nl + nl + table,
			"a = 1" + nl:           nl + table,
			"a = 1" + nl + nl:      table,
			"a = 1" + nl + nl + nl: table,
		} {
			if got := insertion(before, "", "x", nl); got != want {
				t.Errorf("after %q: %q, want %q", before, got, want)
			}
		}
		if got, want := insertion("", "b = 2"+nl, "x", nl), table+nl; got != want {
			t.Errorf("before a line: %q, want %q", got, want)
		}
	}
}

// oneBackendTables are the model settings of a file with one profile.
const oneBackendTables = "[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n\n[model.main]\nname = \"gemini-x\"\n"

const cloudLogging = `[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "gemini-x"

[telemetry.cloud_logging]   # to the project of the models, so far
enabled = true
`

// Cloud Logging took its project from the profiles; the line is written
// under the table's header, and the configuration then writes where it
// did.
func TestTheCloudLoggingProjectIsWritten(t *testing.T) {
	path := put(t, cloudLogging)
	p := build(t, path)
	if p.CloudLoggingProject != "example-project" {
		t.Fatalf("project = %q", p.CloudLoggingProject)
	}
	want := "[model]\nset = \"gemini\"\n\n[telemetry.cloud_logging]   # to the project of the models, so far\nproject = \"example-project\"\nenabled = true\n"
	if p.New != want {
		t.Errorf("config.toml:\n%q\nwant\n%q", p.New, want)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Telemetry.CloudLogging.Project; got != "example-project" {
		t.Errorf("Cloud Logging writes to %q", got)
	}
	var out bytes.Buffer
	p.Render(&out, func(s string) string { return s })
	if !strings.Contains(out.String(), `adds     project = "example-project" under [telemetry.cloud_logging]`) {
		t.Errorf("the list does not show the line:\n%s", out.String())
	}

	// A table that names its project gets no line.
	named := strings.Replace(cloudLogging, "enabled = true\n", "enabled = true\nproject = \"other-project\"\n", 1)
	if p := build(t, put(t, named)); p.CloudLoggingProject != "" || strings.Contains(p.New, "example-project") {
		t.Errorf("a project was written over the one that is named:\n%s", p.New)
	}
}

// Where the table has no header of its own there is no place for the
// line, and nothing is written.
func TestCloudLoggingWithoutAHeaderStops(t *testing.T) {
	for name, tail := range map[string]string{
		"dotted":  "[telemetry]\ncloud_logging.enabled = true\n",
		"inline":  "[telemetry]\ncloud_logging = { enabled = true }\n",
		"no rule": "[backend.other]\nkind = \"vertex\"\nproject = \"other-project\"\n\n[telemetry.cloud_logging]\nenabled = true\n",
	} {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(cloudLogging, "[telemetry.cloud_logging]   # to the project of the models, so far\nenabled = true\n", tail, 1)
			if name == "no rule" {
				// Main on a local profile and two Vertex AI profiles: no
				// project followed from them.
				text = strings.Replace(text, "[model.main]\n", "[backend.local]\nkind = \"openai\"\n\n[model.main]\nbackend = \"local\"\n", 1)
			}
			err := refused(t, text, noEnv)
			if !strings.Contains(err.Error(), "[telemetry.cloud_logging]") || !strings.Contains(err.Error(), "project") {
				t.Errorf("the error does not say what to write: %v", err)
			}
			want := "the line cannot be added for you"
			if name == "no rule" {
				want = "none followed from the profiles"
			}
			if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "run `nagent migrate` again") {
				t.Errorf("the error does not say why, or to run again: %v", err)
			}
		})
	}
}

// Model settings in a spelling that cannot be moved as text: nothing is
// written, and the error says to move them by hand.
func TestWhatCannotBeMovedStops(t *testing.T) {
	base := "[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n\n[model.main]\nname = \"gemini-x\"\n"
	for name, text := range map[string]string{
		"bare backend":      "[backend]\ngemini = { kind = \"vertex\", project = \"example-project\" }\n\n[model.main]\nname = \"gemini-x\"\n",
		"bare model":        "[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n\n[model]\nmain = { name = \"gemini-x\" }\n",
		"bare models":       base + "\n[models]\nfast.main = { name = \"small\" }\n",
		"bare set":          base + "\n[models.fast]\nmain = { name = \"small\" }\n",
		"quoted header":     "[backend.\"gemini\"]\nkind = \"vertex\"\nproject = \"example-project\"\n\n[model.main]\nname = \"gemini-x\"\n",
		"dotted key":        "model.main.name = \"gemini-x\"\n\n[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n",
		"dotted under":      base + "\n[sandbox]\nenabled = true\n\n[model.risk]\nname = \"r\"\n",
		"inline backend":    "backend = { gemini = { kind = \"vertex\", project = \"example-project\" } }\n\n[model.main]\nname = \"gemini-x\"\n",
		"inline uses":       "model = { main = { name = \"gemini-x\" } }\n\n[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n",
		"new shape as well": base + "\n[model]\nset = \"gemini\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if name == "dotted under" {
				// The control: the same text in the spelling that moves.
				build(t, put(t, text))
				return
			}
			err := refused(t, text, noEnv)
			if !strings.Contains(err.Error(), "nothing was written") || !strings.Contains(err.Error(), "by hand") {
				t.Errorf("the error does not say to move them by hand: %v", err)
			}
			// It is the file's spelling, and the error says which; it
			// is not reported as a fault of the command.
			if strings.Contains(err.Error(), "fault of") {
				t.Errorf("the file's spelling is reported as the command's fault: %v", err)
			}
			switch name {
			case "dotted key", "inline backend", "inline uses":
				if !strings.Contains(err.Error(), "outside the tables") {
					t.Errorf("the error does not say where the settings are written: %v", err)
				}
			default:
				if !strings.Contains(err.Error(), "in a form that cannot be moved") {
					t.Errorf("the error does not name the header: %v", err)
				}
			}
		})
	}
}

// A file whose model settings leaned on the environment does not resolve
// as written. Nothing is written, and the error names the key to write —
// in the file, never a variable.
func TestWhatDoesNotResolveStops(t *testing.T) {
	for name, tc := range map[string]struct{ text, key string }{
		"no project": {"[backend.gemini]\nkind = \"vertex\"\n\n[model.main]\nname = \"gemini-x\"\n", "[backend.gemini].project"},
		"no model":   {"[backend.gemini]\nkind = \"vertex\"\nproject = \"example-project\"\n\n[model.risk]\nname = \"r\"\n", "[model.main].name"},
		"set":        {oneBackend + "\n[models.fast.main]\nbackend = \"nowhere\"\nname = \"small\"\n", "[models.fast]"},
		// The uses alone, the profile having come from the environment:
		// there is something to move, and it does not resolve.
		"only uses": {"[model.main]\nname = \"gemini-x\"\n", "[backend.<name>]"},
	} {
		t.Run(name, func(t *testing.T) {
			err := refused(t, tc.text, func(string) string { return "set-in-the-shell" })
			msg := err.Error()
			if !strings.Contains(msg, tc.key) {
				t.Errorf("the error does not name %s: %v", tc.key, err)
			}
			if !strings.Contains(msg, "run `nagent migrate` again") {
				t.Errorf("the error does not say to run again: %v", err)
			}
			// There is no model settings file yet: what is missing is
			// written in the file being moved, and both halves say so.
			if strings.Contains(msg, "in the model settings file") || !strings.Contains(msg, "write what is missing in ") {
				t.Errorf("the error sends the operator to a file that is not there yet: %v", err)
			}
			for _, word := range append(config.RemovedEnvNames(), "GOOGLE_CLOUD", "environment", "variable", "set-in-the-shell") {
				if strings.Contains(msg, word) {
					t.Errorf("the error speaks of %q: %v", word, err)
				}
			}
		})
	}
}

// With GOOGLE_CLOUD_PROJECT or GOOGLE_CLOUD_LOCATION set, sessions from
// this shell ran on the variable's value. The list names the variable
// and never its value.
func TestASetGoogleVariableIsNamedNotShown(t *testing.T) {
	path := put(t, oneBackend)
	p, err := Build(path, "", func(name string) string {
		if name == "GOOGLE_CLOUD_PROJECT" {
			return "the-shells-project"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p.Render(&out, func(s string) string { return s })
	if !strings.Contains(out.String(), "GOOGLE_CLOUD_PROJECT is set in this shell") {
		t.Errorf("the list does not name the variable:\n%s", out.String())
	}
	if strings.Contains(out.String(), "the-shells-project") || strings.Contains(out.String(), "GOOGLE_CLOUD_LOCATION") {
		t.Errorf("the list shows a value, or a variable that is not set:\n%s", out.String())
	}
	if strings.Contains(p.New+p.Files[0].Text, "the-shells-project") {
		t.Error("the variable's value was written to a file")
	}

	var quiet bytes.Buffer
	build(t, path).Render(&quiet, func(s string) string { return s })
	if strings.Contains(quiet.String(), "GOOGLE_CLOUD") {
		t.Errorf("a variable is named with none set:\n%s", quiet.String())
	}
}

// A file that is already there is never replaced: with exactly the text
// to be written it is kept and the run goes on, with any other it stops.
// The copy of the old file likewise.
func TestAFileAlreadyThere(t *testing.T) {
	t.Run("the same model settings file", func(t *testing.T) {
		path := put(t, twoSets)
		first := build(t, path)
		models := filepath.Join(filepath.Dir(path), "models")
		if err := os.Mkdir(models, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(first.Files[1].Path, []byte(first.Files[1].Text), 0o600); err != nil {
			t.Fatal(err)
		}
		p := build(t, path)
		if !p.Files[1].Present || p.Files[0].Present || p.Files[2].Present {
			t.Errorf("present = %v %v %v", p.Files[0].Present, p.Files[1].Present, p.Files[2].Present)
		}
		if got, want := p.Writes(), 4; got != want {
			t.Errorf("writes = %d, want %d", got, want)
		}
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		// Kept as it was, mode and all.
		if fi, _ := os.Stat(first.Files[1].Path); fi.Mode().Perm() != 0o600 {
			t.Errorf("the file that was there was rewritten: mode %v", fi.Mode().Perm())
		}
		if _, err := config.Load(path); err != nil {
			t.Errorf("after the run: %v", err)
		}
	})
	t.Run("another model settings file", func(t *testing.T) {
		for i, advice := range []string{"--set", "move that file away", "move that file away"} {
			path := put(t, twoSets)
			first := build(t, path)
			if err := os.Mkdir(filepath.Join(filepath.Dir(path), "models"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(first.Files[i].Path, []byte(first.Files[i].Text+"# mine\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := tree(t, filepath.Dir(path))
			_, err := Build(path, "", noEnv)
			if err == nil || !strings.Contains(err.Error(), first.Files[i].Path) || !strings.Contains(err.Error(), advice) || !strings.Contains(err.Error(), "nothing was written") {
				t.Errorf("file %d: %v", i, err)
			}
			if after := tree(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
				t.Errorf("file %d: something was written", i)
			}
		}
	})
	t.Run("--set takes another name", func(t *testing.T) {
		path := put(t, oneBackend)
		models := filepath.Join(filepath.Dir(path), "models")
		if err := os.Mkdir(models, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(models, "gemini.toml"), []byte("# mine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := Build(path, "work", noEnv)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if err != nil || cfg.SetName != "work" {
			t.Errorf("runs on %v, %v", cfg, err)
		}
		if got := read(t, filepath.Join(models, "gemini.toml")); got != "# mine\n" {
			t.Errorf("the other file was touched: %q", got)
		}
	})
	t.Run("another copy", func(t *testing.T) {
		path := put(t, oneBackend)
		if err := os.WriteFile(path+BackupSuffix, []byte("# an older file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := tree(t, filepath.Dir(path))
		_, err := Build(path, "", noEnv)
		if err == nil || !strings.Contains(err.Error(), BackupSuffix) || !strings.Contains(err.Error(), "nothing was written") {
			t.Errorf("err = %v", err)
		}
		if after := tree(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
			t.Error("something was written")
		}
	})
}

// A run that stopped after the copy was written and before config.toml
// was replaced is finished by running again.
func TestARunStoppedPartWayIsFinishedByRunningAgain(t *testing.T) {
	path := put(t, twoSets)
	first := build(t, path)
	// What Apply does up to its last step.
	if err := os.Mkdir(filepath.Join(filepath.Dir(path), "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range first.Files {
		if err := writeNew(f.Path, f.Text, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeNew(first.Backup, first.Old, 0o640); err != nil {
		t.Fatal(err)
	}

	p := build(t, path)
	if !p.BackupPresent || p.Writes() != 1 {
		t.Errorf("the second run would write %d file(s), copy present %v", p.Writes(), p.BackupPresent)
	}
	var out bytes.Buffer
	p.Render(&out, func(s string) string { return s })
	if !strings.Contains(out.String(), "already there with exactly this text") {
		t.Errorf("the list does not say what is kept:\n%s", out.String())
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("after the second run: %v", err)
	}
	if got := read(t, path+BackupSuffix); got != twoSets {
		t.Error("the copy is no longer the old file")
	}
}

// A file that appears between the plan and the write is not replaced.
func TestAFileThatAppearsIsNotReplaced(t *testing.T) {
	path := put(t, oneBackend)
	p := build(t, path)
	if err := os.Mkdir(filepath.Join(filepath.Dir(path), "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Files[0].Path, []byte("# appeared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(); err == nil {
		t.Fatal("Apply replaced a file that appeared")
	}
	if got := read(t, p.Files[0].Path); got != "# appeared\n" {
		t.Errorf("the file was replaced: %q", got)
	}
	if got := read(t, path); got != oneBackend {
		t.Error("config.toml was replaced after a write failed")
	}
	// Nothing temporary is left.
	for name := range tree(t, filepath.Dir(path)) {
		if strings.Contains(name, ".migrate-") {
			t.Errorf("left behind: %s", name)
		}
	}
}

// On a file system with no hard links (exFAT, some network shares) the
// files are written all the same, and a file that appeared is still left
// as it is (the importer's rule, from its pre-release review).
func TestWritingWithoutHardLinks(t *testing.T) {
	saved := linkFile
	linkFile = func(string, string) error {
		return &os.LinkError{Op: "link", Err: errors.New("operation not supported")}
	}
	t.Cleanup(func() { linkFile = saved })

	path := put(t, twoBackends)
	// A mode the umask would not give a new file: it is set, not left
	// to the create.
	if err := os.Chmod(path, 0o660); err != nil {
		t.Fatal(err)
	}
	p := build(t, path)
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Files {
		if got := read(t, f.Path); got != f.Text {
			t.Errorf("%s holds %q", f.Path, got)
		}
		if fi, err := os.Stat(f.Path); err != nil || fi.Mode().Perm() != 0o660 {
			t.Errorf("%s: mode %v, %v; want the configuration file's", f.Path, fi.Mode().Perm(), err)
		}
	}
	if got := read(t, p.Backup); got != twoBackends {
		t.Error("the copy does not hold the file as it was")
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("the moved configuration does not load: %v", err)
	}
	for name := range tree(t, filepath.Dir(path)) {
		if strings.Contains(name, ".migrate-") {
			t.Errorf("left behind: %s", name)
		}
	}

	again := put(t, oneBackend)
	q := build(t, again)
	if err := os.Mkdir(filepath.Join(filepath.Dir(again), "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q.Files[0].Path, []byte("# appeared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := q.Apply(); err == nil || read(t, q.Files[0].Path) != "# appeared\n" || read(t, again) != oneBackend {
		t.Errorf("a file that appeared was replaced, or config.toml was: %v", err)
	}
}

// Without hard links, a write that fails part way leaves no part of the
// file under its name: the next run writes it, where a part left there
// would be refused as a file that is not what this would write.
func TestAFailedWriteWithoutHardLinksLeavesNothing(t *testing.T) {
	savedLink, savedWrite := linkFile, writeText
	t.Cleanup(func() { linkFile, writeText = savedLink, savedWrite })
	linkFile = func(string, string) error {
		return &os.LinkError{Op: "link", Err: errors.New("operation not supported")}
	}
	writeText = func(f *os.File, text string) error {
		_, _ = f.WriteString(text[:len(text)/2])
		return errors.New("no space left on device")
	}

	path := put(t, oneBackend)
	p := build(t, path)
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(p.Files[0].Path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a part of %s is left: %v", p.Files[0].Path, err)
	}
	if got := read(t, path); got != oneBackend {
		t.Error("config.toml was replaced though the write failed")
	}

	// The disk has room again: the same command finishes the move.
	writeText = savedWrite
	q := build(t, path)
	if err := q.Apply(); err != nil {
		t.Fatalf("the next run does not finish the move: %v", err)
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("the moved configuration does not load: %v", err)
	}
}

// A configuration file edited between the plan and the write stops it.
func TestAChangedFileStopsTheWrite(t *testing.T) {
	path := put(t, oneBackend)
	p := build(t, path)
	if err := os.WriteFile(path, []byte(oneBackend+"# edited\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	before := tree(t, filepath.Dir(path))
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("err = %v", err)
	}
	if after := tree(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
		t.Error("something was written")
	}
}

// A configuration file that is a link: the link stays, what it leads to
// is replaced, and the copy and models/ are beside the link, where the
// model settings files are read from.
func TestALinkedFile(t *testing.T) {
	cleanEnv(t)
	dir := t.TempDir()
	dot, home := filepath.Join(dir, "dotfiles"), filepath.Join(dir, "home")
	for _, d := range []string{dot, home} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	real := filepath.Join(dot, "nagent.toml")
	if err := os.WriteFile(real, []byte(oneBackend), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config.toml")
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	p := build(t, path)
	var out bytes.Buffer
	p.Render(&out, func(s string) string { return s })
	if !strings.Contains(out.String(), "is a link to it, and stays one") {
		t.Errorf("the list does not say the file is a link:\n%s", out.String())
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(path); err != nil || to != real {
		t.Errorf("the link is gone: %q, %v", to, err)
	}
	if got := read(t, real); got != p.New {
		t.Errorf("what the link leads to was not replaced:\n%s", got)
	}
	got := tree(t, dir)
	for _, want := range []string{"home/models/gemini.toml", "home/config.toml" + BackupSuffix, "dotfiles/nagent.toml"} {
		if _, ok := got[want]; !ok {
			t.Errorf("%s is not there: %v", want, keys(got))
		}
	}
	if len(tree(t, dot)) != 2 { // the directory and the file
		t.Errorf("the link's directory holds more than the file: %v", keys(tree(t, dot)))
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("after the run: %v", err)
	}
}

// The name of the model settings file: main's profile's, or --set; a
// name no file may have, or one a set has, stops with what to do.
func TestTheNameOfTheFile(t *testing.T) {
	t.Run("--set", func(t *testing.T) {
		p, err := Build(put(t, oneBackend), "work", noEnv)
		if err != nil {
			t.Fatal(err)
		}
		if p.Set != "work" || filepath.Base(p.Files[0].Path) != "work.toml" || !strings.Contains(p.New, `set = "work"`) {
			t.Errorf("set = %q, file %s", p.Set, p.Files[0].Path)
		}
	})
	t.Run("a profile name no file may have", func(t *testing.T) {
		text := strings.ReplaceAll(oneBackend, "backend.gemini", "backend.Gemini_AI")
		err := refused(t, text, noEnv)
		if !strings.Contains(err.Error(), "--set") || !strings.Contains(err.Error(), "Gemini_AI") {
			t.Errorf("err = %v", err)
		}
		path := put(t, text)
		if _, err := Build(path, "gemini", noEnv); err != nil {
			t.Errorf("with --set: %v", err)
		}
	})
	t.Run("the reserved name", func(t *testing.T) {
		text := strings.ReplaceAll(oneBackend, "backend.gemini", "backend.default")
		if err := refused(t, text, noEnv); !strings.Contains(err.Error(), "--set") {
			t.Errorf("err = %v", err)
		}
		path := put(t, oneBackend)
		if _, err := Build(path, "default", noEnv); err == nil || !strings.Contains(err.Error(), "--set") {
			t.Errorf("--set default: %v", err)
		}
		if _, err := Build(path, "No Such", noEnv); err == nil {
			t.Error("--set took a name no file may have")
		}
	})
	t.Run("a set's name", func(t *testing.T) {
		text := oneBackend + "\n[models.gemini.main]\nname = \"gemini-y\"\n"
		if err := refused(t, text, noEnv); !strings.Contains(err.Error(), "--set") {
			t.Errorf("err = %v", err)
		}
		path := put(t, text)
		if _, err := Build(path, "main", noEnv); err != nil {
			t.Errorf("with --set: %v", err)
		}
		if _, err := Build(path, "gemini", noEnv); err == nil {
			t.Error("--set took the set's name")
		}
	})
}

// A file with nothing to move, and one that is not there.
func TestNothingToMove(t *testing.T) {
	for name, text := range map[string]string{
		"new shape": "[model]\nset = \"gemini\"\n\n[sandbox]\nenabled = true\n",
		"no models": "[sandbox]\nenabled = true\n",
		"empty":     "",
	} {
		t.Run(name, func(t *testing.T) {
			path := put(t, text)
			before := tree(t, filepath.Dir(path))
			if _, err := Build(path, "", noEnv); !errors.Is(err, ErrNothingToMove) {
				t.Errorf("err = %v, want ErrNothingToMove", err)
			}
			if after := tree(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
				t.Error("something was written")
			}
		})
	}
	if _, err := Build(filepath.Join(t.TempDir(), "config.toml"), "", noEnv); err == nil || errors.Is(err, ErrNothingToMove) || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("a file that is not there: %v", err)
	}
	if _, err := Build(put(t, "[backend.gemini\n"), "", noEnv); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Errorf("a file that does not parse: %v", err)
	}
}

// The checks before the write are what stand between a fault of the
// splitter and the operator's files: a plan whose texts do not resolve
// as the old file did is refused, whichever text is at fault.
func TestVerifyRefusesWhatDoesNotMatch(t *testing.T) {
	for name, spoil := range map[string]func(p *Plan){
		"main resolves otherwise": func(p *Plan) {
			p.Files[0].Text = strings.Replace(p.Files[0].Text, `name = "gemini-x"`, `name = "gemini-z"`, 1)
		},
		"a set resolves otherwise": func(p *Plan) {
			p.Files[1].Text = strings.Replace(p.Files[1].Text, `thinking = "high"`, `thinking = "low"`, 1)
		},
		"a set on another profile": func(p *Plan) {
			p.Files[2].Text = strings.Replace(p.Files[2].Text, `kind = "openai"`, "kind = \"openai\"\nbase_url = \"http://localhost:1/v1\"", 1)
		},
		"config.toml lost a table": func(p *Plan) {
			p.New = strings.Replace(p.New, "[sandbox]\nenabled = true\n", "", 1)
		},
		"config.toml changed a value": func(p *Plan) {
			p.New = strings.Replace(p.New, "enabled = true", "enabled = false", 1)
		},
		"config.toml changed a comment": func(p *Plan) {
			p.New += "# added\n"
		},
		"config.toml names another file": func(p *Plan) {
			// Of the same length, so the text around it is where it was.
			p.New = strings.Replace(p.New, `set = "gemini"`, `set = "gemino"`, 1)
		},
		"the added text says more than the name": func(p *Plan) {
			// A table that is valid where it stands, inside what the
			// text comparison takes for the addition.
			extra := "[tui]\ntheme = \"dark\"\n"
			at := p.added[0][1]
			p.New = p.New[:at] + extra + p.New[at:]
			p.added[0][1] += len(extra)
		},
		"the files do not load": func(p *Plan) {
			p.Files[0].Text += "[model.nope]\nname = \"x\"\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := put(t, twoSets)
			old, err := config.ResolveOldShape(twoSets, path)
			if err != nil {
				t.Fatal(err)
			}
			doc, err := Split(twoSets)
			if err != nil {
				t.Fatal(err)
			}
			p := build(t, path)
			if err := p.verify(doc, old); err != nil {
				t.Fatalf("the plan as built: %v", err)
			}
			spoil(p)
			err = p.verify(doc, old)
			if err == nil {
				t.Fatal("verify passed a plan that does not match the old file")
			}
			if !strings.Contains(err.Error(), "nothing was written") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// The list says what is written where, what leaves config.toml, and that
// the rest stays.
func TestRender(t *testing.T) {
	path := put(t, twoSets)
	p := build(t, path)
	var out bytes.Buffer
	p.Render(&out, func(s string) string { return strings.Replace(s, filepath.Dir(path), "<dir>", 1) })
	got := out.String()
	for _, want := range []string{
		"nagent migrate: <dir>/config.toml",
		"write   <dir>/models/gemini.toml",
		"the model settings file config.toml names",
		"[backend.gemini] [backend.local] [backend.spare] [model.main]",
		"write   <dir>/models/offline.toml",
		`the set [models.offline], for a runbook's model_set = "offline"`,
		"copy    <dir>/config.toml" + BackupSuffix,
		"rewrite <dir>/config.toml",
		`adds     [model] set = "gemini"`,
		"removes  [backend.gemini] (line 1)",
		"removes  [models.deep.risk] (line 31)",
		"every other line stays as it is",
		"each use resolves to the same backend, model, thinking level and context window",
		"for each set too",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the list lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "is a link") || strings.Contains(got, "Cloud Logging") {
		t.Errorf("the list says more than is so:\n%s", got)
	}
}

// A configuration file with another name (`--config local.toml`) is
// called by that name throughout: the list used to say "the model
// settings file config.toml names" for it (found on the operator's
// second configuration file, at the real-machine check).
func TestTheListNamesTheFileAsItIsNamed(t *testing.T) {
	cleanEnv(t)
	path := filepath.Join(t.TempDir(), "local.toml")
	if err := os.WriteFile(path, []byte(oneBackend), 0o640); err != nil {
		t.Fatal(err)
	}
	p := build(t, path)
	var out bytes.Buffer
	p.Render(&out, func(s string) string { return s })
	got := out.String()
	if !strings.Contains(got, "the model settings file local.toml names") {
		t.Errorf("the list does not name local.toml:\n%s", got)
	}
	if strings.Contains(got, "config.toml") {
		t.Errorf("the list names config.toml for a file called local.toml:\n%s", got)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("the moved local.toml does not load: %v", err)
	}
}

// The splitter reads lines, and can be wrong about them. Its pieces are
// held to the file before anything is built from them: a splitter that
// loses a line that stays — which nothing later would miss, every later
// check starting from what the splitter kept — writes nothing.
func TestAWrongSplitWritesNothing(t *testing.T) {
	prev := splitFile
	t.Cleanup(func() { splitFile = prev })
	splitFile = func(text string) (*Doc, error) {
		doc, err := Split(text)
		if err != nil {
			return nil, err
		}
		for i, s := range doc.Segments {
			if !s.Move && len(s.Lines) > 1 {
				doc.Segments[i].Lines = s.Lines[:len(s.Lines)-1]
				return doc, nil
			}
		}
		t.Fatal("no segment to spoil")
		return nil, nil
	}
	err := refused(t, twoBackends, noEnv)
	if !strings.Contains(err.Error(), "do not add up") || !strings.Contains(err.Error(), "nothing was written") {
		t.Errorf("err = %v", err)
	}
}
