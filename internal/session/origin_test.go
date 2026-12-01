package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"golang.org/x/sys/unix"
)

// record writes one transcript with a conversation, of the given origin,
// and sets its last-written time to at.
func record(t *testing.T, dir, project, origin string, at time.Time) string {
	t.Helper()
	open := Open
	if origin == OriginWorker {
		open = OpenWorker
	}
	l, err := open(dir, project)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Log(KindHeader, Header{Schema: SchemaVersion, Model: "m", Project: project, Origin: origin}); err != nil {
		t.Fatal(err)
	}
	if err := l.Log(KindMessage, llm.Message{Role: llm.RoleUser, Content: "q " + origin}); err != nil {
		t.Fatal(err)
	}
	path := l.Path()
	_ = l.Close()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return l.ID()
}

// Design §13.3: --continue's Latest takes the newest interactive session,
// passing over newer one-shot and worker ones; a header without origin
// (every transcript before v0.3.3) is interactive.
func TestLatestTakesTheNewestInteractiveSession(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	inter := record(t, dir, "/proj", "", now.Add(-3*time.Hour))
	record(t, dir, "/proj", OriginOneShot, now.Add(-2*time.Hour))
	record(t, dir, "/proj", OriginWorker, now.Add(-time.Hour))
	m, ok, more, _, err := Latest(dir, "/proj")
	if err != nil || !ok || more || m.ID != inter {
		t.Errorf("Latest = %s ok=%v more=%v err=%v, want the interactive %s", m.ID, ok, more, err, inter)
	}
}

// With only one-shot or only worker sessions, nothing is found, and the
// caller is told that others exist.
func TestLatestReportsOtherSessions(t *testing.T) {
	for _, origin := range []string{OriginOneShot, OriginWorker} {
		dir := t.TempDir()
		record(t, dir, "/proj", origin, time.Now())
		_, ok, _, others, err := Latest(dir, "/proj")
		if err != nil || ok || !others {
			t.Errorf("%s only: ok=%v others=%v err=%v, want not found with others", origin, ok, others, err)
		}
	}
	_, ok, _, others, _ := Latest(t.TempDir(), "/proj")
	if ok || others {
		t.Errorf("an empty directory: ok=%v others=%v", ok, others)
	}
}

// The listing is not filtered: one-shot transcripts are in it (nagent
// sessions and /learn read it); the worker's, kept apart, are not.
func TestListKeepsOneShotAndLeavesWorkerApart(t *testing.T) {
	dir := t.TempDir()
	one := record(t, dir, "/proj", OriginOneShot, time.Now())
	work := record(t, dir, "/proj", OriginWorker, time.Now())
	metas, _, err := List(dir, "/proj")
	if err != nil || len(metas) != 1 || metas[0].ID != one {
		t.Fatalf("List = %v (%v), want only the one-shot session", metas, err)
	}
	for _, project := range []string{"/proj", ""} {
		w, _, err := ListWorker(dir, project)
		if err != nil || len(w) != 1 || w[0].ID != work || w[0].Header.Origin != OriginWorker {
			t.Errorf("ListWorker(%q) = %v (%v), want the worker session", project, w, err)
		}
	}
}

// A worker child's transcript lives under WorkerSubdir, and resume by id,
// by prefix and the in-use probe find it there.
func TestWorkerTranscriptIsFoundWhereItLives(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenWorker(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if want := filepath.Join(projectSubdir(dir, "/proj"), WorkerSubdir); filepath.Dir(l.Path()) != want {
		t.Errorf("written in %s, want %s", filepath.Dir(l.Path()), want)
	}
	if _, err := Find(dir, "/proj", l.ID()); err != nil {
		t.Errorf("Find: %v", err)
	}
	if _, err := Find(dir, "/elsewhere", l.ID()); err != nil {
		t.Errorf("Find from another project: %v", err)
	}
	if m, err := FindByPrefix(dir, "/proj", l.ID()[:8]); err != nil || m.ID != l.ID() {
		t.Errorf("FindByPrefix = %v, %v", m.ID, err)
	}
	if m, err := FindByPrefix(dir, "/elsewhere", l.ID()[:8]); err != nil || m.ID != l.ID() {
		t.Errorf("FindByPrefix from another project = %v, %v", m.ID, err)
	}
	if !InUse(dir, "/proj", l.ID()) {
		t.Error("InUse does not see the open worker transcript")
	}
}

// Design §13.4: worker transcripts last written more than WorkerKeep ago
// are removed; a newer one, one a process holds, a link and a file not
// named as a session are left.
func TestPruneWorkerRemovesOnlyOldTranscripts(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := record(t, dir, "/proj", OriginWorker, now.Add(-WorkerKeep-time.Hour))
	fresh := record(t, dir, "/proj", OriginWorker, now.Add(-WorkerKeep+time.Hour))
	wd := filepath.Join(projectSubdir(dir, "/proj"), WorkerSubdir)
	// One held open by a running process, and old.
	heldLog, err := OpenWorker(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = heldLog.Close() }()
	if err := os.Chtimes(heldLog.Path(), now.Add(-2*WorkerKeep), now.Add(-2*WorkerKeep)); err != nil {
		t.Fatal(err)
	}
	// A link named like a session, and a file that is not one, both old.
	target := filepath.Join(t.TempDir(), "keep.jsonl")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(wd, NewID()+".jsonl")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	// The link itself old, so only the "never a link" rule keeps it.
	tv := unix.NsecToTimeval(now.Add(-2 * WorkerKeep).UnixNano())
	if err := unix.Lutimes(link, []unix.Timeval{tv, tv}); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(wd, "notes.txt")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{other} {
		if err := os.Chtimes(p, now.Add(-2*WorkerKeep), now.Add(-2*WorkerKeep)); err != nil {
			t.Fatal(err)
		}
	}
	n, err := PruneWorker(dir, "/proj", WorkerKeep, now)
	if err != nil || n != 1 {
		t.Errorf("PruneWorker removed %d (%v), want 1", n, err)
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	if exists(filepath.Join(wd, old+".jsonl")) {
		t.Error("the old transcript is still there")
	}
	for _, p := range []string{filepath.Join(wd, fresh+".jsonl"), heldLog.Path(), link, other, target} {
		if !exists(p) {
			t.Errorf("%s was removed", strings.TrimPrefix(p, dir))
		}
	}
	// A project with no worker directory has nothing to prune.
	if n, err := PruneWorker(dir, "/none", WorkerKeep, now); err != nil || n != 0 {
		t.Errorf("no worker directory: %d, %v", n, err)
	}
}

// A prefix shared by an interactive session and a worker child's is
// ambiguous, and said so: the worker's directory is searched with the
// project's own, not only as a fallback.
func TestPrefixSharedWithAWorkerSessionIsAmbiguous(t *testing.T) {
	dir := t.TempDir()
	project := "/proj"
	sub := projectSubdir(dir, project)
	if _, err := Open(dir, project); err != nil { // makes the directory and its marker
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sub, WorkerSubdir), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(sub, "aaaaaaaa-0000-4000-8000-000000000001.jsonl"),
		filepath.Join(sub, WorkerSubdir, "aaaaaaaa-0000-4000-8000-000000000002.jsonl"),
	} {
		if err := os.WriteFile(p, []byte(`{"kind":"session","data":{"project":"/proj"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if m, err := FindByPrefix(dir, project, "aaaaaaaa"); err == nil || !strings.Contains(err.Error(), "matches 2 sessions") {
		t.Errorf("FindByPrefix = %s, %v; want the two named ambiguous", m.ID, err)
	}
}

// writeOld creates an empty worker transcript last written at at.
func writeOld(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// Every entry is read: more old transcripts than ListCap are all
// removed in one sweep (pre-release review of v0.3.3, A-F1).
func TestPruneWorkerReadsPastTheListingCap(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenWorker(dir, "/proj"); err != nil { // the directory
		t.Fatal(err)
	}
	wd := filepath.Join(projectSubdir(dir, "/proj"), WorkerSubdir)
	old := time.Now().Add(-2 * WorkerKeep)
	n := ListCap + 500
	for i := 0; i < n; i++ {
		writeOld(t, filepath.Join(wd, fmt.Sprintf("00000000-0000-4000-8000-%012d.jsonl", i)), old)
	}
	got, err := PruneWorker(dir, "/proj", WorkerKeep, time.Now())
	if err != nil || got != n {
		t.Errorf("removed %d of %d (%v)", got, n, err)
	}
}

// A WorkerSubdir that is a link is not followed: the sweep removes
// nothing where it leads (A-F3).
func TestPruneWorkerDoesNotFollowALinkedWorkerDirectory(t *testing.T) {
	dir := t.TempDir()
	id := record(t, dir, "/proj", "", time.Now().Add(-2*WorkerKeep)) // an interactive one, old
	sub := projectSubdir(dir, "/proj")
	if err := os.Symlink(".", filepath.Join(sub, WorkerSubdir)); err != nil {
		t.Fatal(err)
	}
	if n, err := PruneWorker(dir, "/proj", WorkerKeep, time.Now()); err != nil || n != 0 {
		t.Errorf("PruneWorker through a link removed %d (%v)", n, err)
	}
	if _, err := os.Stat(filepath.Join(sub, id+".jsonl")); err != nil {
		t.Errorf("the interactive transcript is gone: %v", err)
	}
}

// A file replaced after it was judged is not removed: the sweep removes
// only the file it locked (A-F4).
func TestPruneWorkerRemovesOnlyTheFileItJudged(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenWorker(dir, "/proj"); err != nil {
		t.Fatal(err)
	}
	wd := filepath.Join(projectSubdir(dir, "/proj"), WorkerSubdir)
	name := NewID() + ".jsonl"
	writeOld(t, filepath.Join(wd, name), time.Now().Add(-2*WorkerKeep))
	pruneJudged = func(n string) {
		// A new file of the same name, written now, in its place.
		p := filepath.Join(wd, n)
		_ = os.Remove(p)
		_ = os.WriteFile(p, []byte("new"), 0o600)
	}
	defer func() { pruneJudged = nil }()
	if n, _ := PruneWorker(dir, "/proj", WorkerKeep, time.Now()); n != 0 {
		t.Errorf("removed %d, want the replacement kept", n)
	}
	if got, err := os.ReadFile(filepath.Join(wd, name)); err != nil || string(got) != "new" {
		t.Errorf("the replacement is gone (%q, %v)", got, err)
	}
}

// A resume whose transcript was removed between its open and its lock
// fails instead of writing into a file nobody can find (A-F4).
func TestReopenRefusesATranscriptRemovedUnderIt(t *testing.T) {
	dir := t.TempDir()
	id := record(t, dir, "/proj", OriginWorker, time.Now())
	reopenLocked = func(path string) { _ = os.Remove(path) }
	defer func() { reopenLocked = nil }()
	if l, err := Reopen(dir, "/proj", id); err == nil {
		_ = l.Close()
		t.Error("Reopen kept a transcript removed under it")
	}
}

// The project's own worker transcript is found even when the listing of
// every project is cut before it (A-F6).
func TestFindReachesTheOwnWorkerTranscriptPastTheCap(t *testing.T) {
	dir := t.TempDir()
	projects := filepath.Join(dir, "projects")
	for i := 0; i < ListCap+2000; i++ {
		if err := os.MkdirAll(filepath.Join(projects, fmt.Sprintf("-p-%05d", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A project whose directory the cut listing does not reach.
	f, err := os.Open(projects)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	first, _ := f.ReadDir(ListCap)
	_ = f.Close()
	for _, e := range first {
		seen[e.Name()] = true
	}
	project := ""
	for i := 0; i < ListCap+2000 && project == ""; i++ {
		p := fmt.Sprintf("/p/%05d", i)
		if !seen[filepath.Base(projectSubdir(dir, p))] {
			project = p
		}
	}
	if project == "" {
		t.Skip("every project directory fell inside the cut listing")
	}
	l, err := OpenWorker(dir, project)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	if seen[filepath.Base(projectSubdir(dir, project))] {
		t.Fatal("the chosen project is inside the cut listing")
	}
	if _, err := Find(dir, project, l.ID()); err != nil {
		t.Errorf("Find missed the project's own worker transcript: %v", err)
	}
}

// Only regular files are removed: a FIFO named as a session is left.
func TestPruneWorkerLeavesAFifo(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenWorker(dir, "/proj"); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(projectSubdir(dir, "/proj"), WorkerSubdir, NewID()+".jsonl")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * WorkerKeep)
	if err := os.Chtimes(fifo, old, old); err != nil {
		t.Fatal(err)
	}
	if n, _ := PruneWorker(dir, "/proj", WorkerKeep, time.Now()); n != 0 {
		t.Errorf("removed %d, want the FIFO left", n)
	}
	if _, err := os.Lstat(fifo); err != nil {
		t.Errorf("the FIFO is gone: %v", err)
	}
}

// A resume that wrote between the sweep's first look and its lock made
// the transcript new again: it is kept (pass 2, #2).
func TestPruneWorkerKeepsATranscriptWrittenAfterItWasJudged(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenWorker(dir, "/proj"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(projectSubdir(dir, "/proj"), WorkerSubdir, NewID()+".jsonl")
	writeOld(t, path, time.Now().Add(-2*WorkerKeep))
	pruneJudged = func(string) {
		// What a resume does: append, close; the inode stays the same.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("{}\n")
		_ = f.Close()
	}
	defer func() { pruneJudged = nil }()
	if n, _ := PruneWorker(dir, "/proj", WorkerKeep, time.Now()); n != 0 {
		t.Errorf("removed %d, want the freshly written transcript kept", n)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the transcript is gone: %v", err)
	}
}

// A transcript replaced by a link is refused with a message that says so
// (pass 2, #3).
func TestReopenRefusesALinkedTranscriptPlainly(t *testing.T) {
	dir := t.TempDir()
	id := record(t, dir, "/proj", "", time.Now())
	path := filepath.Join(projectSubdir(dir, "/proj"), id+".jsonl")
	moved := filepath.Join(t.TempDir(), id+".jsonl")
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, path); err != nil {
		t.Fatal(err)
	}
	l, err := Reopen(dir, "/proj", id)
	if err == nil {
		_ = l.Close()
		t.Fatal("resumed a transcript through a link")
	}
	if !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("error %q does not say it is a link", err)
	}
}
