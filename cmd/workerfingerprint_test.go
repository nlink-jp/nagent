package cmd

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
)

// The fingerprint follows where data goes in the real configuration:
// a Vertex project, location or main's bucket, an OpenAI-compatible
// scheme, host or port, [model.*]'s destination, and the model_set
// value. It does not follow the model's name, the thinking level, the
// API key, a profile renamed with the same destination, or a base URL's
// path or user part (design §14.5, §14.11).
func TestFingerprintFollowsTheConfiguration(t *testing.T) {
	tg, proj := opsTargetWith(t, modelSetsConfig)
	for name, set := range map[string]string{"onlocal": "local", "onmixed": "mixed", "ondefault": "default"} {
		p, err := tg.planSave(name, fixRunbook(proj, "can = [\"read_project\"]\nmodel_set = \""+set+"\""), 1000, 5)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tg.apply(p, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	path, _ := config.DefaultPath()
	base, _ := os.ReadFile(path)
	hashes := func(cfg string) map[string]string {
		t.Helper()
		if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		set, err := loadRunbookSet()
		if err != nil {
			t.Fatalf("%v\n%s", err, cfg)
		}
		out := map[string]string{}
		for _, rb := range set.Runbooks {
			out[rb.Name] = rb.Hash
		}
		return out
	}
	before := hashes(string(base))
	edit := func(old, new string) string {
		t.Helper()
		if !strings.Contains(string(base), old) {
			t.Fatalf("no %q in the fixture", old)
		}
		return strings.Replace(string(base), old, new, 1)
	}
	for _, tc := range []struct {
		what, cfg string
		changes   []string
	}{
		{"the local server's port", edit("LocalHost:1234", "LocalHost:4321"), []string{"onlocal", "onmixed"}},
		{"the local server's host", edit("LocalHost:1234", "otherhost:1234"), []string{"onlocal", "onmixed"}},
		{"the local server's scheme", edit("http://user:pw-secret@LocalHost:1234", "https://user:pw-secret@LocalHost:1234"), []string{"onlocal", "onmixed"}},
		{"main's bucket", edit(`bucket = "bkt-b"`, `bucket = "bkt-c"`), []string{"onmixed"}},
		{"a Vertex project", edit(`project = "proj-b"`, `project = "proj-c"`), []string{"onmixed"}},
		{"a Vertex location", edit("[backend.store]\nkind = \"vertex\"\n", "[backend.store]\nkind = \"vertex\"\nlocation = \"us\"\n"), []string{"onmixed"}},
		{"[model.*]'s project", strings.Replace(string(base), `project = "p"`, `project = "q"`, 1), []string{"ondefault"}},
		{"a set moved to Vertex", edit("[models.local.main]\nbackend = \"local\"", "[models.local.main]\nbackend = \"store\""), []string{"onlocal"}},
		{"the model's name", edit(`name = "local-model"`, `name = "bigger-model"`), nil},
		{"the thinking level", edit(`thinking = "high"`, `thinking = "low"`), nil},
		{"the base URL's path and user part", edit("http://user:pw-secret@LocalHost:1234/v1?k=q-secret", "http://other:pw2@LocalHost:1234/v2"), nil},
		{"the API key", edit("[backend.local]\nkind = \"openai\"\n", "[backend.local]\nkind = \"openai\"\napi_key = \"sk-other\"\n"), nil},
		{"a profile renamed", strings.ReplaceAll(edit("[backend.store]", "[backend.depot]"), `backend = "store"`, `backend = "depot"`), nil},
	} {
		after := hashes(tc.cfg)
		for name, h := range before {
			changed := after[name] != h
			if changed != strings.Contains(strings.Join(tc.changes, ","), name) {
				t.Errorf("%s: %s changed=%v", tc.what, name, changed)
			}
		}
	}
}
