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
	"github.com/nlink-jp/nagent/internal/risk"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/uitext"
)

func needSandboxForPlaces(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	if err := sandbox.Available(); err != nil {
		t.Skipf("no sandbox: %v", err)
	}
}

func placesSession(t *testing.T, proj string) (*liveSession, *bytes.Buffer) {
	var out bytes.Buffer
	sess := newLiveSession()
	sess.stderr = &out
	sess.msgs = uitext.For(uitext.EN)
	sess.projectDir = proj
	sess.cfg = &config.Config{}
	sess.cfg.Sandbox.Enabled = true
	sess.cfg.Agent.ShellTimeoutSec = 5
	return sess, &out
}

// The policy's temporary file and lock beside a --config elsewhere are
// places: the save writes the temporary file with os.WriteFile, which
// follows a link (design §12.7, upstream reconciliation; gem-agent
// 981af58).
func TestPolicyTmpAndLockAreProtected(t *testing.T) {
	needSandboxForPlaces(t)
	t.Setenv(statedir.EnvRoot, t.TempDir())
	proj := underHome(t, "proj")
	t.Setenv("HOME", underHome(t, "home"))
	cfgPath := filepath.Join(proj, "cfg", "nagent.toml")
	_ = os.MkdirAll(filepath.Dir(cfgPath), 0o755)
	_ = os.WriteFile(cfgPath, []byte("# config\n"), 0o600)
	policy := config.PolicyPath(cfgPath)
	sess, _ := placesSession(t, proj)
	if _, err := buildConfinement(sess, runFlags{}, runSettings{cfgPath: cfgPath}, admission{home: os.Getenv("HOME")}, sess.workArea); err != nil || !sess.registry.Confined() {
		t.Skipf("sandbox unverified: %v", err)
	}
	places := sess.registry.Protected()
	for _, want := range []string{cfgPath, policy, policy + ".tmp", policy + ".lock"} {
		if !sandbox.InProtected(sandbox.ResolvePlace(want), places) {
			t.Errorf("places lack %s", filepath.Base(want))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := sess.shellExec.run(ctx, "ln -s /dev/null "+shellQuoteTest(policy+".tmp"), sandbox.LaneWrite).Run(); err == nil {
		t.Errorf("the write lane planted a link at the policy's temporary name")
	}
	for _, f := range []string{policy + ".tmp", policy + ".lock"} {
		v := risk.Protect(risk.Verdict{Tier: risk.Safe}, "write_file", map[string]any{"path": f}, sess.registry.ProjectDir(), sess.registry.WorkDir(), sess.registry.Protected())
		if !v.OperatorOnly {
			t.Errorf("file tool write of %s is %+v", filepath.Base(f), v)
		}
	}
}

// A skill kept as a link in <config home>/skills is a place: every
// session loads its SKILL.md (design §12.7, upstream reconciliation;
// gem-agent 981af58).
func TestSkillLinkIsAPlace(t *testing.T) {
	home := underHome(t, "home")
	t.Setenv("HOME", home)
	t.Setenv(statedir.EnvRoot, filepath.Join(home, ".local", "state", "nagent"))
	dot := underHome(t, "dot")
	_ = os.MkdirAll(filepath.Join(home, ".config", "nagent", "skills"), 0o755)
	if err := os.Symlink(dot, filepath.Join(home, ".config", "nagent", "skills", "b")); err != nil {
		t.Fatal(err)
	}
	places := rootBaseContext("").Protected
	if !sandbox.InProtected(sandbox.ResolvePlace(filepath.Join(dot, "SKILL.md")), places) {
		t.Errorf("places %v lack nagent's own skill kept as a link", places)
	}
}
