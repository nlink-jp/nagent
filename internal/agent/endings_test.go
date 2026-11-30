package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// An OpenAI-compatible server ends normally on stop or tool_calls; only
// the other endings are reported (design B-agent-20, B-llm-05). Before
// kind=openai, every turn that ended on "stop" was reported as cut off,
// because only Gemini's STOP was taken as normal.
func TestOpenAIEndingsAreReportedOnlyWhenAbnormal(t *testing.T) {
	for _, c := range []struct {
		finish string
		notice bool
	}{
		{"stop", false}, {"tool_calls", false}, {"", false},
		{"length", true}, {"content_filter", true},
	} {
		backend := &scriptedBackend{responses: []*llm.Response{
			{Content: "an answer", FinishReason: c.finish, PromptTokens: 10, OutputTokens: 2},
		}}
		var notices []string
		a := newLogAgent(t, nil, func(m string) { notices = append(notices, m) })
		a.backend = backend
		a.maxTurns = 3
		if _, err := a.Run(context.Background(), "q", nil); err != nil {
			t.Fatal(err)
		}
		reported := len(notices) == 1 && strings.Contains(notices[0], c.finish)
		if c.notice != reported || (!c.notice && len(notices) != 0) {
			t.Errorf("finish %q: notices %v, want a cut-off notice %v", c.finish, notices, c.notice)
		}
	}
}

// An empty response explains itself in either backend's word: length is
// the output limit as MAX_TOKENS is, and content_filter is the server's
// filter, not the [backend] safety key Vertex has.
func TestEmptyResponseExplainsOpenAIEndings(t *testing.T) {
	for _, c := range []struct {
		resp     llm.Response
		want     string
		withheld string
	}{
		{llm.Response{FinishReason: "length"}, "output limit before answering — ask for something narrower", "reasoning tokens"},
		{llm.Response{FinishReason: "length", ThoughtTokens: 900}, "900 reasoning tokens spent", ""},
		{llm.Response{FinishReason: "content_filter"}, "server's content filter", "safety ="},
	} {
		err := emptyResponseError(&c.resp)
		if err == nil || !strings.Contains(err.Error(), c.want) || (c.withheld != "" && strings.Contains(err.Error(), c.withheld)) {
			t.Errorf("%+v: %v, want %q without %q", c.resp, err, c.want, c.withheld)
		}
	}
}
