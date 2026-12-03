package runbook

import "testing"

// A task runbook whose tokens_per_run is more than the day's tokens never
// starts (design §16.2 Q16-5, §17.9); equal is fine, and discoveries and
// idle runbooks run cut to the day's remainder.
func TestNeverStarts(t *testing.T) {
	rb := func(name, kind string, per int64, disabled bool) Runbook {
		r := Runbook{Name: name, Disabled: disabled}
		r.Head.Kind, r.Head.Budget.TokensPerRun = kind, per
		return r
	}
	s := &Set{}
	s.Decl.Budget.DailyTokens = 1000
	s.Runbooks = []Runbook{
		rb("over", KindTask, 1001, false),
		rb("equal", KindTask, 1000, false),
		rb("under", KindTask, 999, false),
		rb("discovery", KindDiscovery, 5000, false),
		rb("idle", KindIdle, 5000, false),
		rb("off", KindTask, 2000, true),
	}
	var got []string
	for _, r := range s.NeverStarting() {
		got = append(got, r.Name)
	}
	if len(got) != 2 || got[0] != "over" || got[1] != "off" {
		t.Fatalf("%v", got)
	}
	for _, r := range s.Runbooks {
		want := r.Name == "over" || r.Name == "off"
		if s.NeverStarts(r) != want {
			t.Errorf("%s: %v", r.Name, !want)
		}
	}
}
