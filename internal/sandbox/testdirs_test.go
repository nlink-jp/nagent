package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// outsideScratchDir returns a fresh directory, links resolved, that no
// lane counts as shared scratch and that is not in the real home: TMPDIR
// is pointed at a fresh directory for the test and the one returned is
// beside it, both inside the system's own temporary directory. A test
// killed before its cleanup leaves nothing in the home.
func outsideScratchDir(t *testing.T) string {
	t.Helper()
	base, err := ResolveWriteDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, shared := range []string{"/private/tmp", "/private/var/tmp"} {
		if base == shared || strings.HasPrefix(base, shared+"/") {
			t.Fatalf("the test's temporary directory %s lies in the shared %s, which the sandbox treats as scratch: run the tests with TMPDIR set to a per-user directory", base, shared)
		}
	}
	tmp := filepath.Join(base, "tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	dir, err := os.MkdirTemp(base, "dir-")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
