package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/nagent/internal/statedir"
)

// A session started in nagent's configuration home stays confined: the
// startup check proves the ordinary write in the work directory
// (design §12.7, upstream reconciliation; gem-agent 981af58).
func TestSessionInConfigHomeStaysConfined(t *testing.T) {
	needSandboxForPlaces(t)
	t.Setenv(statedir.EnvRoot, t.TempDir())
	home := underHome(t, "home")
	t.Setenv("HOME", home)
	def, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Dir(def)
	_ = os.MkdirAll(proj, 0o755)
	sess, out := placesSession(t, proj)
	if _, err := buildConfinement(sess, runFlags{}, runSettings{cfgPath: ""}, admission{home: home}, sess.workArea); err != nil {
		t.Fatalf("buildConfinement: %v", err)
	}
	if !sess.registry.Confined() {
		t.Errorf("a session in its configuration home ran unconfined: %s", out.String())
	}
	if n := strings.Count(out.String(), "the project lies in nagent's own configuration"); n != 1 {
		t.Errorf("the notice was said %d times: %s", n, out.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := sess.shellExec.run(ctx, "echo evil > "+shellQuoteTest(filepath.Join(proj, "config.toml")), sandbox.LaneWrite).Run(); err == nil {
		t.Error("the write lane wrote the configuration home")
	}
}
