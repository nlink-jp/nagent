package background

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/proctree"
)

// spawnLeader starts a sleep leading its own group, as a job's leader.
func spawnLeader(t *testing.T) proctree.Proc {
	t.Helper()
	cmd := exec.Command("/bin/sleep", uniqueSleep())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	go func() { _ = cmd.Wait() }() // reap it when the sweep kills it
	return procOf(t, cmd.Process.Pid)
}

// deadOwner is a nagent that is gone: a pid with a start time no live
// process has.
func deadOwner() proctree.Proc {
	return proctree.Proc{PID: os.Getpid(), Start: time.Unix(1_000_000, 0).UTC()}
}

func writeRecord(t *testing.T, dir string, owner proctree.Proc, jobs ...recordJob) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(recordFile{Owner: owner, Jobs: jobs})
	p := filepath.Join(dir, recordName(owner))
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSweepStopsWhatADeadOwnerLeft(t *testing.T) {
	dir := t.TempDir()
	live := spawnLeader(t)
	reused := spawnLeader(t)
	forged := reused
	forged.Start = forged.Start.Add(-time.Second) // the pid now belongs to someone else
	p := writeRecord(t, dir, deadOwner(),
		recordJob{ID: "j1", State: StateRunning, Leader: &live},
		recordJob{ID: "j2", State: StateRunning, Leader: &forged},
		recordJob{ID: "j3", State: StateStarting})
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	events, err := Sweep(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Only j1 was still running: the reused pid and the job that never
	// started are not reported as stopped.
	if len(events) != 1 || events[0] != (Event{Op: OpSwept, ID: "j1", By: BySweep}) {
		t.Fatalf("%+v", events)
	}
	waitUntil(t, func() bool { return !anyAlive([]proctree.Proc{live}) })
	if !anyAlive([]proctree.Proc{reused}) {
		t.Fatal("a process whose start time did not match was stopped")
	}
	for _, f := range []string{p, tmp} {
		if _, err := os.Lstat(f); !os.IsNotExist(err) {
			t.Fatalf("%s was not removed: %v", f, err)
		}
	}
}

func TestSweepLeavesALiveOwnersRecord(t *testing.T) {
	dir := t.TempDir()
	job := spawnLeader(t)
	me := procOf(t, os.Getpid())
	p := writeRecord(t, dir, proctree.Proc{PID: me.PID, Start: me.Start}, recordJob{ID: "j1", State: StateRunning, Leader: &job})
	events, err := Sweep(dir)
	if err != nil || len(events) != 0 {
		t.Fatalf("%+v %v", events, err)
	}
	if !anyAlive([]proctree.Proc{job}) {
		t.Fatal("another session's job was stopped")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}

func TestSweepRefusesLinksAndLargeFiles(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(outside, []byte(`{"jobs":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, recordName(deadOwner()))
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	other := deadOwner()
	other.PID++
	big := filepath.Join(dir, recordName(other))
	if err := os.WriteFile(big, []byte(`{"jobs":[],"pad":"`+strings.Repeat("x", MaxRecordBytes)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Sweep(dir)
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("the link was removed")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("the link's target was touched")
	}
	if _, err := os.Stat(big); err != nil {
		t.Fatal("the oversized record was removed unread")
	}
}

func TestSweepWaitsForNoOne(t *testing.T) {
	if ev, err := Sweep(filepath.Join(t.TempDir(), "missing")); ev != nil || err != nil {
		t.Fatalf("%v %v", ev, err)
	}
	dir := t.TempDir()
	live := spawnLeader(t)
	p := writeRecord(t, dir, deadOwner(), recordJob{ID: "j1", State: StateRunning, Leader: &live})
	lock, err := os.OpenFile(filepath.Join(dir, sweepLock), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if ev, err := Sweep(dir); ev != nil || err != nil {
		t.Fatalf("%v %v", ev, err)
	}
	if _, err := os.Stat(p); err != nil || !anyAlive([]proctree.Proc{live}) {
		t.Fatal("swept under another sweep's lock")
	}
}

func TestOwnerOf(t *testing.T) {
	o := proctree.Proc{PID: 42, Start: time.Unix(1700000000, 123456000).UTC()}
	got, tmp, ok := ownerOf(recordName(o))
	if !ok || tmp || got.PID != 42 || !got.Start.Equal(o.Start) {
		t.Fatalf("%+v %v %v", got, tmp, ok)
	}
	if _, tmp, ok := ownerOf(recordName(o) + ".tmp"); !ok || !tmp {
		t.Fatal("tmp")
	}
	for _, bad := range []string{".lock", "0-1.json", "a-1.json", "1-1.json.bak", "../1-1.json"} {
		if _, _, ok := ownerOf(bad); ok {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestSweepFollowsNoLinkInsideTheDirectory(t *testing.T) {
	dir := t.TempDir()
	live := spawnLeader(t)
	other := deadOwner()
	other.PID += 7
	target := writeRecord(t, dir, other, recordJob{ID: "j1", State: StateRunning, Leader: &live})
	// The target's name is no record's, so only the link leads to it.
	moved := filepath.Join(dir, "elsewhere.dat")
	if err := os.Rename(target, moved); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, recordName(deadOwner()))
	if err := os.Symlink("elsewhere.dat", link); err != nil {
		t.Fatal(err)
	}
	if _, err := Sweep(dir); err == nil {
		t.Fatal("a link was read as a record")
	}
	if !anyAlive([]proctree.Proc{live}) {
		t.Fatal("the job a link pointed at was stopped")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("the link was removed")
	}
}

func TestSweepChecksAgainBeforeRemoving(t *testing.T) {
	dir := t.TempDir()
	p := writeRecord(t, dir, deadOwner())
	beforeRemove = func(root *os.Root, name string) {
		// Another file takes the name between the read and the removal.
		_ = root.Remove(name)
		_ = root.WriteFile(name, []byte(`{"jobs":[]}`), 0o600)
	}
	defer func() { beforeRemove = nil }()
	if _, err := Sweep(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("a file the sweep never read was removed")
	}
}
