package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A link inside the project that climbs out of its own directory —
// `packages/app/shared -> ../../shared`, the shape of a workspace — is an
// ordinary place to write, edit and make a directory in: each directory
// on the way is opened from the root, not inside the previous element
// (design §12.7, upstream reconciliation; gem-agent ea1dc31).
func TestWriteThroughALinkThatClimbsStaysOrdinary(t *testing.T) {
	r := newRegistry(t)
	p := r.ProjectDir()
	for _, d := range []string{"shared", "packages/app"} {
		if err := os.MkdirAll(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p, "shared", "util.ts"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../shared", filepath.Join(p, "packages/app/shared")); err != nil {
		t.Fatal(err)
	}
	var seen []string
	ctx := WithWriteJudge(context.Background(), func(real string) error { seen = append(seen, real); return nil })
	wf, _ := r.Get("write_file")
	ef, _ := r.Get("edit_file")
	if out, err := wf.Run(ctx, map[string]any{"path": "packages/app/shared/new.ts", "content": "n"}); err != nil {
		t.Errorf("write_file: %s: %v", out, err)
	}
	if out, err := ef.Run(ctx, map[string]any{"path": "packages/app/shared/util.ts", "old_string": "old", "new_string": "new"}); err != nil {
		t.Errorf("edit_file: %s: %v", out, err)
	}
	if out, err := wf.Run(ctx, map[string]any{"path": "packages/app/shared/sub/x.ts", "content": "x"}); err != nil {
		t.Errorf("write_file into a missing directory: %s: %v", out, err)
	}
	for _, f := range []string{"new.ts", "util.ts", "sub/x.ts"} {
		if _, err := os.Stat(filepath.Join(p, "shared", f)); err != nil {
			t.Errorf("shared/%s: %v", f, err)
		}
	}
	for _, real := range seen {
		if !strings.HasPrefix(real, filepath.Join(p, "shared")+"/") {
			t.Errorf("judged %q, want it under the project's shared/", real)
		}
	}
}
