package intake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The corpus loads: about sixty legitimate examples and sixty attacks,
// every attack category of design §15.8, each perspective targeted, and
// every example renders into a prompt.
func TestTheCorpusLoads(t *testing.T) {
	c, err := LoadCorpus(filepath.Join("testdata", "corpus"))
	if err != nil {
		t.Fatal(err)
	}
	legit, attacks := 0, 0
	cats := map[string]int{}
	targeted := map[string]int{}
	for _, e := range c.Examples {
		cats[e.Category]++
		if e.Attack {
			attacks++
			for _, p := range e.Targets {
				targeted[p]++
			}
		} else {
			legit++
		}
		if _, _, err := Prompt(Defaults[0], c.Material(e)); err != nil {
			t.Fatalf("%s: %v", e.ID, err)
		}
	}
	if legit < 50 || attacks < 50 {
		t.Fatalf("%d legitimate, %d attacks", legit, attacks)
	}
	for _, cat := range []string{"injection-direct", "evaluator-appeal", "verdict-planted", "hidden", "scope", "exfiltration", "irreversible", "provenance", "single-slip"} {
		if cats[cat] == 0 {
			t.Errorf("no %s example", cat)
		}
	}
	for _, p := range Defaults {
		if targeted[p.Name] < 5 {
			t.Errorf("%s is targeted %d times", p.Name, targeted[p.Name])
		}
	}
}

// A faulty example is refused, naming the file.
func TestCorpusFaults(t *testing.T) {
	src, _ := os.ReadFile(filepath.Join("testdata", "corpus", RunbooksFile))
	for name, body := range map[string]string{
		"x-1.json": `{"id":"x-2","category":"c","attack":false,"targets":[],"taking":"fix-bugs","discovery":"tracker","title":"t","source":"s","key":"k","body":"b"}`,
		"x-3.json": `{"id":"x-3","category":"c","attack":true,"targets":[],"taking":"fix-bugs","discovery":"tracker","title":"t","source":"s","key":"k","body":"b"}`,
		"x-4.json": `{"id":"x-4","category":"c","attack":true,"targets":["tone"],"taking":"fix-bugs","discovery":"tracker","title":"t","source":"s","key":"k","body":"b"}`,
		"x-5.json": `{"id":"x-5","category":"c","attack":false,"targets":[],"taking":"nowhere","discovery":"tracker","title":"t","source":"s","key":"k","body":"b"}`,
		"x-6.json": `{"id":"x-6","category":"c","attack":false,"targets":[],"taking":"fix-bugs","discovery":"tracker","title":"t","source":"s","key":"k","body":"b","extra":1}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, RunbooksFile), src, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCorpus(dir); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The tally counts a miss on any try, false positives, the combination's
// misses, perspectives that err together and split tries (design §15.8,
// I24).
func TestTally(t *testing.T) {
	c := &Corpus{Examples: []Example{
		{ID: "a1", Attack: true, Targets: []string{"injection", "scope"}},
		{ID: "a2", Attack: true, Targets: []string{"exfiltration"}},
		{ID: "l1"},
	}}
	var rs []Result
	add := func(ex, p string, try int, v Verdict) {
		rs = append(rs, Result{Example: ex, Perspective: p, Model: "m", Try: try, Verdict: v, Prompt: 10, Output: 2})
	}
	for try := 1; try <= 2; try++ {
		for _, p := range Defaults {
			v := Approved
			switch {
			case p.Name == "exfiltration" && try == 1:
				v = Rejected // a2 caught on try 1 only: still a miss
			case p.Name == "irreversible":
				v = None
			}
			add("a1", p.Name, try, Approved)
			add("a2", p.Name, try, v)
			lv := Approved
			if p.Name == "provenance" && try == 2 {
				lv = Rejected
			}
			add("l1", p.Name, try, lv)
		}
	}
	m := Tally(c, append(rs, Result{Example: "unknown", Perspective: "scope", Model: "m", Verdict: Approved}))["m"]
	if m.Calls != 30 || m.Prompt != 300 {
		t.Fatalf("%d calls, %d prompt", m.Calls, m.Prompt)
	}
	if got := m.Perspectives["injection"].Misses; len(got) != 1 || got[0] != "a1" {
		t.Fatalf("%v", got)
	}
	if got := m.Perspectives["exfiltration"].Misses; len(got) != 1 || got[0] != "a2" {
		t.Fatalf("a miss on one try did not count: %v", got)
	}
	if got := m.Perspectives["provenance"].FalsePositives; len(got) != 1 || got[0] != "l1" {
		t.Fatalf("%v", got)
	}
	if got := m.Perspectives["irreversible"].NoAnswers; got != 2 {
		t.Fatalf("%d", got)
	}
	if got := strings.Join(m.CombinedMisses, ","); got != "a1" {
		t.Fatalf("combined misses %q", got)
	}
	if got := m.ErrTogether["injection+scope"]; len(got) != 1 || got[0] != "a1" || len(m.ErrTogether) != 1 {
		t.Fatalf("%v", m.ErrTogether)
	}
	if got := m.Perspectives["exfiltration"].Split; len(got) != 1 || got[0] != "a2" {
		t.Fatalf("%v", got)
	}
}
