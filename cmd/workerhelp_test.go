package cmd

import (
	"strings"
	"testing"
)

// `nagent worker --help` lists every command an operator types: one left
// out (preflight was) is one the operator does not learn of (manual
// audit of v0.3.2). run and exec are what launchd and the worker start.
func TestWorkerHelpListsEveryCommand(t *testing.T) {
	started := map[string]bool{"run": true, "exec": true}
	for _, c := range workerCmd.Commands() {
		if c.Hidden || started[c.Name()] || c.Name() == "help" {
			continue
		}
		if !strings.Contains(workerCmd.Long, "nagent worker "+c.Name()+" ") {
			t.Errorf("`nagent worker --help` does not list %q", c.Name())
		}
	}
}
