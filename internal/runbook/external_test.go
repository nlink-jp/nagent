package runbook

import (
	"strings"
	"testing"
	"time"
)

// A runbook may be started from outside (design §27.3): a discovery with
// external alone is complete, a task that can be called runs with no
// approval as a timed one does, and an idle one never can.
func TestExternalDeclaration(t *testing.T) {
	f := newFixture(t)
	f.write("find.md", strings.Replace(discovery(), `every = "30m"`, "external = true\n"+`min_interval = "10m"`, 1))
	f.write("label.md", task("[trigger]", "external = true", `min_interval = "1h"`))
	f.write("tidy.md", idle())
	set, err := f.load()
	if err != nil {
		t.Fatal(err)
	}
	find, _ := set.Find("find")
	if !find.External() || find.Timed() || find.MinInterval != 10*time.Minute || !find.RunsUnapproved() {
		t.Fatalf("find %+v", find)
	}
	label, _ := set.Find("label")
	if !label.External() || label.Timed() || label.MinInterval != time.Hour || !label.RunsUnapproved() {
		t.Fatalf("label %+v", label)
	}
	tidy, _ := set.Find("tidy")
	if tidy.External() || tidy.MinInterval != 0 {
		t.Fatalf("tidy %+v", tidy)
	}
}

// A task with neither a schedule nor external still waits for approval.
func TestATaskNotCalledWaitsForApproval(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", task())
	set, err := f.load()
	if err != nil {
		t.Fatal(err)
	}
	label, _ := set.Find("label")
	if label.External() || label.RunsUnapproved() {
		t.Fatalf("label %+v", label)
	}
}

// Being callable is named in the confirmation's diff, not only "the
// declaration" (design §27.3), and a compact entry keeps it.
func TestChangesNameTheCall(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", task("[trigger]", "external = true", `min_interval = "10m"`))
	set, err := f.load()
	if err != nil {
		t.Fatal(err)
	}
	label, _ := set.Find("label")
	e := elementsOf(label)
	if e.Call != "10m" {
		t.Fatalf("call %q", e.Call)
	}
	was := e
	was.Call, was.Head = "", "old"
	ch := Changes(was, e)
	if len(ch) != 2 || ch[0].What != "call" || ch[0].Was != "" || ch[0].Now != "10m" || ch[1].What != "head" {
		t.Fatalf("%+v", ch)
	}
	compact := Elements{FingerprintVersion: e.FingerprintVersion, Rest: e.Rest, Compact: true, File: e.File, Head: "old", Body: e.Body}
	if ch := Changes(compact, e); len(ch) != 2 || ch[0].What != "call" {
		t.Fatalf("%+v", ch)
	}
	// An entry written before calls existed reads as not callable: a
	// runbook that is not callable shows no change.
	plain := Elements{Head: "h", Body: "b", File: "f"}
	if ch := Changes(plain, plain); len(ch) != 0 {
		t.Fatalf("%+v", ch)
	}
}

// external and min_interval survive a draft's trip (design §27.3).
func TestDraftCarriesTheCall(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	d := fullDraft(f.proj)
	d.Trigger = Trigger{External: true, MinInterval: "15m"}
	set, err := LoadWith(f.set, f.canEnv(), Overlay{Runbooks: map[string][]byte{"find": d.Bytes()}})
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	rb, _ := set.Find("find")
	if err := CheckDraft(d, rb); err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	if !rb.External() || rb.MinInterval != 15*time.Minute {
		t.Fatalf("%+v", rb)
	}
	other := d
	other.Trigger.MinInterval = "20m"
	if err := CheckDraft(other, rb); err == nil || !strings.Contains(err.Error(), "trigger.min_interval") {
		t.Fatalf("got %v", err)
	}
}
