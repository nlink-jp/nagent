package cmd

import (
	"io"
	"os"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/inert"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// inertStreams makes the command's stdout and stderr inert where each one
// is a terminal, and leaves it alone where it is not (gem-agent ADR-0093 §3). The
// plain REPL and -p write the model's text to stdout and its tool details,
// approval prompts and questions to stderr; a terminal executes some of
// those bytes, a pipe or a file does not. This is `ls -q` / `ls -w`: the
// host's own convention for text it did not write.
//
// gem-agent ADR-0042 §4's contract — stdout is model text only — keeps its meaning for
// the reader it was written for: a program reading a pipe gets every byte.
//
// Called by every command's hook (commandEntry), so every later print
// is covered without knowing it. The TUI writes to the terminal through Bubble Tea,
// not through these streams, and makes its own text inert at its ingress.
func inertStreams(cmd *cobra.Command, isTerminal func(io.Writer) bool) {
	if w := cmd.OutOrStdout(); isTerminal(w) {
		cmd.SetOut(inert.Writer(w))
	}
	if w := cmd.ErrOrStderr(); isTerminal(w) {
		cmd.SetErr(inert.Writer(w))
	}
}

// commandEntry is every command's hook, the root's and that of any
// subcommand with a hook of its own: what happens before a command does
// anything.
//
// The streams come first, so that the error below is written through
// them. Then the removed environment variables (design §23.5): a command
// stops here with one of them set, whether or not it reads the
// configuration, and before the places that read it and go on without
// it — `nagent worker runbooks confirm` would otherwise complain of a
// configuration it never loaded. --help and --version do not come here.
func commandEntry(cmd *cobra.Command, _ []string) error {
	commandStreams(cmd, commandTerminal)
	return config.CheckRemovedEnv(os.Getenv)
}

// commandStreams makes the command's streams inert, and the root's,
// since cobra prints a subcommand's error through the root's stderr
// (design §12.7, upstream reconciliation). An inert writer is not
// wrapped twice.
func commandStreams(cmd *cobra.Command, isTerminal func(io.Writer) bool) {
	inertStreams(cmd, isTerminal)
	if r := cmd.Root(); r != cmd {
		inertStreams(r, isTerminal)
	}
}

// terminalWriter reports whether w is a terminal: the stream under an
// inert writer, so the answer is the same after inertStreams wrapped it.
func terminalWriter(w io.Writer) bool {
	f, ok := inert.Underlying(w).(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
