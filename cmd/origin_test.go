package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/spf13/cobra"
)

// Design §13.2: a worker's child, then a one-shot run, then interactive.
// The worker's child runs on the one-shot path too, so it is tested first.
func TestSessionOrigin(t *testing.T) {
	w := newWorkerChild(worker.Spec{}, t.TempDir())
	for _, c := range []struct {
		fl   runFlags
		want string
	}{
		{runFlags{}, ""},
		{runFlags{prompt: "do it"}, session.OriginOneShot},
		{runFlags{prompt: "do it", worker: w}, session.OriginWorker},
	} {
		if got := sessionOrigin(c.fl); got != c.want {
			t.Errorf("sessionOrigin(%+v) = %q, want %q", c.fl, got, c.want)
		}
	}
}

// seedOrigin records a transcript with a conversation, of the given
// origin, last written at at.
func seedOrigin(t *testing.T, dir, project, origin string, at time.Time) (id, path string) {
	t.Helper()
	lg, err := openSessionLog(dir, "", project, "m", "global", "v0.0.0-test", origin, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.Log(session.KindMessage, llm.Message{Role: llm.RoleUser, Content: "q " + origin}); err != nil {
		t.Fatal(err)
	}
	id, path = lg.ID(), lg.Path()
	_ = lg.Close()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return id, path
}

// The header carries the origin, and a worker child's transcript is
// written apart (design §13.2, §13.4).
func TestOpenSessionLogRecordsTheOrigin(t *testing.T) {
	dir := t.TempDir()
	for _, origin := range []string{"", session.OriginOneShot, session.OriginWorker} {
		_, path := seedOrigin(t, dir, "/proj", origin, time.Now())
		_, header, _, err := session.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if header.Origin != origin {
			t.Errorf("origin %q: header says %q", origin, header.Origin)
		}
		if inWorker := filepath.Base(filepath.Dir(path)) == session.WorkerSubdir; inWorker != (origin == session.OriginWorker) {
			t.Errorf("origin %q written in %s", origin, filepath.Dir(path))
		}
	}
}

// A resume keeps the header of the run that began the transcript, and
// its resumed record names the resuming run's origin (design §13.2).
func TestResumeKeepsTheOriginAndNamesTheResumingRun(t *testing.T) {
	dir := t.TempDir()
	id, path := seedOrigin(t, dir, "/proj", session.OriginWorker, time.Now())
	lg, err := openSessionLog(dir, id, "/proj", "m", "global", "v0.0.0-test", "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = lg.Close()
	_, header, _, err := session.Load(path)
	if err != nil || header.Origin != session.OriginWorker {
		t.Errorf("after an interactive resume the header says %q (%v), want worker", header.Origin, err)
	}
	var resumedBy string
	_ = session.Scan(path, func(kind string, _ time.Time, data json.RawMessage) error {
		if kind == session.KindResumed {
			var r map[string]string
			_ = json.Unmarshal(data, &r)
			resumedBy = r["origin"]
		}
		return nil
	})
	if resumedBy != "interactive" {
		t.Errorf("the resumed record names %q, want interactive", resumedBy)
	}
}

// A worker child opening its transcript sweeps its project's worker
// transcripts past 90 days (design §13.4).
func TestWorkerOpenPrunesOldTranscripts(t *testing.T) {
	dir := t.TempDir()
	_, old := seedOrigin(t, dir, "/proj", session.OriginWorker, time.Now().Add(-session.WorkerKeep-time.Hour))
	_, fresh := seedOrigin(t, dir, "/proj", session.OriginWorker, time.Now())
	if _, err := os.Stat(old); err == nil {
		t.Error("the old worker transcript survived the next worker child's open")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("the new one is gone: %v", err)
	}
	// An interactive open sweeps nothing.
	_, old2 := seedOrigin(t, dir, "/proj", session.OriginWorker, time.Now().Add(-session.WorkerKeep-time.Hour))
	seedOrigin(t, dir, "/proj", "", time.Now())
	if _, err := os.Stat(old2); err != nil {
		t.Error("an interactive open removed a worker transcript")
	}
}

// --continue resumes the newest interactive session, passing over newer
// one-shot and worker ones (design §13.3).
func TestContinueSkipsOneShotAndWorkerSessions(t *testing.T) {
	dir := sessionsDir(t)
	now := time.Now()
	inter, _ := seedOrigin(t, dir, "/proj", "", now.Add(-3*time.Hour))
	seedOrigin(t, dir, "/proj", session.OriginOneShot, now.Add(-2*time.Hour))
	seedOrigin(t, dir, "/proj", session.OriginWorker, now.Add(-time.Hour))
	meta, err := resolveResume(dir, "/proj", "m", "")
	if err != nil || meta.ID != inter {
		t.Errorf("--continue resolved %s (%v), want the interactive %s", meta.ID, err, inter)
	}
}

// With only one-shot or worker sessions, --continue says where they are.
func TestContinueWithOnlyUnattendedSessionsNamesResume(t *testing.T) {
	for _, origin := range []string{session.OriginOneShot, session.OriginWorker} {
		dir := sessionsDir(t)
		seedOrigin(t, dir, "/proj", origin, time.Now())
		_, err := resolveResume(dir, "/proj", "m", "")
		if err == nil || !strings.Contains(err.Error(), "--resume <id>") || !strings.Contains(err.Error(), "nagent sessions") {
			t.Errorf("%s only: %v, want the way to them named", origin, err)
		}
	}
}

// A cut listing is reported before "not found": a project whose first
// ListCap transcripts hold no interactive session is not "a project with
// no session" (design §13.3).
func TestContinueReportsACutListingFirst(t *testing.T) {
	dir := sessionsDir(t)
	_, path := seedOrigin(t, dir, "/proj", session.OriginOneShot, time.Now())
	sub := filepath.Dir(path)
	for i := 0; i < session.ListCap; i++ {
		name := fmt.Sprintf("00000000-0000-4000-8000-%012d.jsonl", i)
		if err := os.WriteFile(filepath.Join(sub, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := resolveResume(dir, "/proj", "m", "")
	if err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("--continue over a cut listing: %v, want the cut named", err)
	}
}

// nagent sessions marks the sessions --continue passes over, and lists
// the worker's children kept apart (design §13.3, §13.4).
func TestSessionsListingMarksOrigins(t *testing.T) {
	dir := sessionsDir(t)
	seedOrigin(t, dir, "/proj", "", time.Now())
	seedOrigin(t, dir, "/proj", session.OriginOneShot, time.Now())
	seedOrigin(t, dir, "/proj", session.OriginWorker, time.Now())
	saved := flagSessionsAll
	flagSessionsAll = true
	defer func() { flagSessionsAll = saved }()
	var out bytes.Buffer
	c := &cobra.Command{}
	c.SetOut(&out)
	c.SetErr(&out)
	if err := runSessions(c, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" [-p]", " [worker]"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the listing lacks %q:\n%s", want, out.String())
		}
	}
	if n := strings.Count(out.String(), "/proj  q"); n != 3 {
		t.Errorf("listed %d sessions, want 3:\n%s", n, out.String())
	}
}

// An origin this version does not know is shown as it is.
func TestOriginMarkShowsAnUnknownOrigin(t *testing.T) {
	if got := originMark("later"); got != " [later]" {
		t.Errorf("originMark(later) = %q", got)
	}
	if got := originMark(""); got != "" {
		t.Errorf("originMark(\"\") = %q", got)
	}
}
