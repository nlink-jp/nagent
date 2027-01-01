package cmd

// Driving the TUI from a test (ported from lagent ADR-0054 §2.6): the characterization
// child runs as a TUI under a private tmux server — a real terminal the
// test types into and reads back. Bubble Tea's behaviour inside Update,
// the class of the /clear freeze lagent's ADR-0054 calls Found 1, shows
// only there. Skipped where tmux
// is absent.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/session"
)

type tuiRun struct {
	t    *testing.T
	sock string
	// pid is the session's process: the pane's, since the wrapper execs
	// into it. 0 when tmux did not say.
	pid int
}

// startTUI runs the session as a TUI in a 110×30 tmux pane and waits for
// its footer.
func startTUI(t *testing.T, e charEnv, turns []scriptTurn, args ...string) *tuiRun {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed: the TUI cannot be driven here")
	}
	scriptPath := filepath.Join(e.root, "script.json")
	raw, err := json.Marshal(turns)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	argv, err := json.Marshal(append([]string{"--config", e.config}, args...))
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "NAGENT_") || k == "HOME" || k == "LANG" || k == "LC_ALL" || k == "TMUX" || k == "TERM" {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+e.home,
		"LANG=C",
		"TERM=xterm-256color",
		charChildEnv+"=1",
		charScriptEnv+"="+scriptPath,
		charRecordEnv+"="+filepath.Join(e.root, "calls.jsonl"),
		charArgsEnv+"="+string(argv),
	)
	var w strings.Builder
	fmt.Fprintf(&w, "#!/bin/sh\ncd %s || exit 1\nexec env -i", shellQuote(e.project))
	for _, kv := range env {
		fmt.Fprintf(&w, " %s", shellQuote(kv))
	}
	fmt.Fprintf(&w, " %s '-test.run=^$'\n", shellQuote(self))
	wrapper := filepath.Join(e.root, "tui.sh")
	if err := os.WriteFile(wrapper, []byte(w.String()), 0o700); err != nil {
		t.Fatal(err)
	}
	// The temporary root ends in a counter that every test shares; its
	// parent is unique to this test run.
	r := &tuiRun{t: t, sock: "nagent-test-" + filepath.Base(filepath.Dir(e.root)) + "-" + filepath.Base(e.root)}
	if err := r.tmux("new-session", "-d", "-s", "s", "-x", "110", "-y", "30", wrapper); err != nil {
		t.Fatalf("tmux: %v", err)
	}
	// The server's socket file outlives kill-server; it is ours, by the
	// name we gave it, so it goes too.
	sockPath, _ := exec.Command("tmux", "-L", r.sock, "display-message", "-p", "#{socket_path}").Output()
	t.Cleanup(func() {
		r.hangup()
		if p := strings.TrimSpace(string(sockPath)); strings.HasSuffix(p, "/"+r.sock) {
			_ = os.Remove(p)
		}
	})
	_ = r.tmux("set-option", "-t", "s", "remain-on-exit", "on")
	if out, err := exec.Command("tmux", "-L", r.sock, "display-message", "-p", "-t", "s", "#{pane_pid}").Output(); err == nil {
		r.pid, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	}
	if !r.waitFor("scripted-main", 20*time.Second) {
		t.Fatalf("the TUI did not start:\n%s", r.screen())
	}
	return r
}

// hangup closes the terminal under the session, as a closed window does,
// and waits for the session to end: it runs its cleanups on SIGHUP
// (design §20.12), and they write under the test's temporary home,
// which must outlive them. It reports whether the session ended.
func (r *tuiRun) hangup() bool {
	_ = r.tmux("kill-server")
	if r.pid <= 0 {
		return false
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(r.pid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (r *tuiRun) tmux(args ...string) error {
	return exec.Command("tmux", append([]string{"-L", r.sock}, args...)...).Run()
}

func (r *tuiRun) screen() string {
	out, _ := exec.Command("tmux", "-L", r.sock, "capture-pane", "-p", "-J", "-t", "s").Output()
	return string(out)
}

// scrollback is the pane's whole history, what scrolled off included.
func (r *tuiRun) scrollback() string {
	out, _ := exec.Command("tmux", "-L", r.sock, "capture-pane", "-p", "-J", "-S", "-", "-t", "s").Output()
	return string(out)
}

func (r *tuiRun) dead() bool {
	out, _ := exec.Command("tmux", "-L", r.sock, "display-message", "-p", "-t", "s", "#{pane_dead}").Output()
	return strings.TrimSpace(string(out)) == "1"
}

// typeLine types text and presses Enter.
func (r *tuiRun) typeLine(text string) {
	r.t.Helper()
	if err := r.tmux("send-keys", "-t", "s", "-l", text); err != nil {
		r.t.Fatal(err)
	}
	if err := r.tmux("send-keys", "-t", "s", "Enter"); err != nil {
		r.t.Fatal(err)
	}
}

// waitFor polls the screen until text shows or the time runs out.
func (r *tuiRun) waitFor(text string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(r.screen(), text) {
			return true
		}
		if r.dead() {
			return strings.Contains(r.screen(), text)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func (r *tuiRun) waitExit(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if r.dead() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// A session in the TUI: a turn, /clear, /quit — each answered, and two
// transcripts left behind.
func TestTUITurnClearQuit(t *testing.T) {
	e := newCharEnv(t)
	r := startTUI(t, e, []scriptTurn{{Text: "Hello."}}, "--no-sandbox")
	r.typeLine("hi")
	if !r.waitFor("Hello.", 10*time.Second) {
		t.Fatalf("the turn did not answer:\n%s", r.screen())
	}
	r.typeLine("/clear")
	if !r.waitFor("history cleared", 10*time.Second) {
		t.Fatalf("/clear did not answer:\n%s", r.screen())
	}
	r.typeLine("/quit")
	if !r.waitExit(10 * time.Second) {
		t.Fatalf("/quit did not end the session:\n%s", r.screen())
	}
	if n := strings.Count(readTranscripts(t, filepath.Join(e.home, ".local", "state", "nagent", "sessions")), "--- transcript "); n != 2 {
		t.Fatalf("want two transcripts (before and after /clear), got %d", n)
	}
}

// A session_start hook that prints (lagent ADR-0054 Found 1, fixed here
// before it was found there): a session_start hook that prints makes /clear report
// the attached context, and the report went to the program from inside
// Update — where a Send never returns. /clear must answer, and so must
// the command typed after it.
func TestTUIClearWithAPrintingSessionStartHook(t *testing.T) {
	e := newCharEnvWith(t, `
[[hooks.session_start]]
command = "echo context-from-hook"
`)
	r := startTUI(t, e, nil, "--no-sandbox")
	r.typeLine("/clear")
	if !r.waitFor("history cleared", 10*time.Second) {
		t.Fatalf("/clear did not answer — the TUI is frozen:\n%s", r.screen())
	}
	if !r.waitFor("session_start hook (clear) attached", 5*time.Second) {
		t.Fatalf("the hook's notice is not in /clear's output:\n%s", r.screen())
	}
	r.typeLine("/version")
	if !r.waitFor("darwin", 10*time.Second) {
		t.Fatalf("the command after /clear did not answer:\n%s", r.screen())
	}
}

// gem-agent ADR-0124 addendum, Found 4 (lagent ADR-0054): a persistent file
// changed during a TUI session is named at /clear. The note was written
// to the terminal while the TUI held the screen, and the next redraw
// covered it; it is the command's output now.
func TestTUIClearNamesAChangedPersistentFile(t *testing.T) {
	e := newCharEnv(t)
	r := startTUI(t, e, nil, "--no-sandbox")
	if err := os.WriteFile(filepath.Join(e.project, "AGENTS.md"), []byte("# Project rules\n\nChanged during the session.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.typeLine("/clear")
	if !r.waitFor("history cleared", 10*time.Second) {
		t.Fatalf("/clear did not answer:\n%s", r.screen())
	}
	if !r.waitFor("files that affect later sessions: AGENTS.md", 5*time.Second) {
		t.Fatalf("the persistent-file note is not on the screen:\n%s", r.screen())
	}
}

// gem-agent ADR-0124 addendum, Found 5 (lagent ADR-0054): what the exit says
// after the TUI has ended reaches the terminal. A session_end hook's
// notice was sent to the ended program, which drops it without a word;
// the plain REPL showed it. It comes before the exit summary, as there.
func TestTUIExitShowsTheSessionEndHookNotice(t *testing.T) {
	e := newCharEnvWith(t, `
[[hooks.session_end]]
command = "exit 3"
`)
	r := startTUI(t, e, []scriptTurn{{Text: "Hello."}}, "--no-sandbox")
	r.typeLine("hi")
	if !r.waitFor("Hello.", 10*time.Second) {
		t.Fatalf("the turn did not answer:\n%s", r.screen())
	}
	r.typeLine("/quit")
	if !r.waitExit(10 * time.Second) {
		t.Fatalf("/quit did not end the session:\n%s", r.screen())
	}
	s := r.scrollback()
	hook, summary := strings.LastIndex(s, "exit 3"), strings.LastIndex(s, "resume: nagent -c")
	if hook < 0 {
		t.Fatalf("the failing hook's notice is not in the scrollback:\n%s", s)
	}
	if summary < hook {
		t.Fatalf("want the exit summary after the hook's notice:\n%s", s)
	}
}

// gem-agent ADR-0124 addendum, Found 6: a telemetry export failure during a TUI
// session is a note that stays on the screen. The exporter's error
// handler wrote to the terminal from its own goroutine: the line landed
// on the input row, and the next redraw covered it and left the input
// row and the footer run together. Nothing listens at the collector's
// address, so the export fails at its first attempt.
func TestTUITelemetryFailureIsANote(t *testing.T) {
	e := newCharEnvWith(t, `
[telemetry.otlp]
enabled = true
protocol = "http"
endpoint = "127.0.0.1:9"
insecure = true
`)
	r := startTUI(t, e, []scriptTurn{{Text: "Hello."}, {Text: "Again."}}, "--no-sandbox")
	r.typeLine("hi")
	if !r.waitFor("Hello.", 10*time.Second) {
		t.Fatalf("the turn did not answer:\n%s", r.screen())
	}
	// The failure shows, by either route, once the export has run.
	if !r.waitFor("connection refused", 10*time.Second) {
		t.Fatalf("the export did not fail:\n%s", r.screen())
	}
	// A redraw after it: the note is still there, the screen whole.
	r.typeLine("again")
	if !r.waitFor("Again.", 10*time.Second) {
		t.Fatalf("the second turn did not answer:\n%s", r.screen())
	}
	time.Sleep(300 * time.Millisecond)
	screen := r.screen()
	if !strings.Contains(screen, "telemetry export failing (reported once)") {
		t.Fatalf("the export failure did not stay on the screen:\n%s", screen)
	}
	for _, line := range strings.Split(screen, "\n") {
		if strings.Contains(line, "message…") && strings.Contains(line, "scripted-main") {
			t.Fatalf("the input row and the footer ran together:\n%s", screen)
		}
	}
}

// gem-agent ADR-0124 addendum, Found 6: an export failure during the start — a slow
// session_start hook keeps the TUI from running past the exporter's first
// attempt — is a note in the TUI too. It went to the terminal above the
// TUI's first clear, and the clear wiped it.
func TestTUITelemetryFailureDuringStartIsANote(t *testing.T) {
	e := newCharEnvWith(t, `
[telemetry.otlp]
enabled = true
protocol = "http"
endpoint = "127.0.0.1:9"
insecure = true

[[hooks.session_start]]
command = "sleep 3"
`)
	r := startTUI(t, e, nil, "--no-sandbox")
	if !r.waitFor("telemetry export failing (reported once)", 10*time.Second) {
		t.Fatalf("the export failure during the start is not on the screen:\n%s", r.screen())
	}
}

// Design §20.12: a closed terminal window ends the session the way /quit
// does. SIGHUP killed the process before any cleanup ran, so the
// session_end hooks never did.
func TestTUIHangupRunsTheCleanups(t *testing.T) {
	e := newCharEnv(t)
	mark := filepath.Join(e.root, "session-ended")
	e = newCharEnvWith(t, fmt.Sprintf("\n[[hooks.session_end]]\ncommand = %q\n", "touch "+shellQuote(mark)))
	r := startTUI(t, e, nil, "--no-sandbox")
	if !r.hangup() {
		t.Fatal("the session did not end after the hangup")
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatalf("the session_end hook did not run on the hangup: %v", err)
	}
}

// Design §20.12: a turn still running when the program ends — here by a
// hangup — is cancelled, and its shell_exec child with it.
func TestTUIHangupStopsARunningShellChild(t *testing.T) {
	e := newCharEnv(t)
	// The duration is made here, so no other process's arguments — the
	// shell that started the tests, say — carry it.
	sleep := fmt.Sprintf("sleep %d", 3000+time.Now().UnixMicro()%5000)
	r := startTUI(t, e, []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": sleep, "purpose": "wait"}},
		{Text: "done."},
	}, "--no-sandbox")
	r.typeLine("go")
	if !r.waitFor("approval required: shell_exec", 10*time.Second) {
		t.Fatalf("no approval for the command:\n%s", r.screen())
	}
	// Past the dialog's grace, which drops keys already in flight.
	time.Sleep(time.Second)
	if err := r.tmux("send-keys", "-t", "s", "y"); err != nil {
		t.Fatal(err)
	}
	running := func() bool { return exec.Command("pgrep", "-f", sleep+"$").Run() == nil }
	deadline := time.Now().Add(10 * time.Second)
	for !running() {
		if time.Now().After(deadline) {
			ps, _ := exec.Command("ps", "-axo", "pid,ppid,args").Output()
			var lines []string
			for _, l := range strings.Split(string(ps), "\n") {
				if strings.Contains(l, sleep) {
					lines = append(lines, l)
				}
			}
			t.Fatalf("the command never started:\n%s\nprocesses:\n%s", r.screen(), strings.Join(lines, "\n"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Cleanup(func() { _ = exec.Command("pkill", "-f", sleep+"$").Run() })
	if !r.hangup() {
		t.Fatal("the session did not end after the hangup")
	}
	if running() {
		t.Fatal("the turn's shell_exec child outlived the session")
	}
	// The turn ended before the session's records closed: its end is
	// in them, the tool's interrupted result too.
	tr := readTranscripts(t, e.home)
	for _, want := range []string{`"event":"turn.end"`, `"outcome":"interrupted"`, `"role":"tool"`} {
		if !strings.Contains(tr, want) {
			t.Errorf("the records lack %s:\n%s", want, tr)
		}
	}
}

// Design §20: the model sets an alarm and ends its turn; /jobs lists it;
// when it fires and the operator is idle, its notice starts a turn of
// its own, with the memo attached.
func TestTUIAlarmFiresIntoATurn(t *testing.T) {
	e := newCharEnv(t)
	r := startTUI(t, e, []scriptTurn{
		{Tool: "alarm", Args: map[string]any{"action": "set", "after_sec": 10, "memo": "check the export job"}},
		{Text: "Alarm set."},
		{Text: "The alarm went off; checking."},
	}, "--no-sandbox")
	r.typeLine("remind me")
	if !r.waitFor("Alarm set.", 10*time.Second) {
		t.Fatalf("the turn did not set the alarm:\n%s", r.screen())
	}
	r.typeLine("/jobs")
	if !r.waitFor("a1  alarm, fires in", 5*time.Second) || !r.waitFor("check the export job", time.Second) {
		t.Fatalf("/jobs does not list the alarm:\n%s", r.screen())
	}
	if !r.waitFor("◇ alarm a1 fired (set 10s ago). Its memo is attached.", 20*time.Second) {
		t.Fatalf("the alarm did not fire:\n%s", r.screen())
	}
	if !r.waitFor("The alarm went off; checking.", 10*time.Second) {
		t.Fatalf("the notice did not start a turn:\n%s", r.screen())
	}
	r.typeLine("/quit")
	if !r.waitExit(10 * time.Second) {
		t.Fatalf("/quit did not end the session:\n%s", r.screen())
	}
	tr := readTranscripts(t, e.home)
	for _, want := range []string{
		`"kind":"background","data":{"op":"alarm_set","id":"a1","by":"model"`,
		`"kind":"background","data":{"op":"alarm_fired","id":"a1"`,
		`"kind":"notice_turn","data":{"outcome":"started","notices":1,"chain":1}`,
		`"started_by":"notice"`,
		`"attachments":[{"ref":"a1","kind":"notice","content":"memo: check the export job"}],"notice":true`,
		`"event":"background.alarm"`,
	} {
		if !strings.Contains(tr, want) {
			t.Errorf("the records lack %s", want)
		}
	}
	// The memo is the alarm's own text: records carry metadata only
	// (design §20.15), and the memo reaches the model as an attachment.
	for _, l := range strings.Split(tr, "\n") {
		if (strings.Contains(l, `"event":"background.alarm"`) || strings.Contains(l, `"kind":"background"`)) && strings.Contains(l, "export job") {
			t.Errorf("a background record carries the memo: %s", l)
		}
	}
}

// Design §20.11: /clear with an alarm set asks first, off the TUI's loop.
// Enter answers cancel; stop clears and takes the alarm with it.
func TestTUIClearAsksAboutAlarms(t *testing.T) {
	e := newCharEnv(t)
	r := startTUI(t, e, []scriptTurn{
		{Tool: "alarm", Args: map[string]any{"action": "set", "after_sec": 600, "memo": "later"}},
		{Text: "Alarm set."},
	}, "--no-sandbox")
	r.typeLine("remind me")
	if !r.waitFor("Alarm set.", 10*time.Second) {
		t.Fatalf("the turn did not set the alarm:\n%s", r.screen())
	}
	r.typeLine("/clear")
	if !r.waitFor("1 alarm(s) set, 0 notice(s) held", 10*time.Second) {
		t.Fatalf("/clear did not ask:\n%s", r.screen())
	}
	time.Sleep(time.Second) // past the dialog's grace
	if err := r.tmux("send-keys", "-t", "s", "Enter"); err != nil {
		t.Fatal(err)
	}
	if !r.waitFor("/clear cancelled", 5*time.Second) {
		t.Fatalf("Enter did not cancel:\n%s", r.screen())
	}
	r.typeLine("/clear")
	if !r.waitFor("stop them, then clear", 10*time.Second) {
		t.Fatalf("/clear did not ask again:\n%s", r.screen())
	}
	time.Sleep(time.Second)
	if err := r.tmux("send-keys", "-t", "s", "Right", "Right", "Enter"); err != nil {
		t.Fatal(err)
	}
	if !r.waitFor("history cleared", 10*time.Second) {
		t.Fatalf("stop did not clear:\n%s", r.screen())
	}
	r.typeLine("/jobs")
	if !r.waitFor("no alarms or background jobs", 5*time.Second) {
		t.Fatalf("the alarm outlived stop:\n%s", r.screen())
	}
}

// Design §20.8, §20.19: the model runs a command in the background and
// ends its turn; when the command ends and the operator is idle, its
// notice starts a turn of its own, with the output's end attached.
// With the sandbox: the background form needs it.
func TestTUIBackgroundJobEndsIntoATurn(t *testing.T) {
	e := newSandboxedEnv(t)
	r := startTUI(t, e, []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": "sleep 1; echo built-ok", "access": "read", "background": true, "purpose": "build"}},
		{Text: "Started it."},
		{Text: "The build finished."},
	})
	r.typeLine("build it")
	if !r.waitFor("Started it.", 15*time.Second) {
		t.Fatalf("the turn did not start the job:\n%s", r.screen())
	}
	if !r.waitFor("◇ background job j1 ended with exit status 0 after", 20*time.Second) {
		t.Fatalf("the job's end was not told:\n%s", r.screen())
	}
	if !r.waitFor("The build finished.", 10*time.Second) {
		t.Fatalf("the notice did not start a turn:\n%s", r.screen())
	}
	r.typeLine("/jobs")
	if !r.waitFor("j1  exited 0 after", 5*time.Second) || !r.waitFor("output: ", time.Second) {
		t.Fatalf("/jobs does not list the job:\n%s", r.screen())
	}
	r.typeLine("/quit")
	if !r.waitExit(10 * time.Second) {
		t.Fatalf("/quit did not end the session:\n%s", r.screen())
	}
	tr := readTranscripts(t, e.home)
	for _, want := range []string{
		`started background job j1 in the read lane`,
		`"kind":"background","data":{"op":"job_started","id":"j1","by":"model","lane":"read"}`,
		`"kind":"background","data":{"op":"job_ended","id":"j1","lane":"read","exit_status":0,"duration_ms":`,
		`"event":"background.job"`,
		`"started_by":"notice"`,
		`built-ok`,
	} {
		if !strings.Contains(tr, want) {
			t.Errorf("the records lack %s", want)
		}
	}
	for _, l := range strings.Split(tr, "\n") {
		if (strings.Contains(l, `"event":"background.job"`) || strings.Contains(l, `"kind":"background"`)) && strings.Contains(l, "echo") {
			t.Errorf("a background record carries the command: %s", l)
		}
	}
}

// newSandboxedEnv is newCharEnv with the sandbox on: the background form
// is offered only under it (design §20.8).
func newSandboxedEnv(t *testing.T) charEnv {
	t.Helper()
	e := newCharEnv(t)
	raw, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	on := strings.Replace(string(raw), "[sandbox]\nenabled = false\n", "[sandbox]\nenabled = true\n", 1)
	if on == string(raw) {
		t.Fatal("the characterization config no longer turns the sandbox off")
	}
	if err := os.WriteFile(e.config, []byte(on), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

// startSleepJob drives one turn that puts a unique sleep in the
// background, and returns its pattern for pgrep.
func startSleepJob(t *testing.T, e charEnv) (*tuiRun, string) {
	t.Helper()
	sleep := fmt.Sprintf("sleep %d", 3000+time.Now().UnixMicro()%5000)
	r := startTUI(t, e, []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": sleep, "access": "read", "background": true, "purpose": "wait"}},
		{Text: "Started it."},
	})
	r.typeLine("go")
	if !r.waitFor("Started it.", 15*time.Second) {
		t.Fatalf("the turn did not start the job:\n%s", r.screen())
	}
	pattern := sleep + "$"
	deadline := time.Now().Add(10 * time.Second)
	for exec.Command("pgrep", "-f", pattern).Run() != nil {
		if time.Now().After(deadline) {
			t.Fatalf("the job's command never ran:\n%s", r.screen())
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Cleanup(func() { _ = exec.Command("pkill", "-f", pattern).Run() })
	return r, pattern
}

// Design §20.12: closing the terminal ends the session with its
// cleanups, and they stop the background jobs.
func TestTUIHangupStopsTheBackgroundJobs(t *testing.T) {
	e := newSandboxedEnv(t)
	r, pattern := startSleepJob(t, e)
	if !r.hangup() {
		t.Fatal("the session did not end after the hangup")
	}
	if exec.Command("pgrep", "-f", pattern).Run() == nil {
		t.Fatal("the background job outlived the session")
	}
	tr := readTranscripts(t, e.home)
	if !strings.Contains(tr, `"op":"job_stopped","id":"j1","by":"session_end"`) {
		t.Errorf("the stop is not recorded:\n%s", tr)
	}
}

// Design §20.12, §20.16: SIGTERM — a logout — ends the session with its
// cleanups as the hangup does.
func TestTUITerminateStopsTheBackgroundJobs(t *testing.T) {
	e := newSandboxedEnv(t)
	r, pattern := startSleepJob(t, e)
	if r.pid <= 0 {
		t.Skip("tmux did not give the session's pid")
	}
	if err := syscall.Kill(r.pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if !r.waitExit(15 * time.Second) {
		t.Fatalf("SIGTERM did not end the session:\n%s", r.screen())
	}
	if exec.Command("pgrep", "-f", pattern).Run() == nil {
		t.Fatal("the background job outlived the session")
	}
	if tr := readTranscripts(t, e.home); !strings.Contains(tr, `"op":"job_stopped","id":"j1","by":"session_end"`) {
		t.Errorf("the stop is not recorded:\n%s", tr)
	}
}

// Design §20.16: a background job runs in its lane's sandbox — a read-lane
// job cannot write the project.
func TestTUIReadLaneJobCannotWriteTheProject(t *testing.T) {
	e := newSandboxedEnv(t)
	target := filepath.Join(e.project, "written-by-job")
	r := startTUI(t, e, []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": "touch " + shellQuote(target), "access": "read", "background": true, "purpose": "try"}},
		{Text: "Started it."},
		{Text: "Seen."},
	})
	r.typeLine("try it")
	if !r.waitFor("◇ background job j1 ended with exit status 1 after", 20*time.Second) {
		t.Fatalf("the job's refused write was not told:\n%s", r.screen())
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("a read-lane job wrote the project: %v", err)
	}
}

// Design §20.12, §20.19: a nagent killed outright leaves its job running;
// the next interactive session stops it and says so.
func TestTUISweepsWhatAKilledSessionLeft(t *testing.T) {
	e := newSandboxedEnv(t)
	r, pattern := startSleepJob(t, e)
	if r.pid <= 0 {
		t.Skip("tmux did not give the session's pid")
	}
	if err := syscall.Kill(r.pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(r.pid, 0) != syscall.ESRCH {
		if time.Now().After(deadline) {
			t.Fatal("the session did not die")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if exec.Command("pgrep", "-f", pattern).Run() != nil {
		t.Fatal("the job died with the session; the sweep has nothing to prove")
	}
	_ = r.tmux("kill-server")
	next := startTUI(t, e, []scriptTurn{{Text: "Hello."}})
	if !next.waitFor("stopped 1 background job(s) left running by a nagent that ended without cleaning up", 10*time.Second) {
		t.Fatalf("the sweep did not say so:\n%s", next.screen())
	}
	deadline = time.Now().Add(10 * time.Second)
	for exec.Command("pgrep", "-f", pattern).Run() == nil {
		if time.Now().After(deadline) {
			t.Fatal("the job the killed session left is still running")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Design §20.11: /clear answered "continue" keeps the job, marks it as
// the previous conversation's, and moves its output file into the new
// work directory — the old one, then empty, is removed.
func TestTUIClearContinueCarriesAJob(t *testing.T) {
	e := newSandboxedEnv(t)
	sleep := fmt.Sprintf("sleep %d", 3000+time.Now().UnixMicro()%5000)
	r := startTUI(t, e, []scriptTurn{
		{Tool: "shell_exec", Args: map[string]any{"command": "echo started-ok; " + sleep, "access": "read", "background": true, "purpose": "wait"}},
		{Text: "Started it."},
	})
	t.Cleanup(func() { _ = exec.Command("pkill", "-f", sleep+"$").Run() })
	r.typeLine("go")
	if !r.waitFor("Started it.", 15*time.Second) {
		t.Fatalf("the turn did not start the job:\n%s", r.screen())
	}
	r.typeLine("/clear")
	if !r.waitFor("1 background job(s) running, 0 alarm(s) set, 0 notice(s) held", 10*time.Second) {
		t.Fatalf("/clear did not ask:\n%s", r.screen())
	}
	time.Sleep(time.Second) // past the dialog's grace
	if err := r.tmux("send-keys", "-t", "s", "Right", "Enter"); err != nil {
		t.Fatal(err)
	}
	if !r.waitFor("history cleared", 10*time.Second) {
		t.Fatalf("continue did not clear:\n%s", r.screen())
	}
	r.typeLine("/jobs stop j1")
	if !r.waitFor("background job j1 stopped", 5*time.Second) {
		t.Fatalf("the job was not carried:\n%s", r.screen())
	}
	r.typeLine("/jobs")
	if !r.waitFor("(started in the previous conversation)", 5*time.Second) {
		t.Fatalf("the job is not marked:\n%s", r.screen())
	}
	// The stop is the new conversation's: its transcript names the
	// session whose work directory the file must now be in. (Neither
	// work directory is empty — the lanes' scratch is in each — so the
	// old one stays.)
	var outputs []string
	newID := ""
	_ = filepath.WalkDir(e.home, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), "background-j1-") {
			outputs = append(outputs, p)
		}
		// Transcripts are named by their session id; the telemetry log,
		// named by date, carries the stop too.
		if id := strings.TrimSuffix(d.Name(), ".jsonl"); id != d.Name() && session.ValidID(id) {
			if raw, err := os.ReadFile(p); err == nil && strings.Contains(string(raw), `"op":"job_stopped"`) {
				newID = id
			}
		}
		return nil
	})
	if len(outputs) != 1 || newID == "" || filepath.Base(filepath.Dir(outputs[0])) != newID {
		t.Fatalf("outputs %v, the new session %q", outputs, newID)
	}
	if b, err := os.ReadFile(outputs[0]); err != nil || string(b) != "started-ok\n" {
		t.Fatalf("%q %v", b, err)
	}
}
