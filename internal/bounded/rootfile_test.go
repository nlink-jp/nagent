package bounded

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadRootFileFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "target"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if raw, _, err := ReadRootFile(root, "link", 100); err == nil {
		t.Fatalf("a link inside the root was followed: %q", raw)
	}
	if _, _, err := ReadRootFile(root, "sub", 100); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory: %v", err)
	}
	if _, _, err := ReadRootFile(root, "missing", 100); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, _, err := ReadRootFile(root, "target", 3); err == nil || !strings.Contains(err.Error(), "larger than 3 bytes") {
		t.Fatalf("cap: %v", err)
	}
	raw, st, err := ReadRootFile(root, "target", 100)
	if err != nil || string(raw) != "secret" || st.Size() != 6 {
		t.Fatalf("%q %v", raw, err)
	}
}

func TestOpenRootNoFollowRefusesALinkSwappedIn(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "file")
	for _, f := range []string{name, filepath.Join(dir, "target")} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	afterLstat = func() {
		_ = os.Remove(name)
		_ = os.Symlink("target", name)
	}
	defer func() { afterLstat = nil }()
	if f, _, err := OpenRootNoFollow(root, "file"); err == nil || !strings.Contains(err.Error(), "changed") {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("%v", err)
	}
}
