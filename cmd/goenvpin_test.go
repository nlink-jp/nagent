package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The go command's caches stay where they were before the tests took a
// home of their own: a `go build` from a test does not download a module
// cache into the test's home and leave it behind (pre-release pass 1 of
// v0.7.2).
func TestGoCachesStayOutsideTheTestHome(t *testing.T) {
	home := os.Getenv("HOME")
	for _, k := range goEnvPinned {
		v := os.Getenv(k)
		if v == "" {
			t.Errorf("%s is not pinned", k)
			continue
		}
		if v == home || strings.HasPrefix(filepath.Clean(v), filepath.Clean(home)+string(filepath.Separator)) {
			t.Errorf("%s = %q lies in the test's home %q", k, v, home)
		}
	}
}
