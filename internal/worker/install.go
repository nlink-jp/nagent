package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// PreflightLabel is the one-shot launchd job install starts so the
// protected-folder dialogs come up while the operator is there (design
// §10.7).
const PreflightLabel = Label + ".preflight"

// PreflightWait is how long install waits for preflight before removing
// its job and saying where it stopped (design §10.7).
const PreflightWait = 2 * time.Minute

// loginEnvMarker separates what a login shell prints on start from the
// environment printed after it.
const loginEnvMarker = "\x1e"

// CaptureLoginEnv asks the operator's login shell for its environment
// and keeps the allowlisted variables (design §10.6; L5 shows launchd
// gives almost none). Anything the shell prints before the marker is
// ignored.
func CaptureLoginEnv(ctx context.Context, shell string) (map[string]string, error) {
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-l", "-c", `printf '\036'; /usr/bin/env -0`)
	cmd.Env = sandbox.ChildEnv(os.Environ())
	cmd.Stdin = nil
	// A login profile may start something in the background that keeps
	// the output pipe open; the shell gets its own process group, the
	// group is killed on timeout, and the wait for the pipe is bounded
	// once the shell itself has ended (pre-release review: install hung).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, more, err := bounded.CombinedOutput(cmd, 1<<20)
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return nil, fmt.Errorf("%s -l: %w", shell, err)
	}
	if more {
		return nil, fmt.Errorf("%s -l printed more than 1 MiB", shell)
	}
	return ParseLoginEnv(out), nil
}

// ParseLoginEnv reads env -0 output after the marker and filters it.
func ParseLoginEnv(out []byte) map[string]string {
	if i := bytes.LastIndex(out, []byte(loginEnvMarker)); i >= 0 {
		out = out[i+len(loginEnvMarker):]
	}
	var env []string
	for _, kv := range bytes.Split(out, []byte{0}) {
		if len(kv) > 0 {
			env = append(env, string(kv))
		}
	}
	return FilterEnv(env)
}

// MergeEnv lays [worker].env over what the login shell gave. A key not
// on the allowlist is refused: it could hold a secret, and the plist is
// readable by anyone (design §10.6).
func MergeEnv(login, configured map[string]string) (map[string]string, error) {
	allowed := map[string]bool{}
	for _, n := range EnvAllowlist {
		allowed[n] = true
	}
	out := map[string]string{}
	for k, v := range login {
		out[k] = v
	}
	for k, v := range configured {
		if !allowed[k] {
			return nil, fmt.Errorf("[worker].env names %s, which install does not copy: only %s (none of them holds a secret)", k, strings.Join(EnvAllowlist, ", "))
		}
		out[k] = v
	}
	return out, nil
}

// DeniedHint is the next step after macOS was told not to let nagent
// open a directory: where the answer can be changed, and the reset that
// clears that folder's answers for every app (T3, T4).
func DeniedHint(dir, home string) string {
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	service := ""
	for name, sub := range map[string]string{"SystemPolicyDocumentsFolder": "Documents", "SystemPolicyDesktopFolder": "Desktop", "SystemPolicyDownloadsFolder": "Downloads"} {
		if pathid.Within(filepath.Join(home, sub), dir) {
			service = name
		}
	}
	if pathid.Within("/Volumes", dir) && !pathid.Same("/Volumes", dir) {
		service = "SystemPolicyRemovableVolumes"
	}
	hint := "macOS was told not to let nagent open " + dir + ". Allow it in System Settings > Privacy & Security > Files and Folders if nagent is listed there, then run `nagent worker preflight`"
	if service != "" {
		hint += "; if it is not listed, `tccutil reset " + service + "` clears that folder's answers for every app, and the next preflight asks again"
	}
	return hint
}

// PreflightResult is one directory listed by preflight.
type PreflightResult struct {
	Dir   string `json:"dir"`
	Took  string `json:"took"`
	Error string `json:"error,omitempty"`
}

// Preflight lists the first entry of each directory, which is enough for
// TCC to ask about a protected one (T1), and writes the results to
// report one line at a time, so install can say where it stopped.
func Preflight(dirs []string, report string) error {
	f, err := os.OpenFile(report, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	for _, d := range dirs {
		t0 := time.Now()
		res := PreflightResult{Dir: d}
		if err := listOne(d); err != nil {
			res.Error = err.Error()
		}
		res.Took = time.Since(t0).Round(time.Millisecond).String()
		b, _ := json.Marshal(res)
		if _, err := f.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return nil
}

func listOne(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	_, _, err = bounded.ReadDir(d, 1)
	return err
}

// ReadPreflightReport reads what preflight wrote so far.
func ReadPreflightReport(report string) ([]PreflightResult, error) {
	b, err := readSmall(report, stateCap)
	if err != nil {
		return nil, err
	}
	var out []PreflightResult
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r PreflightResult
		if json.Unmarshal([]byte(line), &r) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// RenderPreflightPlist is the one-shot job: `nagent worker preflight`
// for the directories, run once, not kept alive.
func RenderPreflightPlist(program, report string, dirs []string) []byte {
	var b bytes.Buffer
	esc := func(s string) string {
		var e bytes.Buffer
		_ = xml.EscapeText(&e, []byte(s))
		return e.String()
	}
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>` + PreflightLabel + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, a := range append([]string{program, "worker", "preflight", "--report", report}, dirFlags(dirs)...) {
		b.WriteString("    <string>" + esc(a) + "</string>\n")
	}
	b.WriteString(`  </array>
  <key>RunAtLoad</key>
  <true/>
</dict>
</plist>
`)
	return b.Bytes()
}

func dirFlags(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		out = append(out, "--dir", d)
	}
	return out
}
