package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tui"
)

// savedAndEdited saves label and tidy through the desk (confirming them),
// then edits label's body by hand: it is unconfirmed.
func savedAndEdited(t *testing.T) (runbookSlash, *deskRec, *runbookDesk, string) {
	t.Helper()
	s, rec, d, proj := slashFor(t)
	for i, body := range []string{"Label it.", "Tidy it."} {
		dr := taskDraft(proj, body)
		if i == 1 {
			dr.Name = "tidy"
		}
		if _, err := d.propose(dr, 1000, 5); err != nil {
			t.Fatal(err)
		}
		if got := d.save(context.Background(), i+1, false); !strings.HasPrefix(got, "saved") {
			t.Fatal(got)
		}
	}
	path := filepath.Join(config.DefaultRunbooks(), "label.md")
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "Label it.", "Label it now.", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	rec.emitted, rec.asked = nil, nil
	return s, rec, d, proj
}

func confirmedNow(t *testing.T, name string) bool {
	t.Helper()
	tg, _, _, _ := defaultRunbookTarget("")
	set, err := runbook.Load(tg.Dir, tg.Env)
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := set.Find(name)
	return set.IsConfirmed(rb)
}

// /runbook confirm renders why the runbook is held and what changed, asks
// with "no" first, and records; a confirmed runbook is said so (design
// §14.13.5).
func TestRunbookConfirm(t *testing.T) {
	s, rec, d, _ := savedAndEdited(t)
	m := d.msgs
	ctx := context.Background()
	if confirmedNow(t, "label") || !confirmedNow(t, "tidy") {
		t.Fatal("the hand edit did not leave label unconfirmed")
	}
	rec.answer = 0
	s.run(ctx, "/runbook confirm label")
	said := rec.said()
	if len(rec.asked) != 1 || rec.asked[0][0] != m.RbAskConfirm || rec.asked[0][1] != m.RbDontConfirm ||
		!strings.Contains(said, m.RbConfirming) || !strings.Contains(said, "changed since it was confirmed on") ||
		!strings.Contains(said, "  - "+m.RbChangeBody) || confirmedNow(t, "label") {
		t.Fatalf("%v\n%s", rec.asked, said)
	}
	rec.answer = 1
	s.run(ctx, "/runbook confirm label")
	// runbook.change names the operation confirm (runbookWritten takes p.Op).
	if !confirmedNow(t, "label") || !strings.Contains(rec.said(), "written confirm") {
		t.Fatalf("%s", rec.said())
	}
	rec.asked, rec.emitted = nil, nil
	s.run(ctx, "/runbook confirm label")
	if len(rec.asked) != 0 || !strings.Contains(rec.said(), "label is confirmed as it is") {
		t.Fatalf("%s", rec.said())
	}
	s.run(ctx, "/runbook confirm")
	if len(rec.asked) != 0 || !strings.Contains(rec.said(), m.RbNothingToConfirm) {
		t.Fatalf("%s", rec.said())
	}
}

// Without a name, each unconfirmed runbook is asked on its own; a
// disabled one is pointed to enable.
func TestRunbookConfirmOneByOne(t *testing.T) {
	s, rec, d, _ := savedAndEdited(t)
	ctx := context.Background()
	path := filepath.Join(config.DefaultRunbooks(), "tidy.md")
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "Tidy it.", "Tidy it now.", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	rec.answer = 1
	s.run(ctx, "/runbook confirm")
	if len(rec.asked) != 2 || !confirmedNow(t, "label") || !confirmedNow(t, "tidy") {
		t.Fatalf("%d asked\n%s", len(rec.asked), rec.said())
	}
	s.run(ctx, "/runbook disable tidy")
	rec.asked, rec.emitted = nil, nil
	s.run(ctx, "/runbook confirm tidy")
	if len(rec.asked) != 0 || !strings.Contains(rec.said(), "/runbook enable tidy") {
		t.Fatalf("%s", rec.said())
	}
	_ = d
}

// A render that went stale before the answer is refused.
func TestRunbookConfirmRefusesAStaleRender(t *testing.T) {
	s, rec, d, _ := savedAndEdited(t)
	path := filepath.Join(config.DefaultRunbooks(), "label.md")
	asked := d.ask
	d.ask = func(ctx context.Context, q string, options []string) (int, error) {
		b, _ := os.ReadFile(path)
		_ = os.WriteFile(path, []byte(strings.Replace(string(b), "now.", "later.", 1)), 0o600)
		return asked(ctx, q, options)
	}
	rec.answer = 1
	s.run(context.Background(), "/runbook confirm label")
	if confirmedNow(t, "label") || !strings.Contains(rec.said(), "Nothing was written") {
		t.Fatalf("%s", rec.said())
	}
}

// A save says its "yes" confirms; the same bytes saved again confirm; a
// show of an unconfirmed runbook points to confirm (§14.13.5, V10).
func TestSavingConfirms(t *testing.T) {
	s, rec, d, _ := savedAndEdited(t)
	m := d.msgs
	tg, _ := d.target()
	cur, _ := runbook.ReadCurrent(tg.Dir, tg.Env.Home, "label")
	p, err := tg.planSave("label", cur, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := d.render.render(p)
	if !strings.Contains(out, m.RbYesConfirms) || !strings.Contains(out, "changed since it was confirmed on") {
		t.Fatalf("%s", out)
	}
	s.run(context.Background(), "/runbook show label")
	if !strings.Contains(rec.said(), "/runbook confirm label") {
		t.Fatalf("%s", rec.said())
	}
	if _, err := tg.apply(p, p.After.Confirmed["label"].ConfirmedAt); err != nil {
		t.Fatal(err)
	}
	if !confirmedNow(t, "label") {
		t.Fatal("saving the same bytes did not confirm")
	}
	rec.emitted = nil
	s.run(context.Background(), "/runbook show label")
	if strings.Contains(rec.said(), "/runbook confirm label") {
		t.Fatalf("a confirmed runbook pointed to confirm:\n%s", rec.said())
	}
	// A disable does not confirm.
	if p, err := tg.planEnabled("tidy", false); err != nil || len(p.Write.Confirm) != 0 {
		t.Fatalf("%v %+v", err, p.Write)
	}
}

// Approving a task of an unconfirmed runbook is refused (§14.13.5, V2).
func TestApproveNeedsAConfirmedRunbook(t *testing.T) {
	savedAndEdited(t)
	st, _, _ := workerLedger()
	e, err := st.Add(ledger.New{Runbook: "label", Key: "k", Body: "b", State: ledger.Review, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	out, err := runCmd(t, "worker", "ledger", "approve", e.ID)
	if err == nil || !strings.Contains(err.Error(), "is not confirmed as it is now") || !strings.Contains(err.Error(), "nagent worker runbooks confirm label") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := st.Get(e.ID); got.State != ledger.Review {
		t.Fatalf("%+v", got)
	}
}

// `nagent worker runbooks confirm` asks at a terminal only; an empty
// answer is no.
func TestWorkerRunbooksConfirm(t *testing.T) {
	savedAndEdited(t)
	prev := workerCLITerminal
	t.Cleanup(func() { workerCLITerminal = prev; rootCmd.SetIn(nil) })
	workerCLITerminal = func(*cobra.Command) bool { return false }
	if _, err := runCmd(t, "worker", "runbooks", "confirm", "label"); err == nil || !strings.Contains(err.Error(), "only when standard input and output are both a terminal") {
		t.Fatalf("%v", err)
	}
	workerCLITerminal = func(*cobra.Command) bool { return true }
	rootCmd.SetIn(strings.NewReader("\n"))
	out, err := runCmd(t, "worker", "runbooks", "confirm", "label")
	if err != nil || !strings.Contains(out, "Confirm this runbook as it is now") || !strings.Contains(out, "Nothing was written") || confirmedNow(t, "label") {
		t.Fatalf("%v\n%s", err, out)
	}
	rootCmd.SetIn(strings.NewReader("y\n"))
	out, err = runCmd(t, "worker", "runbooks", "confirm", "label")
	if err != nil || !confirmedNow(t, "label") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, _ = runCmd(t, "worker", "runbooks", "confirm", "label"); !strings.Contains(out, "label is confirmed as it is") {
		t.Fatalf("%s", out)
	}
}

// /runbook, the /worker screen, nagent worker runbooks, install and a
// session's start say what is unconfirmed (design §14.13.6): a runbook
// the worker holds, and a task runbook whose tasks cannot be approved,
// each in its words (pre-release pass 2, #7).
func TestUnconfirmedIsShown(t *testing.T) {
	s, rec, d, _ := savedAndEdited(t)
	m := d.msgs
	lineOf := func(name string) string {
		for _, l := range rec.emitted {
			if strings.HasPrefix(strings.TrimSpace(l), name+" ") {
				return l
			}
		}
		return ""
	}
	s.run(context.Background(), "/runbook")
	if l := lineOf("label"); !strings.Contains(l, "label — ") || !strings.Contains(l, m.RbUnconfirmedTaskMark) {
		t.Fatalf("%s", rec.said())
	}
	if l := lineOf("tidy"); strings.Contains(l, m.RbUnconfirmedMark) || strings.Contains(l, m.RbUnconfirmedTaskMark) {
		t.Fatalf("a confirmed runbook marked: %s", l)
	}
	// tidy, edited by hand into a timed task, is held.
	path := filepath.Join(config.DefaultRunbooks(), "tidy.md")
	b, _ := os.ReadFile(path)
	timed := strings.Replace(string(b), "[limits]", "[trigger]\nevery = \"1h\"\n[limits]", 1)
	if timed == string(b) {
		t.Fatal("the fixture did not change")
	}
	if err := os.WriteFile(path, []byte(timed), 0o600); err != nil {
		t.Fatal(err)
	}
	rec.emitted = nil
	s.run(context.Background(), "/runbook")
	if l := lineOf("tidy"); !strings.Contains(l, m.RbUnconfirmedMark) {
		t.Fatalf("%s", rec.said())
	}
	// Shown alone, each says what waits on confirming it; so does a
	// copy never confirmed.
	label0, _ := os.ReadFile(filepath.Join(config.DefaultRunbooks(), "label.md"))
	for name, text := range map[string]string{"copy-held": timed, "copy-task": string(label0)} {
		if err := os.WriteFile(filepath.Join(config.DefaultRunbooks(), name+".md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for cmd, want := range map[string][]string{
		"label":     {fmt.Sprintf(m.RbConfirmTaskHintFmt, "label")},
		"tidy":      {fmt.Sprintf(m.RbConfirmHintFmt, "tidy")},
		"copy-held": {m.RbNeverConfirmed, fmt.Sprintf(m.RbConfirmHintFmt, "copy-held")},
		"copy-task": {m.RbNeverConfirmedTask, fmt.Sprintf(m.RbConfirmTaskHintFmt, "copy-task")},
	} {
		rec.emitted = nil
		s.run(context.Background(), "/runbook show "+cmd)
		for _, w := range want {
			if !strings.Contains(rec.said(), w) {
				t.Fatalf("%s: no %q\n%s", cmd, w, rec.said())
			}
		}
	}
	for _, name := range []string{"copy-held", "copy-task"} {
		if err := os.Remove(filepath.Join(config.DefaultRunbooks(), name+".md")); err != nil {
			t.Fatal(err)
		}
	}
	tg, _ := d.target()
	w := workerScreen{msgs: m, render: d.render, now: time.Now,
		target: func() (runbookTarget, string, string, error) { return tg, "", "", nil }}
	got := w.load()
	rbs := rowsOf(got, m.WorkerSecRunbooks)
	var label, tidy tui.WorkerRow
	for _, r := range rbs {
		switch r.Key {
		case "label":
			label = r
		case "tidy":
			tidy = r
		}
	}
	if a, ok := actionOf(label, "c"); !ok || a.Command != "/runbook confirm label" || !strings.Contains(label.Text, m.RbUnconfirmedTaskMark) {
		t.Fatalf("%+v", label)
	}
	if a, ok := actionOf(tidy, "c"); !ok || a.Command != "/runbook confirm tidy" || !strings.Contains(tidy.Text, m.RbUnconfirmedMark) {
		t.Fatalf("%+v", tidy)
	}
	if wr := rowsOf(got, m.WorkerSecWorker); len(wr) != 1 || !strings.Contains(wr[0].Text, fmt.Sprintf(m.RbUnconfirmedCountFmt, 2)) {
		t.Fatalf("%+v", wr)
	}
	out, _ := runCmd(t, "worker", "runbooks")
	if !strings.Contains(out, "unconfirmed: its tasks cannot be approved until confirmed — `nagent worker runbooks confirm label`") ||
		!strings.Contains(out, "unconfirmed: held until confirmed — `nagent worker runbooks confirm tidy`") || strings.Count(out, "unconfirmed:") != 2 {
		t.Fatalf("%s", out)
	}
	if n := unconfirmedCount(""); n != 2 {
		t.Fatalf("%d", n)
	}
	// install says how many are unconfirmed, before it reaches launchd
	// (which tests replace and which refuses here).
	out, _ = runCmd(t, "worker", "install")
	if !strings.Contains(out, "note: 2 runbook(s) are unconfirmed") || strings.Contains(out, "§") {
		t.Fatalf("%s", out)
	}
}
