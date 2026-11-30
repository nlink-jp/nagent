package session

import (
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
