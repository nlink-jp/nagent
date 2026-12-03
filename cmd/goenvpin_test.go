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
	// Named here, not read from the list the pinning walks, so a name
	// dropped from it is caught. GOENV keeps the real go env file
	// (GOFLAGS, GOPROXY, GOPRIVATE and the like).
	for _, k := range []string{"GOENV", "GOPATH", "GOMODCACHE", "GOCACHE"} {
		v := os.Getenv(k)
		if k == "GOENV" && v == "off" {
			continue
		}
		if v == "" || v == home || strings.HasPrefix(filepath.Clean(v), filepath.Clean(home)+string(filepath.Separator)) {
			t.Errorf("%s = %q is not pinned outside the test's home %q", k, v, home)
		}
	}
}

// The go command's telemetry is off in the tests' home, so no telemetry
// child writes there after the home is removed.
func TestGoTelemetryIsOffInTheTestHome(t *testing.T) {
	conf, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(conf, "go", "telemetry", "mode"))
	if err != nil || string(b) != "off" {
		t.Fatalf("%q %v", b, err)
	}
}
