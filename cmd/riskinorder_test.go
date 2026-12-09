package cmd

import (
	"os"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

func TestRiskInOrderFollowsTheReviewsBackend(t *testing.T) {
	vertex := backend.Profile{Name: "g", Kind: backend.Vertex}
	openai := backend.Profile{Name: "l", Kind: backend.OpenAI}
	for _, tc := range []struct {
		name       string
		main, risk backend.Profile
		want       bool
	}{
		{"vertex, the review riding main", vertex, vertex, false},
		{"openai, the review riding main", openai, openai, true},
		{"vertex main, the review on an openai slot", vertex, openai, true},
		{"openai main, the review on a vertex slot", openai, vertex, false},
	} {
		uses := backend.Assignment{
			Main: backend.Use{Purpose: backend.Main, Profile: tc.main, Own: true},
			Risk: backend.Use{Purpose: backend.Risk, Profile: tc.risk, Own: tc.main != tc.risk},
		}
		if got := riskInOrder(uses); got != tc.want {
			t.Errorf("%s: riskInOrder = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The session's agent is the one that runs the ladder; the file-search
// child never auto-approves (design §25.7), so startup is the one place.
func TestStartupPassesRiskInOrder(t *testing.T) {
	src, err := os.ReadFile("startup.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "RiskInOrder: riskInOrder(sess.cfg.Uses),") {
		t.Error("startup.go no longer passes riskInOrder to the agent")
	}
}
