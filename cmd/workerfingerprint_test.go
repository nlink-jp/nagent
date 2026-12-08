package cmd

import (
	"github.com/nlink-jp/nagent/internal/configtest"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
)

// The fingerprint follows where data goes in the real configuration:
// a Vertex project, location or main's bucket, an OpenAI-compatible
// scheme, host or port, the default file's destination, and the model_set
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
	base := ledgerConfigText(modelSetsConfig)
	hashes := func(cfg string) map[string]string {
		t.Helper()
		configtest.Rewrite(t, path, cfg)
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
	before := hashes(base)
	edit := func(old, new string) string {
		t.Helper()
		if !strings.Contains(base, old) {
			t.Fatalf("no %q in the fixture", old)
		}
		return strings.Replace(base, old, new, 1)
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
		{"the default file's project", strings.Replace(base, `project = "p"`, `project = "q"`, 1), []string{"ondefault"}},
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

// Moving a configuration to the two files does not move a fingerprint
// (design §23.12): the fingerprint takes the model_set value and where
// each use sends data, and those are the same from the new shape as they
// were from the old.
//
// The destinations below are what nagent at 3d50724 — the last commit
// that read one config.toml holding the [backend.*], [model.*] and
// [models.*.*] tables — resolved for this same fixture written in that
// shape. They were printed there and are pinned here, since this tree no
// longer reads the old shape. internal/runbook pins the fingerprint of
// the same destinations the same way, so the two together hold an
// approved entry where it was after `nagent migrate`.
func TestDestinationsAreWhatTheOldShapeGave(t *testing.T) {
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
	set, err := loadRunbookSet()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, rb := range set.Runbooks {
		for _, d := range rb.Dests {
			got = append(got, rb.Name+"\t"+rb.ModelSet+"\t"+d.Use+"\t"+d.Dest)
		}
	}
	want := []string{
		"ondefault\tdefault\tmain\tvertex project=p location=global bucket=",
		"ondefault\tdefault\trisk\tvertex project=p location=global bucket=",
		"ondefault\tdefault\tsummary\tvertex project=p location=global bucket=",
		"ondefault\tdefault\tlibrarian\tvertex project=p location=global bucket=",
		"onlocal\tlocal\tmain\topenai origin=http://localhost:1234",
		"onlocal\tlocal\trisk\topenai origin=http://localhost:1234",
		"onlocal\tlocal\tsummary\topenai origin=http://localhost:1234",
		"onlocal\tlocal\tlibrarian\topenai origin=http://localhost:1234",
		"onmixed\tmixed\tmain\tvertex project=proj-b location=global bucket=bkt-b",
		"onmixed\tmixed\trisk\topenai origin=http://localhost:1234",
		"onmixed\tmixed\tsummary\tvertex project=proj-b location=global bucket=",
		"onmixed\tmixed\tlibrarian\topenai origin=http://localhost:1234",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
