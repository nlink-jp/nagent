package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// opsTarget is the worker's default set in a home of its own, with a
// project to run in.
func opsTarget(t *testing.T) (runbookTarget, string) {
	t.Helper()
	return opsTargetWith(t, "")
}

// opsTargetWith is opsTarget with extra appended to the configuration,
// inside [model.main] at first (configtest.Split says which file each
// table of it lands in).
func opsTargetWith(t *testing.T, extra string) (runbookTarget, string) {
	t.Helper()
	ledgerHomeOutsideTemp(t, extra)
	proj := filepath.Join(os.Getenv("HOME"), "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	path, _ := config.DefaultPath()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return targetFor(config.DefaultRunbooks(), cfg, path), proj
}

func opsRunbook(proj, extra string) []byte {
	return []byte("+++\nkind = \"task\"\ndescription = \"label\"\nproject = \"" + proj + "\"\ncan = [\"read_project\"]\n[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = 100\n[done]\ncriteria = \"done\"\n+++\nLabel it." + extra + "\n")
}

func TestRunbookPlans(t *testing.T) {
	tg, proj := opsTarget(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if _, err := tg.planSave("label", opsRunbook(proj, ""), 0, 0); err == nil || !strings.Contains(err.Error(), "daily limits") {
		t.Fatalf("a first save without the daily limits: %v", err)
	}
	p, err := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if err != nil || p.Op != opCreate || p.NewSet == nil || p.Before != nil || p.NewFingerprint() == "" {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := tg.apply(p, at); err != nil {
		t.Fatal(err)
	}
	p, err = tg.planSave("label", opsRunbook(proj, " Then say so."), 0, 0)
	if err != nil || p.Op != opChange || p.NewSet != nil || p.OldFingerprint() == "" || p.OldFingerprint() == p.NewFingerprint() {
		t.Fatalf("%v %+v", err, p)
	}
	// Changed on disk after it was shown: refused.
	stale := p
	if err := os.WriteFile(filepath.Join(tg.Dir, "label.md"), opsRunbook(proj, " By hand."), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(stale, at); !errors.Is(err, runbook.ErrChanged) {
		t.Fatalf("a stale plan: %v", err)
	}
	if p, err = tg.planSave("label", opsRunbook(proj, " Then say so."), 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	off, err := tg.planEnabled("label", false)
	if err != nil || off.Op != opDisable {
		t.Fatalf("%v %+v", err, off)
	}
	if _, err := tg.apply(off, at.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.planEnabled("label", false); err == nil || !strings.Contains(err.Error(), "already disabled") {
		t.Fatalf("%v", err)
	}
	on, err := tg.planEnabled("label", true)
	if err != nil || on.Op != opEnable || string(on.New) != string(off.Old) || on.NewFingerprint() != off.OldFingerprint() {
		t.Fatalf("enable did not return the bytes and the fingerprint: %v", err)
	}
	if _, err := tg.apply(on, at.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}

	rm, err := tg.planRemove("label")
	if err != nil || rm.Op != opRemove || rm.NewFingerprint() != "" || len(rm.After.Runbooks) != 0 {
		t.Fatalf("%v %+v", err, rm)
	}
	if _, err := tg.apply(rm, at.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.planRemove("label"); err == nil {
		t.Fatal("removed what is not there")
	}
	back, err := tg.planRestore("label", 1)
	if err != nil || back.Op != opRestore || string(back.New) != string(rm.Old) || back.Old != nil {
		t.Fatalf("%v %+v", err, back)
	}
	if _, err := tg.apply(back, at.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}

	b, err := tg.planBudget(2000, 9)
	if err != nil || b.Op != opBudget || b.After.Decl.Budget.DailyRuns != 9 {
		t.Fatalf("%v %+v", err, b)
	}
	if _, err := tg.planBudget(0, 9); err == nil {
		t.Fatal("a zero limit was taken")
	}
	set, err := tg.apply(b, at.Add(6*time.Second))
	if err != nil || set.Decl.Budget.DailyTokens != 2000 || len(set.Runbooks) != 1 {
		t.Fatalf("%v %+v", err, set)
	}
	// A budget change keeps [intake] (design §15.4, I2).
	cur, _ := runbook.ReadCurrent(tg.Dir, tg.Env.Home, "")
	withIntake := string(cur) + "\n[intake]\noperator_review = true\n\n[[intake.perspective]]\nname = \"no-billing\"\nprompt = \"Reject billing.\"\n"
	if err := os.WriteFile(filepath.Join(tg.Dir, runbook.SetFile), []byte(withIntake), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err = tg.planBudget(3000, 7)
	if err != nil {
		t.Fatal(err)
	}
	set, err = tg.apply(b, at.Add(7*time.Second))
	if err != nil || set.Decl.Budget.DailyTokens != 3000 || !set.Decl.Intake.OperatorReview || len(set.Intake) != 6 || set.Intake[5].Name != "no-billing" {
		t.Fatalf("%v %+v", err, set)
	}
}

// A change that breaks the whole set is refused before anything is
// shown: a discovery feeds the runbook being removed.
func TestRunbookPlanChecksTheWholeSet(t *testing.T) {
	tg, proj := opsTarget(t)
	p, err := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	find := "+++\nkind = \"discovery\"\ndescription = \"find\"\nproject = \"" + proj + "\"\ncan = [\"read_project\"]\nfeeds = [\"label\"]\n[trigger]\nevery = \"1h\"\n[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = 100\n+++\nFind.\n"
	p, err = tg.planSave("find", []byte(find), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.planRemove("label"); err == nil || !strings.Contains(err.Error(), `feeds names "label"`) {
		t.Fatalf("%v", err)
	}
}

// After a write the worker is asked to reload, the operator is told
// whether the new set is in effect, and runbook.change is recorded with
// the fingerprints (design §12.6, §12.10, G10).
func TestRunbookWrittenReloadsAndRecords(t *testing.T) {
	tg, proj := opsTarget(t)
	m := uitext.For(uitext.EN)
	type ev struct {
		name, op, fp, prev string
		loaded             bool
	}
	var got []ev
	record := func(name, op, fp, prev string, loaded bool) { got = append(got, ev{name, op, fp, prev, loaded}) }
	p, _ := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	set, err := tg.apply(p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lines := runbookWritten(m, p, set, "v-test", record)
	dir, _ := workerDir()
	if _, err := os.Stat(filepath.Join(dir, "reload")); err != nil {
		t.Fatal("the worker was not asked to reload")
	}
	if len(lines) != 2 || !strings.Contains(lines[0], "label written") || !strings.Contains(lines[1], "not in effect yet: the worker is not running") {
		t.Fatalf("%q", lines)
	}
	if len(got) != 1 || got[0] != (ev{"label", opCreate, p.NewFingerprint(), "", false}) {
		t.Fatalf("%+v", got)
	}
	b, _ := tg.planBudget(9, 9)
	set2, err := tg.apply(b, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	runbookWritten(m, b, set2, "v-test", record)
	if got[1] != (ev{"", opBudget, set2.Fingerprint, set.Fingerprint, false}) {
		t.Fatalf("%+v", got[1])
	}
}

// A confirm's runbook.change names, as the earlier fingerprint, the one
// confirmed before it ("" when never), not the file's, which a confirm
// does not change (found on the real machine: both were the same).
func TestRunbookConfirmRecordsWhatWasConfirmedBefore(t *testing.T) {
	tg, proj := opsTarget(t)
	m := uitext.For(uitext.EN)
	var prevs, fps []string
	record := func(_, op, fp, prev string, _ bool) {
		if op == opConfirm {
			prevs, fps = append(prevs, prev), append(fps, fp)
		}
	}
	p, _ := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	saved, err := tg.apply(p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	was := saved.Confirmed["label"].Fingerprint
	path := filepath.Join(tg.Dir, "label.md")
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(b, []byte("And again.\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := tg.planConfirm("label")
	if err != nil {
		t.Fatal(err)
	}
	set, err := tg.apply(c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	runbookWritten(m, c, set, "v-test", record)
	now := set.Confirmed["label"].Fingerprint
	if was == "" || now == was || len(prevs) != 1 || prevs[0] != was || fps[0] != now {
		t.Fatalf("confirmed %q then %q; recorded %q → %q", was, now, prevs, fps)
	}
	// Never confirmed: the earlier is "".
	c.Before.Confirmed = map[string]runbook.Confirmation{}
	runbookWritten(m, c, set, "v-test", record)
	if len(prevs) != 2 || prevs[1] != "" {
		t.Fatalf("%q", prevs)
	}
	// Any other operation keeps the file's earlier fingerprint: a change
	// of a hand-edited runbook names the edit, not the confirmed one.
	b, _ = os.ReadFile(path)
	if err := os.WriteFile(path, append(b, []byte("Once more.\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	ch, err := tg.planSave("label", opsRunbook(proj, ""), 0, 0)
	if err != nil || ch.Op != opChange {
		t.Fatalf("%v %+v", err, ch)
	}
	edited, confirmed := ch.OldFingerprint(), ch.Before.Confirmed["label"].Fingerprint
	set3, err := tg.apply(ch, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var changePrev string
	runbookWritten(m, ch, set3, "v-test", func(_, op, _, prev string, _ bool) { changePrev = prev })
	if edited == confirmed || changePrev != edited {
		t.Fatalf("the file's %q, the confirmed %q; recorded %q", edited, confirmed, changePrev)
	}
}

// The session's runbook.change reaches its telemetry.
func TestSessionRecordsRunbookChange(t *testing.T) {
	sink, rec := telemetry.NewRecording()
	sess := &liveSession{sink: sink}
	sess.runbookEvent("label", opDisable, "fp", "prev", true)
	evs := rec.Events()
	if len(evs) != 1 || evs[0].Name != "runbook.change" || evs[0].Attrs["op"] != opDisable {
		t.Fatalf("%+v", evs)
	}
	(&liveSession{}).runbookEvent("label", opDisable, "fp", "prev", true) // no sink: nothing
}

// Disabling is refused when the result would not be disabled (pre-release
// pass 1, #1): the plan checks the loaded runbook, not only that the
// bytes changed.
func TestPlanEnabledChecksTheResult(t *testing.T) {
	tg, proj := opsTarget(t)
	p, _ := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	// A head the text edit reads otherwise than TOML does: a literal
	// string holding """ makes it take the multi-line criteria's text for
	// a root key.
	raw := string(opsRunbook(proj, ""))
	raw = strings.Replace(raw, `description = "label"`, `description = 'x"""'`, 1)
	raw = strings.Replace(raw, `criteria = "done"`, "criteria = \"\"\"\nenabled = true\n\"\"\"", 1)
	if err := os.WriteFile(filepath.Join(tg.Dir, "label.md"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.planEnabled("label", false); err == nil || !strings.Contains(err.Error(), "could not be changed safely") {
		t.Fatalf("got %v", err)
	}
}

// "Already" is what loading says (pre-release pass 2, #1): a head the
// text edit cannot read is disabled, enabling it is refused as unsafe —
// never answered "already enabled" — and disabling it is "already".
func TestPlanEnabledJudgesTheStateByLoading(t *testing.T) {
	tg, proj := opsTarget(t)
	p, _ := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, head := range []string{"enabled = false # paused", "enabled\t=\tfalse"} {
		raw := strings.Replace(string(opsRunbook(proj, "")), "+++\nkind", "+++\n"+head+"\nkind", 1)
		if err := os.WriteFile(filepath.Join(tg.Dir, "label.md"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := tg.planEnabled("label", true); err == nil || !strings.Contains(err.Error(), "could not be changed safely") {
			t.Errorf("%q: enable: %v", head, err)
		}
		if _, err := tg.planEnabled("label", false); err == nil || !strings.Contains(err.Error(), "already disabled") {
			t.Errorf("%q: disable: %v", head, err)
		}
	}
}

// A plan is not made from a set it could not read (pre-release pass 2,
// #3): the set's lock held past its wait stops it.
func TestAPlanNeedsTheSetAsItIs(t *testing.T) {
	tg, proj := opsTarget(t)
	p, _ := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	saved := runbook.LockWait
	runbook.LockWait = 100 * time.Millisecond
	t.Cleanup(func() { runbook.LockWait = saved })
	lock, err := os.Open(filepath.Join(tg.Dir, runbook.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for name, plan := range map[string]func() (*runbookPlan, error){
		"remove": func() (*runbookPlan, error) { return tg.planRemove("label") },
		"budget": func() (*runbookPlan, error) { return tg.planBudget(9, 9) },
		"enable": func() (*runbookPlan, error) { return tg.planEnabled("label", false) },
	} {
		if _, err := plan(); !errors.Is(err, runbook.ErrLocked) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// "Already" comes from the runbook's own head: a fault elsewhere in the
// set does not turn it into "edit it by hand" (pre-release pass 3, #2).
func TestAlreadyEnabledWithAFaultElsewhere(t *testing.T) {
	tg, proj := opsTarget(t)
	p, _ := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tg.Dir, "broken.md"), []byte("+++\nkind = 1\n+++\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.planEnabled("label", true); err == nil || !strings.Contains(err.Error(), "already enabled") {
		t.Fatalf("got %v", err)
	}
}

// A budget change applies to the bytes it was planned from: a hand edit
// in between is refused, not lost; one written from the declaration says
// its comments go (pre-release pass 2 of step 3, #7).
func TestBudgetChangeKeepsToItsBytes(t *testing.T) {
	tg, _ := opsTarget(t)
	path := filepath.Join(tg.Dir, runbook.SetFile)
	if err := os.MkdirAll(tg.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# ours\n[budget]\ndaily_tokens = 100\ndaily_runs = 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := tg.planBudget(200, 6)
	if err != nil || p.SetRewritten {
		t.Fatalf("%v %+v", err, p)
	}
	if err := os.WriteFile(path, []byte("# edited by hand\n[budget]\ndaily_tokens = 100\ndaily_runs = 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err == nil {
		t.Fatal("a hand edit after planning was overwritten")
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "edited by hand") {
		t.Fatalf("%s", b)
	}
	if err := os.WriteFile(path, []byte("budget.daily_tokens = 100\nbudget.daily_runs = 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err = tg.planBudget(200, 6)
	if err != nil || !p.SetRewritten {
		t.Fatalf("%v %+v", err, p)
	}
	if out := renderer(uitext.EN, fakeMCPView{}).render(p); !strings.Contains(out, "comments are not kept") {
		t.Fatalf("%s", out)
	}
}
