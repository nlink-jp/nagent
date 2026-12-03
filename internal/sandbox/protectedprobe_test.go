package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A project inside one of nagent's own places is written by no write-lane
// command, so the startup check proves the ordinary write in the work
// directory instead, and skips it when there is none; the cage is still
// told from none by the persistent-name probe (design §12.7, upstream
// reconciliation).
func TestVerifyWriteLaneInAProtectedProject(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("sandbox-exec is macOS-only")
	}
	if err := Available(); err != nil {
		t.Skipf("sandbox-exec cannot apply a profile here: %v", err)
	}
	base, err := ResolveWriteDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(base, "conf")
	work := filepath.Join(base, "state", "work")
	for _, d := range []string{proj, work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		spec Spec
	}{
		{"with a work directory", Spec{ProjectDir: proj, WorkDir: work, Protected: []string{proj}}},
		{"without one", Spec{ProjectDir: proj, Protected: []string{proj}}},
	} {
		profile, err := LaneProfile(LaneWrite, c.spec)
		if err != nil {
			t.Fatal(err)
		}
		if left, err := VerifyWriteLane(profile, c.spec); err != nil || len(left) != 0 {
			t.Errorf("%s: a protected project failed the check: %v %v", c.name, err, left)
		}
		if _, err := VerifyWriteLane("(version 1)(allow default)", c.spec); err == nil {
			t.Errorf("%s: an allow-everything profile passed", c.name)
		}
	}
	// A cage that runs programs and refuses the persistent name but
	// cannot write where the ordinary write is proved fails the check:
	// in the work directory for a protected project, in the project
	// otherwise.
	plainProj := filepath.Join(base, "plain")
	if err := os.MkdirAll(plainProj, 0o755); err != nil {
		t.Fatal(err)
	}
	denyWrites := func(dirs ...string) string {
		p := "(version 1)(allow default)(deny file-write*"
		for _, d := range dirs {
			p += ` (subpath "` + d + `")`
		}
		return p + ")"
	}
	for _, c := range []struct {
		name, profile, says string
		spec                Spec
	}{
		{"a protected project whose work directory cannot be written", denyWrites(proj, work), "ordinary file in the work directory", Spec{ProjectDir: proj, WorkDir: work, Protected: []string{proj}}},
		{"a project that cannot be written", denyWrites(plainProj), "ordinary project file", Spec{ProjectDir: plainProj}},
	} {
		if _, err := VerifyWriteLane(c.profile, c.spec); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: passed the check (%v)", c.name, err)
		}
	}
	for _, d := range []string{proj, work, plainProj} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".nagent-lane-probe-") {
				t.Errorf("probe left behind in %s: %s", d, e.Name())
			}
		}
	}
}
