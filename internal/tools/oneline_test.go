package tools

import (
	"strings"
	"testing"
)

func TestOneLine(t *testing.T) {
	for in, want := range map[string]string{
		" a\r\n\u2028b\u00a0\u200bc ":      "a b c",
		"x\ty\u202ez\a":                    "x yz",
		"\n\t\u200b":                       "",
		"already one line. Two sentences.": "already one line. Two sentences.",
	} {
		if got := OneLine(in); got != want {
			t.Errorf("OneLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// The model's notes name every file the write lane denies inside the
// project, the older runtimes' project files included (pre-release
// review).
func TestTheLaneNotesNameEveryProtectedFile(t *testing.T) {
	desc := (&Registry{}).shellExec().Description
	for _, name := range []string{"AGENTS.md", "CLAUDE.md", "AGENT.md", "GEMINI.md", ".mcp.json", ".nagent.toml", ".gem-agent.toml", ".lagent.toml", ".claude/"} {
		if !strings.Contains(writeLaneDeniedNote, name) {
			t.Errorf("the write-lane note lacks %s", name)
		}
		if !strings.Contains(desc, name) {
			t.Errorf("shell_exec's description lacks %s", name)
		}
	}
}
