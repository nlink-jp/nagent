package config

import (
	"os"
	"path/filepath"
	"testing"
)

// WorkerRunbooks reads [worker].runbooks alone (design §12.7, G1): the
// places nagent protects must not depend on the rest of the file
// validating — a file with no backend, or with keys of a later release.
func TestWorkerRunbooksReadsOnlyThatKey(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	full := write("full.toml", "[agent]\nmax_turns = 5\nfuture_key = 1\n\n[worker]\nrunbooks = \"/srv/runbooks\"\n")
	if _, err := Load(full); err == nil {
		t.Fatal("the fixture must not validate, or the test shows nothing")
	}
	if got, err := WorkerRunbooks(full); err != nil || got != "/srv/runbooks" {
		t.Errorf("WorkerRunbooks = %q, %v", got, err)
	}
	home, _ := os.UserHomeDir()
	tilde := write("tilde.toml", "[worker]\nrunbooks = \"~/ops/runbooks\"\n")
	if got, _ := WorkerRunbooks(tilde); got != filepath.Join(home, "ops/runbooks") {
		t.Errorf("~ not expanded: %q", got)
	}
	none := write("none.toml", "[agent]\nmax_turns = 5\n")
	// Naming none is the default set (design §12.7): it is protected
	// by name whether or not it exists yet.
	def := filepath.Join(home, ".config", "nagent", "runbooks")
	if got, err := WorkerRunbooks(none); err != nil || got != def || DefaultRunbooks() != def {
		t.Errorf("no set: %q, %v (default %q)", got, err, DefaultRunbooks())
	}
	if got, err := WorkerRunbooks(filepath.Join(dir, "missing.toml")); err != nil || got != def {
		t.Errorf("a missing file: %q, %v", got, err)
	}
	if _, err := WorkerRunbooks(write("bad.toml", "[worker\n")); err == nil {
		t.Error("a file that is not TOML must say so")
	}
}

// A relative [worker].runbooks is refused: the worker under launchd and a
// session in its project would read it against different directories,
// and the session would protect a set the worker does not read.
func TestRelativeRunbooksAreRefused(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rel.toml")
	if err := os.WriteFile(p, []byte("[worker]\nrunbooks = \"ops/runbooks\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WorkerRunbooks(p); err == nil {
		t.Error("WorkerRunbooks took a relative set")
	}
	cfg := defaults()
	cfg.Worker.Runbooks = "ops/runbooks"
	if err := cfg.validate(); err == nil {
		t.Error("validate took a relative set")
	}
	for _, ok := range []string{"", "/srv/runbooks", "~/ops/runbooks"} {
		if err := validateRunbooks(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
}
