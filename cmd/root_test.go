package cmd

import (
	"bytes"
	"testing"
)

// TestVersionFlagPrintsTheVersion pins --version: a Homebrew formula's
// `brew test` and `make verify-release` both run it and look for the
// version string (CONVENTIONS §Scaffold checklist).
func TestVersionFlagPrintsTheVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	root := newRootCmd("v0.1.0-test", &out, &errOut)
	root.SetArgs([]string{"--version"})
	if err := root.Execute(); err != nil {
		t.Fatalf("--version: %v", err)
	}
	if got, want := out.String(), "nagent v0.1.0-test\n"; got != want {
		t.Fatalf("--version printed %q, want %q", got, want)
	}
	if errOut.Len() != 0 {
		t.Fatalf("--version wrote to stderr: %q", errOut.String())
	}
}

// TestNoVersionSubcommand pins design §5.2: nagent has no `version`
// subcommand (gem-agent is canonical, and there a positional "version" is
// the first message). The version is shown by --version only.
func TestNoVersionSubcommand(t *testing.T) {
	root := newRootCmd("v0.1.0-test", &bytes.Buffer{}, &bytes.Buffer{})
	for _, c := range root.Commands() {
		if c.Name() == "version" {
			t.Fatal("a version subcommand exists; nagent shows its version with --version only")
		}
	}
}
