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
