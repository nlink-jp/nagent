package cmd

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const hostileText = "answer\x1b]52;c;RVNDUFdO\a\x1b[2J\rtail\n"

// A terminal gets the text inert; a pipe or a file gets every byte, which is
// gem-agent ADR-0042 §4's contract for the reader it was written for.
func TestInertStreamsOnlyWhereATerminalReads(t *testing.T) {
	for _, tc := range []struct {
		name           string
		outTTY, errTTY bool
		wantOut        string
		wantErr        string
	}{
		{"both terminals", true, true, "answer]52;c;RVNDUFdO[2Jtail\n", "answer]52;c;RVNDUFdO[2Jtail\n"},
		{"stdout piped, stderr a terminal", false, true, hostileText, "answer]52;c;RVNDUFdO[2Jtail\n"},
		{"neither a terminal", false, false, hostileText, hostileText},
	} {
		var out, errOut bytes.Buffer
		c := &cobra.Command{}
		c.SetOut(&out)
		c.SetErr(&errOut)
		inertStreams(c, func(w io.Writer) bool {
			return (w == &out && tc.outTTY) || (w == &errOut && tc.errTTY)
		})
		fmt.Fprint(c.OutOrStdout(), hostileText)
		fmt.Fprint(c.ErrOrStderr(), hostileText)
		if out.String() != tc.wantOut || errOut.String() != tc.wantErr {
			t.Errorf("%s: stdout %q, stderr %q; want %q, %q", tc.name, out.String(), errOut.String(), tc.wantOut, tc.wantErr)
		}
	}
}

// A buffer is not a terminal; the check must not wrap what tests and pipes
// hand the command.
func TestTerminalWriterRefusesANonFile(t *testing.T) {
	if terminalWriter(&bytes.Buffer{}) {
		t.Fatal("a bytes.Buffer was taken for a terminal")
	}
}

// Every command writes to a terminal through the inert streams: the hook
// that runs before it (its own PersistentPreRunE or the nearest parent's)
// wraps a terminal (gem-agent ADR-0093 §3) — `sessions` shows outside
// text, and so do the worker's commands.
func TestEveryCommandWritesInertToATerminal(t *testing.T) {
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
			hook = hook.Parent()
		}
		if hook == nil {
			t.Errorf("%s: nothing makes its terminal output inert", c.CommandPath())
			return
		}
		var buf bytes.Buffer
		c.SetOut(&buf)
		if err := hook.PersistentPreRunE(c, nil); err != nil {
			t.Errorf("%s: %v", c.CommandPath(), err)
		}
		_, _ = c.OutOrStdout().Write([]byte("a\x1b[2Jb\n"))
		c.SetOut(nil)
		c.SetErr(nil)
		if strings.ContainsRune(buf.String(), 0x1b) {
			t.Errorf("%s: an escape reached the terminal", c.CommandPath())
		}
	}
	walk(rootCmd)
}
