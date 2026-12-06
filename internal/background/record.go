package background

// The record of running jobs (design §20.12). macOS cannot tell a child
// that its parent died, so a nagent killed outright leaves its jobs
// running. Each session process keeps a file naming itself and its
// running jobs — every pid with its start time — in the state
// directory, where the model's lanes cannot write (design §12.7), and
// the next interactive session stops what a dead owner left (Sweep).
//
// The directory is reached only through an os.Root on it, the file is
// read without following a link and with a size cap, and a rewrite
// replaces it from a temporary file.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/nlink-jp/nagent/internal/proctree"
)

// MaxRecordBytes caps a record file.
const MaxRecordBytes = 64 << 10

type recordFile struct {
	Owner proctree.Proc `json:"owner"`
	Jobs  []recordJob   `json:"jobs"`
}

type recordJob struct {
	ID     string          `json:"id"`
	State  string          `json:"state"`
	Leader *proctree.Proc  `json:"leader,omitempty"`
	Seen   []proctree.Proc `json:"seen,omitempty"`
}

// recordName is the owner's file: fixed by the nagent process, so it
// stays the same file when /clear changes the session id.
func recordName(owner proctree.Proc) string {
	return fmt.Sprintf("%d-%d.json", owner.PID, owner.Start.UnixNano())
}

var recordNameRe = regexp.MustCompile(`^([0-9]+)-([0-9]+)\.json(\.tmp)?$`)

// ownerOf reads the owner a record's name gives.
func ownerOf(name string) (proctree.Proc, bool, bool) {
	m := recordNameRe.FindStringSubmatch(name)
	if m == nil {
		return proctree.Proc{}, false, false
	}
	pid, err1 := strconv.Atoi(m[1])
	ns, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil || pid <= 0 {
		return proctree.Proc{}, false, false
	}
	return proctree.Proc{PID: pid, Start: time.Unix(0, ns).UTC()}, m[3] != "", true
}

type recorder struct {
	dir string

	mu    sync.Mutex
	root  *os.Root
	owner proctree.Proc
	name  string
	last  []byte
	off   bool
}

func newRecorder(dir string) *recorder { return &recorder{dir: dir, off: dir == ""} }

// open makes the directory and learns this process's start time, once.
func (r *recorder) open() bool {
	if r.off {
		return false
	}
	if r.root != nil {
		return true
	}
	t, err := proctree.Snapshot()
	if err != nil {
		r.off = true
		return false
	}
	me, ok := t[os.Getpid()]
	if !ok || me.Start.IsZero() {
		r.off = true
		return false
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		r.off = true
		return false
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		r.off = true
		return false
	}
	r.root, r.owner, r.name = root, proctree.Proc{PID: me.PID, Start: me.Start}, recordName(me)
	return true
}

// saveRecord writes the running jobs, or removes the file when none
// runs. The lock is the recorder's, taken before the Manager's, so two
// writes never land out of order.
func (m *Manager) saveRecord() {
	r := m.rec
	r.mu.Lock()
	defer r.mu.Unlock()
	m.mu.Lock()
	var jobs []recordJob
	for _, j := range m.jobs {
		if j.state != StateRunning && j.state != StateStarting {
			continue
		}
		rj := recordJob{ID: j.id, State: j.state, Seen: append([]proctree.Proc(nil), j.seen...)}
		if j.leader.PID > 0 {
			l := j.leader
			rj.Leader = &l
		}
		jobs = append(jobs, rj)
	}
	m.mu.Unlock()
	if len(jobs) == 0 {
		r.removeLocked()
		return
	}
	if !r.open() {
		return
	}
	b, ok := encodeRecord(recordFile{Owner: r.owner, Jobs: jobs})
	if !ok || bytes.Equal(b, r.last) {
		return
	}
	if err := writeReplace(r.root, r.name, b); err == nil {
		r.last = b
	}
}

// encodeRecord fits the record under the cap by halving the recorded
// descendants until it does; leaders are kept.
func encodeRecord(f recordFile) ([]byte, bool) {
	for {
		b, err := json.Marshal(f)
		if err != nil {
			return nil, false
		}
		if len(b) <= MaxRecordBytes {
			return b, true
		}
		cut := false
		for i := range f.Jobs {
			if n := len(f.Jobs[i].Seen); n > 0 {
				f.Jobs[i].Seen = f.Jobs[i].Seen[:n/2]
				cut = true
			}
		}
		if !cut {
			return nil, false
		}
	}
}

func writeReplace(root *os.Root, name string, b []byte) error {
	tmp := name + ".tmp"
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = root.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return root.Rename(tmp, name)
}

func (r *recorder) removeLocked() {
	if r.root == nil || r.last == nil {
		return
	}
	if err := r.root.Remove(r.name); err == nil || errors.Is(err, os.ErrNotExist) {
		r.last = nil
	}
}

// remove deletes the record and closes the directory: the session ended.
func (r *recorder) remove() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removeLocked()
	if r.root != nil {
		_ = r.root.Close()
		r.root = nil
	}
	r.off = true
}
