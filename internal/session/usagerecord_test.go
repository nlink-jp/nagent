package session

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
)

// gem-agent ADR-0066 §1: tool_prompt is written ALWAYS, zero included. A missing
// key is how an aggregator tells a pre-0066 record (derive the bucket
// from the remainder) from a measured zero (trust it); omitempty
// would fold the two into one. The key sits before total — addends
// before the checksum — so the line reads as the equation it is.
func TestUsageRecordAlwaysWritesToolPrompt(t *testing.T) {
	b, err := json.Marshal(UsageRecord{Source: UsageMain, Model: "m",
		Prompt: 10, Output: 2, Thoughts: 3, Cached: 4, Total: 15})
	if err != nil {
		t.Fatal(err)
	}
	line := string(b)
	if !strings.Contains(line, `"tool_prompt":0`) {
		t.Errorf("a zero tool_prompt was omitted: %s", line)
	}
	if strings.Index(line, `"tool_prompt"`) > strings.Index(line, `"total"`) {
		t.Errorf("tool_prompt should precede total: %s", line)
	}

	// The reporter's shape (issue #1): a web_fetch whose URL-context
	// result was 7000 tokens, round-tripped intact.
	in := UsageRecord{Source: UsageWebFetch, Model: "m",
		Prompt: 1200, Output: 900, Thoughts: 40, ToolPrompt: 7000, Total: 9140}
	b, _ = json.Marshal(in)
	var out UsageRecord
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Errorf("round trip = %+v, want %+v", out, in)
	}
	if out.Prompt+out.Output+out.Thoughts+out.ToolPrompt != out.Total {
		t.Errorf("checksum broken on %s", b)
	}
}

// Times are milliseconds rounded up, so anything measured is at least 1
// and 0 keeps meaning "not measured" (design §19.5); a call that did
// not stream has no first chunk, and the key is left out rather than
// written as a measured zero.
func TestSetTimingRoundsUpAndLeavesOutWhatWasNotMeasured(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want int
	}{{0, 0}, {-time.Millisecond, 0}, {time.Nanosecond, 1}, {time.Millisecond, 1},
		{time.Millisecond + 1, 2}, {1500 * time.Millisecond, 1500}} {
		if got := CeilMS(c.d); got != c.want {
			t.Errorf("CeilMS(%v) = %d, want %d", c.d, got, c.want)
		}
	}
	var r UsageRecord
	r.SetTiming(llm.Timing{Call: 1200 * time.Microsecond, Attempt: 400 * time.Microsecond})
	if r.CallMS != 2 || r.AttemptMS != 1 || r.FirstChunkMS != 0 {
		t.Fatalf("times = %d/%d/%d, want 2/1/0", r.CallMS, r.AttemptMS, r.FirstChunkMS)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	line := string(b)
	if !strings.Contains(line, `"call_ms":2`) || !strings.Contains(line, `"attempt_ms":1`) || strings.Contains(line, "first_chunk_ms") {
		t.Errorf("record = %s: want call_ms and attempt_ms, and no first_chunk_ms", line)
	}
	r.SetTiming(llm.Timing{Call: 3 * time.Millisecond, Attempt: 2 * time.Millisecond, FirstChunk: 1500 * time.Microsecond})
	if r.FirstChunkMS != 2 {
		t.Errorf("first chunk = %d, want 2", r.FirstChunkMS)
	}
	var untimed UsageRecord
	b, _ = json.Marshal(untimed)
	for _, k := range []string{"call_ms", "attempt_ms", "first_chunk_ms"} {
		if strings.Contains(string(b), k) {
			t.Errorf("an untimed record wrote %s: %s", k, b)
		}
	}
}
