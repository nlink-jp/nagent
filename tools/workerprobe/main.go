// Command workerprobe measures, on the operator's Mac, how a process run
// by launchd behaves: restarts, a binary replaced under it, sleep, a
// locked screen, protected folders and the keychain (development plan,
// Phase 3 step 1; RFP §7; org ADR-023 — measure before designing), and
// whether a signal sent through launchctl reaches a job from other
// contexts — ssh, cron, another launchd job, a DarkWake (RFP addendum I,
// I.4). It is
// a measuring tool, not part of nagent: it writes one JSON line per event
// to the log it is given and reads no file's contents.
//
//	workerprobe tick  -log F [-every 5s] [-check 30s] [-keychain SERVICE] [-file PATH]
//	workerprobe crash -log F [-after 2s] [-code 1]
//	workerprobe tcc   -log F -path DIR
//	workerprobe usr1  -log F [-every 5s]
//	workerprobe send  -log F -target gui/UID/LABEL [-signal SIGUSR1] [-ctx NAME]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/sandbox"
)

type logger struct {
	f     *os.File
	start time.Time
	pid   int
}

func newLogger(path string) (*logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &logger{f: f, start: time.Now(), pid: os.Getpid()}, nil
}

// event writes one line: the wall clock, the time since start on Go's
// monotonic clock (which stops during sleep on darwin), the pid, and the
// fields given.
func (l *logger) event(kind string, fields map[string]any) {
	rec := map[string]any{
		"t":    time.Now().Format(time.RFC3339Nano),
		"mono": time.Since(l.start).Round(time.Millisecond).String(),
		"pid":  l.pid,
		"ev":   kind,
	}
	for k, v := range fields {
		rec[k] = v
	}
	b, _ := json.Marshal(rec)
	_, _ = l.f.Write(append(b, '\n'))
}

func sysctl(names ...string) map[string]string {
	out := map[string]string{}
	for _, n := range names {
		cmd := exec.Command("/usr/sbin/sysctl", "-n", n)
		cmd.Env = sandbox.ChildEnv(os.Environ())
		b, err := cmd.Output()
		if err == nil {
			out[n] = strings.TrimSpace(string(b))
		}
	}
	return out
}

func consoleLocked() string {
	cmd := exec.Command("/usr/sbin/ioreg", "-n", "Root", "-d1")
	cmd.Env = sandbox.ChildEnv(os.Environ())
	b, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if i := strings.Index(line, `"IOConsoleLocked" = `); i >= 0 {
			return strings.TrimSpace(line[i+len(`"IOConsoleLocked" = `):])
		}
	}
	return "absent"
}

// envShape records which variables launchd gives the process — names
// only, and PATH, LANG and HOME's presence — since a child of the worker
// inherits them.
func envShape() map[string]any {
	var names []string
	for _, kv := range os.Environ() {
		names = append(names, strings.SplitN(kv, "=", 2)[0])
	}
	sort.Strings(names)
	return map[string]any{"env_names": names, "PATH": os.Getenv("PATH"), "LANG": os.Getenv("LANG"), "has_HOME": os.Getenv("HOME") != ""}
}

// check reads what a worker's child would need while unattended: a file
// it can open (contents not read) and a keychain item (the secret is
// asked for and discarded; only whether it could be read is logged).
func check(l *logger, keychain, file string) {
	fields := map[string]any{"console_locked": consoleLocked()}
	if file != "" {
		f, err := os.Open(file)
		if err == nil {
			_ = f.Close()
		}
		fields["file_open"] = errString(err)
	}
	if keychain != "" {
		cmd := exec.Command("/usr/bin/security", "find-generic-password", "-s", keychain, "-w")
		cmd.Env = sandbox.ChildEnv(os.Environ())
		cmd.Stdout = nil // the secret is discarded
		err := cmd.Run()
		fields["keychain_read"] = errString(err)
	}
	l.event("check", fields)
}

func errString(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: workerprobe tick|crash|tcc|usr1|send -log FILE …")
		os.Exit(2)
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	logPath := fs.String("log", "", "the JSONL log to append to")
	every := fs.Duration("every", 5*time.Second, "tick: interval")
	checkEvery := fs.Duration("check", 30*time.Second, "tick: interval of the lock/file/keychain check")
	keychain := fs.String("keychain", "", "tick: a generic-password service to read")
	file := fs.String("file", "", "tick: a file to open")
	after := fs.Duration("after", 2*time.Second, "crash: run this long")
	code := fs.Int("code", 1, "crash: exit code")
	path := fs.String("path", "", "tcc: a directory to list")
	target := fs.String("target", "", "send: the launchd service target, gui/<uid>/<label>")
	sig := fs.String("signal", "SIGUSR1", "send: the signal to send")
	ctxName := fs.String("ctx", "", "send: a name for the context the sender runs in")
	_ = fs.Parse(os.Args[2:])
	if *logPath == "" {
		fmt.Fprintln(os.Stderr, "-log is required")
		os.Exit(2)
	}
	l, err := newLogger(*logPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	exe, _ := os.Executable()
	start := map[string]any{"mode": os.Args[1], "exe": exe, "ppid": os.Getppid()}
	for k, v := range envShape() {
		start[k] = v
	}
	l.event("start", start)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	switch os.Args[1] {
	case "tick":
		tick := time.NewTicker(*every)
		defer tick.Stop()
		last := time.Now()
		nextCheck := time.Now()
		for {
			select {
			case <-ctx.Done():
				l.event("signal", map[string]any{"after": time.Since(l.start).String()})
				return
			case <-tick.C:
				now := time.Now()
				// Wall time passing much faster than the ticker means the
				// machine slept (or the process was stopped): record the
				// kernel's own sleep and wake marks.
				gap := now.Round(0).Sub(last.Round(0))
				if gap > 3**every {
					f := map[string]any{"wall_gap": gap.Round(time.Second).String()}
					for k, v := range sysctl("kern.sleeptime", "kern.waketime") {
						f[k] = v
					}
					l.event("gap", f)
				}
				last = now
				if !now.Before(nextCheck) {
					check(l, *keychain, *file)
					nextCheck = now.Add(*checkEvery)
				}
			}
		}
	case "crash":
		select {
		case <-ctx.Done():
			l.event("signal", nil)
		case <-time.After(*after):
			l.event("exit", map[string]any{"code": *code})
			os.Exit(*code)
		}
	case "tcc":
		if *path == "" {
			l.event("error", map[string]any{"msg": "-path is required"})
			os.Exit(2)
		}
		t0 := time.Now()
		entries, err := os.ReadDir(*path)
		l.event("tcc", map[string]any{"path": *path, "took": time.Since(t0).Round(time.Millisecond).String(), "entries": len(entries), "err": errString(err)})
	case "usr1":
		// Receive SIGUSR1 as the worker does and log each one with the
		// kernel's sleep and wake marks; tick to see sleeps.
		usr1 := make(chan os.Signal, 8)
		signal.Notify(usr1, syscall.SIGUSR1)
		tick := time.NewTicker(*every)
		defer tick.Stop()
		last := time.Now()
		for {
			select {
			case <-ctx.Done():
				l.event("signal", map[string]any{"after": time.Since(l.start).String()})
				return
			case <-usr1:
				f := map[string]any{}
				for k, v := range sysctl("kern.sleeptime", "kern.waketime") {
					f[k] = v
				}
				l.event("usr1", f)
			case <-tick.C:
				now := time.Now()
				gap := now.Round(0).Sub(last.Round(0))
				if gap > 3**every {
					f := map[string]any{"wall_gap": gap.Round(time.Second).String()}
					for k, v := range sysctl("kern.sleeptime", "kern.waketime") {
						f[k] = v
					}
					l.event("gap", f)
				}
				last = now
			}
		}
	case "send":
		// Send a signal the way nagent's worker control does and log what
		// launchctl said, with the context the sender ran in.
		if *target == "" {
			l.event("error", map[string]any{"msg": "-target is required"})
			os.Exit(2)
		}
		mgr := exec.Command("/bin/launchctl", "managername")
		mgr.Env = sandbox.ChildEnv(os.Environ())
		mb, _ := mgr.Output()
		cmd := exec.Command("/bin/launchctl", "kill", *sig, *target)
		cmd.Env = sandbox.ChildEnv(os.Environ())
		out, err := cmd.CombinedOutput()
		l.event("send", map[string]any{
			"ctx": *ctxName, "target": *target, "signal": *sig,
			"managername": strings.TrimSpace(string(mb)), "uid": os.Getuid(),
			"ssh": os.Getenv("SSH_CONNECTION") != "",
			"err": errString(err), "out": strings.TrimSpace(string(out)),
		})
		if err != nil {
			os.Exit(1)
		}
	default:
		l.event("error", map[string]any{"msg": "unknown mode"})
		os.Exit(2)
	}
}
