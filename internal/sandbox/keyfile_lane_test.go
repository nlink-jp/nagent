package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// UnderHomeCredentialDir is what api_key_file trusts to keep a key out of
// the read lane (design §10.6, decision P5). It must agree with the real
// profile on every shape the pre-release review found: a key under the
// home's keys directory is denied and accepted; a ".ssh" outside the
// home, a "../" escape, and a keys directory that is a link into a
// dotfiles tree are readable by the read lane, so they must be refused.
func TestUnderHomeCredentialDirAgreesWithTheReadLane(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec is macOS-only")
	}
	if err := Available(); err != nil {
		t.Skipf("sandbox-exec cannot apply a profile here: %v", err)
	}
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	proj, err := os.MkdirTemp(realHome, ".nagent-keyfile-test-")
	if err != nil {
		t.Skip("cannot create a directory under home")
	}
	defer func() { _ = os.RemoveAll(proj) }()
	proj, _ = filepath.EvalSymlinks(proj)
	home := filepath.Join(proj, "home")
	write := func(p string) string {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("SECRET\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write(filepath.Join(home, ".config", "nagent", "keys", "k"))
	sshElsewhere := write(filepath.Join(proj, "work", ".ssh", "k"))
	write(filepath.Join(home, "notes", "k"))
	escape := filepath.Join(home, ".config", "nagent", "keys", "..", "..", "..", "notes", "k")
	dot := write(filepath.Join(proj, "dotfiles", "keys", "k"))
	linkedHome := filepath.Join(proj, "home2")
	if err := os.MkdirAll(filepath.Join(linkedHome, ".config", "nagent"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(dot), filepath.Join(linkedHome, ".config", "nagent", "keys")); err != nil {
		t.Fatal(err)
	}
	throughLink := filepath.Join(linkedHome, ".config", "nagent", "keys", "k")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	readable := func(h, p string) bool {
		scratch, _ := ResolveWriteDir(t.TempDir())
		profile, err := LaneProfile(LaneRead, Spec{ProjectDir: proj, Home: h, DenyExec: DefaultDenyExec, ReadScratch: scratch})
		if err != nil {
			t.Fatal(err)
		}
		argv := Wrap(profile, "/bin/bash", "cat "+shellQuote(p))
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		out, _ := cmd.CombinedOutput()
		return strings.Contains(string(out), "SECRET")
	}
	for _, c := range []struct {
		name, home, path string
	}{
		{"keys dir under home", home, good},
		{".ssh outside home", home, sshElsewhere},
		{"../ escape", home, escape},
		{"keys dir linked into dotfiles", linkedHome, throughLink},
	} {
		resolved, err := filepath.EvalSymlinks(filepath.Clean(c.path))
		if err != nil {
			t.Fatal(err)
		}
		accepted := UnderHomeCredentialDir(c.home, resolved)
		// The real file is what the read lane would open by its own path.
		if r := readable(c.home, resolved); r == accepted {
			t.Errorf("%s: accepted=%v, and the read lane can read %s: %v — they must disagree", c.name, accepted, resolved, r)
		}
	}
}
