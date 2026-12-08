package cmd

import (
	"context"
	"github.com/nlink-jp/nagent/internal/configtest"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tools"
)

// runbook_options lists the model sets, each use with its destination
// and the notices that apply (design §14.8).
func TestRunbookOptionsListsModelSets(t *testing.T) {
	d, _, _ := deskForWith(t, modelSetsConfig)
	out, err := d.options()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"model_set (required)",
		"- model set default (the model settings file [model] set names)\n  - main (the work): profile gemini (vertex), model m",
		"- model set local\n  - main (the work): profile local (openai), model local-model, thinking the model's default — the OpenAI-compatible server http://localhost:1234",
		"  - web_search is not available on this set: it needs main on Vertex AI",
		"- model set mixed\n",
		"tool calls are judged by a model on an OpenAI-compatible server",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret") {
		t.Fatalf("a base URL's userinfo was listed:\n%s", out)
	}
}

// A model settings file that does not load is listed in one line with
// why, and the others are still offered: one broken file does not take
// the drafting tool away (design §23.4).
func TestRunbookOptionsListsAFileThatDoesNotLoad(t *testing.T) {
	d, _, _ := deskForWith(t, modelSetsConfig)
	path, _ := config.DefaultPath()
	broken := config.ModelSetPath(path, "mixed")
	garble(t, broken)
	d.target = func() (runbookTarget, error) {
		cfg, err := config.Load(path)
		if err != nil {
			return runbookTarget{}, err
		}
		return targetFor(config.DefaultRunbooks(), cfg, path), nil
	}
	out, err := d.options()
	if err != nil {
		t.Fatalf("one broken file took the options away: %v", err)
	}
	for _, want := range []string{
		"- mixed: cannot be used now: parse " + broken,
		"- model set default (the model settings file [model] set names)\n",
		"- model set local\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "- model set mixed") {
		t.Errorf("the broken file was offered as usable:\n%s", out)
	}
}

// A draft names its set: none is refused with the names it can take, a
// name not in the configuration is refused when the tool is called
// though the schema listed it, and the name survives the round trip
// (design §14.8, D14).
func TestProposeNamesAModelSet(t *testing.T) {
	d, _, proj := deskForWith(t, modelSetsConfig)
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerRunbookTools(reg, d); err != nil {
		t.Fatal(err)
	}
	propose, _ := reg.Get(ProposeRunbookName)
	props := propose.Parameters["properties"].(map[string]any)
	// default, then every model settings file by name — the one [model]
	// set names among them (design §23.4).
	if enum, _ := props["model_set"].(map[string]any)["enum"].([]string); strings.Join(enum, ",") != "default,local,main,mixed" {
		t.Fatalf("enum %v", props["model_set"])
	}
	if req := propose.Parameters["required"].([]string); !strings.Contains(strings.Join(req, ","), "model_set") {
		t.Fatalf("required %v", req)
	}

	none := taskDraft(proj, "Label it.")
	none.ModelSet = ""
	if _, err := d.propose(none, 1000, 5); err == nil || !strings.Contains(err.Error(), "model_set is required: name one of default, local, main, mixed") {
		t.Fatalf("%v", err)
	}
	// The configuration loses a set after the tool was registered.
	path, _ := config.DefaultPath()
	raw := ledgerConfigText(modelSetsConfig)
	cut := strings.Replace(raw, "[models.mixed.main]\nbackend = \"store\"\nname = \"cloud-model\"\nthinking = \"high\"\n[models.mixed.risk]\nbackend = \"local\"\nname = \"judge\"\n", "", 1)
	if cut == raw {
		t.Fatal("the fixture did not change")
	}
	configtest.Rewrite(t, path, cut)
	d.target = func() (runbookTarget, error) {
		cfg, err := config.Load(path)
		if err != nil {
			return runbookTarget{}, err
		}
		return targetFor(config.DefaultRunbooks(), cfg, path), nil
	}
	mixed := taskDraft(proj, "Label it.")
	mixed.ModelSet = "mixed"
	if _, err := d.propose(mixed, 1000, 5); err == nil || !strings.Contains(err.Error(), `model_set "mixed" is not a model settings file of the worker's configuration: name one of default, local, main `) {
		t.Fatalf("%v", err)
	}
	local := taskDraft(proj, "Label it.")
	local.ModelSet = "local"
	if _, err := d.propose(local, 1000, 5); err != nil {
		t.Fatal(err)
	}
	dr, _ := d.draft(1)
	if !strings.Contains(string(dr.Raw), "project = \""+proj+"\"\nmodel_set = \"local\"\n") {
		t.Fatalf("%s", dr.Raw)
	}
	// The default is written too.
	if _, err := d.propose(taskDraft(proj, "Label it again."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if dr, _ := d.draft(2); !strings.Contains(string(dr.Raw), "model_set = \"default\"\n") {
		t.Fatalf("%s", dr.Raw)
	}
}

// CheckDraft holds model_set to the draft.
func TestDraftModelSetRoundTrip(t *testing.T) {
	dr := runbook.Draft{ModelSet: "local"}
	if err := runbook.CheckDraft(dr, runbook.Runbook{Head: runbook.Head{ModelSet: "other"}}); err == nil || !strings.Contains(err.Error(), "model_set") {
		t.Fatalf("%v", err)
	}
	args := map[string]any{"name": "x", "model_set": "local"}
	if d, _, _, err := draftFromArgs(args); err != nil || d.ModelSet != "local" {
		t.Fatalf("%v %+v", err, d)
	}
	if _, _, _, err := draftFromArgs(map[string]any{"model_set": 1.0}); err == nil {
		t.Fatal("a number was taken as a set's name")
	}
}

// A configuration changed between the rendering and the answer refuses
// the save: the fingerprint shown is compared under the lock (design
// §12.6, §14.11).
func TestSaveRefusesAChangedDestination(t *testing.T) {
	d, rec, proj := deskForWith(t, modelSetsConfig)
	path, _ := config.DefaultPath()
	d.target = func() (runbookTarget, error) {
		cfg, err := config.Load(path)
		if err != nil {
			return runbookTarget{}, err
		}
		return targetFor(config.DefaultRunbooks(), cfg, path), nil
	}
	local := taskDraft(proj, "Label it.")
	local.ModelSet = "local"
	if _, err := d.propose(local, 1000, 5); err != nil {
		t.Fatal(err)
	}
	asked := d.ask
	d.ask = func(ctx context.Context, q string, options []string) (int, error) {
		raw := ledgerConfigText(modelSetsConfig)
		moved := strings.Replace(raw, "LocalHost:1234", "LocalHost:4321", 1)
		if moved == raw {
			t.Fatal("the fixture did not change")
		}
		configtest.Rewrite(t, path, moved)
		return asked(ctx, q, options)
	}
	if got := d.save(context.Background(), 1, false); strings.HasPrefix(got, "saved") {
		t.Fatalf("saved over a changed destination: %q\n%v", got, rec.emitted)
	}
	if !strings.Contains(strings.Join(rec.emitted, "\n"), "Nothing was written") {
		t.Fatalf("%v", rec.emitted)
	}
}

// runbook_options does not call a ModelSets it was not given.
func TestRunbookOptionsWithoutModelSets(t *testing.T) {
	d, _, _ := deskFor(t)
	tg, _ := d.target()
	tg.Env.ModelSets = nil
	d.target = func() (runbookTarget, error) { return tg, nil }
	out, err := d.options()
	if err != nil || !strings.Contains(out, "- none: the worker's configuration does not load now") {
		t.Fatalf("%v\n%s", err, out)
	}
}
