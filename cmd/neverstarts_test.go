package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
)

func neverStartsTask(proj string, perRun int) string {
	return fmt.Sprintf("+++\nkind = \"task\"\ndescription = \"label\"\nproject = %q\ncan = [\"read_project\"]\n[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = %d\n[done]\ncriteria = \"done\"\n+++\nLabel it.\n", proj, perRun)
}

// A task runbook whose tokens_per_run is more than the set's daily_tokens
// is warned of wherever the set is shown: runbooks, reload, install and
// the plans; the set stays valid (design §17.9). Equal is fine.
func TestNeverStartingRunbooksAreWarned(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	proj := filepath.Join(os.Getenv("HOME"), "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDefaultSet(t, map[string]string{"big.md": neverStartsTask(proj, 2000), "equal.md": neverStartsTask(proj, 1000)})

	out, err := runCmd(t, "worker", "runbooks")
	if err != nil || strings.Count(out, "warning:") != 1 ||
		!strings.Contains(out, "warning: its tasks never start: tokens_per_run (2000) is more than the set's daily_tokens (1000) — lower its tokens_per_run, or raise daily_tokens") {
		t.Fatalf("%v\n%s", err, out)
	}
	const named = "warning: the tasks of big never start: its tokens_per_run (2000) is more than the set's daily_tokens (1000)"
	if out, _ := runCmd(t, "worker", "reload"); strings.Count(out, "warning:") != 1 || !strings.Contains(out, named) {
		t.Fatalf("reload: %s", out)
	}
	if out, _ := runCmd(t, "worker", "install"); strings.Count(out, "warning:") != 1 || !strings.Contains(out, named) {
		t.Fatalf("install: %s", out)
	}

	tg, _, _, err := defaultRunbookTarget("")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
		m := uitext.For(lang)
		r := runbookRenderer{msgs: m}
		p, err := tg.planConfirm("big")
		if err != nil {
			t.Fatal(err)
		}
		if got := r.renderLines(p); !strings.Contains(got, fmt.Sprintf(m.RbNeverStartsFmt, 2000, 1000)) {
			t.Fatalf("%s confirm big:\n%s", lang, got)
		}
		p, err = tg.planConfirm("equal")
		if err != nil {
			t.Fatal(err)
		}
		if got := r.renderLines(p); strings.Contains(got, fmt.Sprintf(m.RbNeverStartsFmt, 1000, 1000)) {
			t.Fatalf("%s confirm equal:\n%s", lang, got)
		}
		// Lowering the day's tokens below a runbook's run is warned of
		// before it is saved; raising it enough is not.
		p, err = tg.planBudget(1500, 5)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.renderLines(p); !strings.Contains(got, fmt.Sprintf(m.RbNeverStartsNameFmt, "big", 2000, 1500)) || strings.Contains(got, "equal") {
			t.Fatalf("%s budget:\n%s", lang, got)
		}
		p, err = tg.planBudget(2000, 5)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.renderLines(p); strings.Contains(got, fmt.Sprintf(m.RbNeverStartsNameFmt, "big", 2000, 2000)) {
			t.Fatalf("%s budget raised:\n%s", lang, got)
		}
	}
}

// The notice says which task, and how to put it right; it offers nothing
// to overturn (design §17.9).
func TestNeverStartsNoticeText(t *testing.T) {
	for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
		x := worker.Notice{Kind: worker.NotifyNeverStarts, ID: "20261203T100000Z-00000001", Runbook: "big", Count: 1}
		got := noticeText(uitext.For(lang), x)
		if !strings.Contains(got.Text, x.ID) || !strings.Contains(got.Text, "big") || !strings.Contains(got.Text, "tokens_per_run") ||
			!strings.Contains(got.Next, "tokens_per_run") || !strings.Contains(got.Next, "/runbook budget") || !strings.Contains(got.Next, "ledger show "+x.ID) {
			t.Fatalf("%s: %+v", lang, got)
		}
	}
}
