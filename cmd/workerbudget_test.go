package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/spf13/cobra"
)

func writeWorkerFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// status puts a trip first, the day's three limits on one line, and per
// runbook its largest recent run against its tokens_per_run — from the
// meter's record, or from the transcript of a run before it (design
// §16.6, J22).
func TestStatusSaysTheBudgetAndTheBreaker(t *testing.T) {
	tg, proj := opsTarget(t)
	p, err := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	dir, _ := workerDir()
	today := time.Now().Local().Format("2006-01-02")
	writeWorkerFile(t, dir, "tokens-today.json", `{"day":"`+today+`","tokens":500}`)
	writeWorkerFile(t, dir, "runs-today.json", `{"day":"`+today+`","runs":2}`)
	writeWorkerFile(t, dir, "breaker.json", `{"runbooks":{"label":{"count":3,"strikes":[{"at":"2026-12-02T10:00:00Z","run_id":"20261202T100000Z-00000001","reason":"no_result","denials":1}]}},"tripped_at":"2026-12-02T10:00:00Z","tripped_by":"label"}`)
	runs := worker.RunsDir(dir)
	writeWorkerFile(t, runs, "20261202T100000Z-00000002/usage.json", `{"runbook":"label","kind":"task","tokens":150,"calls":3,"unmetered":2}`)
	// A run from before the meter: its transcript holds its spend.
	sdir, _ := session.DefaultDir()
	lg, err := session.OpenWorker(sdir, proj)
	if err != nil {
		t.Fatal(err)
	}
	_ = lg.Log(session.KindUsage, session.UsageRecord{Source: "main", Prompt: 60, Output: 10, Total: 70})
	_ = lg.Log(session.KindUsage, session.UsageRecord{Source: "risk", Prompt: 20, Output: 5, Total: 25})
	_ = lg.Close()
	writeWorkerFile(t, runs, "20261202T090000Z-00000003/spec.json", `{"run_id":"20261202T090000Z-00000003","runbook":"other","kind":"task","project":"`+proj+`"}`)
	writeWorkerFile(t, runs, "20261202T090000Z-00000003/child.json", `{"pid":1,"session_id":"`+lg.ID()+`"}`)
	// An evaluation's spend is not a runbook's run.
	writeWorkerFile(t, runs, "20261202T110000Z-00000004/usage.json", `{"runbook":"label","kind":"intake","tokens":99999}`)
	p2, err := tg.planSave("other", opsRunbook(proj, ""), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p2, time.Now()); err != nil {
		t.Fatal(err)
	}
	// A child running now, 40 tokens in.
	writeWorkerFile(t, dir, "children", `[{"run_id":"20261202T120000Z-00000005","runbook":"label","kind":"task","pid":1}]`)
	writeWorkerFile(t, runs, "20261202T120000Z-00000005/usage.json", `{"runbook":"label","kind":"task","tokens":40,"calls":1}`)
	var out bytes.Buffer
	if err := workerStatus(&out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "BREAKER: tripped on label") || !strings.Contains(got, "no_result  run 20261202T100000Z-00000001 (1 denied)") {
		t.Fatalf("the trip is not first:\n%s", got)
	}
	for _, want := range []string{
		"today: tokens 500/1000 (+40 running), runs 2/5, evaluations 0/100",
		"label: largest recent run 150 tokens of 100 (tokens_per_run) — over: it would stop at token_cap; 2 call(s) returned no usage",
		"other: largest recent run 95 tokens of 100 (tokens_per_run)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "99999") {
		t.Errorf("an evaluation counted as a run:\n%s", got)
	}
	// A count that cannot be read is said so.
	writeWorkerFile(t, dir, "runs-today.json", "{")
	out.Reset()
	_ = workerStatus(&out)
	if !strings.Contains(out.String(), "runs unreadable (taken as used up)") {
		t.Fatal(out.String())
	}
}

// ledger show gives each run's spend (design §16.6).
func TestLedgerShowsEachRunsTokens(t *testing.T) {
	st := ledgerHomeOutsideTemp(t, "")
	e, err := st.Add(ledger.New{Runbook: "label", Key: "k", Body: "b", State: ledger.Review, MaxAttempts: 2, RunbookHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if e, err = st.Decide(e.ID, ledger.Decision{Name: "operator", Approved: true}, "h"); err != nil {
		t.Fatal(err)
	}
	run := "20261202T100000Z-00000009"
	if _, err := st.Start(e.ID, run); err != nil {
		t.Fatal(err)
	}
	dir, _ := workerDir()
	writeWorkerFile(t, worker.RunsDir(dir), run+"/usage.json", `{"runbook":"label","kind":"task","tokens":321,"calls":4}`)
	var out bytes.Buffer
	if err := ledgerShow(&out, e.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "run "+run+": 321 tokens in 4 calls") {
		t.Fatal(out.String())
	}
}

// The /worker screen's worker row says a trip first and the day's
// tokens (design §16.6).
func TestWorkerScreenSaysTheBudgetAndTheBreaker(t *testing.T) {
	w, d, proj := screenFor(t)
	m := d.msgs
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	d.save(context.Background(), 1, false)
	tg, _, _, _ := w.target()
	set, err := runbook.Load(tg.Dir, tg.Env)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := workerDir()
	writeWorkerFile(t, dir, "tokens-today.json", `{"day":"`+time.Now().Local().Format("2006-01-02")+`","tokens":250}`)
	r := w.workerRow(set)
	if !strings.Contains(r.Text, "250/1000") || strings.Contains(r.Text, "BREAKER") {
		t.Fatalf("%q", r.Text)
	}
	writeWorkerFile(t, dir, "breaker.json", `{"runbooks":{"label":{"count":3}},"tripped_at":"2026-12-02T10:00:00Z","tripped_by":"label"}`)
	if r := w.workerRow(set); !strings.HasPrefix(r.Text, strings.Split(m.WorkerBreakerFmt, "%s")[0]+"label") {
		t.Fatalf("%q", r.Text)
	}
	// A count that cannot be read shows as used up, as the worker reads
	// it (K9).
	writeWorkerFile(t, dir, "tokens-today.json", "{")
	if r := w.workerRow(set); !strings.Contains(r.Text, "1000/1000") {
		t.Fatalf("%q", r.Text)
	}
}

// A task runbook's rendering says it waits for the next day while less
// than its run is left; a discovery's does not (design §16.6).
func TestRenderSaysATaskWaitsForItsTokens(t *testing.T) {
	tg, proj := opsTarget(t)
	p, err := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
		m := uitext.For(lang)
		out := renderer(lang, fakeMCPView{}).render(p)
		if !strings.Contains(out, m.RbTaskWaitsForTokens) || !strings.Contains(out, fmt.Sprintf(m.RbDailyFmt, 1000, 5)) {
			t.Fatalf("%s:\n%s", lang, out)
		}
	}
	disc, _ := plannedSet(t, `tools = ["read_file"]`)
	if out := renderer(uitext.EN, fakeMCPView{}).render(disc); strings.Contains(out, uitext.For(uitext.EN).RbTaskWaitsForTokens) {
		t.Fatalf("a discovery said it waits:\n%s", out)
	}
}

// nagent worker runbooks puts each runbook's recent spend beside its
// limit too (design §16.2, J22; pre-release pass 1, K9).
func TestRunbooksSaysTheSpend(t *testing.T) {
	tg, proj := opsTarget(t)
	p, err := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	dir, _ := workerDir()
	writeWorkerFile(t, worker.RunsDir(dir), "20261202T100000Z-00000002/usage.json", `{"runbook":"label","kind":"task","tokens":150,"calls":3}`)
	var out bytes.Buffer
	c := &cobra.Command{}
	c.SetOut(&out)
	if err := runWorkerRunbooks(c, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "label: largest recent run 150 tokens of 100 (tokens_per_run) — over") {
		t.Fatal(out.String())
	}
}
