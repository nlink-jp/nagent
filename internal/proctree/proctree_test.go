package proctree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// spawn starts sh leading its own group, with a sleep in a second group
// of its own (as a shell command or an MCP server would be).
func spawn(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", `/usr/bin/perl -e 'setpgrp(0,0); sleep 60' & sleep 60`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	return cmd
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met in 5s")
}

func TestSnapshotKnowsThisProcess(t *testing.T) {
	tab, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	me := tab[os.Getpid()]
	if me.PID != os.Getpid() || me.PPID != os.Getppid() || me.Start.IsZero() || time.Since(me.Start) > time.Hour {
		t.Fatalf("%+v", me)
	}
	if !StartOf(os.Getpid()).Equal(me.Start) {
		t.Fatal("StartOf disagrees with the snapshot")
	}
}

func TestDescendantsAndKill(t *testing.T) {
	cmd := spawn(t)
	sh := cmd.Process.Pid
	var desc []Proc
	groups := map[int]bool{}
	// Until perl has made its own group: the two are listed before that.
	waitFor(t, func() bool {
		tab, _ := Snapshot()
		desc = tab.Descendants(sh)
		groups = map[int]bool{}
		for _, p := range desc {
			groups[p.PGID] = true
		}
		return len(desc) == 2 && len(groups) == 2
	})
	if len(groups) != 2 {
		t.Fatalf("want the sleep in a group of its own: %+v", desc)
	}
	tab, _ := Snapshot()
	all := append([]Proc{tab[sh]}, desc...)
	// A recorded start that is not the process's: nothing is sent.
	forged := make([]Proc, len(all))
	for i, p := range all {
		p.Start = p.Start.Add(-time.Second)
		forged[i] = p
	}
	if n := Kill(forged, syscall.SIGKILL); n != 0 {
		t.Fatalf("%d signals sent to processes whose start did not match", n)
	}
	if n := Kill(all, syscall.SIGKILL); n < 2 {
		t.Fatalf("%d signals sent", n)
	}
	_ = cmd.Wait()
	waitFor(t, func() bool {
		tab, _ := Snapshot()
		for _, p := range desc {
			if tab.Alive(p) {
				return false
			}
		}
		return true
	})
}

// A2: a backgrounded command outlives the shell that led its group.
// Recorded while the shell lived and merged after, it is still stopped
// through its group.
func TestAnOrphanInARecordedGroupIsStopped(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("/bin/sh", "-c", "/bin/sleep 61 & echo $! > "+pidFile+"; /bin/sleep 1; true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var orphanPID int
	waitFor(t, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		orphanPID, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})
	t.Cleanup(func() { _ = syscall.Kill(orphanPID, syscall.SIGKILL) })
	// Recorded while the shell lives, as the child's watcher does.
	tab, _ := Snapshot()
	seen := Merge(nil, tab.Descendants(os.Getpid()), tab)
	orphan := tab[orphanPID]
	_ = cmd.Wait() // the shell exits; the sleep is orphaned in its group
	tab, _ = Snapshot()
	seen = Merge(seen, tab.Descendants(os.Getpid()), tab)
	if !tab.Alive(orphan) || tab[orphanPID].PPID == cmd.Process.Pid {
		t.Fatalf("the sleep was not orphaned: %+v", tab[orphanPID])
	}
	found := false
	for _, p := range seen {
		found = found || (p.PID == orphan.PID && p.Start.Equal(orphan.Start))
	}
	if !found {
		t.Fatal("the merged record dropped the orphan")
	}
	if n := Kill(seen, syscall.SIGKILL); n == 0 {
		t.Fatal("nothing was signalled")
	}
	waitFor(t, func() bool { tab, _ := Snapshot(); return !tab.Alive(orphan) })
}

// A2: a whole group is reached through a recorded member that still
// runs, so a process it started after the last record — never recorded
// — is stopped too.
func TestTheGroupOfALiveRecordedMemberIsStopped(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("/bin/sh", "-c", "( sleep 1; /bin/sleep 63 & echo $! > "+pidFile+"; wait ) & sleep 0.3")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	tab, _ := Snapshot()
	seen := Merge(nil, tab.Descendants(os.Getpid()), tab) // before /bin/sleep 63 exists
	_ = cmd.Wait()
	var late int
	waitFor(t, func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		late, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})
	t.Cleanup(func() { _ = syscall.Kill(late, syscall.SIGKILL) })
	tab, _ = Snapshot()
	unrecorded := tab[late]
	for _, p := range seen {
		if p.PID == late {
			t.Fatal("the late process was recorded; the test needs it not to be")
		}
	}
	Kill(seen, syscall.SIGKILL)
	waitFor(t, func() bool { tab, _ := Snapshot(); return !tab.Alive(unrecorded) })
}
