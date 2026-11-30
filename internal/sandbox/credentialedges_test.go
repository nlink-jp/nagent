package sandbox

import "testing"

// From lagent 8c9ad65 TestPersistentAndCredentialRulesAgree: the edges of
// the segment matching that nagent's lists did not pin.
func TestCredentialPathEdges(t *testing.T) {
	for _, p := range []string{".aws/credentials", "~/.npmrc", "~/.config/gh/hosts.yml"} {
		if !CredentialPath(p) {
			t.Errorf("%q not credential", p)
		}
	}
	// A sibling that shares a credential directory's prefix, and a name
	// that only ends in a credential spelling, are not credentials.
	for _, p := range []string{"~/.config/mcp-bridge-docs/README.md", "docs/mcp-bridge/notes.md", "data.docker/config.json", "backup.ssh/notes"} {
		if CredentialPath(p) {
			t.Errorf("%q wrongly credential", p)
		}
	}
}
