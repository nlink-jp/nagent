package cmd

import (
	"github.com/nlink-jp/nagent/internal/backend"
	"strings"
	"testing"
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
