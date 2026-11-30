package proctree

import (
	"os"
	"os/exec"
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
	waitFor(t, func() bool {
		tab, _ := Snapshot()
		desc = tab.Descendants(sh)
		return len(desc) == 2
	})
	groups := map[int]bool{}
	for _, p := range desc {
		groups[p.PGID] = true
	}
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
