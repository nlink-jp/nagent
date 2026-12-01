package runbook

import (
	"fmt"
	"strings"
	"testing"
)

// sets is a configuration's model sets as cmd supplies them; dests can be
// changed between loads.
type sets map[string][]UseDest

func (s sets) env(f *fixture) Env {
	env := f.canEnv()
	env.ModelSets = func(name string) ([]UseDest, bool) {
		d, ok := s[name]
		return d, ok
	}
	return env
}

func dests(main, risk string) []UseDest {
	return []UseDest{{Use: "main", Dest: main}, {Use: "risk", Dest: risk}, {Use: "summary", Dest: main}, {Use: "librarian", Dest: risk}}
}

// model_set names a set the worker's configuration defines; none and
// "default" load to [model.*] (design §14.4).
func TestModelSetResolves(t *testing.T) {
	f := newFixture(t)
	s := sets{DefaultModelSet: dests("vertex project=p location=l bucket=", "vertex project=p location=l bucket="), "local": dests("openai origin=http://localhost:1234", "openai origin=http://localhost:1234")}
	f.write("label.md", taskWith(`can = ["read_project"]`))
	set, err := Load(f.set, s.env(f))
	if err != nil {
		t.Fatal(err)
	}
	none, _ := set.Find("label")
	f.write("label.md", taskWith("can = [\"read_project\"]\nmodel_set = \"default\""))
	set, _ = Load(f.set, s.env(f))
	def, _ := set.Find("label")
	if none.ModelSet != DefaultModelSet || def.ModelSet != DefaultModelSet || fmt.Sprint(none.Dests) != fmt.Sprint(def.Dests) || len(def.Dests) != 4 {
		t.Fatalf("%+v / %+v", none, def)
	}
	f.write("label.md", taskWith("can = [\"read_project\"]\nmodel_set = \"local\""))
	set, err = Load(f.set, s.env(f))
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := set.Find("label")
	if loc.ModelSet != "local" || loc.Dests[0].Dest != "openai origin=http://localhost:1234" {
		t.Fatalf("%+v", loc)
	}
	for _, bad := range []string{`model_set = "nowhere"`, `model_set = ""`} {
		f.write("label.md", taskWith("can = [\"read_project\"]\n"+bad))
		if _, err := Load(f.set, s.env(f)); err == nil || !strings.Contains(err.Error(), "label: model_set") {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	// Without the configuration's sets only default is known.
	f.write("label.md", taskWith("can = [\"read_project\"]\nmodel_set = \"local\""))
	if _, err := f.loadCan(); err == nil || !strings.Contains(err.Error(), "model_set \"local\"") {
		t.Fatal(err)
	}
	f.write("label.md", taskWith("can = [\"read_project\"]\nmodel_set = \"default\""))
	f.mustLoadCan()
}

// Where data goes is in the fingerprint; what only changes the cost or
// the judge is not (design §14.5, decision B-Q3). cmd builds Dest from
// the destination alone, so a model, thinking level or profile name
// change reaches the runbook as the same Dest.
func TestFingerprintFollowsWhereDataGoes(t *testing.T) {
	f := newFixture(t)
	s := sets{DefaultModelSet: dests("vertex project=p location=l bucket=", "vertex project=p location=l bucket="), "local": dests("openai origin=http://localhost:1234", "openai origin=http://localhost:1234")}
	f.write("label.md", taskWith("can = [\"read_project\"]\nmodel_set = \"local\""))
	fp := func() string {
		t.Helper()
		set, err := Load(f.set, s.env(f))
		if err != nil {
			t.Fatal(err)
		}
		rb, _ := set.Find("label")
		return rb.Hash
	}
	first := fp()
	// Shown details that are not where data goes.
	s["local"] = []UseDest{{Use: "main", Profile: "renamed", Model: "other", Thinking: "high", Dest: "openai origin=http://localhost:1234"}, {Use: "risk", Dest: "openai origin=http://localhost:1234"}, {Use: "summary", Dest: "openai origin=http://localhost:1234"}, {Use: "librarian", Dest: "openai origin=http://localhost:1234"}}
	if fp() != first {
		t.Fatal("a detail that is not a destination changed the fingerprint")
	}
	for i := range 4 {
		d := dests("openai origin=http://localhost:1234", "openai origin=http://localhost:1234")
		d[i].Dest = "vertex project=p location=l bucket="
		s["local"] = d
		if fp() == first {
			t.Fatalf("use %d moved to Vertex and the fingerprint stayed", i)
		}
	}
	s["local"] = dests("openai origin=http://localhost:1234", "openai origin=http://localhost:1234")
	if fp() != first {
		t.Fatal("restoring the set did not restore the fingerprint")
	}
	// The set's name is in it even when the destinations match.
	s["other"] = s["local"]
	f.write("label.md", taskWith("can = [\"read_project\"]\nmodel_set = \"other\""))
	renamedFile := fp()
	set, _ := Load(f.set, s.env(f))
	rb, _ := set.Find("label")
	c := &checker{env: s.env(f)}
	rb.ModelSet = "local"
	if c.fingerprint(rb) == renamedFile {
		t.Fatal("the set's name is not in the fingerprint")
	}
	// default's destination is in it too.
	f.write("label.md", taskWith(`can = ["read_project"]`))
	before := fp()
	s[DefaultModelSet] = dests("vertex project=q location=l bucket=", "vertex project=p location=l bucket=")
	if fp() == before {
		t.Fatal("[model.*]'s destination changed and the fingerprint stayed")
	}
}
