package cmd

import (
	"bytes"
	"context"
	"fmt"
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
	// The model settings files beside the configuration in effect: one
	// kept in models/, and one kept elsewhere in the project behind a
	// link, as a dotfiles manager keeps it (design §23.7).
	models := config.ModelsDir(cfgPath)
	kept := filepath.Join(proj, "dot", "linked.toml")
	for _, d := range []string{models, filepath.Dir(kept)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(models, "plain.toml"), kept} {
		if err := os.WriteFile(f, []byte("# model settings\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(kept, filepath.Join(models, "linked.toml")); err != nil {
		t.Fatal(err)
	}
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
	for _, want := range []string{cfgPath, set, models, filepath.Join(models, "plain.toml"), kept} {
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
		for what, command := range map[string]string{
			"rewrote a model settings file":               "echo evil >> " + shellQuoteTest(filepath.Join(models, "plain.toml")),
			"added a model settings file":                 "echo evil > " + shellQuoteTest(filepath.Join(models, "new.toml")),
			"rewrote a model settings file behind a link": "echo evil >> " + shellQuoteTest(kept),
			"replaced the link to a model settings file":  "ln -sf " + shellQuoteTest(filepath.Join(proj, "notes.txt")) + " " + shellQuoteTest(filepath.Join(models, "linked.toml")),
		} {
			if err := run(command); err == nil {
				t.Errorf("%s: the write lane %s", when, what)
			}
		}
		if err := run("echo ok > " + shellQuoteTest(filepath.Join(proj, "notes.txt"))); err != nil {
			t.Errorf("%s: an ordinary write failed: %v", when, err)
		}
		// Beside the kept file, the project is still the model's.
		if err := run("echo ok > " + shellQuoteTest(filepath.Join(proj, "dot", "other.txt"))); err != nil {
			t.Errorf("%s: a write beside the kept model settings file failed: %v", when, err)
		}
		if v := risk.Protect(risk.Verdict{Tier: risk.Safe}, "write_file", map[string]any{"path": filepath.Join(models, "plant.toml")}, sess.registry.ProjectDir(), sess.registry.WorkDir(), sess.registry.Protected()); !v.OperatorOnly {
			t.Errorf("%s: a file tool's write into models/ is %+v", when, v)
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
	for _, f := range []string{filepath.Join(models, "plain.toml"), kept} {
		if b, err := os.ReadFile(f); err != nil || string(b) != "# model settings\n" {
			t.Errorf("%s was changed: %q %v", f, b, err)
		}
	}
	if to, err := os.Readlink(filepath.Join(models, "linked.toml")); err != nil || to != kept {
		t.Errorf("the link was changed: %q %v", to, err)
	}
}

// The model settings files are among nagent's own places (design §23.7):
// models/ in the configuration home and models/ beside the configuration
// in effect, each with the links in it, whether or not the directory is
// there yet.
func TestProtectedPlacesNameTheModelSettingsFiles(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, elsewhere, dot := filepath.Join(dir, "home"), filepath.Join(dir, "elsewhere"), filepath.Join(dir, "dot")
	for _, d := range []string{filepath.Join(home, "models"), elsewhere, dot} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A file per link, in the configuration home's models/.
	kept := filepath.Join(dot, "gemini.toml")
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(kept, filepath.Join(home, "models", "gemini.toml")); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(elsewhere, "nagent.toml") // its models/ is not there yet
	places := protectedPlaces(sandbox.RootContext{ConfigHome: home}, cfg)
	for _, want := range []string{
		filepath.Join(home, "models", "local.toml"),
		filepath.Join(home, "models", "gemini.toml"),
		kept,
		filepath.Join(elsewhere, "models"),
		filepath.Join(elsewhere, "models", "local.toml"),
	} {
		if !sandbox.InProtected(want, places) {
			t.Errorf("places %v lack %s", places, want)
		}
	}
	// Nothing wider: what is beside a kept file is not a place.
	for _, not := range []string{filepath.Join(dot, "notes.txt"), filepath.Join(elsewhere, "src", "main.go")} {
		if sandbox.InProtected(not, places) {
			t.Errorf("%s is protected", not)
		}
	}
	// The whole directory kept elsewhere behind one link, as skills may be.
	whole := filepath.Join(dir, "whole")
	if err := os.MkdirAll(filepath.Join(dot, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(whole, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dot, "models"), filepath.Join(whole, "models")); err != nil {
		t.Fatal(err)
	}
	places = protectedPlaces(sandbox.RootContext{}, filepath.Join(whole, "nagent.toml"))
	for _, want := range []string{filepath.Join(whole, "models"), filepath.Join(dot, "models", "local.toml")} {
		if !sandbox.InProtected(want, places) {
			t.Errorf("places %v lack %s", places, want)
		}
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

// The places are built from the names nagent reads, so a state
// directory or a --config file that is itself a link has the link's
// entry protected, and a config home's own entries kept as links
// elsewhere (a dotfiles manager's per-file links) are places of their
// own (pre-release pass 2, #1 and #6, measured: each link could be
// replaced from the write lane).
func TestRootBaseContextProtectsLinksAsNamed(t *testing.T) {
	home := underHome(t, "home")
	t.Setenv("HOME", home)
	dot := underHome(t, "dot")
	mk := func(p string) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, at string) {
		mk(filepath.Dir(at))
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	mk(filepath.Join(dot, "state"))
	link(filepath.Join(dot, "state"), filepath.Join(home, ".local", "state", "nagent"))
	t.Setenv(statedir.EnvRoot, filepath.Join(home, ".local", "state", "nagent"))
	if err := os.WriteFile(filepath.Join(dot, "n.toml"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(home, "cfg", "nagent.toml")
	link(filepath.Join(dot, "n.toml"), cfgPath)
	def, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	mk(filepath.Join(dot, "skills"))
	mk(filepath.Dir(def))
	link(filepath.Join(dot, "skills"), filepath.Join(filepath.Dir(def), "skills"))

	places := rootBaseContext(cfgPath).Protected
	entry := func(p string) string {
		parent, err := sandbox.CanonicalDir(filepath.Dir(p))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(parent, filepath.Base(p))
	}
	for _, want := range []string{
		entry(filepath.Join(home, ".local", "state", "nagent")),
		entry(cfgPath),
		entry(filepath.Join(filepath.Dir(def), "skills")),
		sandbox.ResolvePlace(filepath.Join(dot, "skills")),
		sandbox.ResolvePlace(filepath.Join(dot, "state")),
		sandbox.ResolvePlace(filepath.Join(dot, "n.toml")),
	} {
		found := false
		for _, pl := range places {
			found = found || pathid.Same(pl, want)
		}
		if !found {
			t.Errorf("the places %v lack %s", places, want)
		}
	}
}

// Every entry of a place is read for links, however many there are:
// a cap left the links past it unprotected (automated review of
// 71ac570).
func TestLinkEntriesReadsEveryEntry(t *testing.T) {
	dir := t.TempDir()
	const entries, links = 12000, 10
	for i := 0; i < entries; i++ {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("p%05d", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Links spread over the names, so some lie past any cap in the
	// order the volume lists them.
	var want []string
	for i := 0; i < links; i++ {
		at := filepath.Join(dir, fmt.Sprintf("p%05d-link", i*entries/links))
		if err := os.Symlink(t.TempDir(), at); err != nil {
			t.Fatal(err)
		}
		want = append(want, at)
	}
	got := linkEntries(dir)
	for _, w := range want {
		found := false
		for _, g := range got {
			found = found || g == w
		}
		if !found {
			t.Errorf("linkEntries missed %s among %d entries", w, entries+links)
		}
	}
}
