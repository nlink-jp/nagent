package sandbox

import (
	"strings"
	"testing"
)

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

// nagent's key files for a worker under launchd (design §10.6, decision
// P5) are credential material: the read lane is denied them, and the
// config refuses a key file anywhere it is not.
func TestNagentKeysAreCredentials(t *testing.T) {
	for _, p := range []string{"/Users/u/.config/nagent/keys/local.key", "~/.config/nagent/keys/a"} {
		if !CredentialPath(p) {
			t.Errorf("%s is not credential material", p)
		}
	}
	if CredentialPath("/Users/u/.config/nagent/config.toml") {
		t.Error("the config itself became credential material")
	}
	found := false
	for _, f := range CredentialFilters("/Users/u") {
		if strings.Contains(f, "/Users/u/.config/nagent/keys") {
			found = true
		}
	}
	if !found {
		t.Error("the read lane's profile does not deny ~/.config/nagent/keys")
	}
}
