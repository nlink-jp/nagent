package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
)

// The worker's notifier reads [worker.notify] and the language from the
// machine's configuration, and its command starts in that
// configuration's directory (design §16.4, §17.2).
func TestWorkerNotifierReadsTheMachinesConfig(t *testing.T) {
	home := underHome(t, "home")
	confDir := filepath.Join(home, ".config", "nagent")
	tell := filepath.Join(confDir, "tell.sh")
	ledgerHomeAt(t, home, "\n[worker.notify]\ndesktop = false\ncommand = [\""+tell+"\", \"--to\", \"ops\"]\n\n[tui]\nlanguage = \"ja\"\n")
	if err := os.WriteFile(tell, []byte("#!/bin/sh\ncat >/dev/null\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	n := workerNotifier(t.TempDir(), nil)
	if n.Desktop || strings.Join(n.Command, " ") != tell+" --to ops" || n.Lang != "ja" {
		t.Fatalf("%+v", n)
	}
	path, _ := config.DefaultPath()
	if n.Guarded != filepath.Dir(path) {
		t.Fatalf("guarded %q", n.Guarded)
	}
	if got := n.Text(worker.Notice{Kind: worker.NotifyBreaker, Runbook: "label", Reason: "max_turns"}); !strings.Contains(got.Text, "止めました") {
		t.Fatalf("%+v", got)
	}
}

// Every kind has its words and the command to type next, never the one
// that overturns (J11); a gathered notice says how many more.
func TestNoticeText(t *testing.T) {
	for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
		m := uitext.For(lang)
		for _, x := range []worker.Notice{
			{Kind: worker.NotifyBreaker, Runbook: "label", Reason: "max_turns", Count: 1},
			{Kind: worker.NotifyBudget, Budget: "tokens", Count: 1},
			{Kind: worker.NotifyBudget, Budget: "runs", Count: 1},
			{Kind: worker.NotifyBudget, Budget: "intake", Count: 1},
			{Kind: worker.NotifyIntakeRejected, ID: "20261202T100000Z-00000001", Runbook: "label", Count: 1},
			{Kind: worker.NotifyEvaluatorUnavailable, ID: "20261202T100000Z-00000002", Runbook: "label", Count: 1},
			{Kind: worker.NotifyFailed, ID: "20261202T100000Z-00000003", Runbook: "label", Reason: "no_result", Count: 8},
		} {
			got := noticeText(m, x)
			if got.Title == "" || got.Text == "" || got.Next == "" {
				t.Errorf("%s %+v: %+v", lang, x, got)
			}
			if strings.Contains(got.Next, "overrule") || strings.Contains(got.Next, "retry") || strings.Contains(got.Next, "approve") {
				t.Errorf("%s %s offers to act: %q", lang, x.Kind, got.Next)
			}
			if x.ID != "" && !strings.Contains(got.Text, x.ID) || x.ID != "" && !strings.Contains(got.Next, "ledger show "+x.ID) {
				t.Errorf("%s %+v: %+v", lang, x, got)
			}
			if x.Count > 1 && !strings.Contains(got.Text, " 7 ") {
				t.Errorf("%s: the gathered count is not said: %q", lang, got.Text)
			}
		}
		budgets := map[string]bool{}
		for _, b := range []string{"tokens", "runs", "intake"} {
			budgets[noticeText(m, worker.Notice{Kind: worker.NotifyBudget, Budget: b}).Text] = true
		}
		if len(budgets) != 3 {
			t.Errorf("%s: the three limits share words", lang)
		}
		// /runbook budget does not change daily_intake: its notice says
		// where it is changed instead.
		in := noticeText(m, worker.Notice{Kind: worker.NotifyBudget, Budget: "intake"}).Next
		if strings.Contains(in, "/runbook budget") {
			t.Errorf("%s: the evaluations' notice says %q", lang, in)
		}
		for _, w := range []string{"[budget].daily_intake", "set.toml", "nagent worker runbooks", "nagent worker reload"} {
			if !strings.Contains(in, w) {
				t.Errorf("%s: the evaluations' notice lacks %q: %q", lang, w, in)
			}
		}
		// /runbook budget changes daily_tokens and daily_runs.
		for _, b := range []string{"tokens", "runs"} {
			if next := noticeText(m, worker.Notice{Kind: worker.NotifyBudget, Budget: b}).Next; !strings.Contains(next, "/runbook budget") {
				t.Errorf("%s: the %s notice says %q", lang, b, next)
			}
		}
	}
}

// preflight shows a test notification and names the command it uses,
// with where to keep it (J21, design §17.2).
func TestPreflightNotify(t *testing.T) {
	var shown [][]string
	g := t.TempDir()
	tell := filepath.Join(g, "tell.sh")
	if err := os.WriteFile(tell, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	n := &worker.Notifier{Desktop: true, Lang: "en", Command: []string{tell}, Guarded: g,
		Run: func(_ context.Context, argv []string, _ []byte) error { shown = append(shown, argv); return nil }}
	var out bytes.Buffer
	preflightNotify(context.Background(), &out, n)
	if len(shown) != 1 || !strings.Contains(strings.Join(shown[0], " "), uitext.For(uitext.EN).NotifyTest) {
		t.Fatalf("%v", shown)
	}
	if !strings.Contains(out.String(), "Script Editor") || !strings.Contains(out.String(), "the command "+tell+" is used; keep it in nagent's configuration directory") {
		t.Fatal(out.String())
	}
	n.Desktop, n.Command, shown = false, nil, nil
	out.Reset()
	preflightNotify(context.Background(), &out, n)
	if len(shown) != 0 || !strings.Contains(out.String(), "desktop = false") || strings.Contains(out.String(), "the command") {
		t.Fatal(out.String())
	}
}
