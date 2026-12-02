package runbook

import (
	"strings"
	"testing"

	"github.com/nlink-jp/toml"
)

const breakerBudget = "[budget]\ndaily_tokens = 1000\ndaily_runs = 5\n"

// [breaker] consecutive is 1 to 20; left out it is 0, the worker's
// default (design §16.3).
func TestBreakerConsecutive(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int
		bad  bool
	}{
		{breakerBudget, 0, false},
		{breakerBudget + "\n[breaker]\nconsecutive = 1\n", 1, false},
		{breakerBudget + "\n[breaker]\nconsecutive = 20\n", 20, false},
		{breakerBudget + "\n[breaker]\nconsecutive = 0\n", 0, true},
		{breakerBudget + "\n[breaker]\nconsecutive = 21\n", 0, true},
		{breakerBudget + "\n[breaker]\nconsecutive = -1\n", 0, true},
		{breakerBudget + "\n[breaker]\nconsecutives = 3\n", 0, true},
	} {
		f := newFixture(t)
		f.write(SetFile, tc.body)
		set, err := f.load()
		switch {
		case tc.bad && err == nil:
			t.Errorf("%q loaded", tc.body)
		case !tc.bad && err != nil:
			t.Errorf("%q: %v", tc.body, err)
		case !tc.bad && set.Decl.Breaker.Consecutive != tc.want:
			t.Errorf("%q: %d", tc.body, set.Decl.Breaker.Consecutive)
		case tc.bad && !strings.Contains(err.Error(), "breaker"):
			t.Errorf("%q: %v", tc.body, err)
		}
	}
}

// set.toml written from its declaration keeps [breaker], as a budget
// change that falls back to the declaration must (the precedent of I2).
func TestEncodeSetDeclKeepsTheBreaker(t *testing.T) {
	var d SetDecl
	d.Budget.DailyTokens, d.Budget.DailyRuns, d.Breaker.Consecutive = 10, 2, 7
	var back SetDecl
	if _, err := toml.Decode(string(EncodeSetDecl(d)), &back); err != nil || back.Breaker.Consecutive != 7 {
		t.Fatalf("%v %+v\n%s", err, back, EncodeSetDecl(d))
	}
	d.Breaker.Consecutive = 0
	if strings.Contains(string(EncodeSetDecl(d)), "breaker") {
		t.Fatal("an empty [breaker] written")
	}
	// A form a budget change cannot edit in place (an inline table)
	// is written again from its declaration, [breaker] and all.
	raw := []byte("budget = { daily_tokens = 1000, daily_runs = 5 }\n\n[breaker]\nconsecutive = 4\n")
	out, inPlace, err := WithBudget(raw, 9, 3)
	if err != nil || inPlace {
		t.Fatalf("%v %v", err, inPlace)
	}
	back = SetDecl{}
	if _, err := toml.Decode(string(out), &back); err != nil || back.Breaker.Consecutive != 4 || back.Budget.DailyTokens != 9 {
		t.Fatalf("%v %+v\n%s", err, back, out)
	}
}
