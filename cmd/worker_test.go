package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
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
// NAGENT_* and GOOGLE_CLOUD_* variables change nothing (design §14.3).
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
	t.Setenv("NAGENT_PROJECT", "env-project")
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

	// A configuration that loads only with the shell's key.
	path, _ := config.DefaultPath()
	if err := os.WriteFile(path, []byte("[backend.l]\nkind = \"openai\"\napi_key_file = \"/nonexistent/key\"\n[model.main]\nname = \"m\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NAGENT_API_KEY", "sk-shell")
	if _, err := preflightDirs(); err == nil {
		t.Error("preflight passed because the shell had NAGENT_API_KEY")
	}
	if _, err := loadRunbookSet(); err == nil {
		t.Error("the set loaded because the shell had NAGENT_API_KEY")
	}
	if os.Getenv("NAGENT_API_KEY") != "sk-shell" {
		t.Error("the process's environment changed")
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
