package telemetry

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func localSink(t *testing.T, max int64) (*Sink, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "telemetry")
	s, err := New(context.Background(), Config{Local: LocalConfig{Enabled: true, Dir: dir, MaxFileBytes: max, RetainDays: 30}},
		Resource{Version: "v1", ProjectDir: "/proj", Profile: "gemini", BackendKind: "vertex"}, "sess-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func readLines(t *testing.T, path string) []localRecord {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []localRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r localRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("not a JSON line: %q", sc.Text())
		}
		out = append(out, r)
	}
	return out
}

// Each event is one line in today's file, with the event, the session,
// the attributes and the resource; the directory is 0700 and the file
// 0600; the session's end carries the dropped count first (design §6.2,
// §6.3).
func TestLocalLogWritesEveryEventAsALine(t *testing.T) {
	s, dir := localSink(t, 1<<20)
	s.SessionStart("m", true, false, 2, 0, []Use{{Purpose: "main", Backend: "gemini", BackendKind: "vertex", Model: "m", Thinking: "high"}})
	s.ToolCall("shell_exec", true, "ls -la", "look", 5*time.Millisecond, "ok", "read", false)
	s.SessionEnd()
	s.Shutdown()

	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("directory mode = %v, err %v", info.Mode().Perm(), err)
	}
	path := filepath.Join(dir, time.Now().Format("2006-01-02")+".jsonl")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v err %v", info, err)
	}
	lines := readLines(t, path)
	var names []string
	for _, l := range lines {
		names = append(names, l.Event)
		if l.SessionID != "sess-1" || l.Resource["profile"] != "gemini" || l.Resource["service.version"] != "v1" || l.Time == "" {
			t.Errorf("line = %+v", l)
		}
	}
	if strings.Join(names, ",") != "session.start,tool.call,telemetry.dropped,session.end" {
		t.Errorf("events = %v", names)
	}
	if lines[0].Attributes["main.thinking"] != "high" || lines[0].Attributes["mcp_servers"] != float64(2) {
		t.Errorf("session.start attributes = %v", lines[0].Attributes)
	}
	if lines[1].Attributes["detail"] != "ls -la" || lines[1].Attributes["lane"] != "read" {
		t.Errorf("tool.call attributes = %v", lines[1].Attributes)
	}
	if lines[2].Attributes["dropped"] != float64(0) {
		t.Errorf("telemetry.dropped = %v", lines[2].Attributes)
	}
	if s.Remote() {
		t.Error("a local log alone reports an outside destination")
	}
}

// /clear builds a new provider on the same log: the new session's lines
// carry its id, in the same file.
func TestLocalLogFollowsARestart(t *testing.T) {
	s, dir := localSink(t, 1<<20)
	s.SessionEnd()
	if err := s.Restart(context.Background(), "sess-2"); err != nil {
		t.Fatal(err)
	}
	s.SessionStart("m", true, false, 0, 0, nil)
	s.Shutdown()
	lines := readLines(t, filepath.Join(dir, time.Now().Format("2006-01-02")+".jsonl"))
	if last := lines[len(lines)-1]; last.Event != "session.start" || last.SessionID != "sess-2" {
		t.Errorf("after the restart: %+v", last)
	}
}

func rawLog(t *testing.T, max int64) *localLog {
	t.Helper()
	l, err := openLocal(LocalConfig{Dir: filepath.Join(t.TempDir(), "telemetry"), MaxFileBytes: max, RetainDays: 30}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A line goes to its own day's file.
func TestLocalLogSplitsByDay(t *testing.T) {
	l := rawLog(t, 1<<20)
	l.put(localLine{day: "2026-01-01", data: []byte("{\"a\":1}\n")})
	l.put(localLine{day: "2026-01-02", data: []byte("{\"a\":2}\n")})
	l.put(localLine{day: "2026-01-02", data: []byte("{\"a\":3}\n")})
	l.close(context.Background())
	if got := localFiles(l.dir); strings.Join(got, ",") != "2026-01-01.jsonl,2026-01-02.jsonl" {
		t.Fatalf("files = %v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(l.dir, "2026-01-02.jsonl")); string(data) != "{\"a\":2}\n{\"a\":3}\n" {
		t.Errorf("second day = %q", data)
	}
}

// Past the day's cap nothing more is written that day, and every line
// not written is counted; a file made with a wider mode is narrowed.
func TestLocalLogCapsADayAndCountsTheRest(t *testing.T) {
	l := rawLog(t, 4096)
	day := "2026-02-01"
	if err := os.WriteFile(filepath.Join(l.dir, day+".jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	line := []byte(strings.Repeat("x", 99) + "\n")
	for i := 0; i < 100; i++ {
		l.put(localLine{day: day, data: line})
		if i%50 == 0 {
			if err := l.flush(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	l.close(context.Background())
	info, err := os.Stat(filepath.Join(l.dir, day+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 4096 || info.Size() < 4000 {
		t.Errorf("size = %d, want the cap filled", info.Size())
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
	if want := int64(100 - info.Size()/100); l.dropped.Load() != want {
		t.Errorf("dropped = %d, want %d", l.dropped.Load(), want)
	}
}

// A full queue drops without waiting, and counts.
func TestLocalLogNeverWaits(t *testing.T) {
	l := &localLog{ch: make(chan localLine, 1)}
	l.put(localLine{day: "d", data: []byte("1\n")})
	l.put(localLine{day: "d", data: []byte("2\n")})
	if l.dropped.Load() != 1 {
		t.Errorf("dropped = %d, want 1", l.dropped.Load())
	}
	if got := l.sinceReported(); got != 1 {
		t.Errorf("since reported = %d", got)
	}
	if got := l.sinceReported(); got != 0 {
		t.Errorf("a second report repeats the first: %d", got)
	}
}

// The retention removes day files older than retain_days, today counted
// as the first, and nothing that is not named like one.
func TestLocalLogRetention(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"2026-01-01.jsonl", "2026-01-02.jsonl", "2026-01-31.jsonl", "notes.txt", "2026-01-01.jsonl.bak"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prune(dir, 30, time.Date(2026, 1, 31, 12, 0, 0, 0, time.Local))
	for name, want := range map[string]bool{"2026-01-01.jsonl": false, "2026-01-02.jsonl": true, "2026-01-31.jsonl": true, "notes.txt": true, "2026-01-01.jsonl.bak": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", name, err == nil, want)
		}
	}
}

// Nothing enabled is no sink; LocalDropped says there is no log.
func TestNoDestinationIsNoSink(t *testing.T) {
	s, err := New(context.Background(), Config{}, Resource{}, "s", nil)
	if err != nil || s != nil {
		t.Fatalf("sink = %v, err %v", s, err)
	}
	if s.LocalDropped() != -1 || s.Remote() {
		t.Error("a nil sink reports a log")
	}
}

// Two sessions writing the same day share one cap: the size is the
// file's, not each process's count (pre-release review).
func TestTwoLogsOnOneDayShareTheCap(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "telemetry")
	open := func() *localLog {
		l, err := openLocal(LocalConfig{Dir: dir, MaxFileBytes: 4096, RetainDays: 30}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	a, b := open(), open()
	line := []byte(strings.Repeat("x", 99) + "\n")
	for i := 0; i < 60; i++ {
		for _, l := range []*localLog{a, b} {
			l.put(localLine{day: "2026-03-01", data: line})
			if err := l.flush(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
	a.close(context.Background())
	b.close(context.Background())
	info, err := os.Stat(filepath.Join(dir, "2026-03-01.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 4096 {
		t.Errorf("the day's file is %d bytes, over the cap of 4096", info.Size())
	}
}

// A destination that cannot be built is off and said once; the local log
// carries on (pre-release review: a collector's bad headers_file took the
// local log down with it).
func TestABrokenDestinationLeavesTheLocalLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "telemetry")
	headers := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(headers, []byte(`{"Authorization":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	s, err := New(context.Background(), Config{
		Local: LocalConfig{Enabled: true, Dir: dir, MaxFileBytes: 1 << 20, RetainDays: 30},
		OTLP:  OTLPConfig{Enabled: true, Protocol: "http", Endpoint: "127.0.0.1:9", HeadersFile: headers},
	}, Resource{}, "s1", func(m string) { warnings = append(warnings, m) })
	if err != nil || s == nil {
		t.Fatalf("the sink is gone: %v", err)
	}
	if err := s.Restart(context.Background(), "s2"); err != nil {
		t.Fatal(err)
	}
	s.SessionStart("m", true, false, 0, 0, nil)
	s.Shutdown()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "OTLP collector is off") {
		t.Errorf("warnings = %q, want one naming the collector", warnings)
	}
	if s.Remote() {
		t.Error("an unbuilt collector still counts as an outside destination")
	}
	if files := localFiles(dir); len(files) != 1 {
		t.Errorf("the local log wrote %v", files)
	}
}

// A local log that cannot open leaves the outside destinations on
// (pre-release review, second pass).
func TestALocalLogThatCannotOpenLeavesTheCollector(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var warnings []string
	s, err := New(context.Background(), Config{
		Local: LocalConfig{Enabled: true, Dir: filepath.Join(blocker, "telemetry"), MaxFileBytes: 1 << 20, RetainDays: 30},
		OTLP:  OTLPConfig{Enabled: true, Protocol: "http", Endpoint: "127.0.0.1:9", Insecure: true},
	}, Resource{}, "s1", func(m string) { warnings = append(warnings, m) })
	if err != nil || s == nil {
		t.Fatalf("the collector went with the local log: %v", err)
	}
	defer s.Shutdown()
	if !s.Remote() || s.LocalDropped() != -1 {
		t.Errorf("remote %v, local %d", s.Remote(), s.LocalDropped())
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "local log is off") {
		t.Errorf("warnings = %q", warnings)
	}
}
