package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
