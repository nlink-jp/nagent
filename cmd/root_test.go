package cmd

import (
	"bytes"
	"strings"
	"testing"
)

// TestVersionFlag pins the --version contract: a Homebrew formula's
// `brew test` runs `nagent --version`, so the flag must always answer
// with the injected version string (CONVENTIONS.md §Scaffold checklist).
func TestVersionFlag(t *testing.T) {
	rootCmd.Version = "v9.9.9-test"
	buf := &bytes.Buffer{}
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"--version"})
	// rootCmd is shared: a --version left set made every later Execute
	// print the version and run nothing (a repeated run of the package
	// accepted `nagent -p ""`).
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		if f := rootCmd.Flags().Lookup("version"); f != nil {
			_ = f.Value.Set("false")
			f.Changed = false
		}
	})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("--version failed: %v", err)
	}
	got := buf.String()
	if !strings.Contains(got, "v9.9.9-test") {
		t.Fatalf("--version output %q does not contain the version string", got)
	}
}
