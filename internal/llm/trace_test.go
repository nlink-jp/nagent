package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestTraceWritesRequestAndRawReply: with the profile's trace set, one
// attempt leaves the request body and the reply as the server sent it
// — every SSE line, the [DONE] terminator included — so an empty
// completion can be read back byte for byte.
func TestTraceWritesRequestAndRawReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
			`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
		)
	}))
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "trace", "nested")
	o, err := NewOpenAI(srv.URL+"/v1", "test-model", "", ProviderLMStudio, dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.ChatStream(context.Background(), "sys", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("trace dir was not created: %v", err)
	}
	var req, resp string
	for _, e := range entries {
		data, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		switch {
		case strings.HasSuffix(e.Name(), "-request.json"):
			req = string(data)
		case strings.HasSuffix(e.Name(), "-response.sse"):
			resp = string(data)
		}
	}
	if !strings.Contains(req, `"model":"test-model"`) || !strings.Contains(req, `"content":"hi"`) {
		t.Errorf("request trace: %s", req)
	}
	if !strings.Contains(resp, `"finish_reason":"stop"`) || !strings.Contains(resp, "data: [DONE]") {
		t.Errorf("response trace must be the raw stream: %s", resp)
	}
	if len(entries) != 2 {
		t.Errorf("one attempt leaves two files, got %d", len(entries))
	}
}

// lagent ADR-0009, design §2.3: the use's thinking level rides the
// request as reasoning_effort, verbatim and only when set, and the dial
// (/thinking) moves it from the next request.
func TestReasoningEffortRidesTheRequestWhenSet(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	o := newTestBackend(t, srv, ProviderLMStudio)
	if _, err := o.ChatStream(context.Background(), "s", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	o.SetThinking("none")
	if _, err := o.ChatStream(context.Background(), "s", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(bodies[0], "reasoning_effort") {
		t.Errorf("unset effort must send nothing: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], `"reasoning_effort":"none"`) {
		t.Errorf("set effort must ride the request verbatim: %s", bodies[1])
	}
	// "max" goes as it is too: nothing maps or clamps a word on the way
	// (design §21.3).
	o.SetThinking("max")
	if _, err := o.ChatStream(context.Background(), "s", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bodies[2], `"reasoning_effort":"max"`) {
		t.Errorf("max must ride the request verbatim: %s", bodies[2])
	}
}

// The trace is the whole conversation as sent, reasoning deltas
// included (lagent ADR-0009 §3 keeps them out of everything else), and the
// operator points it anywhere — so the runtime creates the directory
// 0700 and the files 0600, as the transcript is.
func TestTraceFilesArePrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	parent := filepath.Join(t.TempDir(), "trace")
	dir := filepath.Join(parent, "nested")
	o, err := NewOpenAI(srv.URL+"/v1", "test-model", "", ProviderLMStudio, dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.ChatStream(context.Background(), "sys", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Every directory MkdirAll created, not only the leaf.
	for _, d := range []string{parent, dir} {
		st, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != 0o700 {
			t.Errorf("%s: directory mode %04o, want 0700", d, got)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("one attempt leaves two files, got %d", len(entries))
	}
	for _, e := range entries {
		st, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != 0o600 {
			t.Errorf("%s: file mode %04o, want 0600", e.Name(), got)
		}
	}
}

func TestTraceOffLeavesNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	o := newTestBackend(t, srv, ProviderLMStudio)
	if _, err := o.ChatStream(context.Background(), "sys", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if o.traceDir != "" {
		t.Error("trace must be off when the profile names no directory")
	}
}

// Two clients tracing into one directory — two kind=openai profiles may
// name the same one — never write the same file (pre-release review).
func TestTwoClientsNeverShareATraceFile(t *testing.T) {
	dir := t.TempDir()
	a, err := NewOpenAI("http://127.0.0.1:1/v1", "m", "", ProviderLMStudio, dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewOpenAI("http://127.0.0.1:1/v1", "m", "", ProviderLMStudio, dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		for _, c := range []*OpenAI{a, b} {
			req, resp, err := c.traceFiles()
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []*os.File{req, resp} {
				if seen[f.Name()] {
					t.Fatalf("%s written twice", f.Name())
				}
				seen[f.Name()] = true
				_ = f.Close()
			}
		}
	}
}

// The trace name carries the process id: two sessions tracing into one
// directory never collide (pre-release review, second pass).
func TestTraceNamesCarryTheProcess(t *testing.T) {
	o, err := NewOpenAI("http://127.0.0.1:1/v1", "m", "", ProviderLMStudio, t.TempDir(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	req, resp, err := o.traceFiles()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = req.Close(); _ = resp.Close() }()
	if !strings.Contains(filepath.Base(req.Name()), "-"+strconv.Itoa(os.Getpid())+"-") {
		t.Errorf("trace name %s lacks the process id", req.Name())
	}
}
