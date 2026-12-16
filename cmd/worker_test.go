package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// status shows the last worker and trigger events from the local
// telemetry log (design §10.3), one readable line each.
func TestRecentWorkerEvents(t *testing.T) {
	dir := t.TempDir()
	today := time.Now().Format("2006-01-02")
	lines := []string{
		`{"time":"2026-12-01T01:00:00Z","event":"session.start","attributes":{}}`,
		`{"time":"2026-12-01T01:00:01Z","event":"worker.state","attributes":{"from":"","to":"running","reason":"start"}}`,
		`{"time":"2026-12-01T01:00:02Z","event":"trigger.fired","attributes":{"schedule":"hourly","outcome":"late"}}`,
		`{"time":"2026-12-01T01:00:03Z","event":"trigger.missed","attributes":{"schedule":"hourly","count":3,"reason":"asleep"}}`,
	}
	if err := os.WriteFile(filepath.Join(dir, today+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := recentWorkerEvents(dir, 2)
	if len(got) != 2 || !strings.Contains(got[0], "fired hourly (late)") || !strings.Contains(got[1], "missed hourly ×3 (asleep)") {
		t.Errorf("recent = %q", got)
	}
	all := strings.Join(recentWorkerEvents(dir, 10), "\n")
	if strings.Contains(all, "session.start") || !strings.Contains(all, "→ running (start)") {
		t.Errorf("recent = %q", all)
	}
}

// Calls from outside are counted apart: a watcher calling every minute
// does not push the fires and runs out of status (design §27.8).
func TestRecentEventsCountCallsApart(t *testing.T) {
	dir := t.TempDir()
	today := time.Now().Format("2006-01-02")
	lines := []string{
		`{"time":"2026-12-01T01:00:00Z","event":"trigger.fired","attributes":{"schedule":"find","outcome":"on_time","source":"watcher","calls":2}}`,
		`{"time":"2026-12-01T01:00:01Z","event":"run.end","attributes":{"runbook":"find","outcome":"done","reason":"","awake_sec":3}}`,
	}
	for i := 0; i < 10; i++ {
		lines = append(lines, fmt.Sprintf(`{"time":"2026-12-01T01:01:%02dZ","event":"trigger.call","attributes":{"call_id":"%016d","runbook":"find","source":"watcher","outcome":"held","reason":"min_interval"}}`, i, i))
	}
	if got := summarizeWorkerEvent(`{"time":"2026-12-01T01:00:00Z","event":"trigger.fired","attributes":{"schedule":"find","outcome":"late","calls":1}}`); !strings.HasSuffix(got, "fired find (late), called ×1") {
		t.Errorf("with no tag: %q", got)
	}
	lines = append(lines, `{"time":"2026-12-01T01:02:00Z","event":"trigger.call","attributes":{"call_id":"1","runbook":"nope","outcome":"refused","reason":"no_runbook"}}`)
	if err := os.WriteFile(filepath.Join(dir, today+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := recentWorkerEvents(dir, 8)
	if len(got) != 5 || !strings.Contains(got[0], "fired find (on_time), called by watcher ×2") || !strings.Contains(got[1], "ended find") ||
		!strings.Contains(got[2], "call find from watcher: held (min_interval)") || !strings.Contains(got[4], "call nope: refused (no_runbook)") {
		t.Errorf("recent = %q", got)
	}
}

// kern.sleeptime and kern.waketime print a timeval (S2).
func TestParseKernTime(t *testing.T) {
	got, ok := parseKernTime("{ sec = 1796026444, usec = 169232 } Mon Nov 30 17:14:04 2026\n")
	if !ok || got.Unix() != 1796026444 {
		t.Errorf("%v %v", got, ok)
	}
	if _, ok := parseKernTime("{ sec = 0, usec = 0 }"); ok {
		t.Error("a zero time was read as a sleep")
	}
}

// Every load that judges a runbook's power or where its data goes reads
// the configuration as the worker under launchd does: the shell's
// GOOGLE_CLOUD_* variables, which nagent does not read, change nothing
// (design §14.3, §23.5).
func TestWorkerLoadsIgnoreTheShell(t *testing.T) {
	tg, proj := opsTarget(t)
	p, err := tg.planSave("label", opsRunbook(proj, ""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}
	quiet, err := loadRunbookSet()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "env-project")
	t.Setenv("GOOGLE_CLOUD_LOCATION", "env-location")
	set, err := loadRunbookSet()
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := set.Find("label")
	if set.Fingerprint != quiet.Fingerprint || rb.Dests[0].Project != "p" || rb.Dests[0].Location != "global" {
		t.Fatalf("the shell reached the worker's set: %+v", rb.Dests)
	}
	def, _, _, err := defaultRunbookTarget("")
	if err != nil {
		t.Fatal(err)
	}
	if s, err := runbook.Load(def.Dir, def.Env); err != nil || s.Fingerprint != quiet.Fingerprint {
		t.Fatalf("the TUI's target took the shell: %v", err)
	}
}

// A set's uses reach a runbook with their destination and nothing secret
// (design §14.4, §14.5).
func TestUseDests(t *testing.T) {
	v := backend.Profile{Name: "cloud", Kind: backend.Vertex, Project: "proj-a", Location: "loc-a", Bucket: "bkt-a"}
	o := backend.Profile{Name: "local", Kind: backend.OpenAI, BaseURL: "http://user:pw@Host.example:8080/v1", APIKey: "sk-secret"}
	a := backend.Assignment{
		Main:      backend.Use{Purpose: backend.Main, Profile: v, Model: "m1", Thinking: "high"},
		Risk:      backend.Use{Purpose: backend.Risk, Profile: o, Model: "m2"},
		Summary:   backend.Use{Purpose: backend.Summary, Profile: v, Model: "m1"},
		Librarian: backend.Use{Purpose: backend.Librarian, Profile: o, Model: "m2"},
	}
	got := useDests(a)
	want := []runbook.UseDest{
		{Use: "main", Profile: "cloud", Kind: "vertex", Model: "m1", Thinking: "high", Dest: "vertex project=proj-a location=loc-a bucket=bkt-a", Project: "proj-a", Location: "loc-a", Bucket: "bkt-a"},
		{Use: "risk", Profile: "local", Kind: "openai", Model: "m2", Dest: "openai origin=http://host.example:8080", Origin: "http://host.example:8080"},
		{Use: "summary", Profile: "cloud", Kind: "vertex", Model: "m1", Dest: "vertex project=proj-a location=loc-a bucket=", Project: "proj-a", Location: "loc-a"},
		{Use: "librarian", Profile: "local", Kind: "openai", Model: "m2", Dest: "openai origin=http://host.example:8080", Origin: "http://host.example:8080"},
	}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if s := fmt.Sprintf("%+v", got); strings.Contains(s, "sk-secret") || strings.Contains(s, "pw@") {
		t.Fatal("a secret reached the runbook")
	}
}
