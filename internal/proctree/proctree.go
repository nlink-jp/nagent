// Package proctree reads the process table and stops what a process
// started (design §11.5, F4). A signal to a child's process group does
// not reach what the child started in groups of its own — MCP servers
// and hooks get their own group, shell commands their own session — and
// a shell command left running is what the per-run cap exists to stop
// (measurement M3b). Every kill is checked against the process's start
// time first, so a reused pid is never signalled.
package proctree

import (
	"sort"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Proc is one process as the kernel lists it.
type Proc struct {
	PID   int       `json:"pid"`
	PPID  int       `json:"ppid"`
	PGID  int       `json:"pgid"`
	Start time.Time `json:"start"`
}

// Table is a snapshot of the process table, by pid.
type Table map[int]Proc

// Snapshot reads every process.
func Snapshot() (Table, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	t := make(Table, len(procs))
	for _, p := range procs {
		pid := int(p.Proc.P_pid)
		t[pid] = Proc{
			PID: pid, PPID: int(p.Eproc.Ppid), PGID: int(p.Eproc.Pgid),
			Start: time.Unix(int64(p.Proc.P_starttime.Sec), int64(p.Proc.P_starttime.Usec)*1000).UTC(),
		}
	}
	return t, nil
}

// StartOf is pid's start time, or zero when it is not running.
func StartOf(pid int) time.Time {
	t, err := Snapshot()
	if err != nil {
		return time.Time{}
	}
	return t[pid].Start
}

// Descendants lists every process below root, root excluded, parents
// before children.
func (t Table) Descendants(root int) []Proc {
	kids := map[int][]int{}
	for pid, p := range t {
		if pid != p.PPID {
			kids[p.PPID] = append(kids[p.PPID], pid)
		}
	}
	var out []Proc
	queue := []int{root}
	seen := map[int]bool{root: true}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		ks := kids[p]
		sort.Ints(ks)
		for _, k := range ks {
			if !seen[k] {
				seen[k] = true
				out = append(out, t[k])
				queue = append(queue, k)
			}
		}
	}
	return out
}

// Alive reports whether p is running: same pid, same start time.
func (t Table) Alive(p Proc) bool {
	q, ok := t[p.PID]
	return ok && !p.Start.IsZero() && q.Start.Equal(p.Start)
}

// Kill signals what is still running of procs: a whole group when its
// leader is the one recorded, otherwise each recorded process that is
// still the same process. It returns how many signals were sent.
func Kill(procs []Proc, sig syscall.Signal) int {
	t, err := Snapshot()
	if err != nil {
		return 0
	}
	sent := 0
	groups := map[int]bool{}
	for _, p := range procs {
		if p.PGID <= 1 || groups[p.PGID] {
			continue
		}
		leader, ok := t[p.PGID]
		recorded := find(procs, p.PGID)
		if ok && recorded != nil && leader.Start.Equal(recorded.Start) && leader.PGID == p.PGID {
			if syscall.Kill(-p.PGID, sig) == nil {
				sent++
			}
			groups[p.PGID] = true
		}
	}
	for _, p := range procs {
		if groups[p.PGID] || !t.Alive(p) {
			continue
		}
		if syscall.Kill(p.PID, sig) == nil {
			sent++
		}
	}
	return sent
}

func find(procs []Proc, pid int) *Proc {
	for i := range procs {
		if procs[i].PID == pid {
			return &procs[i]
		}
	}
	return nil
}
