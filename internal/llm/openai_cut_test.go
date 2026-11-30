package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The two tests below come from lagent fc8d528, the fix after the pinned
// 8c9ad65 (docs/en/work/upstream-fixes.md).

// A call the output limit stopped after its name and before any
// arguments is refused, not run as "{}" on its defaults; an empty
// argument string on a complete response is still "{}".
func TestChatStreamCutBeforeArgumentsIsNotEmptyArgs(t *testing.T) {
	for _, finish := range []string{"length", "tool_calls"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sse(w,
				`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c","function":{"name":"list_files","arguments":""}}]},"finish_reason":null}]}`,
				`{"choices":[{"index":0,"delta":{},"finish_reason":"`+finish+`"}]}`,
			)
		}))
		o := newTestBackend(t, srv, ProviderLMStudio)
		resp, err := o.ChatStream(context.Background(), "", []Message{{Role: RoleUser, Content: "go"}}, nil, nil)
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		tc := resp.ToolCalls[0]
		if finish == "length" && (tc.Args != nil || tc.ArgsError == "") {
			t.Errorf("a call cut before its arguments ran as empty: %+v", tc)
		}
		if finish != "length" && (tc.Args == nil || tc.ArgsError != "") {
			t.Errorf("a complete call with no arguments must be {}: %+v", tc)
		}
		if resp.Truncated() != (finish == "length") {
			t.Errorf("finish %q: Truncated() = %v", finish, resp.Truncated())
		}
	}
}

// Only the last call of a cut response can have been cut before its
// arguments: an earlier call with an empty argument string is complete.
func TestChatStreamCutBeforeArgumentsIsTheLastCallOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"list_files","arguments":""}}]},"finish_reason":null}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"b","function":{"name":"list_tree","arguments":""}}]},"finish_reason":null}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
		)
	}))
	defer srv.Close()
	o := newTestBackend(t, srv, ProviderLMStudio)
	resp, err := o.ChatStream(context.Background(), "", []Message{{Role: RoleUser, Content: "go"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.ToolCalls) != 2 {
		t.Fatalf("calls = %+v", resp.ToolCalls)
	}
	if first := resp.ToolCalls[0]; first.Args == nil || first.ArgsError != "" {
		t.Errorf("an earlier complete call was refused: %+v", first)
	}
	if last := resp.ToolCalls[1]; last.ArgsError != ArgsNotBegun {
		t.Errorf("the last call was not marked cut: %+v", last)
	}
}

// Gemini's MAX_TOKENS is not a cut call: Truncated is the
// OpenAI-compatible finish only (design §3.1).
func TestTruncatedIsTheLengthFinishOnly(t *testing.T) {
	for reason, want := range map[string]bool{"length": true, "MAX_TOKENS": false, "stop": false, "": false} {
		if got := (&Response{FinishReason: reason}).Truncated(); got != want {
			t.Errorf("FinishReason %q: Truncated() = %v, want %v", reason, got, want)
		}
	}
	if (*Response)(nil).Truncated() {
		t.Error("a nil response is not truncated")
	}
}

// EndedEarly says nothing for a normal end in either vocabulary, and the
// backend's word otherwise; a block reason wins (design B-llm-05).
func TestEndedEarlyInBothVocabularies(t *testing.T) {
	for _, c := range []struct {
		r    Response
		want string
	}{
		{Response{FinishReason: "STOP"}, ""},
		{Response{FinishReason: "stop"}, ""},
		{Response{FinishReason: "tool_calls"}, ""},
		{Response{}, ""},
		{Response{FinishReason: "MAX_TOKENS"}, "MAX_TOKENS"},
		{Response{FinishReason: "length"}, "length"},
		{Response{FinishReason: "content_filter"}, "content_filter"},
		{Response{FinishReason: "STOP", BlockReason: "PROHIBITED_CONTENT"}, "PROHIBITED_CONTENT"},
	} {
		if got := c.r.EndedEarly(); got != c.want {
			t.Errorf("%+v: EndedEarly() = %q, want %q", c.r, got, c.want)
		}
	}
	if (*Response)(nil).EndedEarly() != "" {
		t.Error("a nil response ended early")
	}
}
