// Package proctree reads the process table and stops what a process
// started (design §11.5, F4). A signal to a child's process group does
// not reach what the child started in groups of its own — MCP servers
// and hooks get their own group, shell commands their own session — and
// a shell command left running is what the per-run cap exists to stop
// (measurement M3b). Every kill is checked against the process's start
// time first, so a reused pid is never signalled.
package proctree

import (
	"fmt"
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

// Kill signals what is still running of procs. A whole group is
// signalled through its recorded leader (the process whose pid is the
// group's id): while the leader is still that process, or after it has
// exited while the group still has a member — a group id is not reused
// while the group exists, so it is the group recorded, and a command the
// leader put in the background is reached (A2, C5). The caller's own
// group is never signalled whole. Every other recorded process is
// signalled on its own if it is still the same process. It returns how
// many signals were sent.
func Kill(procs []Proc, sig syscall.Signal) int {
	t, err := Snapshot()
	if err != nil {
		return 0
	}
	sent := 0
	groups := Groups(procs, t, syscall.Getpgrp())
	for g := range groups {
		if syscall.Kill(-g, sig) == nil {
			sent++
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

// Groups are the process groups Kill signals whole: each recorded
// leader's, while the leader is still that process or, after it has
// gone, while its group has a member — never the caller's own (self).
func Groups(procs []Proc, t Table, self int) map[int]bool {
	members := map[int]bool{}
	for _, p := range t {
		members[p.PGID] = true
	}
	groups := map[int]bool{}
	for _, p := range procs {
		if p.PID != p.PGID || p.PGID <= 1 || p.PGID == self || groups[p.PGID] || p.Start.IsZero() {
			continue
		}
		cur, ok := t[p.PID]
		switch {
		case ok && cur.Start.Equal(p.Start) && cur.PGID == p.PGID:
		case !ok && members[p.PGID]:
		default:
			continue
		}
		groups[p.PGID] = true
	}
	return groups
}

// Merge adds what a fresh look found to what was seen before. A record
// is kept while its process runs, and a group leader's while its group
// has a member: Kill reaches the group through it after the leader has
// gone (A2). Nothing else is kept (C3). Leaders come first, so a cap cuts
// the others.
func Merge(seen []Proc, now []Proc, t Table) []Proc {
	members := map[int]bool{}
	for _, p := range t {
		members[p.PGID] = true
	}
	key := func(p Proc) string { return fmt.Sprintf("%d@%d", p.PID, p.Start.UnixNano()) }
	have := map[string]bool{}
	var leaders, others []Proc
	add := func(p Proc) {
		if have[key(p)] {
			return
		}
		have[key(p)] = true
		if p.PID == p.PGID {
			leaders = append(leaders, p)
		} else {
			others = append(others, p)
		}
	}
	for _, p := range seen {
		_, present := t[p.PID]
		// A gone leader is kept while its group lives — unless its pid now
		// names another process, which leads a group of its own.
		if t.Alive(p) || (p.PID == p.PGID && !present && members[p.PGID]) {
			add(p)
		}
	}
	for _, p := range now {
		add(p)
	}
	return append(leaders, others...)
}
