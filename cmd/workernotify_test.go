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
	if got := n.Text(worker.Notice{Kind: worker.NotifyBreaker, Runbook: "label", Reason: "max_turns"}); !strings.Contains(got.Text, "停止しました") {
		t.Fatalf("%+v", got)
	}
}

// What a worker that started without its configuration asks at a reload
// is whether the machine's configuration loads: not while the model
// settings are still in config.toml (the shape through v0.11), and again
// once they are moved (design §23.10).
func TestWorkerTelemetryConfigFollowsTheFileOnDisk(t *testing.T) {
	home := underHome(t, "home")
	ledgerHomeAt(t, home, "")
	if _, err := workerTelemetryConfig(); err != nil {
		t.Fatal(err)
	}
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	moved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(ledgerConfigText("")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := workerTelemetryConfig(); err == nil || !strings.Contains(err.Error(), "nagent migrate") {
		t.Fatalf("with the model settings in config.toml: %v", err)
	}
	if err := os.WriteFile(path, moved, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := workerTelemetryConfig(); err != nil {
		t.Fatalf("once moved: %v", err)
	}
}

// A worker whose configuration loaded has no notice and is never asked
// whether it loads: a reload must not restart it (every runbook saved
// from a session asks for one). A worker that started without it says
// why, and what it asks follows the file on disk (design §23.10).
func TestConfigFault(t *testing.T) {
	if notice, loads := configFault(nil); notice != "" || loads != nil {
		t.Fatalf("a configuration that loaded: %q, asked %v", notice, loads != nil)
	}
	home := underHome(t, "home")
	ledgerHomeAt(t, home, "")
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	moved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(ledgerConfigText("")), 0o600); err != nil {
		t.Fatal(err)
	}
	_, cfgErr := workerTelemetryConfig()
	notice, loads := configFault(cfgErr)
	if !strings.Contains(notice, "the configuration does not load") || !strings.Contains(notice, "nagent migrate") || loads == nil {
		t.Fatalf("%q, asked %v", notice, loads != nil)
	}
	if loads() {
		t.Error("it loads, with the model settings still in config.toml")
	}
	if err := os.WriteFile(path, moved, 0o600); err != nil {
		t.Fatal(err)
	}
	if !loads() {
		t.Error("it does not load once moved")
	}
}

// What the worker's telemetry says of itself is kept for the heartbeat
// and written to the worker's output: a destination that could not be
// built at the start was off for the worker's whole life without a word.
// The collector is never reached: its headers file is refused first.
func TestWorkerKeepsWhatItsTelemetrySaid(t *testing.T) {
	home := underHome(t, "home")
	headers := filepath.Join(home, "headers.json")
	if err := os.WriteFile(headers, []byte(`{"Authorization":"placeholder"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ledgerHomeAt(t, home, "\n[telemetry.otlp]\nenabled = true\nprotocol = \"http\"\nendpoint = \"127.0.0.1:9\"\nheaders_file = \""+headers+"\"\n")
	var out bytes.Buffer
	said := &workerSaid{out: &out}
	sink, err := workerSink(said.say)
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Shutdown()
	got := said.notices()
	if len(got) != 1 || !strings.Contains(got[0], "the OTLP collector is off until the worker starts again") || strings.Contains(got[0], "for this session") {
		t.Fatalf("notices = %q", got)
	}
	if !strings.Contains(out.String(), got[0]) {
		t.Errorf("not on the worker's output: %q", out.String())
	}
	// A command that only records passes nothing to take it.
	quiet, err := workerSink(nil)
	if err != nil {
		t.Fatal(err)
	}
	quiet.Shutdown()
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
