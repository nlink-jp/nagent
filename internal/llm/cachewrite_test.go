package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// usageOf answers one request with the given usage object and returns the
// parsed response.
func usageOf(t *testing.T, usage string) *Response {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`,
			`{"choices":[],"usage":`+usage+`}`)
	}))
	t.Cleanup(srv.Close)
	resp, err := newTestBackend(t, srv, ProviderOpenAI).ChatStream(context.Background(), "s", []Message{{Role: RoleUser, Content: "hi"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// The tokens a kind=openai destination says it wrote to its prompt cache
// are read from prompt_tokens_details.cache_write_tokens and kept as they
// came (design §21.4). The first case is a usage object Amazon Bedrock
// returned in the measurement of 2026-12-07.
func TestCacheWriteTokensAreReadAsReturned(t *testing.T) {
	for _, tc := range []struct {
		name, usage                string
		prompt, cached, cacheWrite int
	}{
		{"as Bedrock returned it",
			`{"prompt_tokens":8715,"completion_tokens":50,"total_tokens":8765,"prompt_tokens_details":{"cached_tokens":8606,"cache_write_tokens":105,"audio_tokens":0}}`,
			8715, 8606, 105},
		{"details without the count: a server that caches and does not say what it wrote",
			`{"prompt_tokens":500,"completion_tokens":5,"total_tokens":505,"prompt_tokens_details":{"cached_tokens":400}}`,
			500, 400, 0},
		{"no details at all: a server on this machine",
			`{"prompt_tokens":500,"completion_tokens":5,"total_tokens":505}`,
			500, 0, 0},
		// Nothing is corrected against the prompt count: the relation
		// between the three is a measured fact about one destination, not
		// a definition, and a record that was "fixed" could not be told
		// from one that was returned.
		{"cached plus written exceeds the prompt",
			`{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_tokens_details":{"cached_tokens":80,"cache_write_tokens":90}}`,
			100, 80, 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := usageOf(t, tc.usage)
			if resp.PromptTokens != tc.prompt || resp.CachedTokens != tc.cached || resp.CacheWriteTokens != tc.cacheWrite {
				t.Errorf("prompt/cached/cache_write = %d/%d/%d, want %d/%d/%d",
					resp.PromptTokens, resp.CachedTokens, resp.CacheWriteTokens, tc.prompt, tc.cached, tc.cacheWrite)
			}
			if got := resp.Usage(); got.CacheWrite != tc.cacheWrite || got.Cached != tc.cached || got.Prompt != tc.prompt {
				t.Errorf("Usage() = %+v", got)
			}
		})
	}
}

// filledUsage returns a Usage whose every field holds a distinct non-zero
// count (base+1, base+2, …), by reflection: the fields are counted from the
// type, not named here, so a count added to Usage is in every test that
// uses this without an edit. A field that is not an int stops the test —
// the three operations on Usage assume counts.
func filledUsage(t *testing.T, base int) Usage {
	t.Helper()
	var u Usage
	v := reflect.ValueOf(&u).Elem()
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).Kind() != reflect.Int {
			t.Fatalf("Usage.%s is %s, not an int: Add and the record's SetTokens and Tokens copy token counts", v.Type().Field(i).Name, v.Field(i).Kind())
		}
		v.Field(i).SetInt(int64(base + i + 1))
	}
	return u
}

// Add sums every count of Usage (design §21.4): one left out of it is a
// count the main loop's running total and a child agent's summed record
// silently lose.
func TestUsageAddSumsEveryCount(t *testing.T) {
	a, b := filledUsage(t, 100), filledUsage(t, 5000)
	sum := reflect.ValueOf(a.Add(b))
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	for i := 0; i < sum.NumField(); i++ {
		if got, want := sum.Field(i).Int(), av.Field(i).Int()+bv.Field(i).Int(); got != want {
			t.Errorf("Add dropped or mixed %s: %d, want %d", sum.Type().Field(i).Name, got, want)
		}
	}
	if (Usage{}).Add(a) != a || a.Add(Usage{}) != a {
		t.Error("adding nothing changed the sum")
	}
}

// Response.Usage carries every token count of the response, each to the
// count of its own name: every record of a call passes through it, so a
// count it leaves out is zero in all of them, and two it swaps are wrong in
// all of them. The response's counts are its fields named …Tokens; each is
// set to a distinct value and must come out in the Usage field of that
// name (Thoughts is ThoughtTokens there), and Usage must have nothing else.
func TestResponseUsageCarriesEveryTokenCount(t *testing.T) {
	var r Response
	rv := reflect.ValueOf(&r).Elem()
	want := map[int64]string{}
	for i := 0; i < rv.NumField(); i++ {
		name := rv.Type().Field(i).Name
		if !strings.HasSuffix(name, "Tokens") {
			continue
		}
		n := int64(1000 + i)
		rv.Field(i).SetInt(n)
		want[n] = name
	}
	uv := reflect.ValueOf(r.Usage())
	if uv.NumField() != len(want) {
		t.Errorf("Usage has %d counts and Response has %d …Tokens fields", uv.NumField(), len(want))
	}
	for i := 0; i < uv.NumField(); i++ {
		n, name := uv.Field(i).Int(), uv.Type().Field(i).Name
		from, ok := want[n]
		if !ok {
			t.Errorf("Usage.%s = %d, which is no token count of the response", name, n)
		} else if from != name+"Tokens" && from != strings.TrimSuffix(name, "s")+"Tokens" {
			t.Errorf("Usage.%s holds Response.%s", name, from)
		}
		delete(want, n)
	}
	for _, name := range want {
		t.Errorf("Response.%s does not reach Usage()", name)
	}
}
