package runbook

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func (f *fixture) raw(name string) []byte {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.set, name))
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func (f *fixture) text(s string) []byte { return []byte(strings.ReplaceAll(s, "PROJ", f.proj)) }

func summary(s *Set) map[string]string {
	out := map[string]string{}
	for _, r := range s.Runbooks {
		out[r.Name] = r.Hash
	}
	return out
}

// An overlay of overwrite, add and remove gives what writing the same to
// disk and loading gives (design §12.11).
func TestLoadWithIsLoadAfterTheWrite(t *testing.T) {
	f := newFixture(t)
	f.write("find.md", discoveryWith(`can = ["read_project"]`))
	f.write("label.md", taskWith(`can = ["read_project"]`))
	f.write("tidy.md", idle())
	ov := Overlay{Runbooks: map[string][]byte{
		"label": f.text(taskWith(`can = ["read_project", "use_skills"]`)),
		"fix":   f.text(taskWith(`can = ["edit_project"]`)),
		"tidy":  nil,
	}}
	with, err := LoadWith(f.set, f.canEnv(), ov)
	if err != nil {
		t.Fatal(err)
	}
	f.write("label.md", string(ov.Runbooks["label"]))
	f.write("fix.md", string(ov.Runbooks["fix"]))
	if err := os.Remove(filepath.Join(f.set, "tidy.md")); err != nil {
		t.Fatal(err)
	}
	after := f.mustLoadCan()
	if !reflect.DeepEqual(summary(with), summary(after)) || with.Fingerprint != after.Fingerprint {
		t.Fatalf("overlay %v\nafter %v", summary(with), summary(after))
	}
	// The whole-set checks apply: removing a runbook a discovery feeds.
	if _, err := LoadWith(f.set, f.canEnv(), Overlay{Runbooks: map[string][]byte{"label": nil}}); err == nil || !strings.Contains(err.Error(), `feeds names "label"`) {
		t.Fatalf("got %v", err)
	}
}

// A set the first save creates is judged where it will be.
func TestLoadWithANewSet(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.root, "new")
	ov := Overlay{SetTOML: SetTOML(1000, 5), Runbooks: map[string][]byte{"label": f.text(taskWith(`can = ["read_project"]`))}}
	set, err := LoadWith(dir, f.canEnv(), ov)
	if err != nil || len(set.Runbooks) != 1 || set.Dir != dir {
		t.Fatalf("%v %+v", err, set)
	}
	if _, err := LoadWith(dir, f.canEnv(), Overlay{Runbooks: ov.Runbooks}); err == nil {
		t.Fatal("a new set without set.toml loaded")
	}
}

func TestApplyCreatesTheSet(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.root, "new")
	body := f.text(taskWith(`can = ["read_project"]`))
	set, err := Apply(dir, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(1000, 5), Runbooks: map[string][]byte{"label": body}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"": 0o700, "label.md": 0o600, SetFile: 0o600} {
		st, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || st.Mode().Perm() != mode {
			t.Fatalf("%q: %v %v", name, st.Mode(), err)
		}
	}
	got, err := Load(dir, f.canEnv())
	if err != nil || got.Fingerprint != set.Fingerprint {
		t.Fatalf("%v %s %s", err, got.Fingerprint, set.Fingerprint)
	}
}

// Nothing is written unless the version on disk is the one shown, the
// power is the one shown, and the whole set after the change is valid.
func TestApplyComparesAndChecksFirst(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	old := f.raw("label.md")
	next := f.text(taskWith(`can = ["read_project", "use_skills"]`))
	change := func(w Write) error {
		w.Runbooks = map[string][]byte{"label": next}
		_, err := Apply(f.set, f.canEnv(), w)
		return err
	}
	if err := change(Write{Prev: map[string]string{"label": RawHash([]byte("another"))}}); !errors.Is(err, ErrChanged) {
		t.Fatalf("a changed version on disk: %v", err)
	}
	if err := change(Write{Prev: map[string]string{"label": ""}}); !errors.Is(err, ErrChanged) {
		t.Fatalf("shown as new, but it exists: %v", err)
	}
	if err := change(Write{Prev: map[string]string{"label": RawHash(old)}, Want: map[string]string{"label": "other"}}); !errors.Is(err, ErrChanged) {
		t.Fatalf("power not as shown: %v", err)
	}
	broken := f.text(taskWith(`can = ["read_everything"]`))
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": broken}}, Prev: map[string]string{"label": RawHash(old)}}); err == nil {
		t.Fatal("a set the change breaks was written")
	}
	if !reflect.DeepEqual(f.raw("label.md"), old) {
		t.Fatal("a refused change wrote")
	}
	if _, err := os.Lstat(filepath.Join(f.set, HistoryDir)); err == nil {
		t.Fatal("a refused change kept a version")
	}
	if err := change(Write{Prev: map[string]string{"label": RawHash(old)}}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.raw("label.md"), next) {
		t.Fatal("not written")
	}
}

// Two saves of the same shown version do not both land (G6).
func TestApplyTwoAtOnce(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	prev := RawHash(f.raw("label.md"))
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := f.text(taskWith(`can = ["read_project"]`) + strings.Repeat("x", i+1))
			_, errs[i] = Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": body}}, Prev: map[string]string{"label": prev}})
		}(i)
	}
	wg.Wait()
	landed := 0
	for _, err := range errs {
		if err == nil {
			landed++
		} else if !errors.Is(err, ErrChanged) {
			t.Fatal(err)
		}
	}
	if landed != 1 {
		t.Fatalf("%d saves landed", landed)
	}
}

// The earlier version is kept before it is replaced or removed; the last
// KeepVersions stay, and only the writer's names are pruned (G6, G12).
func TestApplyKeepsEarlierVersions(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	hist := filepath.Join(f.set, HistoryDir, "label")
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var bodies [][]byte
	for i := 0; i < KeepVersions+2; i++ {
		prev := f.raw("label.md")
		bodies = append(bodies, prev)
		next := f.text(taskWith(`can = ["read_project"]`) + strings.Repeat("v", i+1))
		if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": next}}, Prev: map[string]string{"label": RawHash(prev)}, Now: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			// A file of another shape is never pruned.
			if err := os.WriteFile(filepath.Join(hist, "notes.md"), []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	vs, err := History(f.set, "", "label")
	if err != nil || len(vs) != KeepVersions {
		t.Fatalf("%d versions, %v", len(vs), err)
	}
	if _, err := os.Stat(filepath.Join(hist, "notes.md")); err != nil {
		t.Fatal("a file of another shape was pruned")
	}
	newest, err := ReadVersion(f.set, "", "label", 1, 0)
	if err != nil || !reflect.DeepEqual(newest, bodies[len(bodies)-1]) {
		t.Fatalf("newest kept %q, %v", newest, err)
	}
	oldest, _ := ReadVersion(f.set, "", "label", KeepVersions, 0)
	if !reflect.DeepEqual(oldest, bodies[2]) {
		t.Fatalf("oldest kept %q", oldest)
	}
	if _, err := ReadVersion(f.set, "", "label", KeepVersions+1, 0); err == nil {
		t.Fatal("a number past the listing was read")
	}
	// The set still loads: .history is neither read nor counted.
	if s := f.mustLoadCan(); s.Skipped != 0 || len(s.Runbooks) != 1 {
		t.Fatalf("%+v", s)
	}
}

// Removing copies first; the last runbook can be removed (G12).
func TestApplyRemoves(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	prev := f.raw("label.md")
	set, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": nil}}, Prev: map[string]string{"label": RawHash(prev)}})
	if err != nil || len(set.Runbooks) != 0 {
		t.Fatalf("%v %+v", err, set)
	}
	if _, err := os.Lstat(filepath.Join(f.set, "label.md")); err == nil {
		t.Fatal("not removed")
	}
	if kept, err := ReadVersion(f.set, "", "label", 1, 0); err != nil || !reflect.DeepEqual(kept, prev) {
		t.Fatalf("not kept: %v", err)
	}
}

// An earlier version that is a link, another mode or another user's is
// not read (G12).
func TestReadVersionRefusesTamperedFiles(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	prev := f.raw("label.md")
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": nil}}, Prev: map[string]string{"label": RawHash(prev)}}); err != nil {
		t.Fatal(err)
	}
	vs, _ := History(f.set, "", "label")
	p := filepath.Join(f.set, HistoryDir, "label", vs[0].file)
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadVersion(f.set, "", "label", 1, 0); err == nil || !strings.Contains(err.Error(), "mode 600") {
		t.Fatalf("mode: %v", err)
	}
	_ = os.Chmod(p, 0o600)
	if _, err := ReadVersion(f.set, "", "label", 1, os.Getuid()+1); err == nil || !strings.Contains(err.Error(), "owned") {
		t.Fatalf("owner: %v", err)
	}
	secret := filepath.Join(f.root, "secret")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, p); err != nil {
		t.Fatal(err)
	}
	if vs, _ := History(f.set, "", "label"); len(vs) != 0 {
		t.Fatal("a link was listed as a version")
	}
	if _, err := History(f.set, "", "../x"); err == nil {
		t.Fatal("a path was taken for a name")
	}
}

func TestSetEnabledRoundTrips(t *testing.T) {
	for _, src := range []string{
		taskWith(`can = ["read_project"]`), // ends in [done]
		"+++\ndescription = \"x\"\n+++\nbody\n",
		"+++\n+++\nbody\n",
	} {
		off, err := SetEnabled([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		head, _, _ := SplitHead(off)
		if !strings.HasPrefix(head, enabledLine+"\n") {
			t.Fatalf("not the head's first line: %q", off)
		}
		again, _ := SetEnabled(off, false)
		if string(again) != string(off) {
			t.Fatal("disabling twice changed the bytes")
		}
		on, _ := SetEnabled(off, true)
		if string(on) != src {
			t.Fatalf("enable → disable → enable changed the bytes:\n%q\n%q", src, on)
		}
	}
	// A root enabled line written by hand is turned, not doubled.
	hand := "+++\nenabled = true\nkind = \"task\"\n[done]\ncriteria = \"x\"\n+++\nb\n"
	off, _ := SetEnabled([]byte(hand), false)
	if strings.Count(string(off), "enabled") != 1 || !strings.Contains(string(off), enabledLine) {
		t.Fatalf("%q", off)
	}
	// One under a table is that table's, and left alone.
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	off, _ = SetEnabled(f.raw("label.md"), false)
	f.write("label.md", string(off))
	if rb, _ := f.mustLoadCan().Find("label"); !rb.Disabled {
		t.Fatal("not disabled after SetEnabled")
	}
}

// Load holds the set's lock shared: it waits for a writer (G6).
func TestLoadWaitsForAWriter(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	lock, err := os.OpenFile(filepath.Join(f.set, LockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := f.loadCan(); done <- err }()
	select {
	case <-done:
		t.Fatal("Load read while a writer held the lock")
	case <-time.After(150 * time.Millisecond):
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Load did not go on after the writer let go")
	}
}

// A budget change compares set.toml with the version shown.
func TestApplyComparesSetTOML(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	shown := RawHash(f.raw(SetFile))
	f.write(SetFile, string(SetTOML(5, 5)))
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(9, 9)}, PrevSet: shown}); !errors.Is(err, ErrChanged) {
		t.Fatalf("got %v", err)
	}
	if string(f.raw(SetFile)) != string(SetTOML(5, 5)) {
		t.Fatal("written")
	}
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(9, 9)}, PrevSet: RawHash(SetTOML(5, 5))}); err != nil {
		t.Fatal(err)
	}
	if s := f.mustLoadCan(); s.Decl.Budget.DailyTokens != 9 || s.Decl.Budget.DailyRuns != 9 {
		t.Fatalf("%+v", s.Decl)
	}
}

// A line inside a multi-line string is not the head's key, line endings
// are kept, and a hand-written "enabled = true" is left to mean what it
// says (pre-release pass 1, #1, #5).
func TestSetEnabledEdges(t *testing.T) {
	multi := "+++\nkind = \"task\"\ndescription = \"\"\"labels issues\nenabled = true\n\"\"\"\n+++\nb\n"
	off, err := SetEnabled([]byte(multi), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(off), "+++\nenabled = false\nkind") || !strings.Contains(string(off), "labels issues\nenabled = true\n") {
		t.Fatalf("the string's text was taken for the key: %q", off)
	}
	lit := "+++\ndescription = '''x\nenabled = true\n'''\n+++\nb\n"
	if off, _ := SetEnabled([]byte(lit), false); !strings.HasPrefix(string(off), "+++\nenabled = false\n") {
		t.Fatalf("%q", off)
	}
	crlf := "+++\r\nkind = \"task\"\r\n[done]\r\ncriteria = \"x\"\r\n+++\r\nbody\r\n"
	off, _ = SetEnabled([]byte(crlf), false)
	if string(off) != "+++\r\nenabled = false\r\nkind = \"task\"\r\n[done]\r\ncriteria = \"x\"\r\n+++\r\nbody\r\n" {
		t.Fatalf("%q", off)
	}
	if on, _ := SetEnabled(off, true); string(on) != crlf {
		t.Fatalf("CRLF did not round-trip: %q", on)
	}
	yes := "+++\nenabled = true\nkind = \"task\"\n+++\nb\n"
	if on, _ := SetEnabled([]byte(yes), true); string(on) != yes {
		t.Fatalf("enabling an enabled runbook changed it: %q", on)
	}
}

// A save whose time was read before another's still lists after the
// version it replaced (pre-release pass 1, #6).
func TestEarlierVersionsKeepTheirOrder(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	late := time.Date(2026, 12, 1, 10, 0, 1, 0, time.UTC)
	early := late.Add(-time.Second)
	first := f.raw("label.md")
	second := f.text(taskWith(`can = ["read_project"]`) + "two")
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": second}}, Prev: map[string]string{"label": RawHash(first)}, Now: late}); err != nil {
		t.Fatal(err)
	}
	third := f.text(taskWith(`can = ["read_project"]`) + "three")
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": third}}, Prev: map[string]string{"label": RawHash(second)}, Now: early}); err != nil {
		t.Fatal(err)
	}
	newest, _ := ReadVersion(f.set, "", "label", 1, 0)
	if string(newest) != string(second) {
		t.Fatalf("the newest earlier version is %q", newest)
	}
}

// set.toml is written before the runbook: a new set never holds a runbook
// without its set.toml (pre-release pass 1, #8).
func TestApplyWritesSetTOMLFirst(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.root, "new")
	saved := replaceRunbook
	replaceRunbook = func(*os.Root, string, []byte) error { return errors.New("the disk is full") }
	t.Cleanup(func() { replaceRunbook = saved })
	_, err := Apply(dir, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(1000, 5), Runbooks: map[string][]byte{"label": f.text(taskWith(`can = ["read_project"]`))}}})
	if err == nil {
		t.Fatal("a write into a directory succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, SetFile)); err != nil {
		t.Fatalf("set.toml was not written first: %v", err)
	}
}

// The earlier version is copied before the new one replaces it: when the
// copy fails, the runbook on disk is left as it was (§12.6, G6).
func TestApplyKeepsTheRunbookWhenTheCopyFails(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	old := f.raw("label.md")
	f.write(HistoryDir, "not a directory")
	_, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": f.text(taskWith(`can = ["edit_project"]`))}}, Prev: map[string]string{"label": RawHash(old)}})
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("got %v", err)
	}
	if string(f.raw("label.md")) != string(old) {
		t.Fatal("the runbook was replaced although its earlier version was not kept")
	}
}

// A lock held past LockWait fails the load and the write instead of
// waiting without end (pre-release pass 1, #2).
func TestTheSetsLockIsWaitedOnForABoundedTime(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	saved := LockWait
	LockWait = 200 * time.Millisecond
	t.Cleanup(func() { LockWait = saved })
	lock, err := os.OpenFile(filepath.Join(f.set, LockFile), os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	// A read-only descriptor can hold an exclusive lock.
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := f.loadCan(); !errors.Is(err, ErrLocked) {
		t.Fatalf("load: %v", err)
	}
	old := f.raw("label.md")
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": nil}}, Prev: map[string]string{"label": RawHash(old)}}); !errors.Is(err, ErrLocked) {
		t.Fatalf("apply: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("waited %s", d)
	}
	if string(f.raw("label.md")) != string(old) {
		t.Fatal("written under another's lock")
	}
}

// A file system without flock: the set is still read, unlocked, as
// before the wait was bounded; it is not written (pre-release pass 2, #5).
func TestASetWithoutLocks(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	f.write(LockFile, "")
	saved := flock
	t.Cleanup(func() { flock = saved })
	for _, errno := range []syscall.Errno{syscall.ENOTSUP, syscall.ENOLCK, syscall.EOPNOTSUPP} {
		flock = func(int, int) error { return errno }
		if _, err := f.loadCan(); err != nil {
			t.Fatalf("%v: a set on a volume without locks did not load: %v", errno, err)
		}
	}
	old := f.raw("label.md")
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": nil}}, Prev: map[string]string{"label": RawHash(old)}}); err == nil {
		t.Fatal("written without the lock")
	}
}

// A runbook that is a link to another file of the set is not read as
// that file: os.Root follows a link inside the root even under
// O_NOFOLLOW, so the store looks before it opens.
func TestApplyFollowsNoLinkInsideTheSet(t *testing.T) {
	f := newFixture(t)
	f.write("other.md", taskWith(`can = ["read_project"]`))
	other := f.raw("other.md")
	if err := os.Symlink("other.md", filepath.Join(f.set, "label.md")); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": nil}}, Prev: map[string]string{"label": RawHash(other)}})
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(f.set, "other.md")); err != nil {
		t.Fatal("the link's target was removed")
	}
}
