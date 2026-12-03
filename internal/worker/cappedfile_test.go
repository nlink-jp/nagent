package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A child's output is kept up to its cap and the rest counted, so a
// child cannot fill the disk; the file is not reached through a link
// (design §11.5; the gap found by the review of the protections, §17.6).
func TestCappedFileKeepsUpToItsCapAndCountsTheRest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stdout")
	c, err := newCappedFile(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"12345", "67890ab", "cdef"} {
		if n, err := c.Write([]byte(p)); err != nil || n != len(p) {
			t.Fatalf("%q: %d %v", p, n, err)
		}
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(got), "1234567890\n") || !strings.Contains(string(got), "[nagent: 6 more bytes not kept]") {
		t.Fatalf("%q", got)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := newCappedFile(link, 10); err == nil {
		t.Fatal("a link was followed")
	}
	if MaxStdout != 1<<20 || MaxStderr != 256<<10 {
		t.Fatalf("caps %d %d, design §11.5 says 1 MiB and 256 KiB", MaxStdout, MaxStderr)
	}
	// The files the launch gives a child carry those caps (pre-release
	// pass 1 of v0.7.1, P1).
	run := t.TempDir()
	out, errOut, err := openChildOutputs(run)
	if err != nil {
		t.Fatal(err)
	}
	if out.limit != MaxStdout || errOut.limit != MaxStderr || filepath.Base(out.f.Name()) != StdoutFile || filepath.Base(errOut.f.Name()) != StderrFile {
		t.Fatalf("stdout %d %s, stderr %d %s", out.limit, out.f.Name(), errOut.limit, errOut.f.Name())
	}
	_, _ = out.Close(), errOut.Close()
	// Under its cap nothing is added.
	small := filepath.Join(t.TempDir(), "small")
	c, _ = newCappedFile(small, 10)
	_, _ = c.Write([]byte("ok"))
	_ = c.Close()
	if got, _ := os.ReadFile(small); string(got) != "ok" {
		t.Fatalf("%q", got)
	}
}
