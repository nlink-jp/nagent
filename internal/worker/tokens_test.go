package worker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

func rbDiscovery(name string) runbook.Runbook {
	return runbook.Runbook{Name: name, Body: "x", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
}

func (h *harness) setTokens(n int64) {
	h.t.Helper()
	if err := writeDayCount(filepath.Join(h.dir, tokensTodayFile), "tokens", dayCount{Day: h.now.Local().Format(dayLayout), N: n}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) usage(spec Spec, tokens int64) {
	h.t.Helper()
	b := fmt.Appendf(nil, `{"tokens":%d,"calls":1}`, tokens)
	if err := os.WriteFile(filepath.Join(RunsDir(h.dir), spec.RunID, UsageFile), b, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// A day whose tokens are used up starts nothing until midnight (design
// §16.2).
func TestTheDaysTokensStopStarts(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.setTokens(1000)
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 0 || !strings.Contains(notes, "daily_tokens") {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 1 {
		t.Fatalf("started %d the next day", len(f.started))
	}
}

// An unreadable count of tokens fails closed and is written as used up
// (J15).
func TestAnUnreadableTokenCountFailsClosed(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	if err := os.WriteFile(filepath.Join(h.dir, tokensTodayFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 0 || !strings.Contains(notes, "could not be read") {
		t.Fatalf("started %d: %s", len(f.started), notes)
	}
	if c := h.d.tokensToday(h.now); c.Unreadable || c.N != 1000 {
		t.Fatalf("%+v", c)
	}
}

// A task starts only when its tokens_per_run is left; meanwhile a fire
// still starts, and an idle or discovery run takes what is left
// (Q16-1, Q16-5).
func TestATaskWaitsForItsWholeRun(t *testing.T) {
	find := rbDiscovery("find")
	find.Head.Budget.TokensPerRun = 300
	h, f := newFakeHarness(t, 50, find, rbTask("label", "x"))
	task := h.queue("label", "")
	h.setTokens(950)
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions)
	if len(f.started) != 1 || f.started[0].Runbook != "find" || !strings.Contains(notes, "wait for the next day") {
		t.Fatalf("%+v\n%s", f.started, notes)
	}
	if s := f.started[0]; s.TokenCap != 50 || s.CapReason != ReasonDailyTokens {
		t.Fatalf("a discovery with 50 left: %d %s", s.TokenCap, s.CapReason)
	}
	h.usage(f.started[0], 0)
	f.end(t, h, "")
	if len(f.started) != 1 {
		t.Fatalf("the task started with 50 left: %+v", f.started)
	}
	if e := h.entry(task.ID); e.State != ledger.Queued || e.Attempts != 0 {
		t.Fatalf("%+v", e)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].Runbook != "label" || f.started[1].TokenCap != 100 || f.started[1].CapReason != ReasonTokenCap {
		t.Fatalf("%+v", f.started)
	}
}

// With its whole run left, a discovery's cap is its own.
func TestADiscoveryTakesItsOwnCapWhenItFits(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbDiscovery("find"), rbTask("label", "x"))
	h.d.Fire(Fire{Schedule: "find", Kind: KindDiscovery, Scheduled: h.now})
	h.step(false, false)
	if s := f.started[0]; s.TokenCap != 100 || s.CapReason != ReasonTokenCap {
		t.Fatalf("%d %s", s.TokenCap, s.CapReason)
	}
}

// A run's usage is added to the day it started on, once (J6).
func TestARunsUsageIsAddedOnce(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	h.usage(f.started[0], 70)
	f.end(t, h, StatusDone)
	if c := h.d.tokensToday(h.now); c.N != 70 {
		t.Fatalf("%+v", c)
	}
	runDir := filepath.Join(RunsDir(h.dir), f.started[0].RunID)
	if _, err := os.Stat(filepath.Join(runDir, CountedFile)); err != nil {
		t.Fatal("no mark")
	}
	h.d.countTokens(runDir, "", RunInfo{})
	if c := h.d.tokensToday(h.now); c.N != 70 {
		t.Fatalf("added twice: %+v", c)
	}
}

// A run that ends after midnight is counted on the day it started, not
// the new one.
func TestARunCountsOnTheDayItStarted(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	h.usage(f.started[0], 70)
	h.now = h.now.Add(24 * time.Hour)
	f.end(t, h, StatusDone)
	if c := h.d.tokensToday(h.now); c.N != 0 {
		t.Fatalf("counted on the new day: %+v", c)
	}
}

// A run whose usage cannot be read counts as nothing and is said.
func TestUnknownUsageIsCounted(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	f.end(t, h, StatusDone)
	if h.d.unknownUsage != 1 {
		t.Fatalf("%d", h.d.unknownUsage)
	}
	if notes := sentences(h.d.Step(h.now, h.awake, false, false).Conditions); !strings.Contains(notes, "1 run(s) since the worker started left no usage record") {
		t.Fatal(notes)
	}
}

// The startup cleanup counts a run a fallen worker left uncounted, and
// not one it counted (J6).
func TestTheCleanupCountsWhatWasLeft(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	mk := func(id string, tokens int64, counted bool) {
		dir := filepath.Join(RunsDir(h.dir), id)
		_ = os.MkdirAll(dir, 0o700)
		h.usage(Spec{RunID: id}, tokens)
		if counted {
			_ = os.WriteFile(filepath.Join(dir, CountedFile), nil, 0o600)
		}
	}
	mk("20261130T000000Z-00000001", 40, false)
	mk("20261130T000000Z-00000002", 500, true)
	// A run from before the meter: neither counted nor marked.
	before := filepath.Join(RunsDir(h.dir), "20261130T000000Z-00000003")
	_ = os.MkdirAll(before, 0o700)
	h.d.Cleanup()
	if c := h.d.tokensToday(h.now); c.N != 40 {
		t.Fatalf("%+v", c)
	}
	if _, err := os.Stat(filepath.Join(before, CountedFile)); err == nil || h.d.unknownUsage != 0 {
		t.Fatalf("a run without a meter was counted: unknown %d", h.d.unknownUsage)
	}
	h.d.Cleanup()
	if c := h.d.tokensToday(h.now); c.N != 40 {
		t.Fatalf("counted again: %+v", c)
	}
}

// The evaluators get what is left of the day; an evaluation stopped by
// it is not counted, and waits at review (design §16.5).
func TestAnEvaluationStoppedByTheDayIsNotCounted(t *testing.T) {
	h, f := intakeHarness(t)
	h.setTokens(400)
	e := h.found("find")
	h.step(false, false)
	if s := f.started[0]; s.TokenCap != 600 || s.CapReason != ReasonDailyTokens {
		t.Fatalf("%d %s", s.TokenCap, s.CapReason)
	}
	// Two perspectives answered before the day ran out.
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{PID: 1, Stopped: ReasonDailyTokens})
	f.answer(t, h, "approved", "approved")
	if got := h.entry(e.ID); got.State != ledger.Review || got.Intake.Tries != 0 {
		t.Fatalf("%+v", got)
	}
	// Not held: evaluated again the next day, with no reload.
	h.now = h.now.Add(24 * time.Hour)
	h.step(false, false)
	if len(f.started) != 2 || f.started[1].Kind != KindIntake {
		t.Fatalf("%+v", f.started)
	}
	// Stopped before any call, given no cap: not held either.
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[1].RunID), ChildInfo{PID: 1, Stopped: ReasonTokenCap})
	f.end(t, h, "")
	if got := h.entry(e.ID); got.State != ledger.Review || got.Intake.Tries != 0 {
		t.Fatalf("%+v", got)
	}
	if len(f.started) != 3 {
		t.Fatalf("held after a child given no cap: %d", len(f.started))
	}
}

// The files the meter and the count leave are pruned with the run.
func TestPruneRemovesTheUsageFiles(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	dir := filepath.Join(RunsDir(h.dir), "20261001T000000Z-00000001")
	_ = os.MkdirAll(dir, 0o700)
	for _, n := range []string{StdoutFile, UsageFile, CountedFile} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
		when := h.now.Add(-KeepRuns - time.Hour)
		_ = os.Chtimes(filepath.Join(dir, n), when, when)
	}
	h.d.pruneRuns(h.now)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("kept: %v", err)
	}
}

// A task whose run is exactly what is left starts.
func TestATaskWithExactlyItsRunLeftStarts(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.setTokens(900)
	h.step(false, false)
	if len(f.started) != 1 || f.started[0].TokenCap != 100 {
		t.Fatalf("%+v", f.started)
	}
}

// What a child spent and a day's limit reached are recorded (design
// §16.7): the usage with the day's total, the cap it stopped at, and a
// limit once a day.
func TestTheBudgetIsRecorded(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	h.usage(f.started[0], 900)
	_ = WriteChildInfo(filepath.Join(RunsDir(h.dir), f.started[0].RunID), ChildInfo{PID: 1, Stopped: ReasonTokenCap, Denials: 2})
	f.end(t, h, "")
	if !h.ev.has("usage label 900 day 900/1000 token_cap") || !h.ev.has("end label") {
		t.Fatalf("%v", h.ev.lines)
	}
	if !h.ev.has("tokens 900 denials 2") {
		t.Fatalf("run.end lacks the spend: %v", h.ev.lines)
	}
	h.setTokens(1000)
	h.step(false, false)
	h.step(false, false)
	n := 0
	for _, l := range h.ev.lines {
		if strings.HasPrefix(l, "exhausted tokens") {
			n++
		}
	}
	if n != 1 || !h.ev.has("exhausted tokens 1000/1000 false") {
		t.Fatalf("%d: %v", n, h.ev.lines)
	}
	h.now = h.now.Add(24 * time.Hour)
	h.setTokens(1000)
	h.step(false, false)
	if !h.ev.has("exhausted tokens 1000/1000 false") || countPrefix(h.ev.lines, "exhausted tokens") != 2 {
		t.Fatalf("not said the next day: %v", h.ev.lines)
	}
}

func countPrefix(lines []string, p string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, p) {
			n++
		}
	}
	return n
}

// A run is not added to a day's count that cannot be read: that count
// is taken as used up, and adding would make it look read (K4).
func TestNoAddToAnUnreadableCount(t *testing.T) {
	h, f := newFakeHarness(t, 50, rbTask("label", "x"))
	h.queue("label", "")
	h.step(false, false)
	h.usage(f.started[0], 70)
	if err := os.WriteFile(filepath.Join(h.dir, tokensTodayFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.end(t, h, StatusDone)
	raw, _ := os.ReadFile(filepath.Join(h.dir, tokensTodayFile))
	if strings.Contains(string(raw), "70") {
		t.Fatalf("added to an unreadable count: %s", raw)
	}
}

// What the cleanup counts is named in budget.usage as finish names it
// (K9).
func TestTheCleanupNamesWhatItCounts(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	dir := filepath.Join(RunsDir(h.dir), "20261130T000000Z-00000001")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, UsageFile), []byte(`{"runbook":"label","kind":"task","tokens":40,"calls":1}`), 0o600)
	h.d.Cleanup()
	if !h.ev.has("usage label 40") || !h.ev.has(`usage-kind 20261130T000000Z-00000001 "task"`) {
		t.Fatalf("%v", h.ev.lines)
	}
}

// What a child wrote in usage.json names a run only by a runbook of the
// set and a kind a child runs as (pre-release pass 2, L1).
func TestTheCleanupNamesOnlyWhatTheWorkerKnows(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	dir := filepath.Join(RunsDir(h.dir), "20261130T000000Z-00000001")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, UsageFile), []byte(`{"runbook":"INJECTED","kind":"weird","tokens":40,"calls":1}`), 0o600)
	h.d.Cleanup()
	if !h.ev.has("usage  40") || !h.ev.has(`usage-kind 20261130T000000Z-00000001 ""`) {
		t.Fatalf("%v", h.ev.lines)
	}
	for _, l := range h.ev.lines {
		if strings.Contains(l, "INJECTED") || strings.Contains(l, "weird") {
			t.Fatalf("%v", h.ev.lines)
		}
	}
}

func TestKnownKind(t *testing.T) {
	for kind, want := range map[string]string{
		"task": "task", "discovery": "discovery", "idle": "idle", "intake": "intake",
		"weird": "", "": "", "Task": "",
	} {
		if got := knownKind(kind); got != want {
			t.Errorf("%q: %q", kind, got)
		}
	}
}

// Without a set, no name is known (pre-release pass 2, L1).
func TestKnownRunbook(t *testing.T) {
	h, _ := newFakeHarness(t, 50, rbTask("label", "x"))
	if h.d.knownRunbook("label") != "label" || h.d.knownRunbook("other") != "" {
		t.Fatal("with the set")
	}
	var none RunbookDispatcher
	if none.knownRunbook("label") != "" {
		t.Fatal("without a set")
	}
}
