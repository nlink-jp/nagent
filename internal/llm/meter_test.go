package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type spendLog struct {
	mu  sync.Mutex
	got []Spend
}

func (l *spendLog) add(s Spend) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, s)
}

func (l *spendLog) all() []Spend {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Spend(nil), l.got...)
}

func TestUsageAmount(t *testing.T) {
	for _, tc := range []struct {
		u    Usage
		want int64
	}{
		{Usage{Prompt: 10, Output: 5, Thoughts: 3, ToolPrompt: 2, Total: 20}, 20},
		// A server that leaves out its total (J5).
		{Usage{Prompt: 10, Output: 5, Thoughts: 3, ToolPrompt: 2}, 20},
		// A total below its buckets is not believed.
		{Usage{Prompt: 10, Output: 5, Total: 7}, 15},
		// Cached tokens are part of the prompt, not added again.
		{Usage{Prompt: 10, Cached: 8, Total: 10}, 10},
		{Usage{}, 0},
	} {
		if got := tc.u.Amount(); got != tc.want {
			t.Errorf("%+v: %d, want %d", tc.u, got, tc.want)
		}
	}
}

func TestLoopbackHost(t *testing.T) {
	for base, want := range map[string]bool{
		"http://localhost:1234/v1":    true,
		"http://127.0.0.1:1234/v1":    true,
		"http://127.1.2.3/v1":         true,
		"http://[::1]:1234/v1":        true,
		"http://192.168.1.10:1234/v1": false,
		"https://api.example.com/v1":  false,
		"http://localhost.example/v1": false,
		"http://10.0.0.1/v1":          false,
	} {
		if got := loopbackHost(base); got != want {
			t.Errorf("%s: %v", base, got)
		}
	}
}

// Every call of an OpenAI-compatible client reaches the meter, on main
// and on copies made before or after the meter was set; a server on
// this machine is local.
func TestOpenAICallsReachTheMeter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":30,"completion_tokens":7}}`)
	}))
	defer srv.Close()
	main := newTestBackend(t, srv, ProviderLMStudio)
	before := main.WithModel("risk-model").WithThinking("low", "k")
	var log spendLog
	main.SetMeter(log.add)
	after := main.WithModel("summary-model")
	for _, o := range []*OpenAI{main, before, after} {
		if _, err := o.ChatStream(context.Background(), "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := log.all()
	if len(got) != 3 {
		t.Fatalf("%d spends: %+v", len(got), got)
	}
	for _, s := range got {
		if !s.Local || s.WebSearch || s.Usage.Amount() != 37 {
			t.Fatalf("%+v", s)
		}
	}
}

// A call that fails reaches no meter: its spend is not known (§16.2).
func TestAFailedCallReachesNoMeter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"bad"}`)
	}))
	defer srv.Close()
	o := newTestBackend(t, srv, ProviderLMStudio)
	var log spendLog
	o.SetMeter(log.add)
	if _, err := o.ChatStream(context.Background(), "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err == nil {
		t.Fatal("no error")
	}
	if got := log.all(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

// Vertex's stream, its grounded search and its fetch reach the meter; a
// search says so, and nothing from Vertex is local.
func TestVertexCallsReachTheMeter(t *testing.T) {
	const usage = `"usageMetadata":{"promptTokenCount":40,"candidatesTokenCount":6,"thoughtsTokenCount":4,"totalTokenCount":50}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],` + usage + `}`
		if strings.Contains(r.URL.Path, "streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+body+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	v := localVertex(t, srv, "main-model")
	slot := v.WithModel("risk-model")
	var log spendLog
	v.SetMeter(log.add)
	ctx := context.Background()
	if _, err := slot.ChatStream(ctx, "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := v.SearchWeb(ctx, "q"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := v.FetchURL(ctx, "read https://example.com"); err != nil {
		t.Fatal(err)
	}
	got := log.all()
	if len(got) != 3 {
		t.Fatalf("%d spends: %+v", len(got), got)
	}
	for i, s := range got {
		if s.Local || s.Usage.Amount() != 50 || s.WebSearch != (i == 1) {
			t.Fatalf("%d: %+v", i, s)
		}
	}
}

// A client knows whether its server is this machine (Q16-6, pre-release
// pass 1, K4).
func TestOpenAIKnowsWhetherItIsLocal(t *testing.T) {
	for base, want := range map[string]bool{
		"http://127.0.0.1:1234/v1":   true,
		"http://localhost:1234":      true,
		"https://api.example.com/v1": false,
		"http://192.168.1.10:1234":   false,
	} {
		o, err := NewOpenAI(base, "m", "", ProviderLMStudio, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		if o.local != want || o.WithModel("x").local != want {
			t.Errorf("%s: local %v", base, o.local)
		}
	}
}
