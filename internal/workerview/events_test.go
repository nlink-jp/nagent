package workerview

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var jst = time.FixedZone("JST", 9*3600)

func logLine(at time.Time, event string, attrs map[string]any) string {
	b, _ := json.Marshal(struct {
		Time       string         `json:"time"`
		Event      string         `json:"event"`
		SessionID  string         `json:"session_id"`
		Attributes map[string]any `json:"attributes"`
	}{at.Format(time.RFC3339Nano), event, "s", attrs})
	return string(b)
}

func dayLine(at time.Time, max int) string {
	return logLine(at, "worker.day", map[string]any{"date": at.In(jst).Format(dateLayout), "max_file_bytes": max})
}

func records(ans Events) map[string]string {
	out := map[string]string{}
	for _, d := range ans.Days {
		out[d.Date] = d.Record
	}
	return out
}

func TestEventsWithinTheRange(t *testing.T) {
	noon := time.Date(2026, 12, 20, 12, 0, 0, 0, jst)
	c := NewCollector(noon, noon.Add(24*time.Hour), jst)
	missed := map[string]any{"kind": "time", "schedule": "a", "count": 2, "from": "2026-12-20T03:00:00Z", "to": "2026-12-20T04:00:00Z", "reason": "asleep", "later_field": "x"}
	c.ReadDay("2026-12-20", strings.NewReader(strings.Join([]string{
		dayLine(noon.Add(-time.Hour), 1<<20),
		logLine(noon.Add(-1), "run.start", nil),
		logLine(noon.UTC(), "trigger.missed", missed), // the edge, in another zone
		logLine(noon.Add(time.Minute), "session.start", nil),
		logLine(noon.Add(time.Hour), "ledger.state", map[string]any{"id": entID, "runbook": "Say yes", "from": "", "to": "review", "reason": "two\nlines", "attempts": 1.5}),
	}, "\n")+"\n"))
	c.ReadDay("2026-12-21", strings.NewReader(logLine(noon.Add(24*time.Hour-1), "worker.state", map[string]any{"from": "running", "to": "exited", "reason": "stop", "version": "v0.20.0"})+"\n"+
		logLine(noon.Add(24*time.Hour), "worker.state", nil)+"\n"))
	ans, lines := c.Answer(NewHead("v", noon))
	if len(ans.Events) != 3 || len(lines) != 3 || ans.Truncated {
		t.Fatalf("%+v", ans.Events)
	}
	e := ans.Events[0]
	if e["count"] != int64(2) || e["reason"] != "asleep" || e["schedule"] != "a" {
		t.Fatalf("%+v", e)
	}
	if _, passed := e["later_field"]; passed {
		t.Fatal("a field the promise does not name was passed on")
	}
	if l := ans.Events[1]; l["entry_id"] != entID || l["runbook"] != nil || l["reason"] != nil || l["attempts"] != nil || l["from"] != nil || l["id"] == entID {
		t.Fatalf("%+v", l)
	}
	// The 21st has lines, by a command, and no word of the worker's.
	if r := records(ans); r["2026-12-20"] != DayRecorded || r["2026-12-21"] != DayNone || len(r) != 2 {
		t.Fatalf("%v", r)
	}
	again := NewCollector(noon.Add(-time.Hour), noon.Add(time.Hour), jst)
	again.ReadDay("2026-12-20", strings.NewReader(lines[0]+"\n"))
	if b, _ := again.Answer(Head{}); b.Events[0]["id"] != e["id"] {
		t.Fatal("another id on another read")
	}
}

func TestDaysAreRecordedPartialOrNone(t *testing.T) {
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, jst)
	for name, tc := range map[string]struct{ file, want string }{
		"only the worker's word": {dayLine(at, 1<<20) + "\n", DayRecorded},
		"twice":                  {dayLine(at, 1<<20) + "\n" + dayLine(at, 1<<20) + "\n", DayRecorded},
		"no word":                {logLine(at, "run.start", nil) + "\n", DayNone},
		"empty":                  {"", DayNone},
		"torn":                   {dayLine(at, 1<<20) + "\n" + `{"time":"2026-12-20T0` + "\n", DayPartial},
		"torn into the next":     {dayLine(at, 1<<20) + "\n" + `{"time":"2026-1` + logLine(at, "run.start", nil) + "\n", DayPartial},
		"a long line":            {dayLine(at, 1<<30) + "\n" + strings.Repeat("x", 3*maxLine) + "\n" + logLine(at, "run.start", nil) + "\n", DayPartial},
		"near its limit":         {dayLine(at, 8000) + "\n" + logLine(at, "session.start", map[string]any{"x": strings.Repeat("y", 4200)}) + "\n", DayPartial},
		"full, then raised":      {dayLine(at, 8000) + "\n" + logLine(at, "session.start", map[string]any{"x": strings.Repeat("y", 4200)}) + "\n" + dayLine(at, 1<<20) + "\n", DayPartial},
		"below its limit":        {dayLine(at, 8000) + "\n" + logLine(at, "session.start", map[string]any{"x": strings.Repeat("y", 2000)}) + "\n", DayRecorded},
	} {
		c := NewCollector(at.Add(-time.Hour), at.Add(time.Hour), jst)
		c.ReadDay("2026-12-20", strings.NewReader(tc.file))
		ans, _ := c.Answer(Head{})
		if got := records(ans)["2026-12-20"]; got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
		if name == "a long line" && len(ans.Events) != 1 {
			t.Errorf("what follows a long line is lost: %+v", ans.Events)
		}
	}
	c := NewCollector(at.Add(-time.Hour), at.Add(time.Hour), jst)
	c.Unreadable("2026-12-20")
	if ans, _ := c.Answer(Head{}); records(ans)["2026-12-20"] != DayPartial {
		t.Fatalf("%+v", ans.Days)
	}
}

// What did not fit is asked for with the first event's time, and the two
// answers have every event once (design §31.9).
func TestALongRangeComesInPieces(t *testing.T) {
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, jst)
	const total = 4*MaxEvents + 700
	files := map[string]*strings.Builder{}
	for i := range total {
		// Seven at each instant, a few hundred instants a second.
		at := start.Add(time.Duration(i/7) * 40 * time.Second)
		d := at.Format(dateLayout)
		if files[d] == nil {
			files[d] = &strings.Builder{}
		}
		fmt.Fprintln(files[d], logLine(at, "run.start", map[string]any{"attempt": i}))
	}
	var dates []string
	for d := range files {
		dates = append(dates, d)
	}
	slices.Sort(dates)
	seen := map[any]bool{}
	until := start.AddDate(0, 0, 3)
	for calls := 0; ; calls++ {
		c := NewCollector(start, until, jst)
		for _, d := range dates {
			c.ReadDay(d, strings.NewReader(files[d].String()))
		}
		ans, _ := c.Answer(Head{})
		for _, e := range ans.Events {
			if seen[e["attempt"]] {
				t.Fatalf("twice: %v", e)
			}
			seen[e["attempt"]] = true
		}
		first := ans.Events[0]["at"].(time.Time)
		if ans.Truncated && (ans.Days[0].Returned || !ans.Days[len(ans.Days)-1].Returned && calls == 0) {
			t.Fatalf("%+v", ans.Days)
		}
		if !ans.Truncated {
			if !ans.Days[0].Returned || calls < 3 {
				t.Fatalf("%d calls, %+v", calls, ans.Days)
			}
			break
		}
		until = first
	}
	if len(seen) != total {
		t.Fatalf("%d of %d", len(seen), total)
	}
}

// Every event and every field of the promise.
func TestTheEventsKeepTheirPromise(t *testing.T) {
	var lines []string
	for name, fs := range eventFields {
		for _, f := range fs {
			lines = append(lines, fmt.Sprintf("%s.%s %d", name, f.name, f.form))
		}
	}
	slices.Sort(lines)
	const path = "testdata/events.shape"
	if os.Getenv("UPDATE_SHAPE") != "" {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for l := range strings.Lines(string(b)) {
		if !slices.Contains(lines, strings.TrimSpace(l)) {
			t.Errorf("%s was taken away or is of another form: that raises Schema", strings.TrimSpace(l))
		}
	}
}
