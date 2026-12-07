package backend

import (
	"strings"
	"testing"
)

func vertexProfile(name string) Profile {
	return Profile{Name: name, Kind: Vertex, Project: "p-" + name, Location: "global", Safety: "default"}
}

func openaiProfile(name string) Profile {
	return Profile{Name: name, Kind: OpenAI, Provider: "lmstudio", BaseURL: "http://localhost:1234/v1"}
}

func profiles(ps ...Profile) map[string]Profile {
	m := map[string]Profile{}
	for _, p := range ps {
		m[p.Name] = p
	}
	return m
}

// TestUnwrittenUsesRideMainAndLibrarianRidesRisk pins gem-agent's rule
// (cmd/startup.go:716-755): risk and summary with nothing written are the
// same as main, thinking included, and the librarian is the same as risk.
func TestUnwrittenUsesRideMainAndLibrarianRidesRisk(t *testing.T) {
	a, err := Resolve(profiles(vertexProfile("gemini")), map[Purpose]UseConfig{
		Main: {Name: "gemini-3.8-flash", Thinking: "high"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Main.Own || a.Main.Profile.Name != "gemini" || a.Main.Model != "gemini-3.8-flash" || a.Main.Thinking != "high" {
		t.Fatalf("main = %+v", a.Main)
	}
	for _, u := range []Use{a.Risk, a.Summary} {
		if u.Own || u.Follows != Main || u.Model != "gemini-3.8-flash" || u.Thinking != "high" || u.Profile.Name != "gemini" {
			t.Errorf("%s = %+v, want the same as main", u.Purpose, u)
		}
	}
	if a.Librarian.Own || a.Librarian.Follows != Risk {
		t.Errorf("librarian = %+v, want the same as risk", a.Librarian)
	}
	if got := a.Librarian.Line(); got != "librarian: same as risk" {
		t.Errorf("librarian line = %q", got)
	}
}

// TestAWrittenItemMakesASlotWithTheModelDefaultThinking pins
// gem-agent ADR-0082 §2: a slot never inherits main's dial, and either key makes one.
func TestAWrittenItemMakesASlotWithTheModelDefaultThinking(t *testing.T) {
	for _, tc := range []struct {
		name         string
		risk         UseConfig
		wantModel    string
		wantThinking string
	}{
		{"name only", UseConfig{Name: "gemini-3.7-flash"}, "gemini-3.7-flash", ""},
		{"thinking only", UseConfig{Thinking: "low"}, "gemini-3.8-flash", "low"},
		{"both", UseConfig{Name: "gemini-3.7-flash", Thinking: "low"}, "gemini-3.7-flash", "low"},
		{"backend only, same profile", UseConfig{Backend: "gemini"}, "gemini-3.8-flash", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Resolve(profiles(vertexProfile("gemini")), map[Purpose]UseConfig{
				Main: {Name: "gemini-3.8-flash", Thinking: "high"},
				Risk: tc.risk,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !a.Risk.Own || a.Risk.Model != tc.wantModel || a.Risk.Thinking != tc.wantThinking {
				t.Fatalf("risk = %+v, want own slot %s/%q", a.Risk, tc.wantModel, tc.wantThinking)
			}
			// The librarian still follows risk, whatever risk became.
			if a.Librarian.Own || a.Librarian.Follows != Risk || a.Librarian.Model != tc.wantModel {
				t.Fatalf("librarian = %+v, want risk's", a.Librarian)
			}
		})
	}
}

// TestALibrarianSlotTakesMainsDefaults pins gem-agent's LibrarianModel: a
// librarian slot defaults to main's model and backend, not risk's.
func TestALibrarianSlotTakesMainsDefaults(t *testing.T) {
	a, err := Resolve(profiles(vertexProfile("gemini"), vertexProfile("other")), map[Purpose]UseConfig{
		Main:      {Backend: "gemini", Name: "gemini-3.8-flash"},
		Risk:      {Backend: "other", Name: "gemini-3.7-flash"},
		Librarian: {Thinking: "low"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !a.Librarian.Own || a.Librarian.Profile.Name != "gemini" || a.Librarian.Model != "gemini-3.8-flash" || a.Librarian.Thinking != "low" {
		t.Fatalf("librarian = %+v, want main's profile and model at low", a.Librarian)
	}
}

func TestMainProfileSelection(t *testing.T) {
	if _, err := Resolve(nil, map[Purpose]UseConfig{Main: {Name: "m"}}); err == nil || !strings.Contains(err.Error(), "no backend profile") {
		t.Errorf("no profiles: err = %v", err)
	}
	two := profiles(vertexProfile("a"), vertexProfile("b"))
	if _, err := Resolve(two, map[Purpose]UseConfig{Main: {Name: "m"}}); err == nil || !strings.Contains(err.Error(), "[model.main].backend is required") {
		t.Errorf("two profiles, no backend: err = %v", err)
	}
	if _, err := Resolve(two, map[Purpose]UseConfig{Main: {Backend: "c", Name: "m"}}); err == nil || !strings.Contains(err.Error(), "names no [backend.c] profile") {
		t.Errorf("unknown profile: err = %v", err)
	}
	if _, err := Resolve(profiles(vertexProfile("a")), map[Purpose]UseConfig{Main: {}}); err == nil || !strings.Contains(err.Error(), "[model.main].name") {
		t.Errorf("no main name: err = %v", err)
	}
	a, err := Resolve(two, map[Purpose]UseConfig{Main: {Backend: "b", Name: "m"}})
	if err != nil || a.Main.Profile.Name != "b" {
		t.Errorf("named profile: %+v, %v", a.Main, err)
	}
}

func TestASlotNamingAMissingProfileIsAnError(t *testing.T) {
	_, err := Resolve(profiles(vertexProfile("gemini")), map[Purpose]UseConfig{
		Main: {Name: "m"}, Summary: {Backend: "nope"},
	})
	if err == nil || !strings.Contains(err.Error(), "[model.summary].backend") {
		t.Fatalf("err = %v", err)
	}
}

// TestAnotherKindNeedsAName pins design §2.2 (finding N7): a Gemini model
// name is never sent to an OpenAI-compatible server by default.
func TestAnotherKindNeedsAName(t *testing.T) {
	ps := profiles(vertexProfile("gemini"), openaiProfile("local"))
	_, err := Resolve(ps, map[Purpose]UseConfig{
		Main: {Backend: "gemini", Name: "gemini-3.8-flash"},
		Risk: {Backend: "local"},
	})
	if err == nil || !strings.Contains(err.Error(), "[model.risk].name is required") {
		t.Fatalf("err = %v", err)
	}
	a, err := Resolve(ps, map[Purpose]UseConfig{
		Main: {Backend: "gemini", Name: "gemini-3.8-flash"},
		Risk: {Backend: "local", Name: "gemma"},
	})
	if err != nil || a.Risk.Profile.Kind != OpenAI || a.Risk.Model != "gemma" {
		t.Fatalf("risk = %+v, %v", a.Risk, err)
	}
}

// TestThinkingPerKind pins design §2.3.
func TestThinkingPerKind(t *testing.T) {
	for _, tc := range []struct {
		kind  Kind
		level string
		ok    bool
	}{
		{Vertex, "", true}, {Vertex, "minimal", true}, {Vertex, "xhigh", true},
		{Vertex, "none", false}, {Vertex, "default", false}, {Vertex, "max", false},
		{OpenAI, "", true}, {OpenAI, "none", true}, {OpenAI, "high", true},
		{OpenAI, "default", false},
	} {
		p := vertexProfile("x")
		if tc.kind == OpenAI {
			p = openaiProfile("x")
		}
		_, err := Resolve(profiles(p), map[Purpose]UseConfig{Main: {Name: "m", Thinking: tc.level}})
		if (err == nil) != tc.ok {
			t.Errorf("kind=%s thinking=%q: err = %v, want ok=%v", tc.kind, tc.level, err, tc.ok)
		}
	}
	_, err := Resolve(profiles(vertexProfile("g")), map[Purpose]UseConfig{Main: {Name: "m"}, Risk: {Thinking: "none"}})
	if err == nil || !strings.Contains(err.Error(), "[model.risk].thinking") || !strings.Contains(err.Error(), "Gemini has no such level") {
		t.Errorf("risk none on vertex: err = %v", err)
	}
}

func TestLine(t *testing.T) {
	a, err := Resolve(profiles(vertexProfile("gemini")), map[Purpose]UseConfig{
		Main: {Name: "gemini-3.8-flash", Thinking: "high"},
		Risk: {Name: "gemini-3.7-flash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"main: gemini (vertex) gemini-3.8-flash high",
		"risk: gemini (vertex) gemini-3.7-flash default",
		"summary: same as main",
		"librarian: same as risk",
	} {
		found := false
		for _, u := range a.Uses() {
			if u.Line() == want {
				found = true
			}
		}
		if !found {
			t.Errorf("no use renders %q", want)
		}
	}
}

func TestGroupLinesMergeUsesThatResolveAlike(t *testing.T) {
	a, err := Resolve(profiles(vertexProfile("gemini")), map[Purpose]UseConfig{
		Main: {Name: "gemini-3.8-flash", Thinking: "high"},
		Risk: {Name: "gemini-3.7-flash", Thinking: "low"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := GroupLines(a)
	want := []string{
		"main, summary: gemini (vertex) gemini-3.8-flash high",
		"risk, librarian: gemini (vertex) gemini-3.7-flash low",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("GroupLines = %q, want %q", got, want)
	}
}

// The note for risk evaluation on a kind=openai profile (design §21.2): the
// sentence itself, since it is the operator's only word on what was
// measured, and it must stay true of a hosted endpoint as of a local server.
func TestRiskOnOpenAINote(t *testing.T) {
	ps := profiles(vertexProfile("gemini"), openaiProfile("local"))
	a, err := Resolve(ps, map[Purpose]UseConfig{Main: {Backend: "gemini", Name: "m"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := RiskOnOpenAINote(a); n != "" {
		t.Errorf("vertex risk: note = %q, want none", n)
	}
	a, err = Resolve(ps, map[Purpose]UseConfig{Main: {Backend: "gemini", Name: "m"}, Risk: {Backend: "local", Name: "gemma"}})
	if err != nil {
		t.Fatal(err)
	}
	n := RiskOnOpenAINote(a)
	const want = `risk evaluation runs on "local" (kind=openai): the local models measured as the judge approved MCP writes they should not have, and no other model on this kind has been measured — [model.risk].backend and name can point it at a Vertex AI model`
	if n != want {
		t.Errorf("note = %q\nwant   %q", n, want)
	}
	if strings.Contains(n, `"none"`) {
		t.Errorf("note %q speaks of a none level the slot does not have", n)
	}
	a, err = Resolve(ps, map[Purpose]UseConfig{Main: {Backend: "gemini", Name: "m"}, Risk: {Backend: "local", Name: "gemma", Thinking: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := RiskOnOpenAINote(a); !strings.Contains(n, `thinking = "none" too`) {
		t.Errorf("risk at none: note %q does not say none must change with the backend", n)
	}
}
