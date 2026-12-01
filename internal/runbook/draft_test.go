package runbook

import (
	"strings"
	"testing"
)

func bp(b bool) *bool { return &b }

func fullDraft(proj string) Draft {
	return Draft{
		Name: "find", Kind: KindDiscovery, Description: "find \"issues\"\twith\\odd text",
		Project: proj, ReadDirs: []string{proj}, Can: []string{"read_project"}, Tools: []string{"mcp__gh__issue_read"},
		Feeds: []string{"label"}, MaxTasks: 5,
		Trigger: Trigger{Cron: "0 8 * * 1-5", CatchUp: bp(false)},
		Limits:  Limits{MaxAwake: "10m", MaxTurns: 20},
		Budget:  Budget{TokensPerRun: 1000},
		Enabled: bp(false),
		Body:    "\n  Look.\n+++\nThen report.\n\n",
	}
}

// A draft's bytes load back to the draft (design §12.3, G11).
func TestDraftRoundTrips(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	d := fullDraft(f.proj)
	set, err := LoadWith(f.set, f.canEnv(), Overlay{Runbooks: map[string][]byte{"find": d.Bytes()}})
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	rb, _ := set.Find("find")
	if err := CheckDraft(d, rb); err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	if !rb.Disabled || rb.Body != "Look.\n+++\nThen report." {
		t.Fatalf("%+v", rb)
	}
	if !strings.HasPrefix(string(d.Bytes()), "+++\nenabled = false\n") {
		t.Fatal("enabled = false is not the head's first line")
	}
	// Any item that differs is named.
	other := d
	other.Description = "else"
	if err := CheckDraft(other, rb); err == nil || !strings.Contains(err.Error(), "description") {
		t.Fatalf("got %v", err)
	}
	other = d
	other.Body = "else"
	if err := CheckDraft(other, rb); err == nil || !strings.Contains(err.Error(), "body") {
		t.Fatalf("got %v", err)
	}
}

// A hand-written runbook's add_dirs and read_dirs are kept when the TUI
// rewrites it from a draft that carries them (G11).
func TestDraftKeepsDirectories(t *testing.T) {
	f := newFixture(t)
	d := Draft{Name: "label", Kind: KindTask, Description: "d", Project: f.proj, AddDirs: []string{f.proj}, ReadDirs: []string{f.root},
		Can: []string{"edit_project"}, Limits: Limits{MaxAwake: "5m", MaxAttempts: 2}, Budget: Budget{TokensPerRun: 9}, Criteria: "done", Body: "b"}
	set, err := LoadWith(f.set, f.canEnv(), Overlay{Runbooks: map[string][]byte{"label": d.Bytes()}})
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	rb, _ := set.Find("label")
	if err := CheckDraft(d, rb); err != nil || len(rb.AddDirs) != 1 || len(rb.ReadDirs) != 1 || rb.Attempts != 2 {
		t.Fatalf("%v %+v", err, rb)
	}
}
