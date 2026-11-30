package risk

import "testing"

// Design §12.7, G1: a file tool's write into one of nagent's own places
// is the operator's to approve, even where the project contains it (a
// session started in ~/.config, or in a repository holding the runbook
// set). The kernel side is sandbox.Spec.Protected.
func TestProtectRaisesWritesIntoTheProtectedPlaces(t *testing.T) {
	const project = "/u/x/.config"
	work := "/u/x/.local/state/nagent/p/work/s1"
	places := []string{"/u/x/.config/nagent", "/u/x/.local/state/nagent", "/u/x/repo/runbooks"}
	write := func(tool, p string) Verdict {
		args := map[string]any{"path": p, "content": "x", "old": "a", "new": "b"}
		v := Classify(tool, true, args, project, work)
		return Protect(v, tool, args, project, work, places)
	}
	for _, c := range []struct{ tool, path string }{
		{"write_file", "nagent/config.toml"}, // relative to the project
		{"edit_file", "/u/x/.config/nagent/config.toml"},
		{"write_file", "/u/x/.config/nagent/runbooks/plant.md"},
		{"write_file", "/u/x/.config/NAGENT/hooks.toml"}, // the volume folds case
		{"write_file", "nagent"},
	} {
		if v := write(c.tool, c.path); v.Tier != Review || !v.OperatorOnly {
			t.Errorf("%s(%q) = %v operatorOnly=%v, want operator-only review", c.tool, c.path, v.Tier, v.OperatorOnly)
		}
	}
	// Outside the project and the work directory, Classify blocks
	// already; Protect leaves the block as it is.
	for _, p := range []string{"/u/x/repo/runbooks/plant.md", "/u/x/.local/state/nagent/worker/ledger/x/entry.json"} {
		if v := write("write_file", p); v.Tier != Block {
			t.Errorf("write_file(%q) = %v, want the block outside the roots", p, v.Tier)
		}
	}
	// The session's own work directory lies in the state directory and
	// stays an ordinary place to write.
	if v := write("write_file", work+"/out.txt"); v.Tier != Safe {
		t.Errorf("a work-directory write = %v (%s), want safe", v.Tier, v.Reason)
	}
	// Elsewhere in the project, nothing changes.
	for _, p := range []string{"git/ignore", "/u/x/.config/nagent2/x", "nagent-notes.md"} {
		if v := write("write_file", p); v.Tier != Safe {
			t.Errorf("write_file(%q) = %v (%s), want safe", p, v.Tier, v.Reason)
		}
	}
	// A Block stays a Block, and other tools are not this rule's.
	blocked := Verdict{Tier: Block, Reason: "b"}
	if v := Protect(blocked, "write_file", map[string]any{"path": "nagent/x"}, project, work, places); v.Tier != Block {
		t.Errorf("a block became %v", v.Tier)
	}
	safe := Verdict{Tier: Safe}
	if v := Protect(safe, "read_file", map[string]any{"path": "nagent/config.toml"}, project, work, places); v.Tier != Safe {
		t.Errorf("a read became %v", v.Tier)
	}
	if v := Protect(safe, "write_file", map[string]any{"path": "nagent/config.toml"}, project, work, nil); v.Tier != Safe {
		t.Errorf("no places, yet %v", v.Tier)
	}
}
