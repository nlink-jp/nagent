package cmd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

// gem-agent ADR-0082 §4: /info names the slot only when there is one — without
// it the tier is the main model at the main level, already on the line.
func TestRenderInfoNamesTheRiskSlot(t *testing.T) {
	s := infoFixture()
	if out := renderInfo(s); strings.Contains(out, "risk model") {
		t.Errorf("no slot, but /info names one:\n%s", out)
	}
	s.RiskSlot, s.RiskModel, s.RiskThinking = true, "gemini-judge", "low"
	if out := renderInfo(s); !strings.Contains(out, "risk model: gemini-judge (thinking: low)") {
		t.Errorf("slot not named:\n%s", out)
	}
	s.RiskThinking = ""
	if out := renderInfo(s); !strings.Contains(out, "risk model: gemini-judge (thinking: model default)") {
		t.Errorf("unset level not explained:\n%s", out)
	}
}

// The /settings rows say what an unset value means (gem-agent ADR-0009), and the
// meaning of an unset level depends on whether a slot exists (gem-agent ADR-0082
// §2).
func TestRiskSlotSettingsLabels(t *testing.T) {
	main := backend.Use{Purpose: backend.Main, Profile: backend.Profile{Name: "g", Kind: backend.Vertex}, Model: "main", Own: true}
	cases := []struct {
		u          backend.Use
		model, lvl string
	}{
		{backend.Use{Purpose: backend.Risk, Follows: backend.Main, Model: "main"}, "(same as main)", "(follows main)"},
		{backend.Use{Purpose: backend.Risk, Profile: main.Profile, Model: "judge", Own: true}, "judge", "(model default)"},
		{backend.Use{Purpose: backend.Risk, Profile: main.Profile, Model: "judge", Thinking: "low", Own: true}, "judge", "low"},
		{backend.Use{Purpose: backend.Risk, Profile: main.Profile, Model: "main", Thinking: "low", Own: true}, "main", "low"},
	}
	for _, c := range cases {
		if got := useModelLabel(c.u); got != c.model {
			t.Errorf("%+v: model label %q, want %q", c.u, got, c.model)
		}
		if got := useThinkingLabel(c.u); got != c.lvl {
			t.Errorf("%+v: level label %q, want %q", c.u, got, c.lvl)
		}
	}
}

// Every use with a slot of its own names its level in agent_info, as
// /settings and the startup uses lines do: the summary was named only by
// model, and only when the name differed from main's, and the librarian
// not at all.
func TestRenderInfoNamesEverySlotWithItsLevel(t *testing.T) {
	s := infoFixture()
	s.SummarySlot = false
	if out := renderInfo(s); strings.Contains(out, "summary model") {
		t.Errorf("no summary slot, but agent_info names one:\n%s", out)
	}
	// A slot of its own on main's model, at another level: the name alone
	// does not tell it from main.
	s.SummarySlot, s.SummaryModel, s.SummaryThinking = true, s.Model, "low"
	if out := renderInfo(s); !strings.Contains(out, "summary model: gemini-test-model (thinking: low)") {
		t.Errorf("summary slot not named with its level:\n%s", out)
	}
	s.SummaryThinking = ""
	if out := renderInfo(s); !strings.Contains(out, "summary model: gemini-test-model (thinking: model default)") {
		t.Errorf("unset summary level not explained:\n%s", out)
	}

	s.LibrarianSlot, s.LibrarianModel, s.LibrarianThinking = true, "gemini-picker", "minimal"
	if out := renderInfo(s); strings.Contains(out, "librarian model") {
		t.Errorf("the librarian runs only under on-request, but agent_info names it:\n%s", out)
	}
	s.MCPOnRequest = true
	if out := renderInfo(s); !strings.Contains(out, "librarian model: gemini-picker (thinking: minimal)") {
		t.Errorf("librarian slot not named with its level:\n%s", out)
	}
	s.LibrarianSlot = false
	if out := renderInfo(s); strings.Contains(out, "librarian model") {
		t.Errorf("no librarian slot, but agent_info names one:\n%s", out)
	}
}

// The snapshot startup hands agent_info sets every field infoSnapshot
// has: a field added for the page but never filled renders its zero
// value, and every render test above still passes.
func TestInfoSnapshotIsFilledInFull(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "startup.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if id, ok := cl.Type.(*ast.Ident); !ok || id.Name != "infoSnapshot" {
			return true
		}
		for _, e := range cl.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok {
					set[k.Name] = true
				}
			}
		}
		return false
	})
	if len(set) == 0 {
		t.Fatal("no infoSnapshot literal in startup.go")
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(infoSnapshot{})) {
		if !set[field.Name] {
			t.Errorf("startup's infoSnapshot leaves %s unset", field.Name)
		}
	}
}
