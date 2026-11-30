package worker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What a login shell prints before the marker is ignored, and only the
// allowlisted variables survive (design §10.6).
func TestParseLoginEnv(t *testing.T) {
	out := []byte("Last login: today\nwelcome\x1ePATH=/opt/homebrew/bin:/usr/bin\x00LANG=ja_JP.UTF-8\x00NAGENT_API_KEY=sk-x\x00HTTPS_PROXY=http://u:p@h\x00")
	env := ParseLoginEnv(out)
	if env["PATH"] != "/opt/homebrew/bin:/usr/bin" || env["LANG"] != "ja_JP.UTF-8" || len(env) != 2 {
		t.Errorf("env = %v", env)
	}
}

func TestMergeEnvRefusesWhatCouldBeASecret(t *testing.T) {
	got, err := MergeEnv(map[string]string{"PATH": "/a", "LANG": "C"}, map[string]string{"PATH": "/b"})
	if err != nil || got["PATH"] != "/b" || got["LANG"] != "C" {
		t.Errorf("merge: %v %v", got, err)
	}
	if _, err := MergeEnv(nil, map[string]string{"NAGENT_API_KEY": "sk"}); err == nil || !strings.Contains(err.Error(), "NAGENT_API_KEY") {
		t.Errorf("a secret's name was accepted: %v", err)
	}
}

// Preflight lists each directory and reports one line per directory, so
// install can say where it stopped (design §10.7).
func TestPreflightReport(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok")
	_ = os.Mkdir(ok, 0o700)
	report := filepath.Join(dir, "report.jsonl")
	if err := Preflight([]string{ok, filepath.Join(dir, "missing")}, report); err != nil {
		t.Fatal(err)
	}
	res, err := ReadPreflightReport(report)
	if err != nil || len(res) != 2 || res[0].Error != "" || res[1].Error == "" {
		t.Fatalf("report %+v %v", res, err)
	}
	p := string(RenderPreflightPlist("/opt/homebrew/bin/nagent", report, []string{ok, "/a & b"}))
	for _, want := range []string{PreflightLabel, "<string>preflight</string>", "<string>--report</string>", "<string>--dir</string>", "/a &amp; b"} {
		if !strings.Contains(p, want) {
			t.Errorf("preflight plist lacks %q", want)
		}
	}
	if strings.Contains(p, "KeepAlive") {
		t.Error("the one-shot job is kept alive")
	}
}

func TestParsePrint(t *testing.T) {
	s := ParsePrint("gui/503/jp.nlink.nagent.worker = {\n\tactive count = 1\n\tstate = running\n\tpid = 4242\n\truns = 3\n\tlast exit code = 75\n}\n")
	if !s.Registered || s.PID != 4242 || s.Runs != 3 || s.LastExit != "75" {
		t.Errorf("%+v", s)
	}
}

// A login profile that leaves something running in the background must
// not hang install (pre-release review): the capture returns once the
// shell is done, with what it printed.
func TestCaptureLoginEnvDoesNotWaitForBackgroundChildren(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "fakeshell")
	script := "#!/bin/sh\nsleep 30 &\nprintf 'motd\\036PATH=/opt/x/bin\\000LANG=C\\000'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	env, err := CaptureLoginEnv(context.Background(), shell)
	if took := time.Since(t0); took > 10*time.Second {
		t.Fatalf("took %v", took)
	}
	if err != nil || env["PATH"] != "/opt/x/bin" || env["LANG"] != "C" {
		t.Errorf("env %v err %v", env, err)
	}
}

func TestDeniedHint(t *testing.T) {
	h := DeniedHint("/Users/u/Documents/x", "/Users/u")
	if !strings.Contains(h, "Files and Folders") || !strings.Contains(h, "tccutil reset SystemPolicyDocumentsFolder") || !strings.Contains(h, "nagent worker preflight") {
		t.Errorf("%s", h)
	}
	if h := DeniedHint("/Users/u/src", "/Users/u"); strings.Contains(h, "tccutil") {
		t.Errorf("a reset was suggested for an unknown folder: %s", h)
	}
}

// The hint finds the folder through a symlinked home too (second review).
func TestDeniedHintThroughALinkedHome(t *testing.T) {
	real := t.TempDir()
	_ = os.MkdirAll(filepath.Join(real, "Desktop", "x"), 0o700)
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if h := DeniedHint(filepath.Join(link, "Desktop", "x"), link); !strings.Contains(h, "SystemPolicyDesktopFolder") {
		t.Errorf("%s", h)
	}
}
