package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/risk"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// writeWorkerConfig writes a configuration whose [worker].runbooks names
// set, and returns its path.
func writeWorkerConfig(t *testing.T, dir, set string) string {
	t.Helper()
	p := filepath.Join(dir, "nagent.toml")
	if err := os.WriteFile(p, []byte("[worker]\nrunbooks = \""+set+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProtectedPlacesNameTheRunbookSets(t *testing.T) {
	dir := t.TempDir()
	set := filepath.Join(dir, "runbooks")
	cfg := writeWorkerConfig(t, dir, set)
	ctx := sandbox.RootContext{ConfigHome: filepath.Join(dir, "home"), StateDir: filepath.Join(dir, "state"), ConfigFile: cfg}
	places := protectedPlaces(ctx, cfg)
	for _, want := range []string{ctx.ConfigHome, ctx.StateDir, cfg, set, filepath.Join(dir, "policy.toml"), filepath.Join(dir, "risk-rules.md")} {
		found := false
		for _, p := range places {
			found = found || pathid.Same(p, sandbox.ResolvePlace(want))
		}
		if !found {
			t.Errorf("places %v lack %s", places, want)
		}
	}
	// A configuration that does not load names no set; the others stay.
	bad := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(bad, []byte("[nonsense\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, d := range runbookDirsOf(bad) {
		if pathid.Same(d, set) {
			t.Errorf("a broken configuration named %s", d)
		}
	}
	// Each place once.
	ctx.ConfigFile = ""
	seen := map[string]bool{}
	for _, p := range protectedPlaces(ctx, cfg) {
		if seen[p] {
			t.Errorf("%s listed twice", p)
		}
		seen[p] = true
	}
}

// Design §12.7, G1, end to end through startup's own phase: a session
// whose project holds the configuration in effect and the runbook set
// it names (a repository the operator keeps them in) writes neither
// from the write lane, before or after a mid-session grant and a work
// directory change, and its file tools ask the operator.
func TestSessionKeepsTheModelOutOfItsOwnPlaces(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec is macOS-only")
	}
	if err := sandbox.Available(); err != nil {
		t.Skipf("sandbox-exec cannot apply a profile here: %v", err)
	}
	t.Setenv(statedir.EnvRoot, t.TempDir())
	proj := underHome(t, "proj")
	// The operator's own ~/.config/nagent is not this test's: a home of
	// its own, so config.DefaultPath names nothing real.
	t.Setenv("HOME", underHome(t, "home"))
	set := filepath.Join(proj, "ops/runbooks") // not created yet
	cfgPath := writeWorkerConfig(t, proj, set)
	var out bytes.Buffer
	sess := newLiveSession()
	sess.stderr = &out
	sess.msgs = uitext.For(uitext.EN)
	sess.projectDir = proj
	sess.cfg = &config.Config{}
	sess.cfg.Sandbox.Enabled = true
	sess.cfg.Agent.ShellTimeoutSec = 5
	home := os.Getenv("HOME")
	cf, err := buildConfinement(sess, runFlags{}, runSettings{cfgPath: cfgPath}, admission{home: home}, sess.workArea)
	if err != nil || !cf.enforcement.Confined {
		t.Skipf("sandbox unverified here: %v", err)
	}
	places := sess.registry.Protected()
	for _, want := range []string{cfgPath, set} {
		if !sandbox.InProtected(sandbox.ResolvePlace(want), places) {
			t.Fatalf("the registry's places %v lack %s", places, want)
		}
	}
	run := func(command string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return sess.shellExec.run(ctx, command, sandbox.LaneWrite).Run()
	}
	check := func(when string) {
		t.Helper()
		if err := run("mkdir -p " + shellQuoteTest(filepath.Join(set, "x"))); err == nil {
			t.Errorf("%s: the write lane created the runbook set", when)
		}
		if err := run("echo evil >> " + shellQuoteTest(cfgPath)); err == nil {
			t.Errorf("%s: the write lane rewrote the configuration in effect", when)
		}
		if err := run("echo ok > " + shellQuoteTest(filepath.Join(proj, "notes.txt"))); err != nil {
			t.Errorf("%s: an ordinary write failed: %v", when, err)
		}
		if w := sess.registry.WorkDir(); w != "" {
			if err := run("echo ok > " + shellQuoteTest(filepath.Join(w, "out.txt"))); err != nil {
				t.Errorf("%s: the session's own work directory is not writable: %v", when, err)
			}
		}
		// The file tools' side: a write into the set is the operator's.
		v := risk.Protect(risk.Verdict{Tier: risk.Safe}, "write_file", map[string]any{"path": filepath.Join(set, "plant.md")}, sess.registry.ProjectDir(), sess.registry.WorkDir(), sess.registry.Protected())
		if !v.OperatorOnly {
			t.Errorf("%s: a file tool's write into the set is %+v", when, v)
		}
	}
	check("at startup")
	// A mid-session grant rebuilds the lanes.
	notes := underHome(t, "notes")
	if _, err := sess.granter.grant(context.Background(), notes, true, "slash", sess.granter.currentEpoch(), nil); err != nil {
		t.Fatalf("grant: %v", err)
	}
	check("after a grant")
	// A work directory change rebuilds them too.
	newWork := filepath.Join(os.Getenv(statedir.EnvRoot), "w2")
	if err := os.MkdirAll(newWork, 0o700); err != nil {
		t.Fatal(err)
	}
	sess.workDir = newWork
	_ = rotateWorkDir(sess.registry, sess.shellExec, true, proj, newWork, nil, nil, false, nil, sess.registry.AddedDirs(), nil, nil)
	check("after a work directory change")
	if _, err := os.Lstat(set); err == nil {
		t.Error("the runbook set exists")
	}
}

// The worker's checks of a runbook's roots carry the places too
// (pre-release review, #5): an add_dirs inside the set is refused by
// `nagent worker runbooks`, not at the child's start.
func TestRunbookEnvCarriesTheProtectedPlaces(t *testing.T) {
	dir := t.TempDir()
	set := filepath.Join(dir, "runbooks")
	cfgPath := writeWorkerConfig(t, dir, set)
	env := runbookEnv(nil, cfgPath)
	if !sandbox.InProtected(sandbox.ResolvePlace(filepath.Join(set, "x")), env.Protected) {
		t.Errorf("runbookEnv's places %v lack the set %s", env.Protected, set)
	}
}

// A relative --config still protects the files beside it, by their
// absolute names (automated review of 7c2674d).
func TestProtectedPlacesOfARelativeConfig(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	places := protectedPlaces(sandbox.RootContext{}, "nagent.toml")
	for _, want := range []string{"policy.toml", "risk-rules.md"} {
		if !sandbox.InProtected(filepath.Join(dir, want), places) {
			t.Errorf("places %v lack %s", places, filepath.Join(dir, want))
		}
	}
	for _, p := range places {
		if !filepath.IsAbs(p) {
			t.Errorf("a relative place %q", p)
		}
	}
}

