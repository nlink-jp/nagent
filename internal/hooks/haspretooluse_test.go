package hooks

import "testing"

// Range A S10 (from lagent 8c9ad65 internal/hooks/hooks_test.go:186):
// HasPreToolUse says whether a pre-tool hook is configured.
func TestHasPreToolUse(t *testing.T) {
	if New(Hooks{}, nil).HasPreToolUse() {
		t.Error("no hooks, but HasPreToolUse")
	}
	if !New(Hooks{PreToolUse: []Hook{{Matcher: "shell_exec", Command: "true"}}}, nil).HasPreToolUse() {
		t.Error("a pre-tool hook, but not HasPreToolUse")
	}
	if New(Hooks{SessionStart: []Hook{{Command: "true"}}}, nil).HasPreToolUse() {
		t.Error("a session-start hook counted as a pre-tool hook")
	}
}
