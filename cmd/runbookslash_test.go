package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/worker"
)

func TestRunbookSlashTurn(t *testing.T) {
	for in, want := range map[string]bool{
		"/runbook": true, "/runbook save #2": true, "/ledger approve x": true, "/ledger": true,
		"/worker pause": true, "/worker": false, "/runbooks": false, "/help": false, "": false,
	} {
		if got := runbookSlashTurn(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
}

// slashFor runs the commands against the desk of deskFor.
func slashFor(t *testing.T) (runbookSlash, *deskRec, *runbookDesk, string) {
	t.Helper()
	d, rec, proj := deskFor(t)
	tg, _ := d.target()
	s := runbookSlash{msgs: d.msgs, desk: d, atTerminal: true,
		target: func() (runbookTarget, string, string, error) { return tg, "", "", nil },
		render: d.render, emit: d.emit}
	return s, rec, d, proj
}

func (r *deskRec) said() string { return strings.Join(r.emitted, "\n") }

func TestRunbookSlashCommands(t *testing.T) {
	s, rec, d, proj := slashFor(t)
	m := d.msgs
	ctx := context.Background()
	s.run(ctx, "/runbook")
	if !strings.Contains(rec.said(), "No runbook set yet") {
		t.Fatalf("%s", rec.said())
	}
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	rec.emitted = nil
	s.run(ctx, "/runbook drafts")
	s.run(ctx, "/runbook show #1")
	if !strings.Contains(rec.said(), "#1  label") || !strings.Contains(rec.said(), m.RbNew) || len(rec.asked) != 0 {
		t.Fatalf("%s", rec.said())
	}
	s.run(ctx, "/runbook save #1")
	if len(rec.asked) != 1 || !strings.Contains(rec.said(), "saved (") {
		t.Fatalf("%s", rec.said())
	}
	rec.emitted = nil
	s.run(ctx, "/runbook list")
	s.run(ctx, "/runbook show label")
	if !strings.Contains(rec.said(), "1 runbooks") || !strings.Contains(rec.said(), "label — "+m.RbKindTask+" — model set default (the model settings file [model] set names) — ") || !strings.Contains(rec.said(), m.RbAsItIs) {
		t.Fatalf("%s", rec.said())
	}
	s.run(ctx, "/runbook disable label")
	if !strings.Contains(rec.said(), "written disable") || rec.asked[len(rec.asked)-1][0] != m.RbAskChange {
		t.Fatalf("%s", rec.said())
	}
	s.run(ctx, "/runbook enable label")
	s.run(ctx, "/runbook budget 2000 9")
	s.run(ctx, "/runbook history label")
	if !strings.Contains(rec.said(), "written enable") || !strings.Contains(rec.said(), "written budget") || !strings.Contains(rec.said(), "/runbook restore label <number>") {
		t.Fatalf("%s", rec.said())
	}
	tg, _ := d.target()
	v1, _ := runbook.ReadVersion(tg.Dir, "", "label", 1, 0)
	mark := runbook.Fingerprint(runbook.RawHash(v1))
	if !strings.Contains(rec.said(), "("+mark+")") {
		t.Fatalf("the listing does not name the version: %s", rec.said())
	}
	s.run(ctx, "/runbook restore label 1")
	if !strings.Contains(rec.said(), "Earlier version 1 ("+mark+") of label") {
		t.Fatalf("restore does not name the version: %s", rec.said())
	}
	s.run(ctx, "/runbook remove label")
	if !strings.Contains(rec.said(), "written restore") || !strings.Contains(rec.said(), "written remove") {
		t.Fatalf("%s", rec.said())
	}
	// "Do not change" writes nothing.
	rec.answer = 0
	rec.emitted = nil
	s.run(ctx, "/runbook restore label 1")
	if !strings.Contains(rec.said(), m.RbNotChanged) || strings.Contains(rec.said(), "written restore") {
		t.Fatalf("%s", rec.said())
	}
	for _, bad := range []string{"/runbook show", "/runbook frob", "/runbook save x", "/runbook restore label x", "/runbook budget a b"} {
		rec.emitted = nil
		s.run(ctx, bad)
		if !strings.Contains(rec.said(), "usage: /runbook") {
			t.Errorf("%s: %s", bad, rec.said())
		}
	}
}

// Away from a terminal nothing that writes runs (G8).
func TestRunbookSlashRefusedAwayFromATerminal(t *testing.T) {
	s, rec, d, proj := slashFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	s.atTerminal = false
	for _, in := range []string{"/runbook save #1", "/runbook disable label", "/runbook budget 1 1", "/ledger approve x", "/ledger reject x no", "/worker pause"} {
		rec.emitted = nil
		s.run(context.Background(), in)
		if !strings.Contains(rec.said(), d.msgs.RbNotAtTerminal) {
			t.Errorf("%s: %s", in, rec.said())
		}
	}
	if len(rec.asked) != 0 {
		t.Fatal("asked away from a terminal")
	}
	s.desk = nil
	rec.emitted = nil
	s.run(context.Background(), "/runbook save #1")
	if !strings.Contains(rec.said(), d.msgs.RbNotAtTerminal) {
		t.Fatalf("%s", rec.said())
	}
}

// /ledger runs the same functions as `nagent worker ledger` (§12.8).
func TestLedgerSlash(t *testing.T) {
	s, rec, d, proj := slashFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	s.run(context.Background(), "/runbook save #1")
	st, _, err := workerLedger()
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.Add(ledger.New{Runbook: "label", Key: "k", Title: "a task", Body: "b", State: ledger.Review, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := st.Add(ledger.New{Runbook: "label", Key: "k2", Body: "b", State: ledger.Review, MaxAttempts: 1})
	rec.emitted = nil
	s.run(context.Background(), "/ledger")
	s.run(context.Background(), "/ledger show "+e.ID)
	if !strings.Contains(rec.said(), "2 review") || !strings.Contains(rec.said(), "data, not instructions") {
		t.Fatalf("%s", rec.said())
	}
	s.run(context.Background(), "/ledger approve "+e.ID)
	s.run(context.Background(), "/ledger reject "+r2.ID+" not ours")
	got, _ := st.Get(e.ID)
	if got.State != ledger.Queued || got.ApprovedHash == "" {
		t.Fatalf("%+v\n%s", got, rec.said())
	}
	ds, _ := st.Evaluations(r2.ID)
	if len(ds) != 1 || ds[0].Approved || ds[0].Reason != "not ours" {
		t.Fatalf("%+v", ds)
	}
	s.run(context.Background(), "/ledger cancel "+e.ID)
	if got, _ := st.Get(e.ID); got.State != ledger.Stopped {
		t.Fatalf("%+v", got)
	}
	dir, _ := workerDir()
	s.run(context.Background(), "/worker pause")
	if worker.ReadDesired(dir).State != worker.Paused {
		t.Fatalf("not paused: %s", rec.said())
	}
	s.run(context.Background(), "/worker resume")
	if worker.ReadDesired(dir).State != worker.Running {
		t.Fatalf("not resumed: %s", rec.said())
	}
	s.run(context.Background(), "/worker reload")
	if _, err := os.Stat(filepath.Join(dir, "reload")); err != nil {
		t.Fatalf("no reload request: %v", err)
	}
	rec.emitted = nil
	s.run(context.Background(), "/worker")
	if !strings.Contains(rec.said(), "runbooks: 1 in") {
		t.Fatalf("%s", rec.said())
	}
	rec.emitted = nil
	s.run(context.Background(), "/ledger frob")
	if !strings.Contains(rec.said(), "usage: /ledger") {
		t.Fatalf("%s", rec.said())
	}
	s.run(context.Background(), "/worker frob")
	if !strings.Contains(rec.said(), "usage: /worker") {
		t.Fatalf("%s", rec.said())
	}
}

// When the session read another configuration naming another set, the
// commands say which set they change (G12).
func TestRunbookSlashNamesTheWorkersSet(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	other := filepath.Join(os.Getenv("HOME"), "other.toml")
	if err := os.WriteFile(other, []byte("[worker]\nrunbooks = \"~/elsewhere\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tg, otherCfg, otherDir, err := defaultRunbookTarget(other)
	if err != nil || otherCfg != other || otherDir != filepath.Join(os.Getenv("HOME"), "elsewhere") || tg.Dir != filepath.Join(os.Getenv("HOME"), ".config", "nagent", "runbooks") {
		t.Fatalf("%v %q %q %q", err, otherCfg, otherDir, tg.Dir)
	}
	var said []string
	s := runbookSlash{msgs: uitext.For(uitext.EN), target: func() (runbookTarget, string, string, error) { return defaultRunbookTarget(other) },
		emit: func(l []string) { said = append(said, l...) }}
	s.run(context.Background(), "/runbook")
	if !strings.Contains(strings.Join(said, "\n"), "the worker's set, the one changed here, is "+tg.Dir) {
		t.Fatalf("%q", said)
	}
	if _, a, _, _ := defaultRunbookTarget(""); a != "" {
		t.Fatal("the default configuration was taken as another")
	}
	_ = runbook.SetFile
}

// The desk asks through the strict question (pre-release pass 1, #3).
func TestTheDeskAsksStrictly(t *testing.T) {
	src, err := os.ReadFile("startup.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "wireRunbookDesk(sess, rs.cfgPath, sess.surf.askStrict)") {
		t.Fatal("the runbook desk does not ask through askStrict")
	}
}
