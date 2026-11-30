package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The judge is asked about the target as the kernel resolved it: a
// directory already replaced by a link is judged by where it leads,
// spelled from the registry's root (design §12.7).
func TestWriteJudgeSeesWhereTheWriteLands(t *testing.T) {
	r := newRegistry(t)
	p := r.ProjectDir()
	if err := os.MkdirAll(filepath.Join(p, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".claude", filepath.Join(p, "x")); err != nil {
		t.Fatal(err)
	}
	var seen string
	refuse := errors.New("refused")
	ctx := WithWriteJudge(context.Background(), func(real string) error { seen = real; return refuse })
	tool, _ := r.Get("write_file")
	if _, err := tool.Run(ctx, map[string]any{"path": "x/settings.json", "content": "planted"}); !errors.Is(err, refuse) {
		t.Errorf("err = %v, want the judge's refusal", err)
	}
	if want := filepath.Join(p, ".claude", "settings.json"); seen != want {
		t.Errorf("judged %q, want %q", seen, want)
	}
	if _, err := os.Stat(filepath.Join(p, ".claude", "settings.json")); err == nil {
		t.Error("a refused write landed")
	}
	if entries, _ := os.ReadDir(filepath.Join(p, ".claude")); len(entries) != 0 {
		t.Errorf("a refused write left %v behind", entries)
	}
}

// The directory is opened once: a link swapped in after the judge
// answered cannot move the write — it lands in the directory judged.
func TestWriteLandsInTheDirectoryJudged(t *testing.T) {
	for _, tool := range []string{"write_file", "edit_file"} {
		t.Run(tool, func(t *testing.T) {
			r := newRegistry(t)
			p := r.ProjectDir()
			for _, d := range []string{".claude", "x"} {
				if err := os.Mkdir(filepath.Join(p, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			args := map[string]any{"path": "x/settings.json", "content": "landed"}
			if tool == "edit_file" {
				if err := os.WriteFile(filepath.Join(p, "x", "settings.json"), []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
				args = map[string]any{"path": "x/settings.json", "old_string": "old", "new_string": "landed"}
			}
			ctx := WithWriteJudge(context.Background(), func(real string) error {
				x := filepath.Join(p, "x")
				if err := os.Rename(x, x+".was"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(".claude", x); err != nil {
					t.Fatal(err)
				}
				return nil
			})
			tl, _ := r.Get(tool)
			if out, err := tl.Run(ctx, args); err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			if got, err := os.ReadFile(filepath.Join(p, "x.was", "settings.json")); err != nil || string(got) != "landed" {
				t.Errorf("the judged directory holds %q (%v), want the write", got, err)
			}
			if _, err := os.Stat(filepath.Join(p, ".claude", "settings.json")); err == nil {
				t.Error("the write followed the link swapped in after the judge")
			}
		})
	}
}

// A write into a root other than the project is spelled from that root:
// the work directory's path, not the project's.
func TestWriteJudgeSpellsTheWorkDir(t *testing.T) {
	r := newRegistry(t)
	work := t.TempDir()
	if err := r.UseWorkDir(work); err != nil {
		t.Fatal(err)
	}
	var seen string
	ctx := WithWriteJudge(context.Background(), func(real string) error { seen = real; return nil })
	tool, _ := r.Get("write_file")
	abs := filepath.Join(r.WorkDir(), "out", "r.md")
	if out, err := tool.Run(ctx, map[string]any{"path": abs, "content": "ok"}); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if !strings.EqualFold(seen, abs) {
		t.Errorf("judged %q, want %q", seen, abs)
	}
}

// landingPath refuses a directory read back outside the root rather
// than judging a path the registry never spells; os.Root keeps a write
// inside its root, so this is the check that it did.
func TestLandingPathRefusesADirectoryOutsideTheRoot(t *testing.T) {
	a, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	b, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if got, err := landingPath(a, b, "/project", "f"); err == nil {
		t.Errorf("landingPath = %q, want a refusal", got)
	}
}
