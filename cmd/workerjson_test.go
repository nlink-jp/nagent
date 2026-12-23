package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/tui"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/nlink-jp/nagent/internal/workerview"
)

func answer[T any](t *testing.T, args ...string) T {
	t.Helper()
	out, err := runCmd(t, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return v
}

// status --json reads neither the runbook set, nor the ledger's entries,
// nor the audit log while the worker answers (design §31.5): each is made
// unreadable, and the answer does not change.
func TestStatusJSONReadsOnlyTheWorkersOwn(t *testing.T) {
	_, _, _, _ = savedAndEdited(t)
	st, dir, err := workerLedger()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Add(ledger.New{Runbook: "tidy", Body: "b", State: ledger.Review, MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	s := answer[workerview.Status](t, "worker", "status", "--json")
	if s.Schema != 1 || s.Worker.Process != "not_registered" || s.Conditions.Known || s.Ledger == nil || s.Ledger.Counts["review"] != 1 || s.Ledger.WaitingFor != nil || *s.Ledger.Changed != *s.Ledger.Counted {
		t.Fatalf("%+v %+v", s, s.Ledger)
	}
	mark, _ := st.Mark()
	n := 2
	lock, _, err := worker.AcquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := worker.WriteHeartbeat(dir, worker.Heartbeat{PID: os.Getpid(), Start: worker.ProcStart(os.Getpid()), At: time.Now(), Version: "v0.20.0", Desired: "running", Runbooks: &n,
		Conditions: []worker.Condition{}, Ledger: &worker.LedgerCounts{Counts: worker.CountStates(nil), Counted: mark}}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(dir)
	shut := []string{config.DefaultRunbooks(), telemetryDir(root)}
	ents, _ := os.ReadDir(filepath.Join(dir, "ledger"))
	for _, e := range ents {
		if e.IsDir() {
			shut = append(shut, filepath.Join(dir, "ledger", e.Name()))
		}
	}
	for _, p := range shut {
		_ = os.MkdirAll(p, 0o700)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o700) })
	}
	s = answer[workerview.Status](t, "worker", "status", "--json")
	if s.Worker.Process != "by_hand" || !s.Worker.Responding || !s.Conditions.Known || len(s.Conditions.Items) != 0 || s.Ledger == nil || s.Ledger.Counts["review"] != 0 || *s.Ledger.Counted != mark {
		t.Fatalf("%+v %+v", s, s.Ledger)
	}
}

func TestLedgerJSON(t *testing.T) {
	_, _, _, _ = savedAndEdited(t)
	st, _, err := workerLedger()
	if err != nil {
		t.Fatal(err)
	}
	e, _ := st.Add(ledger.New{Runbook: "tidy", Title: "a \x1b title", Body: "the body", State: ledger.Review, MaxAttempts: 1})
	r := rejectedByIntake(t, st, "tidy")
	l := answer[workerview.LedgerList](t, "worker", "ledger", "--json")
	if len(l.Entries) != 2 || l.Entries[0].ID != e.ID || *l.Entries[0].Why != "before_evaluation" || l.Entries[0].Title.Text != "a \x1b title" || !l.Entries[1].Overrulable {
		t.Fatalf("%+v", l)
	}
	if l := answer[workerview.LedgerList](t, "worker", "ledger", "--json", "--state", "rejected"); len(l.Entries) != 1 || l.Entries[0].ID != r.ID {
		t.Fatalf("%+v", l)
	}
	for _, bad := range [][]string{{"--json", "--state", "nope"}, {"--state", "done"}} {
		if _, err := runCmd(t, append([]string{"worker", "ledger"}, bad...)...); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	s := answer[workerview.LedgerShow](t, "worker", "ledger", "show", e.ID, "--json")
	file, err := os.ReadFile(filepath.Join(config.DefaultRunbooks(), "tidy.md"))
	if err != nil {
		t.Fatal(err)
	}
	now := s.Entry.RunbookNow
	if s.Entry.Body.Text != "the body" || now == nil || !now.Confirmed || now.Text.Text != string(file) || now.Fingerprint != runbookHashNow("tidy") || len(now.Models) == 0 {
		t.Fatalf("%+v", s.Entry)
	}
	// The text form names it too, for an entry that can be overturned as
	// well, with where its data would go.
	for _, id := range []string{e.ID, r.ID} {
		if out, _ := runCmd(t, "worker", "ledger", "show", id); !strings.Contains(out, "fingerprint: "+now.Fingerprint+"\n") || !strings.Contains(out, "models (as the runbook is now)") {
			t.Fatal(out)
		}
	}
	if out, err := runCmd(t, "worker", "ledger", "show", "20260101T000000Z-00000000", "--json"); err == nil {
		t.Fatal(out)
	}
}

// Reading leaves no directory behind (design §31.6).
func TestReadingTheLedgerMakesNothing(t *testing.T) {
	st := ledgerHome(t, "")
	if err := os.Remove(st.Dir); err != nil {
		t.Fatal(err)
	}
	if l := answer[workerview.LedgerList](t, "worker", "ledger", "--json"); len(l.Entries) != 0 || l.RunbookError == nil {
		t.Fatalf("%+v", l)
	}
	answer[workerview.Status](t, "worker", "status", "--json")
	if _, err := os.Lstat(st.Dir); !os.IsNotExist(err) {
		t.Fatal("the ledger's directory was made")
	}
}

// An approval holds only for the runbook that was looked at (design
// §31.10): refused with a code of its own, and nothing is written.
func TestApproveExpect(t *testing.T) {
	_, _, _, _ = savedAndEdited(t)
	st, _, err := workerLedger()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { flagLedgerOverrule = false })
	e, _ := st.Add(ledger.New{Runbook: "tidy", Body: "b", State: ledger.Review, MaxAttempts: 1})
	r := rejectedByIntake(t, st, "tidy")
	mark, _ := st.Mark()
	wrong := strings.Repeat("0", 64)
	for _, args := range [][]string{{e.ID, "--expect", wrong}, {r.ID, "--overrule", "--expect", wrong}} {
		_, err := runCmd(t, append([]string{"worker", "ledger", "approve"}, args...)...)
		var changed errRunbookChanged
		if !errors.As(err, &changed) || exitCode(err) != 3 {
			t.Fatalf("%q: %v", args, err)
		}
		flagLedgerOverrule = false
	}
	for _, bad := range []string{"", "abc", wrong[:12], strings.Repeat("G", 64)} {
		if _, err := runCmd(t, "worker", "ledger", "approve", e.ID, "--expect", bad); err == nil || exitCode(err) != 1 {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if m, _ := st.Mark(); m != mark {
		t.Fatal("a refused approval wrote to the ledger")
	}
	fp := runbookHashNow("tidy")
	if out, err := runCmd(t, "worker", "ledger", "approve", e.ID, "--expect", fp); err != nil || !strings.Contains(out, "is queued") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := runCmd(t, "worker", "ledger", "approve", r.ID, "--overrule", "--expect", fp); err != nil || !strings.Contains(out, "is queued") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// touchTidy changes the runbook tidy and confirms it again as it is.
func touchTidy(t *testing.T) {
	t.Helper()
	p := filepath.Join(config.DefaultRunbooks(), "tidy.md")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, []byte("More.\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	tg, _, _, err := defaultRunbookTarget("")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := tg.planConfirm("tidy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(plan, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// The screen's approval is for the runbook its rows were made from, and an
// overturning for the one before the question (design §31.10).
func TestTheScreenApprovesWhatItShowed(t *testing.T) {
	s, rec, d, _ := savedAndEdited(t)
	st, _, err := workerLedger()
	if err != nil {
		t.Fatal(err)
	}
	e, _ := st.Add(ledger.New{Runbook: "tidy", Body: "b", State: ledger.Review, MaxAttempts: 1})
	w := workerScreen{msgs: d.msgs, render: s.render, now: time.Now, target: func() (runbookTarget, string, string, error) { return defaultRunbookTarget("") }}
	row := func() tui.WorkerRow {
		for _, r := range w.load().Rows {
			if r.Key == e.ID {
				return r
			}
		}
		t.Fatal("no row")
		return tui.WorkerRow{}
	}
	old := row()
	touchTidy(t)
	approve := tui.WorkerAction{ID: actApprove}
	if _, said := w.do(old, approve); !strings.Contains(said, "not the one you looked at") {
		t.Fatal(said)
	}
	if got, _ := st.Get(e.ID); got.State != ledger.Review {
		t.Fatalf("%+v", got)
	}
	// A row made while the set did not load has nothing to hold to.
	if _, said := w.do(tui.WorkerRow{Key: e.ID}, approve); !strings.Contains(said, "not the one you looked at") {
		t.Fatal(said)
	}
	if _, said := w.do(row(), approve); !strings.Contains(said, "is queued") {
		t.Fatal(said)
	}
	// Changed while the question stands.
	r := rejectedByIntake(t, st, "tidy")
	rec.answer = 1
	rec.onAsk = func() { touchTidy(t) }
	s.run(context.Background(), "/ledger approve "+r.ID)
	if got, _ := st.Get(r.ID); got.State != ledger.Rejected || !strings.Contains(rec.said(), "not the one you looked at") {
		t.Fatalf("%+v\n%s", got, rec.said())
	}
}
