package background

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"syscall"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/proctree"
)

// beforeRemove, when set (tests), runs between the stop and the check
// before removing.
var beforeRemove func(root *os.Root, name string)

// sweepLock is the lock file in the record directory: one sweep at a
// time.
const sweepLock = ".lock"

// Sweep stops what dead nagent processes left running, at the start of
// an interactive session (design §20.12, point for decision 4). For each
// record whose owner is gone — no such pid, or another start time — it
// stops every recorded job process whose start time still matches,
// checks again that the file is the same and still has no owner, and
// removes it. A record whose owner lives is another session's and is
// left alone. It works inside the opened directory and under a lock;
// another sweep holding the lock makes this one a no-op. The events
// name each job it sent a signal to.
func Sweep(dir string) ([]Event, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	lock, err := root.OpenFile(sweepLock, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, nil // another session is sweeping
	}
	d, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var events []Event
	var errs []error
	for _, name := range names {
		owner, tmp, ok := ownerOf(name)
		if !ok {
			continue
		}
		ev, err := sweepOne(root, name, owner, tmp)
		events = append(events, ev...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return events, errors.Join(errs...)
}

func ownerAlive(owner proctree.Proc) bool {
	t, err := proctree.Snapshot()
	if err != nil {
		return true // cannot tell: leave it
	}
	return t.Alive(owner)
}

func sweepOne(root *os.Root, name string, owner proctree.Proc, tmp bool) ([]Event, error) {
	if ownerAlive(owner) {
		return nil, nil
	}
	// Neither a link nor a file swapped in is read (os.Root alone
	// follows a link inside the root).
	raw, st, err := bounded.ReadRootFile(root, name, MaxRecordBytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	var events []Event
	if !tmp {
		var rec recordFile
		if err := json.Unmarshal(raw, &rec); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, j := range rec.Jobs {
			var procs []proctree.Proc
			if j.Leader != nil {
				procs = append(procs, *j.Leader)
			}
			procs = append(procs, j.Seen...)
			// A job that ended by itself after its owner died is not
			// reported as stopped.
			if proctree.Kill(procs, syscall.SIGKILL) > 0 {
				events = append(events, Event{Op: OpSwept, ID: j.ID, By: BySweep})
			}
		}
	}
	if beforeRemove != nil {
		beforeRemove(root, name)
	}
	// Again, before removing: the same file, and still no owner.
	again, err := root.Lstat(name)
	if err != nil || !os.SameFile(st, again) || ownerAlive(owner) {
		return events, err
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return events, err
	}
	return events, nil
}
