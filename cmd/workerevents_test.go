package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/nlink-jp/nagent/internal/workerview"
)

// What the worker writes is what events reads: the two are joined through
// a real local log.
func TestWorkerEvents(t *testing.T) {
	ledgerHome(t, "")
	root, err := statedir.Root()
	if err != nil {
		t.Fatal(err)
	}
	sink, err := workerSink(nil)
	if sink == nil {
		t.Fatal(err)
	}
	at := &eventClock{}
	loop, runs := sinkEvents{sink, at, workerDayMax()}, runSink{sink, at}
	loop.WorkerDay(time.Now().Format("2006-01-02"))
	if !at.last().IsZero() {
		t.Error("the day's mark counts as an event")
	}
	loop.WorkerState("", "running", "start", "v0.20.0")
	if at.last().IsZero() {
		t.Error("an event did not move the clock")
	}
	loop.TriggerMissed(worker.Missed{Schedule: "find", Count: 2, From: time.Now(), To: time.Now(), Reason: "asleep"})
	runs.LedgerState("20261223T104100Z-4d5e6f70", "tidy", "review", "queued", "approved", 0)
	sink.Shutdown()

	ans := answer[workerview.Events](t, "worker", "events", "--since", "1h", "--json")
	today := ans.Days[len(ans.Days)-1]
	if len(ans.Events) != 3 || today.Record != workerview.DayRecorded || !today.Returned || ans.Events[1]["count"] != float64(2) || ans.Events[2]["entry_id"] != "20261223T104100Z-4d5e6f70" {
		t.Fatalf("%+v", ans)
	}
	out, err := runCmd(t, "worker", "events", "--since", "2d")
	if err != nil || !strings.Contains(out, "missed find ×2 (asleep)") || !strings.Contains(out, "review → queued (approved)") || strings.Count(out, "no record by the worker") != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, bad := range [][]string{{}, {"--since", "yesterday"}, {"--since", "400d"}, {"--since", "1h", "--until", "2h"}, {"--since", ""}} {
		if _, err := runCmd(t, append([]string{"worker", "events"}, bad...)...); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	// A file that is there and cannot be read is no empty day.
	yesterday := filepath.Join(telemetryDir(root), time.Now().AddDate(0, 0, -1).Format("2006-01-02")+".jsonl")
	if err := os.Symlink("/etc/hosts", yesterday); err != nil {
		t.Fatal(err)
	}
	ans = answer[workerview.Events](t, "worker", "events", "--since", "1d", "--json")
	if ans.Days[0].Record != workerview.DayPartial {
		t.Fatalf("%+v", ans.Days)
	}
}

func TestEventTimes(t *testing.T) {
	now := time.Date(2026, 12, 23, 9, 30, 0, 0, time.Local)
	for in, want := range map[string]time.Time{
		"36h":                                 now.Add(-36 * time.Hour),
		"7d":                                  now.AddDate(0, 0, -7),
		"2026-12-20":                          time.Date(2026, 12, 20, 0, 0, 0, 0, time.Local),
		"2026-12-20T09:00:00.123456789+09:00": time.Date(2026, 12, 20, 0, 0, 0, 123456789, time.UTC),
	} {
		if got, err := eventTime("since", in, now); err != nil || !got.Equal(want) {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
}

// Where a day is not 24 hours, a start given in another zone neither skips
// nor doubles a day.
func TestEventsAcrossAClockChange(t *testing.T) {
	ledgerHome(t, "")
	root, err := statedir.Root()
	if err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	dir := telemetryDir(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ since, now, day string }{
		{"2026-03-07T04:30:00Z", "2026-03-10T12:00:00-04:00", "2026-03-08"},
		{"2026-10-31T04:15:00Z", "2026-11-03T12:00:00-05:00", "2026-11-01"},
	} {
		noon, _ := time.ParseInLocation("2006-01-02 15", tc.day+" 12", ny)
		line := `{"time":"` + noon.Format(time.RFC3339Nano) + `","event":"run.start","attributes":{"runbook":"tidy"}}`
		if err := os.WriteFile(filepath.Join(dir, tc.day+".jsonl"), []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		now, _ := time.Parse(time.RFC3339, tc.now)
		var out strings.Builder
		if err := workerEvents(&out, tc.since, "", true, now.In(ny)); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(out.String(), `"run.start"`); n != 1 {
			t.Errorf("%s: %d events, want 1", tc.day, n)
		}
	}
}
