package cmd

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/worker"
)

// `nagent worker runbooks`, `ledger show` and `ledger approve` say which
// models a runbook runs on and where its data goes, as the set on disk
// has it now (design §14.9, D3).
func TestListingsAndTheLedgerShowTheModelSet(t *testing.T) {
	tg, proj := opsTargetWith(t, modelSetsConfig)
	p, err := tg.planSave("label", fixRunbook(proj, "can = [\"read_project\"]\nmodel_set = \"local\""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, "worker", "runbooks")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"\n  models:  model set local\n",
		"\n             main (the work): profile local (openai), model local-model, thinking the model's default — the OpenAI-compatible server http://localhost:1234\n",
		"tool calls are judged by a model on an OpenAI-compatible server",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	st, _, _ := workerLedger()
	e, err := st.Add(ledger.New{Runbook: "label", Key: "k", Title: "t", Body: "b", State: ledger.Review, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	out, err = runCmd(t, "worker", "ledger", "show", e.ID)
	if err != nil || !strings.Contains(out, "models (as the runbook is now): model set local\n") || !strings.Contains(out, "http://localhost:1234") {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = runCmd(t, "worker", "ledger", "approve", e.ID)
	if err != nil || !strings.Contains(out, "models: model set local — the OpenAI-compatible server http://localhost:1234\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, o := range []string{out} {
		if strings.Contains(o, "secret") {
			t.Fatalf("a base URL's userinfo was shown:\n%s", o)
		}
	}
	// A finished entry says nothing of the set as it is now.
	_, _ = st.Cancel(e.ID)
	if out, _ = runCmd(t, "worker", "ledger", "show", e.ID); strings.Contains(out, "models") {
		t.Fatalf("%s", out)
	}
}

// install refuses a runbook set the worker would not load — here a
// runbook naming a model set the configuration lost — before it touches
// launchd (design §14.9; first pre-release pass of addendum B, M1).
func TestInstallRefusesASetTheWorkerWouldNotLoad(t *testing.T) {
	tg, proj := opsTargetWith(t, modelSetsConfig)
	p, err := tg.planSave("label", fixRunbook(proj, "can = [\"read_project\"]\nmodel_set = \"local\""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	path, _ := config.DefaultPath()
	raw, _ := os.ReadFile(path)
	cut := strings.Replace(string(raw), "[models.local.main]\nbackend = \"local\"\nname = \"local-model\"\n", "", 1)
	if cut == string(raw) {
		t.Fatal("the fixture did not change")
	}
	if err := os.WriteFile(path, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, "worker", "install")
	if err == nil || !strings.Contains(err.Error(), "runbook set does not load as the worker will load it") || !strings.Contains(err.Error(), `model_set "local"`) {
		t.Fatalf("%v\n%s", err, out)
	}
	plist, _ := worker.PlistPath()
	if _, err := os.Lstat(plist); err == nil {
		t.Fatal("a plist was written for a set the worker would not load")
	}
}
