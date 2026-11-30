package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// worker/desired that cannot be read makes the worker paused, never
// running (design §10.3).
func TestReadDesiredFailsClosed(t *testing.T) {
	dir := t.TempDir()
	if d := ReadDesired(dir); d.State != Paused || d.Readable {
		t.Errorf("missing: %+v", d)
	}
	for _, body := range []string{"", "\n", "runnin", "RUNNING", "running please"} {
		if err := os.WriteFile(filepath.Join(dir, desiredFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if d := ReadDesired(dir); d.State != Paused || d.Readable || d.Problem == "" {
			t.Errorf("%q: %+v", body, d)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, desiredFile), []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := ReadDesired(dir); d.State != Paused || d.Readable {
		t.Errorf("oversized: %+v", d)
	}
	for _, s := range []string{Running, Paused, Stopped} {
		if err := WriteDesired(dir, s, time.Now()); err != nil {
			t.Fatal(err)
		}
		if d := ReadDesired(dir); d.State != s || !d.Readable {
			t.Errorf("wrote %s, read %+v", s, d)
		}
	}
	if err := WriteDesired(dir, "running please", time.Now()); err == nil {
		t.Error("an unknown state was written")
	}
}

func TestDesiredHistoryNamesTheStateAtATime(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	_ = WriteDesired(dir, Running, t0)
	_ = WriteDesired(dir, Stopped, t0.Add(time.Hour))
	_ = WriteDesired(dir, Running, t0.Add(3*time.Hour))
	h := ReadDesiredHistory(dir)
	for _, c := range []struct {
		at   time.Duration
		want string
	}{{30 * time.Minute, Running}, {2 * time.Hour, Stopped}, {4 * time.Hour, Running}} {
		if got, ok := h.StateAt(t0.Add(c.at)); !ok || got != c.want {
			t.Errorf("at +%v: %q %v, want %q", c.at, got, ok, c.want)
		}
	}
	if _, ok := h.StateAt(t0.Add(-time.Minute)); ok {
		t.Error("a time before the history was named")
	}
	for i := 0; i < desiredHistoryKept+20; i++ {
		_ = WriteDesired(dir, Paused, t0.Add(time.Duration(i)*time.Minute))
	}
	if n := len(ReadDesiredHistory(dir)); n != desiredHistoryKept {
		t.Errorf("history kept %d entries, want %d", n, desiredHistoryKept)
	}
}

// One supervisor holds the lock; a second is told who holds it; Held
// trusts the pid only while its start time matches (design §10.3).
func TestLockAndHolder(t *testing.T) {
	old := ProcStart
	t.Cleanup(func() { ProcStart = old })
	starts := map[int]string{os.Getpid(): "Mon Nov 30 17:00:00 2026"}
	ProcStart = func(pid int) string { return starts[pid] }

	dir := t.TempDir()
	if _, ok := Held(dir); ok {
		t.Fatal("held before anyone took it")
	}
	l, h, err := AcquireLock(dir)
	if err != nil || h.PID != os.Getpid() {
		t.Fatalf("acquire: %v %+v", err, h)
	}
	if _, h2, err := AcquireLock(dir); err != ErrLocked || h2.PID != os.Getpid() {
		t.Fatalf("second acquire: %v %+v", err, h2)
	}
	if hh, ok := Held(dir); !ok || hh.PID != os.Getpid() {
		t.Fatalf("Held: %+v %v", hh, ok)
	}
	starts[os.Getpid()] = "Tue Dec  1 08:00:00 2026" // the pid now belongs to another process
	if _, ok := Held(dir); ok {
		t.Error("a pid whose start time changed was trusted")
	}
	starts[os.Getpid()] = "Mon Nov 30 17:00:00 2026"
	l.Release()
	if _, ok := Held(dir); ok {
		t.Error("held after release")
	}
}

func TestHeartbeatBelongsToTheHolder(t *testing.T) {
	dir := t.TempDir()
	hb := Heartbeat{PID: 42, Start: "a", At: time.Now().UTC().Truncate(time.Second), Version: "v", Desired: Running}
	if err := WriteHeartbeat(dir, hb); err != nil {
		t.Fatal(err)
	}
	back, err := ReadHeartbeat(dir)
	if err != nil || !back.At.Equal(hb.At) {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	if !back.Current(Holder{PID: 42, Start: "a"}) || back.Current(Holder{PID: 42, Start: "b"}) || back.Current(Holder{PID: 43, Start: "a"}) {
		t.Error("Current does not tie the heartbeat to the holder's pid and start time")
	}
}

// The plist names the Homebrew link, not the Cellar file (B1); it
// restarts on anything but exit 0, waits past the children's 30 s, and
// carries only the allowlisted variables (design §10.2, §10.6).
func TestPlist(t *testing.T) {
	root := t.TempDir()
	cellar := filepath.Join(root, "Cellar", "nagent", "0.2.0", "bin", "nagent")
	if err := os.MkdirAll(filepath.Dir(cellar), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cellar, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "bin", "nagent")
	if got := StablePath(cellar); got != filepath.Clean(cellar) {
		t.Errorf("no link yet: %s", got)
	}
	if err := os.Symlink(cellar, link); err != nil {
		t.Fatal(err)
	}
	if got := StablePath(cellar); got != link {
		t.Errorf("StablePath = %s, want the link %s", got, link)
	}
	if got := StablePath("/usr/local/bin/nagent"); got != "/usr/local/bin/nagent" {
		t.Errorf("a non-Cellar path changed: %s", got)
	}

	env := FilterEnv([]string{"PATH=/opt/homebrew/bin:/usr/bin", "LANG=ja_JP.UTF-8", "NAGENT_API_KEY=sk-secret", "HTTPS_PROXY=http://u:p@h", "GOOGLE_APPLICATION_CREDENTIALS=/x/adc.json", "EMPTY_PATH="})
	if _, bad := env["NAGENT_API_KEY"]; bad {
		t.Error("a secret passed the allowlist")
	}
	if _, bad := env["HTTPS_PROXY"]; bad {
		t.Error("HTTPS_PROXY passed the allowlist")
	}
	if env["PATH"] == "" || env["LANG"] == "" || env["GOOGLE_APPLICATION_CREDENTIALS"] == "" {
		t.Errorf("allowlisted variables lost: %v", env)
	}
	p := string(RenderPlist(PlistSpec{Program: link, Env: env, StdoutPath: "/s/out & log", StderrPath: "/s/err"}))
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<string>" + link + "</string>\n    <string>worker</string>\n    <string>run</string>",
		"<key>SuccessfulExit</key>\n    <false/>",
		"<key>ExitTimeOut</key>\n  <integer>45</integer>",
		"<key>PATH</key>",
		"/s/out &amp; log",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("plist lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "sk-secret") {
		t.Error("a secret reached the plist")
	}
}
