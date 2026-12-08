package cmd

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// Every hook wraps the root's streams too: cobra prints a subcommand's
// error through the root's stderr (design §12.7, upstream
// reconciliation; gem-agent e990a09).
func TestHooksWrapTheRootsStreams(t *testing.T) {
	prev := commandTerminal
	commandTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { commandTerminal = prev })
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, k := range c.Commands() {
			walk(k)
		}
		hook := c
		for hook != nil && hook.PersistentPreRunE == nil {
			if hook.PersistentPreRun != nil {
				t.Errorf("%s: PersistentPreRun replaces the hook", hook.CommandPath())
				return
			}
			hook = hook.Parent()
		}
		if hook == nil {
			t.Errorf("%s: no hook", c.CommandPath())
			return
		}
		var rootErr, out, errOut bytes.Buffer
		rootCmd.SetErr(&rootErr)
		c.SetOut(&out)
		c.SetErr(&errOut)
		if err := hook.PersistentPreRunE(c, nil); err != nil {
			t.Errorf("%s: %v", c.CommandPath(), err)
		}
		fmt.Fprint(c.OutOrStdout(), "a\x1b[2Jb\n")
		fmt.Fprint(c.ErrOrStderr(), "a\x1b[2Jb\n")
		fmt.Fprint(rootCmd.ErrOrStderr(), "a\x1b[2Jb\n")
		c.SetOut(nil)
		c.SetErr(nil)
		rootCmd.SetErr(nil)
		for i, got := range []string{out.String(), errOut.String(), rootErr.String()} {
			if strings.ContainsRune(got, 0x1b) {
				t.Errorf("%s: stream %d: escape reached the terminal: %q", c.CommandPath(), i, got)
			}
		}
	}
	walk(rootCmd)
}

// End to end: a subcommand's error through the root's stderr is inert.
func TestSubcommandErrorThroughTheRootIsInert(t *testing.T) {
	prev := commandTerminal
	commandTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { commandTerminal = prev })
	var rootErr bytes.Buffer
	rootCmd.SetErr(&rootErr)
	t.Cleanup(func() { rootCmd.SetOut(nil); rootCmd.SetErr(nil); rootCmd.SetArgs(nil) })
	sub := &cobra.Command{Use: "zz-hostile", RunE: func(*cobra.Command, []string) error { return fmt.Errorf("bad \x1b[2J text") }}
	rootCmd.AddCommand(sub)
	t.Cleanup(func() { rootCmd.RemoveCommand(sub) })
	rootCmd.SetArgs([]string{"zz-hostile"})
	_ = rootCmd.Execute()
	if strings.ContainsRune(rootErr.String(), 0x1b) {
		t.Errorf("escape reached the terminal through root stderr: %q", rootErr.String())
	}
}
