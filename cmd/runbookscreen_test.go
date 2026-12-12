package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tui"
	"github.com/nlink-jp/nagent/internal/worker"
)

func screenFor(t *testing.T) (workerScreen, *runbookDesk, string) {
	t.Helper()
	d, _, proj := deskFor(t)
	tg, _ := d.target()
	w := workerScreen{msgs: d.msgs, render: d.render, now: time.Now,
		target:  func() (runbookTarget, string, string, error) { return tg, "", "", nil },
		written: func(p *runbookPlan, set *runbook.Set) []string { return []string{"written " + p.Op} }}
	return w, d, proj
}

func rowsOf(d tui.WorkerData, section string) []tui.WorkerRow {
	var out []tui.WorkerRow
	for _, r := range d.Rows {
		if r.Section == section {
			out = append(out, r)
		}
	}
	return out
}

func actionOf(r tui.WorkerRow, key string) (tui.WorkerAction, bool) {
	for _, a := range r.Actions {
		if a.Key == key {
			return a, true
		}
	}
	return tui.WorkerAction{}, false
}

// The screen lists the runbooks, the ledger and the worker, each row with
// its actions (design §12.9).
func TestWorkerScreenRows(t *testing.T) {
	w, d, proj := screenFor(t)
	m := d.msgs
	if got := w.load(); !strings.Contains(got.Note, "No runbook set yet") || len(rowsOf(got, m.WorkerSecWorker)) != 1 {
		t.Fatalf("%+v", got)
	}
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	st, _, _ := workerLedger()
	review, _ := st.Add(ledger.New{Runbook: "label", Key: "k", Title: "a\nmulti-line title", Body: "b", State: ledger.Review, MaxAttempts: 1})
	failed, _ := st.Add(ledger.New{Runbook: "label", Key: "k2", Body: "b", State: ledger.Queued, MaxAttempts: 1})
	_, _ = st.Start(failed.ID, "r1")
	_, _ = st.Finish(failed.ID, false, "no_result")

	got := w.load()
	rbs := rowsOf(got, m.WorkerSecRunbooks)
	if len(rbs) != 1 || !strings.HasPrefix(rbs[0].Text, "label — "+m.WorkerEnabled+" — task — model set default (the model settings file [model] set names) — ") {
		t.Fatalf("%+v", rbs)
	}
	if a, ok := actionOf(rbs[0], "v"); !ok || a.Command != "/runbook show label" {
		t.Fatalf("%+v", rbs[0].Actions)
	}
	if a, ok := actionOf(rbs[0], "d"); !ok || !a.Confirm || a.ID != actDisable {
		t.Fatalf("%+v", rbs[0].Actions)
	}
	led := rowsOf(got, m.WorkerSecLedger)
	if len(led) != 2 || led[0].Key != review.ID || strings.Contains(led[0].Text, "\n") {
		t.Fatalf("%+v", led)
	}
	if a, ok := actionOf(led[0], "a"); !ok || !a.Confirm {
		t.Fatalf("%+v", led[0].Actions)
	}
	if _, ok := actionOf(led[1], "t"); !ok {
		t.Fatalf("a failed entry cannot be retried: %+v", led[1].Actions)
	}
	wr := rowsOf(got, m.WorkerSecWorker)
	if len(wr) != 1 || !strings.Contains(wr[0].Text, m.WorkerSetUnknown) {
		t.Fatalf("%+v", wr)
	}

	// Disabling from the screen writes; enabling is the /runbook path.
	if _, line := w.do(rbs[0], tui.WorkerAction{ID: actDisable}); line != "written disable" {
		t.Fatalf("%q", line)
	}
	got = w.load()
	rbs = rowsOf(got, m.WorkerSecRunbooks)
	if a, ok := actionOf(rbs[0], "e"); !ok || a.Command != "/runbook enable label" || a.Confirm || !strings.Contains(rbs[0].Text, m.WorkerDisabled) {
		t.Fatalf("%+v", rbs[0])
	}
	// Approving an entry of a disabled runbook is refused (G5).
	if _, line := w.do(led[0], tui.WorkerAction{ID: actApprove}); !strings.Contains(line, "disabled") {
		t.Fatalf("%q", line)
	}
	if _, line := w.do(led[0], tui.WorkerAction{ID: actReject}); !strings.Contains(line, "rejected") {
		t.Fatalf("%q", line)
	}
	// It never passed review, so a retry sends it back there (step 2).
	if _, line := w.do(led[1], tui.WorkerAction{ID: actRetry}); !strings.Contains(line, "is review") {
		t.Fatalf("%q", line)
	}
	if e, _ := st.Get(led[1].Key); e.State != ledger.Review {
		t.Fatalf("%+v", e)
	}
	if _, line := w.do(led[1], tui.WorkerAction{ID: actCancel}); !strings.Contains(line, "stopped") {
		t.Fatalf("%q", line)
	}
	dir, _ := workerDir()
	w.do(wr[0], tui.WorkerAction{ID: actPause})
	if worker.ReadDesired(dir).State != worker.Paused {
		t.Fatal("not paused")
	}
	w.do(wr[0], tui.WorkerAction{ID: actResume})
	if worker.ReadDesired(dir).State != worker.Running {
		t.Fatal("not resumed")
	}
}

// The worker row says whether the set it runs is the one on disk (G10).
func TestWorkerScreenSetMatch(t *testing.T) {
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
	if err := worker.WriteHeartbeat(dir, worker.Heartbeat{SetFingerprint: set.Fingerprint, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if r := w.workerRow(set); !strings.Contains(r.Text, m.WorkerSetMatches) {
		t.Fatalf("%q", r.Text)
	}
	if err := worker.WriteHeartbeat(dir, worker.Heartbeat{SetFingerprint: "other", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if r := w.workerRow(set); !strings.Contains(r.Text, m.WorkerSetDiffers) {
		t.Fatalf("%q", r.Text)
	}
}

// The /worker screen shows the calls held, as status does, and only
// what status says of the running worker (design §27.9).
func TestHeldCallsOnTheWorkerScreen(t *testing.T) {
	got := heldCalls([]string{"worker: running (pid 1, 1 start(s))", "held: find (waking, 2 call(s))", "next: find at x", "held: fix (min_interval, 1 call(s))"})
	if strings.Join(got, "; ") != "find (waking, 2 call(s)); fix (min_interval, 1 call(s))" {
		t.Fatalf("%q", got)
	}
	if heldCalls([]string{"worker: not registered"}) != nil {
		t.Fatal("held calls without a running worker")
	}
}
