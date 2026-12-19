package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// /model reads the file fresh, so an edit since the start counts, and
// putting it in use makes it what the name reads as and says /model chose
// it (design §30.5, §30.6). Back on the file config.toml names, the
// source is the loaded one again.
func TestReadModelChoiceReadsFreshAndUseIsRecorded(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, setBase+`
[models.local.main]
backend = "local"
name = "local-model"
thinking = "high"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded := cfg.Source("model.set")
	if _, err := cfg.ModelSet("local"); err != nil { // read once, remembered
		t.Fatal(err)
	}
	file := ModelSetPath(path, "local")
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(text), `"local-model"`, `"edited-model"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	before := cfg.Uses
	ch, err := cfg.ReadModelChoice("local")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Uses().Main.Model != "edited-model" || ch.Name() != "local" || ch.Path() != file {
		t.Fatalf("choice = %+v from %s", ch.Uses().Main, ch.Path())
	}
	if cfg.Uses != before {
		t.Fatal("reading changed the assignment in use")
	}
	cfg.UseModelChoice(ch)
	if cfg.SetName != "local" || cfg.Uses.Main.Model != "edited-model" || cfg.Uses.Main.Thinking != "high" {
		t.Fatalf("in use: %s %+v", cfg.SetName, cfg.Uses.Main)
	}
	if got := cfg.Source("model.set"); got != FromModelCommand {
		t.Errorf("model.set source = %q", got)
	}
	if a, _ := cfg.ModelSet("local"); a.Main.Model != "edited-model" {
		t.Errorf("the name still reads as the old file: %s", a.Main.Model)
	}
	back, err := cfg.ReadModelChoice(DefaultModelSet)
	if err != nil {
		t.Fatal(err)
	}
	cfg.UseModelChoice(back)
	if cfg.SetName != cfg.Model.Set || cfg.Source("model.set") != loaded {
		t.Errorf("back on default: %s, source %q (loaded %q)", cfg.SetName, cfg.Source("model.set"), loaded)
	}
}

func TestReadModelChoiceRefusals(t *testing.T) {
	clearEnv(t)
	cfg, err := Load(writeConfig(t, setBase))
	if err != nil {
		t.Fatal(err)
	}
	var none *NoModelSetError
	if _, err := cfg.ReadModelChoice("other"); !errors.As(err, &none) {
		t.Errorf("a name with no file: %v", err)
	}
	for _, bad := range []string{"Local", "../main", ""} {
		if _, err := cfg.ReadModelChoice(bad); err == nil || !strings.Contains(err.Error(), "cannot name a model settings file") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
