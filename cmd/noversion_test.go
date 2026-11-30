package cmd

import "testing"

// Design §5.2 and the RFP's command list: nagent has --version and no
// `version` subcommand (lagent had one; gem-agent did not, and the
// settlement takes gem-agent's). `nagent version` is therefore a first
// message, as `gem-agent version` was — this pins that no subcommand of
// the name comes back unnoticed.
func TestNoVersionSubcommand(t *testing.T) {
	for _, c := range rootCmd.Commands() {
		if c.Name() == "version" {
			t.Fatalf("a version subcommand is registered (%q); the design keeps --version only", c.Use)
		}
		for _, alias := range c.Aliases {
			if alias == "version" {
				t.Fatalf("%q has the alias version", c.Name())
			}
		}
	}
	// --version itself is TestVersionFlag's.
}
