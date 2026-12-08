package configtest

import (
	"os"
	"path/filepath"
	"testing"
)

// One string becomes config.toml and the model settings files it stands
// for: the profiles and [model.<use>] go to Main, a set's tables to the
// file by its name with every profile beside them, and the rest stays.
func TestSplit(t *testing.T) {
	cfg, models := Split(`[agent]
max_turns = 5

[backend.gemini]
kind = "vertex"
project = "p"

[model.main]
name = "m"

[models.local.main]
backend = "gemini"
name = "other"

[mcp]
enabled = false
`)
	if want := "[agent]\nmax_turns = 5\n\n[mcp]\nenabled = false\n[model]\nset = \"main\"\n"; cfg != want {
		t.Errorf("config.toml =\n%s\nwant\n%s", cfg, want)
	}
	profiles := "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n"
	if want := profiles + "[model.main]\nname = \"m\"\n\n"; models[Main] != want {
		t.Errorf("%s =\n%s\nwant\n%s", Main, models[Main], want)
	}
	if want := profiles + "[model.main]\nbackend = \"gemini\"\nname = \"other\"\n\n"; models["local"] != want {
		t.Errorf("local =\n%s\nwant\n%s", models["local"], want)
	}
	if len(models) != 2 {
		t.Errorf("files: %v", models)
	}
}

// A text with no model table is config.toml's as it is, and names no
// file: a test of a configuration without [model] set writes it so.
func TestSplitLeavesASystemTextAlone(t *testing.T) {
	text := "[agent]\nmax_turns = 5\n"
	cfg, models := Split(text)
	if cfg != text || models != nil {
		t.Errorf("config = %q, models = %v", cfg, models)
	}
}

// Rewrite takes away the model settings files the new text no longer
// stands for, and nothing else beside them.
func TestRewriteDropsTheFilesTheTextNoLongerNames(t *testing.T) {
	dir := t.TempDir()
	path := Write(t, dir, "[backend.b]\nkind = \"vertex\"\n[model.main]\nname = \"m\"\n[models.alt.main]\nname = \"n\"\n")
	keep := filepath.Join(dir, "models", "notes.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	Rewrite(t, path, "[backend.b]\nkind = \"vertex\"\n[model.main]\nname = \"m\"\n")
	if _, err := os.Stat(filepath.Join(dir, "models", "alt.toml")); !os.IsNotExist(err) {
		t.Errorf("alt.toml is still there: %v", err)
	}
	for _, p := range []string{filepath.Join(dir, "models", Main+".toml"), keep} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}
