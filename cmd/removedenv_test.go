package cmd

import (
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/spf13/cobra"
)

// Every command stops at its entry while a removed variable is set
// (design §23.5): the hook that runs before it — its own, or the nearest
// parent's — is the one that checks. A subcommand given a hook of its own
// that leaves the check out fails here.
func TestEveryCommandStopsOnARemovedVariable(t *testing.T) {
	for _, name := range config.RemovedEnvNames() {
		t.Setenv(name, "")
	}
	hookOf := func(c *cobra.Command) *cobra.Command {
		for h := c; h != nil; h = h.Parent() {
			if h.PersistentPreRunE != nil {
				return h
			}
		}
		return nil
	}
	var all []*cobra.Command
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		all = append(all, c)
		for _, k := range c.Commands() {
			walk(k)
		}
	}
	walk(rootCmd)
	if len(all) < 10 {
		t.Fatalf("%d commands: the walk is broken", len(all))
	}
	for _, c := range all {
		h := hookOf(c)
		if h == nil {
			t.Errorf("%s: no hook", c.CommandPath())
			continue
		}
		if err := h.PersistentPreRunE(c, nil); err != nil {
			t.Errorf("%s: stopped with nothing set: %v", c.CommandPath(), err)
		}
	}
	t.Setenv("NAGENT_API_KEY", "sk-must-not-show")
	for _, c := range all {
		err := hookOf(c).PersistentPreRunE(c, nil)
		if describesOnly(c) {
			// cobra's own help and completion commands, there once a
			// test has run the root: they are let through.
			if err != nil {
				t.Errorf("%s: stopped: %v", c.CommandPath(), err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: runs with NAGENT_API_KEY set", c.CommandPath())
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, "NAGENT_API_KEY (write [backend.<name>].api_key_file") || strings.Contains(msg, "sk-must-not-show") {
			t.Errorf("%s: %s", c.CommandPath(), msg)
		}
		c.SetOut(nil)
		c.SetErr(nil)
	}
	rootCmd.SetOut(nil)
	rootCmd.SetErr(nil)
}

// The commands that read the configuration and go on without it — the
// runbook commands' default target, the ledger's language, import's
// record — stop with the same error, and so do the ones that read no
// model settings at all: `nagent worker runbooks confirm` used to
// complain of a configuration it had not loaded (design §23.5).
func TestCommandsStopBeforeTheirWorkOnARemovedVariable(t *testing.T) {
	ledgerHome(t, "")
	for _, name := range config.RemovedEnvNames() {
		t.Setenv(name, "")
	}
	t.Setenv("NAGENT_MODEL", "a-model-that-must-not-show")
	for _, args := range [][]string{
		{"worker", "runbooks", "confirm", "label"},
		{"worker", "runbooks"},
		{"worker", "ledger"},
		{"worker", "status"},
		{"trust"},
		{"import", "gem-agent"},
		{"sessions"},
		{"workdirs"},
		// An old-shape file never reaches the loader that would say so:
		// for migrate the entry is the only place it is said.
		{"migrate"},
	} {
		out, err := runCmd(t, args...)
		if err == nil {
			t.Errorf("nagent %s: ran with NAGENT_MODEL set:\n%s", strings.Join(args, " "), out)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, "NAGENT_MODEL (write [model.main].name)") || strings.Contains(msg+out, "a-model-that-must-not-show") {
			t.Errorf("nagent %s: %s\n%s", strings.Join(args, " "), msg, out)
		}
	}
	// The commands cobra supplies answer too: `nagent help` is `nagent
	// --help`, and a completion script calls __complete on every TAB.
	for _, args := range [][]string{
		{"help"},
		{"help", "worker"},
		{"completion", "zsh"},
		{cobra.ShellCompRequestCmd, "wor"},
		{cobra.ShellCompNoDescRequestCmd, "wor"},
	} {
		out, err := runCmd(t, args...)
		if err != nil || strings.Contains(out, "NAGENT_MODEL") {
			t.Errorf("nagent %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	// A command of nagent's own is not let through for being named like
	// one of them.
	for _, c := range []*cobra.Command{rootCmd, workerCmd, migrateCmd} {
		if describesOnly(c) {
			t.Errorf("%s is let through", c.CommandPath())
		}
	}
	// --version and --help answer as before: they are how an operator
	// finds out what this nagent is.
	prev := rootCmd.Version
	rootCmd.Version = "v0.0.0-test"
	t.Cleanup(func() { rootCmd.Version = prev })
	for _, flag := range []string{"version", "help"} {
		out, err := runCmd(t, "--"+flag)
		if err != nil || strings.Contains(out, "NAGENT_MODEL") {
			t.Errorf("nagent --%s: %v\n%s", flag, err, out)
		}
		// cobra keeps a flag's value between runs of the one root
		// command the tests share.
		if f := rootCmd.Flags().Lookup(flag); f != nil {
			_ = f.Value.Set("false")
			f.Changed = false
		}
	}
}
