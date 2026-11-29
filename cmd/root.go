// Package cmd is nagent's command line.
//
// This is the Phase 2 step 1 scaffold (docs/en/development-plan.md): the
// root command answers --version and nothing else yet. gem-agent's cmd/
// replaces it in step 2.
package cmd

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
)

// newRootCmd builds the root command. It takes its streams so a test can
// read what the command prints without touching the process's own.
func newRootCmd(version string, out, errOut io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "nagent",
		Short:         "Agent runtime for Vertex AI Gemini and local LLMs",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(c *cobra.Command, _ []string) error {
			return c.Help()
		},
	}
	root.SetVersionTemplate("nagent {{.Version}}\n")
	root.SetOut(out)
	root.SetErr(errOut)
	return root
}

// Execute runs the root command and exits non-zero on error.
func Execute(version string) {
	root := newRootCmd(version, os.Stdout, os.Stderr)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "nagent:", err)
		os.Exit(1)
	}
}
