package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocsNameEveryTelemetryEvent: every event the code emits, and every
// attribute key written as a literal beside it, has its row in the
// configuration reference's tables, in both languages.
//
// The list was one paragraph of some thirty events, and six that shipped
// later (the worker's budget, breaker, notification and day events, and the
// prompt's composition) were never added to it: nobody reads a paragraph
// like that to see what is missing.
func TestDocsNameEveryTelemetryEvent(t *testing.T) {
	root := repoRoot(t)
	src, err := os.ReadFile(filepath.Join(root, "internal", "telemetry", "telemetry.go"))
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?ms)^func \(s \*Sink\) [^\n]*\n.*?^}`)
	emit := regexp.MustCompile(`\.emit\("([a-z_.]+)"`)
	key := regexp.MustCompile(`attribute\.[A-Za-z0-9]+\("([a-z_]+)"`)
	events := map[string][]string{}
	for _, body := range fn.FindAllString(string(src), -1) {
		names := emit.FindAllStringSubmatch(body, -1)
		for _, n := range names {
			events[n[1]] = nil
		}
		if len(names) == 1 {
			for _, k := range key.FindAllStringSubmatch(body, -1) {
				events[names[0][1]] = append(events[names[0][1]], k[1])
			}
		}
	}
	if len(events) < 30 {
		t.Fatalf("found only %d events: the test no longer knows how they are emitted", len(events))
	}
	for _, doc := range []string{"docs/en/reference/configuration.md", "docs/ja/reference/configuration.ja.md"} {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(doc)))
		if err != nil {
			t.Fatal(err)
		}
		rows := map[string]string{}
		for _, l := range strings.Split(string(b), "\n") {
			if m := regexp.MustCompile("^\\| `([a-z_.]+)` \\|").FindStringSubmatch(l); m != nil {
				rows[m[1]] = l
			}
		}
		for name, keys := range events {
			row, ok := rows[name]
			if !ok {
				t.Errorf("%s has no row for the event %s", doc, name)
				continue
			}
			for _, k := range keys {
				want := "`" + k + "`"
				if strings.HasSuffix(k, "_") { // the front of a name built at run time
					want = "`" + k
				}
				if !strings.Contains(row, want) {
					t.Errorf("%s: the row of %s does not name its attribute %s", doc, name, k)
				}
			}
		}
	}
}
