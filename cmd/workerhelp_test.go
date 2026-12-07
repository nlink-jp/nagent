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

// `nagent --help` says an OpenAI-compatible server need not be on this
// machine (design §21.2): the three it names are examples of one kind of
// destination, and an operator reading only them takes a hosted endpoint
// to be out of reach.
func TestRootHelpNamesAHostedEndpoint(t *testing.T) {
	long := strings.Join(strings.Fields(rootCmd.Long), " ")
	for _, want := range []string{
		"one on this machine (LM Studio, mlx-serve, Ollama)",
		"or a hosted endpoint",
	} {
		if !strings.Contains(long, want) {
			t.Errorf("`nagent --help` lacks %q:\n%s", want, rootCmd.Long)
		}
	}
}
