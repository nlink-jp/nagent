package runbook

import "testing"

// The fingerprint of a runbook with a model set is what it was before the
// configuration became two files (design §23.12): the value below is
// what nagent at 3d50724 gave for this runbook, printed there and pinned
// here. A change of the fingerprint's form sends every approved entry
// back to review, so it comes with a new FingerprintVersion and a new
// value here — never with one alone.
func TestFingerprintOfAModelSetIsPinned(t *testing.T) {
	rb := Runbook{Raw: []byte("kind = \"task\"\ncan = [\"read_project\"]\nmodel_set = \"mixed\"\n"),
		Tools: []string{"read_file", "mcp__gh__list"}, ShellLane: "read", ModelSet: "mixed",
		Dests: []UseDest{
			{Use: "main", Dest: "vertex project=proj-b location=global bucket=bkt-b"},
			{Use: "risk", Dest: "openai origin=http://localhost:1234"},
			{Use: "summary", Dest: "vertex project=proj-b location=global bucket="},
			{Use: "librarian", Dest: "openai origin=http://localhost:1234"},
		}}
	const want = "27771d6286ca4b68faa1d630af737f60ebaaf7e426793ad7cff5608e4903f8a2"
	if got := fingerprintWith(rb, map[string][]byte{"gh": []byte("def")}); got != want {
		t.Fatalf("fingerprint = %s, want %s (FingerprintVersion %s)", got, want, FingerprintVersion)
	}
}
