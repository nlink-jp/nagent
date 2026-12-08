// Package configtest writes configurations for tests.
//
// A test reads best with its whole configuration in one string. nagent's
// configuration is two files — config.toml, and the model settings file
// it names (design §23.2) — so Write takes the one string and writes the
// files it stands for.
package configtest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/bounded"
)

// Main is the name of the model settings file Write makes config.toml
// name.
const Main = "main"

var (
	backendHeader = regexp.MustCompile(`^\[backend\.[^\]]+\]`)
	modelHeader   = regexp.MustCompile(`^\[model\.(main|risk|summary|librarian)\]`)
	setHeader     = regexp.MustCompile(`^\[models\.([^.\]]+)\.(main|risk|summary|librarian)\]`)
	anyHeader     = regexp.MustCompile(`^\[`)
)

// Split divides text, a configuration written as one string, into the
// files it stands for: config.toml's text, and each model settings
// file's by name.
//
// The [backend.<name>] and [model.<use>] tables go to the file named
// Main, and config.toml gets a [model] table naming it. The tables of a
// set, [models.<set>.<use>], go to the file <set> as its [model.<use>]
// tables, with every [backend.<name>] table of the text beside them: a
// model settings file is complete in itself. Everything else is
// config.toml's. A text with none of those tables is config.toml's as it
// is, and names no file.
//
// It reads lines, not TOML: a table is its header line and what follows
// up to the next header. That is enough for a test's text; nagent
// migrate has the careful reader.
func Split(text string) (config string, models map[string]string) {
	var cfg, backends, main strings.Builder
	sets := map[string]*strings.Builder{}
	dst := &cfg
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case backendHeader.MatchString(trimmed):
			dst = &backends
		case modelHeader.MatchString(trimmed):
			dst = &main
		case setHeader.MatchString(trimmed):
			m := setHeader.FindStringSubmatch(trimmed)
			if sets[m[1]] == nil {
				sets[m[1]] = &strings.Builder{}
			}
			dst = sets[m[1]]
			line = strings.Replace(line, "[models."+m[1]+".", "[model.", 1)
		case anyHeader.MatchString(trimmed):
			dst = &cfg
		}
		dst.WriteString(line)
	}
	if backends.Len() == 0 && main.Len() == 0 && len(sets) == 0 {
		return text, nil
	}
	models = map[string]string{Main: join(backends.String(), main.String())}
	for name, b := range sets {
		models[name] = join(backends.String(), b.String())
	}
	return join(cfg.String(), "[model]\nset = \""+Main+"\"\n"), models
}

func join(a, b string) string {
	if a != "" && !strings.HasSuffix(a, "\n") {
		a += "\n"
	}
	return a + b
}

// WriteAt writes text as the configuration whose config.toml is path, and
// the model settings files in models/ beside it (see Split).
func WriteAt(t testing.TB, path, text string) {
	t.Helper()
	config, models := Split(text)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		WriteModels(t, path, name, models[name])
	}
}

// Rewrite is WriteAt after taking away the model settings files that are
// beside path now: the configuration is text and nothing else, so a
// model settings file the text no longer stands for is gone. A test that
// edits its configuration's text — drops a set, moves a destination —
// writes the result with it.
func Rewrite(t testing.TB, path, text string) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(path), "models")
	var entries []os.DirEntry
	if d, err := os.Open(dir); err == nil {
		entries, _, err = bounded.ReadDir(d, 4096)
		_ = d.Close()
		if err != nil {
			t.Fatal(err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".toml") {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	WriteAt(t, path, text)
}

// Write is WriteAt for config.toml in dir, and returns its path.
func Write(t testing.TB, dir, text string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	WriteAt(t, path, text)
	return path
}

// WriteModels writes text as the model settings file name names for the
// configuration file at configPath, and returns its path.
func WriteModels(t testing.TB, configPath, name, text string) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(configPath), "models", name+".toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
