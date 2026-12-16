package ledger

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	s.Now = c.now
	return s, c
}

func add(t *testing.T, s *Store, state string, attempts int) Entry {
	t.Helper()
	// An entry made queued here stands for a time-started task: it needs
	// no review to run.
	e, err := s.Add(New{Runbook: "label", Source: "gh", Key: "k", Title: "t", Body: "the task", RunbookHash: "h1", MaxAttempts: attempts, State: state, Timed: state == Queued})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAddAndRead(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Review, 2)
	if !ValidID(e.ID) || e.State != Review || e.MaxAttempts != 2 {
		t.Fatalf("%+v", e)
	}
	got, err := s.Get(e.ID)
	if err != nil || got.Key != "k" || got.RunbookHash != "h1" {
		t.Fatalf("%+v %v", got, err)
	}
	body, err := s.Body(e.ID)
	if err != nil || body != "the task" {
		t.Fatalf("%q %v", body, err)
	}
	for _, p := range []string{s.Dir, filepath.Join(s.Dir, e.ID), filepath.Join(s.Dir, e.ID, "entry.json"), filepath.Join(s.Dir, e.ID, "body")} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s: %v %v", p, st.Mode(), err)
		}
	}
	if _, err := s.Add(New{Runbook: "x", State: Running}); err == nil {
		t.Fatal("an entry started in running")
	}
	if _, err := s.Add(New{Runbook: "x", State: Review, Body: strings.Repeat("x", MaxBodyBytes+1)}); err == nil {
		t.Fatal("an oversized body went in")
	}
}

// Each row of the table in design §11.10.
func TestTransitions(t *testing.T) {
	t.Run("approve", func(t *testing.T) {
		s, _ := newStore(t)
		e := add(t, s, Review, 1)
		e, err := s.Decide(e.ID, Decision{Name: "operator", Approved: true}, "h1")
		if err != nil || e.State != Queued || e.ApprovedHash != "h1" || e.Eval != "eval.jsonl" {
			t.Fatalf("%+v %v", e, err)
		}
		ds, err := s.Evaluations(e.ID)
		if err != nil || len(ds) != 1 || !ds[0].Approved || ds[0].Name != "operator" {
			t.Fatalf("%+v %v", ds, err)
		}
	})
	t.Run("reject", func(t *testing.T) {
		s, _ := newStore(t)
		e := add(t, s, Review, 1)
		e, err := s.Decide(e.ID, Decision{Name: "operator", Reason: "spam"}, "h1")
		if err != nil || e.State != Rejected || !e.Terminal() || e.Finished.IsZero() {
			t.Fatalf("%+v %v", e, err)
		}
		if _, err := s.Decide(e.ID, Decision{Name: "operator", Approved: true}, "h1"); !errors.Is(err, ErrState) {
			t.Fatalf("a rejected entry was decided again: %v", err)
		}
	})
	t.Run("run to done", func(t *testing.T) {
		s, _ := newStore(t)
		e := add(t, s, Queued, 1)
		e, err := s.Start(e.ID, "run-1")
		if err != nil || e.State != Running || e.Attempts != 1 || e.Runs[0] != "run-1" {
			t.Fatalf("%+v %v", e, err)
		}
		e, err = s.Finish(e.ID, true, "done")
		if err != nil || e.State != Done || !e.Terminal() {
			t.Fatalf("%+v %v", e, err)
		}
	})
	t.Run("fail and retry while attempts remain", func(t *testing.T) {
		s, _ := newStore(t)
		e := add(t, s, Queued, 2)
		_, _ = s.Start(e.ID, "r1")
		e, err := s.Finish(e.ID, false, "no_result")
		if err != nil || e.State != Queued || e.LastReason != "no_result" {
			t.Fatalf("%+v %v", e, err)
		}
		h := e.History[len(e.History)-2:]
		if h[0].To != Failed || h[1].To != Queued {
			t.Fatalf("history %+v", h)
		}
		_, _ = s.Start(e.ID, "r2")
		e, _ = s.Finish(e.ID, false, "awake_cap")
		if e.State != Failed || !e.Terminal() || e.Attempts != 2 {
			t.Fatalf("%+v", e)
		}
		e, err = s.Retry(e.ID)
		if err != nil || e.State != Queued || e.MaxAttempts != 3 || e.Terminal() {
			t.Fatalf("%+v %v", e, err)
		}
	})
	t.Run("not a transition in the table", func(t *testing.T) {
		s, _ := newStore(t)
		e := add(t, s, Queued, 1)
		_, _ = s.Start(e.ID, "r1")
		_, _ = s.Finish(e.ID, true, "")
		if _, err := s.Move(e.ID, []string{Done}, Queued, "", nil); !errors.Is(err, ErrState) {
			t.Fatalf("done moved: %v", err)
		}
		if _, err := s.Start(e.ID, "r2"); !errors.Is(err, ErrState) {
			t.Fatalf("done started: %v", err)
		}
	})
	t.Run("back to review when the runbook changed", func(t *testing.T) {
		s, _ := newStore(t)
		e := add(t, s, Queued, 1)
		if _, err := s.Move(e.ID, []string{Queued}, Review, ReasonRunbookChanged, nil); err != nil {
			t.Fatal(err)
		}
	})
}

// F10: a cancel lands whatever the worker is doing.
func TestCancel(t *testing.T) {
	s, _ := newStore(t)
	for _, st := range []string{Review, Queued} {
		e := add(t, s, st, 1)
		e, err := s.Cancel(e.ID)
		if err != nil || e.State != Stopped {
			t.Fatalf("%s: %+v %v", st, e, err)
		}
	}
	e := add(t, s, Queued, 3)
	_, _ = s.Start(e.ID, "r1")
	e, err := s.Cancel(e.ID)
	if err != nil || e.State != Running || !e.CancelRequested {
		t.Fatalf("%+v %v", e, err)
	}
	// The child failed; attempts remain, but the cancel wins.
	e, err = s.Finish(e.ID, false, "interrupted")
	if err != nil || e.State != Stopped {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err := s.Cancel(e.ID); !errors.Is(err, ErrState) {
		t.Fatalf("a stopped entry was cancelled again: %v", err)
	}
}

// F10: the state is checked inside the lock, so of two writers that
// race for the same entry exactly one wins.
func TestStartRacesOnce(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Queued, 1)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Start(e.ID, "r"); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d starts won", wins)
	}
	got, _ := s.Get(e.ID)
	if got.Attempts != 1 {
		t.Fatalf("attempts %d", got.Attempts)
	}
}

func TestFull(t *testing.T) {
	s, _ := newStore(t)
	defer func(n int) { unfinishedCap = n }(unfinishedCap)
	unfinishedCap = 3
	for i := 0; i < 3; i++ {
		add(t, s, Review, 1)
	}
	if _, err := s.Add(New{Runbook: "x", State: Review}); !errors.Is(err, ErrFull) {
		t.Fatalf("got %v", err)
	}
	// A finished entry does not count.
	list, _, _ := s.List()
	if _, err := s.Cancel(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(New{Runbook: "x", State: Review}); err != nil {
		t.Fatal(err)
	}
}

func TestPrune(t *testing.T) {
	s, c := newStore(t)
	defer func(n int) { finishedCap = n }(finishedCap)
	finishedCap = 2
	old := add(t, s, Review, 1)
	_, _ = s.Cancel(old.ID)
	c.t = c.t.Add(time.Hour)
	var kept []string
	for i := 0; i < 3; i++ {
		e := add(t, s, Review, 1)
		_, _ = s.Cancel(e.ID)
		kept = append(kept, e.ID)
		c.t = c.t.Add(time.Second)
	}
	live := add(t, s, Review, 1)
	n, err := s.Prune()
	if err != nil || n != 2 {
		t.Fatalf("removed %d: %v", n, err)
	}
	list, bad, _ := s.List()
	if bad != 0 || len(list) != 3 || list[0].ID != kept[1] || list[2].ID != live.ID {
		t.Fatalf("%d bad, %+v", bad, list)
	}
	// Past the retention, finished entries go even under the cap.
	finishedCap = 100
	c.t = c.t.Add(KeepFinished + time.Hour)
	if n, _ := s.Prune(); n != 2 {
		t.Fatalf("removed %d", n)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, old.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pruned directory is still there: %v", err)
	}
	if _, err := s.Get(live.ID); err != nil {
		t.Fatalf("an unfinished entry was pruned: %v", err)
	}
}

func TestIDsGuardPaths(t *testing.T) {
	s, _ := newStore(t)
	// An entry outside the ledger that names itself "../x": only the id
	// check keeps it from being read or changed.
	outside := filepath.Join(s.Dir, "..", "x")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "entry.json"), []byte(`{"id":"../x","state":"review","max_attempts":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../x", "20261130T100000Z-1234567/", "", "20261130T100000Z-1234567g"} {
		if _, err := s.Get(id); err == nil {
			t.Fatalf("%q was read", id)
		}
		if _, err := s.Cancel(id); err == nil {
			t.Fatalf("%q was cancelled", id)
		}
	}
}

func TestHistoryIsBounded(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Queued, 1)
	for i := 0; i < MaxHistory; i++ {
		if _, err := s.Move(e.ID, []string{Queued}, Review, "", nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Move(e.ID, []string{Review}, Queued, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Get(e.ID)
	if len(got.History) != MaxHistory {
		t.Fatalf("history %d", len(got.History))
	}
}

func TestAnEntryThatDoesNotReadIsCounted(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Review, 1)
	if err := os.WriteFile(filepath.Join(s.Dir, e.ID, "entry.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, bad, err := s.List()
	if err != nil || bad != 1 || len(list) != 0 {
		t.Fatalf("%d %d %v", len(list), bad, err)
	}
}

// A3: a report goes in under one lock, and past the cap the rest are
// refused one by one.
func TestAddMany(t *testing.T) {
	s, _ := newStore(t)
	defer func(n int) { unfinishedCap = n }(unfinishedCap)
	unfinishedCap = 2
	out, errs, err := s.AddMany([]New{{Runbook: "a", State: Review}, {Runbook: "b", State: Review}, {Runbook: "c", State: Review}})
	if err != nil || errs[0] != nil || errs[1] != nil || !errors.Is(errs[2], ErrFull) || out[1].Runbook != "b" {
		t.Fatalf("%v %v", errs, err)
	}
	if list, _, _ := s.List(); len(list) != 2 {
		t.Fatalf("%d entries", len(list))
	}
}

// C7: only an entry a crash left — no entry.json, or one that is not
// JSON — is pruned; an entry that just cannot be read now is kept.
func TestPruneRemovesOnlyLeakedEntries(t *testing.T) {
	s, c := newStore(t)
	missing := add(t, s, Review, 1)
	broken := add(t, s, Review, 1)
	unreadable := add(t, s, Review, 1)
	_ = os.Remove(filepath.Join(s.Dir, missing.ID, "entry.json"))
	_ = os.WriteFile(filepath.Join(s.Dir, broken.ID, "entry.json"), []byte("{not json"), 0o600)
	_ = os.Chmod(filepath.Join(s.Dir, unreadable.ID, "entry.json"), 0o000)
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(s.Dir, unreadable.ID, "entry.json"), 0o600) })
	old := c.t.Add(-48 * time.Hour)
	for _, e := range []Entry{missing, broken, unreadable} {
		_ = os.Chtimes(filepath.Join(s.Dir, e.ID), old, old)
	}
	if _, err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{missing.ID: false, broken.ID: false, unreadable.ID: true} {
		_, err := os.Stat(filepath.Join(s.Dir, id))
		if (err == nil) != want {
			t.Errorf("%s: kept %v, want %v", id, err == nil, want)
		}
	}
}

// C9: an entry says which move the call that returned it made, and an
// entry read from disk says none.
func TestMovedIsTheCallsOwnMove(t *testing.T) {
	s, _ := newStore(t)
	e := add(t, s, Queued, 1)
	e, _ = s.Start(e.ID, "r1")
	if e.Moved == nil || e.Moved.From != Queued || e.Moved.To != Running {
		t.Fatalf("%+v", e.Moved)
	}
	e, _ = s.Cancel(e.ID) // running: a request, no move
	if e.Moved != nil {
		t.Fatalf("a cancel of a running entry reported a move: %+v", e.Moved)
	}
	if got, _ := s.Get(e.ID); got.Moved != nil {
		t.Fatal("an entry read from disk carried a move")
	}
}

// A retry does not let a task that never passed review into the queue:
// one whose runbook vanished while it waited in review goes back to
// review; a timed or approved one is queued.
func TestRetryKeepsTheReviewGate(t *testing.T) {
	s, _ := newStore(t)
	never := add(t, s, Review, 1)
	if _, err := s.Move(never.ID, []string{Review}, Failed, ReasonRunbookMissing, func(e *Entry) { e.MaxAttempts = e.Attempts }); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Retry(never.ID); err != nil || got.State != Review {
		t.Fatalf("%+v %v", got, err)
	}
	timed, _ := s.Add(New{Runbook: "r", State: Queued, MaxAttempts: 1, Timed: true})
	_, _ = s.Start(timed.ID, "r1")
	_, _ = s.Finish(timed.ID, false, "no_result")
	if got, err := s.Retry(timed.ID); err != nil || got.State != Queued {
		t.Fatalf("%+v %v", got, err)
	}
	// An approved one that failed goes back to the queue.
	approved := add(t, s, Review, 1)
	must := func(_ Entry, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Decide(approved.ID, Decision{Name: "operator", Approved: true}, "h1"))
	must(s.Start(approved.ID, "r2"))
	must(s.Finish(approved.ID, false, "no_result"))
	if got, err := s.Retry(approved.ID); err != nil || got.State != Queued {
		t.Fatalf("approved: %+v %v", got, err)
	}
	// One whose approval was cleared (its runbook changed) and that then
	// failed goes back to review.
	cleared := add(t, s, Review, 1)
	must(s.Decide(cleared.ID, Decision{Name: "operator", Approved: true}, "h1"))
	must(s.Move(cleared.ID, []string{Queued}, Review, ReasonRunbookChanged, func(e *Entry) { e.ApprovedHash = "" }))
	must(s.Move(cleared.ID, []string{Review}, Failed, ReasonRunbookMissing, func(e *Entry) { e.MaxAttempts = e.Attempts }))
	if got, err := s.Retry(cleared.ID); err != nil || got.State != Review {
		t.Fatalf("cleared: %+v %v", got, err)
	}
}

// The inputs of a call are kept beside the entry, private to the user,
// survive a retry and go with the entry (design §29.9).
func TestInputs(t *testing.T) {
	s, c := newStore(t)
	in := map[string]string{"issue": "123", "comment": "a <b> \"c\"\n"}
	e, err := s.Add(New{Runbook: "fix", Key: "external:a", State: Queued, Timed: true, MaxAttempts: 1, Inputs: in})
	if err != nil || !e.HasInputs {
		t.Fatalf("%+v %v", e, err)
	}
	p := filepath.Join(s.Dir, e.ID, inputsFile)
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if body, _ := s.Body(e.ID); body != "" {
		t.Fatalf("the inputs reached the body: %q", body)
	}
	if _, err := s.Start(e.ID, NewID(c.t)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(e.ID, false, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Retry(e.ID); err != nil {
		t.Fatal(err)
	}
	e, _ = s.Get(e.ID)
	if got, err := s.Inputs(e); err != nil || !maps.Equal(got, in) {
		t.Fatalf("%v %v", got, err)
	}
	// None is not an error, and does not read is not none.
	plain, _ := s.Add(New{Runbook: "fix", State: Queued, MaxAttempts: 1})
	if got, err := s.Inputs(plain); err != nil || got != nil || plain.HasInputs {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"", "{}", "[]", "{"} {
		if err := os.WriteFile(p, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Inputs(e); err == nil {
			t.Fatalf("%q was read", bad)
		}
	}
	if _, err := s.Cancel(e.ID); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(KeepFinished + time.Hour)
	if _, err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(s.Dir, e.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the entry was not removed")
	}
}

// An entry that could not be written leaves nothing behind.
func TestAFailedAddLeavesNoDirectory(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Add(New{Runbook: "fix", State: Queued, Inputs: map[string]string{"a": strings.Repeat("\x01", maxInputsBytes)}}); err == nil {
		t.Fatal("inputs past the bound were taken")
	}
	if ids, err := s.ids(); err != nil || len(ids) != 0 {
		t.Fatalf("%v %v", ids, err)
	}
}

// A key is found in an ended entry too, an entry that does not read is
// said rather than skipped, and what a crash left is neither.
func TestFindKeys(t *testing.T) {
	s, c := newStore(t)
	a, _ := s.Add(New{Runbook: "fix", Key: "external:a", State: Queued, Timed: true, MaxAttempts: 1})
	if _, err := s.Cancel(a.ID); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Minute)
	bad, _ := s.Add(New{Runbook: "fix", Key: "external:b", State: Queued, Timed: true, MaxAttempts: 1})
	if err := os.WriteFile(filepath.Join(s.Dir, bad.ID, entryFile), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	left, _ := s.Add(New{Runbook: "fix", Key: "external:c", State: Queued, Timed: true, MaxAttempts: 1})
	if err := os.Remove(filepath.Join(s.Dir, left.ID, entryFile)); err != nil {
		t.Fatal(err)
	}
	found, unread, err := s.FindKeys(map[string]bool{"external:a": true, "external:b": true, "external:c": true})
	if err != nil || len(found) != 1 || found["external:a"].ID != a.ID || len(unread) != 1 || unread[0] != bad.ID {
		t.Fatalf("%v %v %v", found, unread, err)
	}
	if !MadeSince(bad.ID, c.t) || MadeSince(bad.ID, c.t.Add(time.Second)) || MadeSince("x", c.t) {
		t.Fatal("MadeSince")
	}
}
