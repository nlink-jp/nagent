package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The routes to the rest of a cut result (design B-tools-05, J-tools-1:
// the route text without lagent's allotment). Adapted from lagent
// 8c9ad65 internal/tools/allot_test.go, cut by each tool's own cap.

// routeLines writes a file of n distinct, equally long lines.
func routeLines(t *testing.T, dir, name string, n int) {
	t.Helper()
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %06d %s\n", i, strings.Repeat("x", 60))
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A line window past the read cap ends on a whole line and names the
// next one; the dropped lines are still counted.
func TestReadFileLineWindowEndsOnALineAndNamesTheNext(t *testing.T) {
	r := newRegistry(t)
	routeLines(t, r.ProjectDir(), "big.txt", 5000)
	out, err := run(t, r, "read_file", map[string]any{"path": "big.txt", "start_line": float64(1), "end_line": float64(5000)})
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`\[showing lines 1–(\d+) of 5000\] \[start_line=(\d+) reads on\]`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no route in %q", out[len(out)-200:])
	}
	last, _ := strconv.Atoi(m[1])
	next, _ := strconv.Atoi(m[2])
	if next != last+1 || last >= 5000 {
		t.Errorf("shown through line %d, route reads on from %d", last, next)
	}
	body := out[:strings.Index(out, "\n[showing")]
	whole := regexp.MustCompile(`^line \d{6} x{60}$`)
	for _, l := range strings.Split(body, "\n") {
		if !whole.MatchString(l) {
			t.Fatalf("a line was cut: %q", l)
		}
	}
	if !strings.Contains(out, "more line(s) of the window not shown") {
		t.Errorf("the dropped lines are not counted: %q", out[len(out)-200:])
	}
	// A window that fits names no route.
	out, _ = run(t, r, "read_file", map[string]any{"path": "big.txt", "start_line": float64(10), "end_line": float64(20)})
	if strings.Contains(out, "reads on") {
		t.Errorf("a window that fits named a route: %q", out[len(out)-120:])
	}
}

// A line longer than the cap is cut, and the note says a byte window
// reads it whole.
func TestACutLongLineNamesTheByteWindow(t *testing.T) {
	r := newRegistry(t)
	if err := os.WriteFile(filepath.Join(r.ProjectDir(), "long.txt"), []byte(strings.Repeat("z", readCap+100)+"\nshort\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, r, "read_file", map[string]any{"path": "long.txt", "start_line": float64(1), "end_line": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "offset/length reads a long line whole") {
		t.Errorf("no route for the cut line: %q", out[len(out)-160:])
	}
}

// A listing or a search cut at the output cap says to narrow it; one
// that fits says nothing.
func TestCutListingsSayHowToNarrow(t *testing.T) {
	r := newRegistry(t)
	dir := filepath.Join(r.ProjectDir(), "many")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 400 {
		name := fmt.Sprintf("file-with-a-fairly-long-name-%04d.txt", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("needle "+strings.Repeat("y", 80)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// list_tree elides a big directory at its per-directory cap, so its
	// fixture is many directories of a few files each.
	for d := range 60 {
		sub := filepath.Join(r.ProjectDir(), "tree", fmt.Sprintf("directory-%02d", d))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 30 {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("another-fairly-long-file-name-%02d.txt", i)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"search_files", map[string]any{"pattern": "needle"}},
		{"list_tree", map[string]any{}},
	} {
		out, err := run(t, r, c.name, c.args)
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > OutputCap && !strings.Contains(out, narrowRoute) {
			t.Errorf("%s cut names no route: %q", c.name, out[max(len(out)-200, 0):])
		}
		if !strings.Contains(out, narrowRoute) {
			t.Errorf("%s was not cut — the fixture is too small: %d bytes", c.name, len(out))
		}
	}
	out, _ := run(t, r, "search_files", map[string]any{"pattern": "needle", "path": "many/file-with-a-fairly-long-name-0001.txt"})
	if strings.Contains(out, narrowRoute) {
		t.Errorf("a search that fits named a route: %q", out)
	}
}
