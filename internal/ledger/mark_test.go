package ledger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Every change moves the mark, reading does not, and a mark that does not
// read is replaced by the next change (design §31.4).
func TestTheMarkMovesWithEveryChange(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	last := ""
	moved := func(what string, want bool) {
		t.Helper()
		m, err := s.Mark()
		if err != nil || (m != last) != want {
			t.Fatalf("%s: mark %q after %q, %v", what, m, last, err)
		}
		last = m
	}
	moved("nothing yet", false)
	e, err := s.Add(New{Runbook: "a", Body: "b", MaxAttempts: 1, State: Review})
	if err != nil {
		t.Fatal(err)
	}
	moved("add", true)
	if all, bad, err := s.List(); err != nil || bad != 0 || len(all) != 1 {
		t.Fatalf("the mark is taken for an entry: %d %d %v", len(all), bad, err)
	}
	moved("list", false)
	if _, err := s.Move(e.ID, []string{Review}, Rejected, "no", nil); err != nil {
		t.Fatal(err)
	}
	moved("move", true)
	if err := os.WriteFile(filepath.Join(s.Dir, markFile), []byte("../x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Mark(); err == nil {
		t.Fatalf("read %q", m)
	}
	s.Now = func() time.Time { return time.Now().Add(400 * 24 * time.Hour) }
	if _, err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	moved("prune", true)
}

func TestAtMakesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ledger")
	if m, err := At(dir).Mark(); m != "" || err != nil {
		t.Fatal(m, err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("made the ledger's directory")
	}
}
