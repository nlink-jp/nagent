package risk

import "testing"

// From lagent 8c9ad65 TestCredentialReadsAreOperatorOnly (its PathJudged
// part): the tools whose real path is resolved before judging, and the
// ones judged on their arguments as given. nagent's set is gem-agent's
// (verification F6), with read_document and summarize_file in it.
func TestJudgesPath(t *testing.T) {
	for _, name := range []string{"write_file", "edit_file", "read_file", "view_image", "file_info", "read_document", "summarize_file"} {
		if !JudgesPath(name) {
			t.Errorf("JudgesPath(%s) = false — the rule tier would judge its spelling, not its real path", name)
		}
	}
	for _, name := range []string{"list_files", "list_tree", "search_files", "shell_exec", "mcp__x__y", "save_memory"} {
		if JudgesPath(name) {
			t.Errorf("JudgesPath(%s) = true", name)
		}
	}
}
