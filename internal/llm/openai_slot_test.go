package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// effortServer answers every request with "ok" and keeps each request's
// reasoning_effort and model, in order.
func effortServer(t *testing.T) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		seen = append(seen, body)
		mu.Unlock()
		sse(w,
			`{"choices":[{"index":0,"delta":{"reasoning_content":"thinking"},"finish_reason":null}]}`,
			`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
		)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), seen...)
	}
}

func chat(t *testing.T, o *OpenAI) {
	t.Helper()
	if _, err := o.ChatStream(context.Background(), "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// The slots behave as the Vertex backend's (gem-agent ADR-0025 §2,
// gem-agent ADR-0082 §3, gem-agent ADR-0098 §5): WithModel addresses another model with no
// level of its own, WithThinking gives a slot its level, and turning
// main's dial moves main only.
func TestOpenAISlotsHoldDialsOfTheirOwn(t *testing.T) {
	srv, seen := effortServer(t)
	main, err := NewOpenAI(srv.URL+"/v1", "main-model", "", ProviderLMStudio, "", "high", false)
	if err != nil {
		t.Fatal(err)
	}
	plain := main.WithModel("judge")
	judge := main.WithModel("judge").WithThinking("none", "[model.risk].thinking")
	main.SetThinking("low")
	chat(t, main)
	chat(t, plain)
	chat(t, judge)
	got := seen()
	want := []struct{ model, effort string }{{"main-model", "low"}, {"judge", ""}, {"judge", "none"}}
	for i, w := range want {
		effort, _ := got[i]["reasoning_effort"].(string)
		if got[i]["model"] != w.model || effort != w.effort {
			t.Errorf("request %d: model %v effort %q, want %s %q", i, got[i]["model"], effort, w.model, w.effort)
		}
	}
	if main.Thinking() != "low" || plain.Thinking() != "" || judge.Thinking() != "none" {
		t.Errorf("dials: main %q plain %q judge %q", main.Thinking(), plain.Thinking(), judge.Thinking())
	}
}

// Reasoning deltas reach the observer only when thoughts are shown, and
// a slot's stream has no audience (gem-agent ADR-0033 §3).
func TestOpenAIThoughtsFollowTheSwitchAndSlotsHaveNoAudience(t *testing.T) {
	srv, _ := effortServer(t)
	for _, show := range []bool{true, false} {
		o, err := NewOpenAI(srv.URL+"/v1", "m", "", ProviderLMStudio, "", "", show)
		if err != nil {
			t.Fatal(err)
		}
		var thoughts atomic.Int32
		o.SetObserver(func(ev StreamEvent) {
			if ev.Kind == "thought" {
				thoughts.Add(1)
			}
		})
		chat(t, o)
		if (thoughts.Load() > 0) != show {
			t.Errorf("show_thoughts %v: %d thought events", show, thoughts.Load())
		}
		thoughts.Store(0)
		chat(t, o.WithModel("side"))
		if thoughts.Load() != 0 {
			t.Errorf("a slot's stream reached main's observer: %d thought events", thoughts.Load())
		}
	}
}

// A retry is recorded with the call's source, on main and on every copy
// made before or after the recorder was set (gem-agent ADR-0116).
func TestOpenAIRetriesAreRecordedWithTheirSource(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1)%2 == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":"loading"}`)
			return
		}
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	main, err := NewOpenAI(srv.URL+"/v1", "m", "", ProviderLMStudio, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	before := main.WithModel("risk-model")
	var mu sync.Mutex
	var got []RetryEvent
	main.SetRetryRecorder(func(ev RetryEvent) { mu.Lock(); got = append(got, ev); mu.Unlock() })
	after := main.WithModel("summary-model")
	for _, c := range []struct {
		o      *OpenAI
		source string
	}{{main, "main"}, {before, "risk"}, {after, "compact"}} {
		ctx := WithSource(context.Background(), c.source)
		if _, err := c.o.ChatStream(ctx, "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := []struct{ model, source string }{{"m", "main"}, {"risk-model", "risk"}, {"summary-model", "compact"}}
	if len(got) != len(want) {
		t.Fatalf("retry records = %+v", got)
	}
	for i, w := range want {
		ev := got[i]
		if ev.Model != w.model || ev.Source != w.source || ev.Attempt != 2 || ev.Max != maxStreamAttempts || ev.Cause != "503" || ev.Status != "" {
			t.Errorf("record %d = %+v, want model %s source %s attempt 2 cause 503 and no status", i, ev, w.model, w.source)
		}
	}
}
