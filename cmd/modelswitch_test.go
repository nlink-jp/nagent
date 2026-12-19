package cmd

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// A resumed conversation over the new model's length is told before its
// first round, and one that fits, or whose length is not known, is not
// (design §30.7).
func TestResumeFitNotice(t *testing.T) {
	msgs := uitext.For(uitext.EN)
	reg, err := tools.New(t.TempDir(), func(ctx context.Context, c string) *exec.Cmd {
		return exec.CommandContext(ctx, "/bin/bash", "-c", c)
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ag := agent.New(agent.Options{Registry: reg, System: "s", MaxTurns: 5, AutoCompact: false, CompactAtPct: 80})
	ag.SetHistory([]llm.Message{{Role: llm.RoleUser, Content: strings.Repeat("x", 40_000)}})
	if n := resumeFitNotice(ag, "small", msgs); n != "" {
		t.Errorf("an unknown length was told: %q", n)
	}
	ag.SetContextWindow(1_000_000)
	if n := resumeFitNotice(ag, "large", msgs); n != "" {
		t.Errorf("a conversation that fits was told: %q", n)
	}
	ag.SetContextWindow(4_000)
	if n := resumeFitNotice(ag, "small", msgs); !strings.Contains(n, "small takes 4000") || !strings.Contains(n, "/compact") {
		t.Errorf("notice = %q", n)
	}
}

// The destination lines group the uses by unit and show an
// OpenAI-compatible server by its origin only (design §30.4).
func TestDestLines(t *testing.T) {
	msgs := uitext.For(uitext.EN)
	a := testAssignment()
	all := []string{"bucket project=p bucket=b", "openai origin=http://localhost:1234", "vertex project=p location=global"}
	got := destLines(msgs, a, all)
	for _, want := range []string{
		"  main, risk, librarian: Vertex AI (project p, location global)\n",
		"  main: attachment bucket b (project p)\n",
		"  summary: OpenAI-compatible server http://localhost:1234\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "pw") || strings.Contains(got, "/v1") {
		t.Errorf("the server's user or path is shown:\n%s", got)
	}
	if got := destLines(msgs, a, all[1:2]); strings.Count(got, "\n") != 1 {
		t.Errorf("only the units asked about:\n%s", got)
	}
}

func testAssignment() backend.Assignment {
	vertex := backend.Profile{Name: "gemini", Kind: backend.Vertex, Project: "p", Location: "global", Bucket: "b"}
	local := backend.Profile{Name: "local", Kind: backend.OpenAI, BaseURL: "http://user:pw@localhost:1234/v1?k=x"}
	return backend.Assignment{
		Main:      backend.Use{Purpose: backend.Main, Profile: vertex, Model: "neon"},
		Risk:      backend.Use{Purpose: backend.Risk, Profile: vertex, Model: "helium"},
		Summary:   backend.Use{Purpose: backend.Summary, Profile: local, Model: "inkling"},
		Librarian: backend.Use{Purpose: backend.Librarian, Profile: vertex, Model: "helium"},
	}
}
