package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/worker"
)

func fireRunbook(proj, trigger string) string {
	return fmt.Sprintf("+++\nkind = \"task\"\ndescription = \"fix\"\nproject = %q\ncan = [\"read_project\"]\n%s[limits]\nmax_awake = \"5m\"\n[budget]\ntokens_per_run = 10\n[done]\ncriteria = \"done\"\n+++\nFix it.\n", proj, trigger)
}

// fireCode runs `nagent worker fire` and returns what it said and the
// code it would exit with.
func fireCode(t *testing.T, args ...string) (string, int, error) {
	t.Helper()
	code := 0
	prev := fireExit
	fireExit = func(c int) { code = c }
	t.Cleanup(func() { fireExit = prev })
	out, err := runCmd(t, append([]string{"worker", "fire"}, args...)...)
	return out, code, err
}

// The command refuses early what the worker would refuse, and with no
// worker running writes no call (design §27.4, §27.7).
func TestWorkerFire(t *testing.T) {
	ledgerHomeOutsideTemp(t, "")
	proj := filepath.Join(os.Getenv("HOME"), "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDefaultSet(t, map[string]string{
		"fix.md":   fireRunbook(proj, "[trigger]\nexternal = true\nmin_interval = \"10m\"\n"),
		"plain.md": fireRunbook(proj, ""),
	})
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"nope"}, worker.FireRefused, "has no runbook nope (no_runbook)"},
		{[]string{"plain"}, worker.FireRefused, "(not_external)"},
		{[]string{"fix", "--source", "cron.hourly"}, worker.FireRefused, "not called: the worker is not installed"},
		{[]string{"fix", "--wait", "--timeout", "10m"}, worker.FireRefused, "not called: the worker is not installed"},
	} {
		out, code, err := fireCode(t, tc.args...)
		if err != nil || code != tc.code || !strings.Contains(out, tc.want) {
			t.Errorf("%v: %d %v\n%s", tc.args, code, err, out)
		}
	}
	dir, _ := workerDir()
	if worker.PendingCalls(dir) != 0 {
		t.Fatal("a call was written with no worker to take it")
	}
	for _, args := range [][]string{
		{"Fix"},
		{"fix", "--source", "Has Spaces"},
		{"fix", "--source", strings.Repeat("a", 33)},
		{"fix", "--timeout", "10m"},
		{"fix", "--wait", "--timeout", "0s"},
		{"fix", "--wait", "--timeout", "25h"},
		{"fix", "extra"},
	} {
		if _, code, err := fireCode(t, args...); err == nil || code != 0 {
			t.Errorf("%v was taken (%d)", args, code)
		}
	}
}

// inputRunbook takes one input of every type a command line can carry.
func inputRunbook(proj string) string {
	return fireRunbook(proj, `[trigger]
external = true
min_interval = "10m"
[[trigger.input]]
name = "issue"
type = "integer"
description = "the issue's number"
[[trigger.input]]
name = "comment"
type = "text"
description = "what was written"
max_bytes = 2048
required = false
[[trigger.input]]
name = "where"
type = "file"
description = "the report"
required = false
`)
}

// fireInputHome is a set with the input runbook fix and the input-less
// plain, in an existing project.
func fireInputHome(t *testing.T) string {
	t.Helper()
	ledgerHomeOutsideTemp(t, "")
	proj := filepath.Join(os.Getenv("HOME"), "proj")
	if err := os.Mkdir(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDefaultSet(t, map[string]string{
		"fix.md":   inputRunbook(proj),
		"plain.md": fireRunbook(proj, "[trigger]\nexternal = true\nmin_interval = \"10m\"\n"),
	})
	return proj
}

const firePayload = "ZQX-PAYLOAD"

// What only the command line can get wrong exits 1, what the worker would
// refuse exits 3, and neither repeats what was typed after the = (design
// §29.5).
func TestWorkerFireInputs(t *testing.T) {
	proj := fireInputHome(t)
	at := func(name string, size int) string {
		p := filepath.Join(os.Getenv("HOME"), name)
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := os.WriteFile(filepath.Join(proj, "r.txt"), []byte("r"), 0o600); err != nil {
		t.Fatal(err)
	}
	exact, over := at(firePayload+"-exact", 2048), at(firePayload+"-over", 2049)
	taken := "not called: the worker is not installed"
	for _, tc := range []struct {
		args []string
		code int // -1 a mistake in the command
		want string
	}{
		{[]string{"fix", "--input", "issue" + firePayload}, -1, "--input takes name=value"},
		{[]string{"fix", "--input-file", firePayload}, -1, "--input-file takes name=path"},
		{[]string{"fix", "--input", firePayload + "=1"}, -1, "not an input's name"},
		{[]string{"fix", "--input", "issue=1", "--input", "issue=2"}, -1, "the input issue is given twice"},
		{[]string{"fix", "--input", "comment=1", "--input-file", "comment=-"}, -1, "the input comment is given twice"},
		{[]string{"fix", "--input-file", "comment=-", "--input-file", "issue=-"}, -1, "for one input only"},
		{[]string{"fix", "--input", "issue=1", "--input", "comment=" + firePayload}, -1,
			"--input-file comment=<path, or - for standard input>"},
		{[]string{"fix", "--input-file", "issue=" + firePayload}, -1, "goes with --input"},
		{[]string{"fix", "--input", "issue=1", "--input-file", "comment=" + firePayload}, -1, "there is no file"},
		{[]string{"fix", "--input", "issue=1", "--input-file", "comment=" + proj}, -1, "cannot be read"},
		{[]string{"fix", "--input", "issue=1", "--input-file", "comment="}, -1, "no path is given"},

		// Nor does what the flags' parser says, or a value typed with no flag.
		{[]string{"fix", "-input=comment=" + firePayload}, -1, "two dashes"},
		{[]string{"fix", "--inptu=comment=" + firePayload}, -1, "there is no flag --inptu"},
		{[]string{"fix", "--timeout=" + firePayload}, -1, "--timeout: the value given"},
		{[]string{"fix", "--=" + firePayload}, -1, "cannot be read"},
		{[]string{"fix", "--input"}, -1, "--input needs a value"},
		{[]string{"comment=" + firePayload}, -1, "not a runbook's name"},
		{[]string{"fix", "--source", "comment=" + firePayload}, -1, "--source: a tag is"},

		{[]string{"fix"}, worker.FireRefused, "the input issue is required (input_missing); it declares issue, comment (optional), where (optional)"},
		{[]string{"fix", "--input", "isue=" + firePayload}, worker.FireRefused, "does not declare the input isue (input_undeclared); it declares issue"},
		{[]string{"plain", "--input", "issue=" + firePayload}, worker.FireRefused, "(input_undeclared); it takes no input"},
		{[]string{"fix", "--input", "issue=" + firePayload}, worker.FireRefused, "a whole number (input_invalid)"},
		{[]string{"fix", "--input", "issue=1", "--input-file", "comment=" + over}, worker.FireRefused, "at most 2048 bytes (input_too_large)"},
		{[]string{"fix", "--input", "issue=1", "--input", "where=" + exact}, worker.FireRefused, "(input_invalid)"},

		{[]string{"fix", "--input", "issue=1", "--input-file", "comment=" + exact}, worker.FireRefused, taken},
		{[]string{"fix", "--input", "issue=1", "--input", "where=" + filepath.Join(proj, "r.txt")}, worker.FireRefused, taken},
		{[]string{"plain"}, worker.FireRefused, taken},
	} {
		out, code, err := fireCode(t, tc.args...)
		said := out
		if err != nil {
			code, said = -1, said+err.Error()
		}
		if code != tc.code || !strings.Contains(said, tc.want) {
			t.Errorf("%v: %d\n%s", tc.args, code, said)
		}
		if strings.Contains(said, firePayload) || strings.Contains(said, proj) {
			t.Errorf("%v: what was typed is repeated\n%s", tc.args, said)
		}
	}
}

// The line a runbook is shown with, filled in, is one the command takes;
// a text comes from standard input and a path is made absolute from here
// (design §29.5, §29.10).
func TestWorkerFireReadsWhatItHandsOver(t *testing.T) {
	proj := fireInputHome(t)
	if err := os.WriteFile(filepath.Join(proj, "r.txt"), []byte("r"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	set, err := loadRunbookSet()
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := set.Find("fix")
	given, err := parseFireInputs([]string{"issue=7", "where=r.txt"}, []string{"comment=-"})
	if err != nil {
		t.Fatal(err)
	}
	text := "first = line\nsecond\n"
	in, refused, err := readFireInputs(rb, given, strings.NewReader(text))
	if err != nil || refused != nil {
		t.Fatal(err, refused)
	}
	in, refused = rb.CheckInputs(in)
	if refused != nil || in["issue"] != "7" || in["comment"] != text || filepath.Base(in["where"]) != "r.txt" || !filepath.IsAbs(in["where"]) {
		t.Fatalf("%v %v", refused, in)
	}
	if _, refused, _ := readFireInputs(rb, given, strings.NewReader(strings.Repeat("x", 2049))); refused == nil || refused.Code != "input_too_large" {
		t.Fatalf("%v", refused)
	}
	// A command that will be typed again leaves standard input unread.
	bad, err := parseFireInputs([]string{"comment=x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := readFireInputs(rb, bad, nil); err == nil {
		t.Fatal("a text was taken on the command line")
	}
}

// One run's inputs are not left for the next (the command is run again in
// one process by the tests).
func TestWorkerFireForgetsTheInputs(t *testing.T) {
	fireInputHome(t)
	if out, _, err := fireCode(t, "fix", "--input", "issue=1"); err != nil || !strings.Contains(out, "not installed") {
		t.Fatal(err, out)
	}
	if out, _, err := fireCode(t, "fix"); err != nil || !strings.Contains(out, "input_missing") {
		t.Fatal(err, out)
	}
}
