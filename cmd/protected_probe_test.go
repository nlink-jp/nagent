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
	"github.com/nlink-jp/nagent/internal/workdir"
)

// A session started in nagent's configuration home stays confined: the
// startup check proves the ordinary write in the work directory, which
// lies in the protected state directory and is allowed again, and skips
// it with no work directory; the notice is said once and the probes
// leave nothing (design §12.7, upstream reconciliation; gem-agent
// 981af58; pre-release pass 1 of v0.7.1, P2).
func TestSessionInConfigHomeStaysConfined(t *testing.T) {
	needSandboxForPlaces(t)
	for _, withWork := range []bool{true, false} {
		t.Run(map[bool]string{true: "with a work directory", false: "without one"}[withWork], func(t *testing.T) {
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
			if withWork {
				w, err := workdir.Ensure(proj, "s1")
				if err != nil {
					t.Fatal(err)
				}
				sess.workArea.workDir = w
			}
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
			for _, d := range []string{proj, sess.workArea.workDir} {
				if d == "" {
					continue
				}
				entries, _ := os.ReadDir(d)
				for _, e := range entries {
					if strings.HasPrefix(e.Name(), ".nagent-lane-probe-") {
						t.Errorf("probe left in %s: %s", d, e.Name())
					}
				}
			}
		})
	}
}
