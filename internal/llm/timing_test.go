package llm

// A call's times (design §19.5): the whole call with its retries, its
// last attempt, and that attempt's first chunk. Taken at the backend,
// so the times every usage record carries are the same measurement on
// both backends.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/genai"
)

const chunkDelay = 60 * time.Millisecond

// slowFirstChunk answers after the headers are out and chunkDelay has
// passed, so the first chunk arrives no sooner than the delay into the
// attempt. The first refuse requests get a 429 instead.
func slowFirstChunk(t *testing.T, refuse int32, write func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) <= refuse {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"code":429,"message":"busy","status":"RESOURCE_EXHAUSTED"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(chunkDelay)
		write(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func vertexChunk(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`+"\n\n")
}

func openaiChunk(w http.ResponseWriter, _ *http.Request) {
	fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":null}]}`+"\n\n")
	fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

type timedBackend struct {
	name string
	call func(t *testing.T, refuse int32) (*Response, time.Duration)
}

func timedBackends() []timedBackend {
	run := func(t *testing.T, b Backend) (*Response, time.Duration) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		start := time.Now()
		resp, err := b.ChatStream(ctx, "", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil)
		took := time.Since(start)
		if err != nil {
			t.Fatalf("ChatStream: %v", err)
		}
		if resp.Content != "ok" {
			t.Fatalf("content = %q, want ok", resp.Content)
		}
		return resp, took
	}
	return []timedBackend{
		{"vertex", func(t *testing.T, refuse int32) (*Response, time.Duration) {
			return run(t, localVertex(t, slowFirstChunk(t, refuse, vertexChunk), "m"))
		}},
		{"openai", func(t *testing.T, refuse int32) (*Response, time.Duration) {
			return run(t, newTestBackend(t, slowFirstChunk(t, refuse, openaiChunk), ProviderLMStudio))
		}},
	}
}

// On both backends the three times nest — the first chunk inside the
// attempt inside the call — and none is longer than the caller waited.
// The first chunk is not earlier than the server sent it.
func TestCallTimesNestAndSeeTheFirstChunk(t *testing.T) {
	for _, b := range timedBackends() {
		t.Run(b.name, func(t *testing.T) {
			resp, took := b.call(t, 0)
			tm := resp.Timing
			if tm.FirstChunk < chunkDelay {
				t.Errorf("first chunk %v, want ≥ %v — the server held it that long", tm.FirstChunk, chunkDelay)
			}
			if tm.FirstChunk > tm.Attempt || tm.Attempt > tm.Call || tm.Call > took {
				t.Errorf("times %+v (caller waited %v): want first chunk ≤ attempt ≤ call ≤ the wait", tm, took)
			}
		})
	}
}

// A call that was refused once and then answered: the call holds the
// refused attempt and the backoff, the attempt only the last request.
// So call − attempt is at least the shortest backoff, and the first
// chunk is the answering attempt's, not the refused one's.
func TestCallTimeHoldsTheRetryWait(t *testing.T) {
	for _, b := range timedBackends() {
		t.Run(b.name, func(t *testing.T) {
			resp, _ := b.call(t, 1)
			tm := resp.Timing
			if gap := tm.Call - tm.Attempt; gap < retryBase-retryJitter {
				t.Errorf("call − attempt = %v, want ≥ %v (the backoff before the second request)", gap, retryBase-retryJitter)
			}
			if tm.Attempt >= retryBase-retryJitter+chunkDelay {
				t.Errorf("attempt %v holds the earlier request's wait — it must time only the last request", tm.Attempt)
			}
			if tm.FirstChunk < chunkDelay || tm.FirstChunk > tm.Attempt {
				t.Errorf("first chunk %v, want within the answering attempt (≥ %v, ≤ %v)", tm.FirstChunk, chunkDelay, tm.Attempt)
			}
		})
	}
}

// The one-shot calls behind the web tools are not streamed: they have a
// call and an attempt and no first chunk, and the call holds the retry.
func TestOneShotTimesHaveNoFirstChunk(t *testing.T) {
	srv, _ := rateLimited(t, 1)
	v := localVertex(t, srv, "m")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, tm, err := v.generateWithRetry(ctx, []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}, &genai.GenerateContentConfig{})
	if err != nil {
		t.Fatalf("generateWithRetry: %v", err)
	}
	if tm.FirstChunk != 0 {
		t.Errorf("first chunk = %v on a call that was not streamed, want none", tm.FirstChunk)
	}
	if tm.Attempt <= 0 || tm.Call-tm.Attempt < retryBase-retryJitter {
		t.Errorf("times %+v: want an attempt, and a call that holds the backoff of ≥ %v", tm, retryBase-retryJitter)
	}
}

// The public web calls hand the same times on.
func TestWebCallsReturnTheirTimes(t *testing.T) {
	srv, _ := rateLimited(t, 0)
	v := localVertex(t, srv, "m")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, _, _, tm, err := v.SearchWeb(ctx, "q"); err != nil || tm.Attempt <= 0 || tm.Call < tm.Attempt || tm.FirstChunk != 0 {
		t.Errorf("SearchWeb times %+v, err %v: want an attempt inside the call and no first chunk", tm, err)
	}
	if _, _, _, tm, err := v.FetchURL(ctx, "read https://example.com"); err != nil || tm.Attempt <= 0 || tm.Call < tm.Attempt || tm.FirstChunk != 0 {
		t.Errorf("FetchURL times %+v, err %v: want an attempt inside the call and no first chunk", tm, err)
	}
}

// A new attempt forgets the previous attempt's first chunk: a stream
// that broke after a chunk and was retried reports the retry's.
func TestANewAttemptForgetsTheFirstChunk(t *testing.T) {
	c := startCall()
	c.newAttempt()
	c.chunk()
	c.newAttempt()
	if tm := c.timing(); tm.FirstChunk != 0 {
		t.Errorf("first chunk = %v after a new attempt with no chunk, want none", tm.FirstChunk)
	}
	c.chunk()
	first := c.first
	c.chunk()
	if c.first != first {
		t.Error("a later chunk moved the first chunk's time")
	}
}
