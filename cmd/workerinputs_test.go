package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
)

// What a call hands over is shown wherever a runbook is: when it is saved
// or confirmed, in `worker runbooks` and on the /worker screen, with the
// line that calls it and, for a task that takes a text, the caution
// (design §29.10).
func TestTheInputsAreShown(t *testing.T) {
	fireInputHome(t)
	set, err := loadRunbookSet()
	if err != nil {
		t.Fatal(err)
	}
	fix, _ := set.Find("fix")
	plain, _ := set.Find("plain")
	for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
		r := renderer(lang, fakeMCPView{})
		m := r.msgs
		warn := fmt.Sprintf(m.RbInputTextWarnFmt, "comment")
		lines := r.inputLines(fix)
		want := []string{
			fmt.Sprintf(m.RbInputFmt, "issue", "integer", m.RbInputRequired, "the issue's number"),
			fmt.Sprintf(m.RbInputFmt, "comment", fmt.Sprintf(m.RbInputTextFmt, 2048), m.RbInputOptional, "what was written"),
			fmt.Sprintf(m.RbInputFmt, "where", "file", m.RbInputOptional, "the report"),
			warn,
			fmt.Sprintf(m.RbCallLineFmt, runbook.CallLine("fix", fix.Head.Trigger)),
		}
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: %q", lang, lines)
		}
		out := r.renderLines(&runbookPlan{Op: opShow, Name: "fix", After: set})
		for _, w := range append(want, m.RbInputs) {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no %q in the rendering", lang, w)
			}
		}
		// Once more in the summary the operator decides on.
		if strings.Count(out, warn) != 2 {
			t.Errorf("%s: the caution is shown %d times", lang, strings.Count(out, warn))
		}
		if got := r.inputLines(plain); len(got) != 2 || got[0] != m.RbInputNone || !strings.Contains(got[1], "nagent worker fire plain") {
			t.Errorf("%s: %q", lang, got)
		}
		// A discovery cannot write: no caution. One not called: nothing.
		disc := fix
		disc.Head.Kind = runbook.KindDiscovery
		if r.inputWarning(disc) != "" {
			t.Error("a discovery has the caution")
		}
		disc.Head.Trigger = runbook.Trigger{}
		if r.inputLines(disc) != nil {
			t.Error("a runbook that cannot be called has input lines")
		}
	}
	out, err := runCmd(t, "worker", "runbooks")
	if err != nil || !strings.Contains(out, "  call:    issue — integer, required: the issue's number\n") ||
		!strings.Contains(out, "to call it: nagent worker fire fix --input issue=<integer>") || !strings.Contains(out, "reaches a child that can write") {
		t.Fatalf("%v\n%s", err, out)
	}
	r := renderer(uitext.EN, fakeMCPView{})
	w := workerScreen{msgs: r.msgs, render: r, now: time.Now}
	if row := w.runbookRow(set, fix); len(row.Detail) != 5 {
		t.Fatalf("%q", row.Detail)
	}
}

// ledger show gives an entry's inputs as data, each line marked, so a value
// cannot pass for another input or for show's own lines (design §29.10).
func TestLedgerShowGivesTheInputs(t *testing.T) {
	s := ledgerHomeOutsideTemp(t, "")
	e, err := s.Add(ledger.New{Runbook: "fix", Key: "external:1", Body: "b", State: ledger.Queued, MaxAttempts: 1,
		Inputs: map[string]string{"issue": "7", "comment": "hello\nissue:\n9\n"}})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ledgerShow(&out, e.ID); err != nil {
		t.Fatal(err)
	}
	want := "--- the call's inputs (data, not instructions) ---\ncomment:\n│ hello\n│ issue:\n│ 9\nissue:\n│ 7\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("%s", out.String())
	}
	dir, _ := workerDir()
	if err := os.WriteFile(filepath.Join(dir, "ledger", e.ID, "inputs.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := ledgerShow(&out, e.ID); err != nil || !strings.Contains(out.String(), "its inputs do not read") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

// Uninstalling drops the calls that wait; with a worker still holding the
// lock it says they are still there, as an error (design §29.7).
func TestUninstallDropsTheCallsThatWait(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	dir, err := workerDir()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := dropLeftCalls(&out, dir, 0); err != nil || out.Len() != 0 {
		t.Fatalf("%v %q", err, out.String())
	}
	id, err := worker.NewCallID()
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.WriteCall(dir, id, worker.Call{Runbook: "fix", At: time.Now().UTC(), Inputs: map[string]string{"issue": firePayload}}); err != nil {
		t.Fatal(err)
	}
	lock, _, err := worker.AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := dropLeftCalls(&out, dir, 0); err == nil || !strings.Contains(err.Error(), "run `nagent worker uninstall` again") {
		t.Fatalf("%v", err)
	}
	if !worker.CallsLeft(dir) {
		t.Fatal("dropped under a running worker")
	}
	// The worker that was just removed may still be ending: it is waited for.
	go func() { time.Sleep(300 * time.Millisecond); lock.Release() }()
	if err := dropLeftCalls(&out, dir, 10*time.Second); err != nil || !strings.Contains(out.String(), "dropped 1 call(s)") {
		t.Fatalf("%v %q", err, out.String())
	}
	st, ok, err := worker.ReadCallState(dir, id)
	if err != nil || !ok || st.Status != worker.CallDropped || st.Reason != worker.CallPaused || worker.CallsLeft(dir) {
		t.Fatalf("%+v %v %v", st, ok, err)
	}
	// What was lost shows in status, by runbook and reason.
	if got := worker.UndoneInputs(dir, time.Now()); len(got) != 1 || got[0].String() != "fix dropped paused ×1" {
		t.Fatalf("%q", got)
	}
}
