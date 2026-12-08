package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/uitext"
)

// Placeholders only.
const modelSetsConfig = `backend = "gemini"

[backend.local]
kind = "openai"
base_url = "http://user:pw-secret@LocalHost:1234/v1?k=q-secret"

[backend.store]
kind = "vertex"
project = "proj-b"
bucket = "bkt-b"

[models.local.main]
backend = "local"
name = "local-model"

[models.mixed.main]
backend = "store"
name = "cloud-model"
thinking = "high"
[models.mixed.risk]
backend = "local"
name = "judge"
`

// Item 4b, item 6 and the summary say which models a runbook runs on and
// where its data goes, never a base URL's userinfo, path or query
// (design §14.7).
func TestRenderModelSets(t *testing.T) {
	tg, proj := opsTargetWith(t, modelSetsConfig)
	defineGlobalMCP(t, "gh")
	m := uitext.For(uitext.EN)
	r := renderer(uitext.EN, fakeMCPView{same: true})
	p, err := tg.planSave("fix", fixRunbook(proj, "can = [\"read_project\", \"search_web\", \"fetch_web\"]\nmodel_set = \"local\""), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	out := r.render(p)
	for _, want := range []string{
		m.RbModels + "\n  model set local\n",
		"main (the work): profile local (openai), model local-model, thinking the model's default — the OpenAI-compatible server http://localhost:1234",
		"librarian (not used by a worker's child): profile local (openai)",
		m.RbRiskOpenAI,
		"web_search is not available on this set: it needs main on Vertex AI",
		"web_fetch is not available on this set: it needs summary on Vertex AI",
		"\n  models: model set local — the OpenAI-compatible server http://localhost:1234\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret") || strings.Contains(out, "user:") {
		t.Fatalf("a base URL's userinfo or query was shown:\n%s", out)
	}
	if _, err := tg.apply(p, time.Now()); err != nil {
		t.Fatal(err)
	}

	// A discovery on the default file feeding it: item 6 gives the target's set.
	p, err = tg.planSave("find", findRunbook(proj), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	out = r.render(p)
	for _, want := range []string{
		"model set default (the model settings file [model] set names)",
		"main (the work): profile gemini (vertex), model m, thinking the model's default — Vertex AI, project p, location global",
		m.RbFeeds + "\n  fix: can ",
		"\n    models: model set local — the OpenAI-compatible server http://localhost:1234\n",
		"\n  models: model set default (the model settings file [model] set names) — Vertex AI, project p, location global\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, m.RbRiskOpenAI) || strings.Contains(out, "is not available on this set") {
		t.Errorf("a notice that does not apply:\n%s", out)
	}
	item6 := out[strings.Index(out, m.RbFeeds):strings.Index(out, m.RbLimits)]
	if !strings.Contains(item6, "\n    models: model set local — the OpenAI-compatible server http://localhost:1234\n") {
		t.Errorf("item 6 does not give the target's set:\n%s", item6)
	}

	// Judged on the resolved tools: web_search named in tools too (D9).
	p, err = tg.planSave("fix", fixRunbook(proj, "tools = [\"web_search\"]\nmodel_set = \"local\""), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if out = r.render(p); !strings.Contains(out, "web_search is not available on this set") || strings.Contains(out, "web_fetch is not available") {
		t.Errorf("tools = [web_search]:\n%s", out)
	}

	// Without the web tools there is nothing to say about them.
	p, err = tg.planSave("fix", fixRunbook(proj, "can = [\"read_project\"]\nmodel_set = \"local\""), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if out = r.render(p); strings.Contains(out, "is not available on this set") || !strings.Contains(out, m.RbRiskOpenAI) {
		t.Errorf("the web notice without the web tools:\n%s", out)
	}

	// Main's bucket is a destination; a risk use elsewhere is listed too.
	p, err = tg.planSave("fix", fixRunbook(proj, "can = [\"read_project\"]\nmodel_set = \"mixed\""), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	out = r.render(p)
	for _, want := range []string{
		"main (the work): profile store (vertex), model cloud-model, thinking high — Vertex AI, project proj-b, location global; attachments are uploaded to the bucket bkt-b",
		"summary (summarize_file, web_fetch): profile store (vertex), model cloud-model, thinking high — Vertex AI, project proj-b, location global\n",
		"risk (judges tool calls): profile local (openai), model judge",
		"models: model set mixed — Vertex AI, project proj-b, location global; attachments are uploaded to the bucket bkt-b; the OpenAI-compatible server http://localhost:1234; Vertex AI, project proj-b, location global\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	ja := renderer(uitext.JA, fakeMCPView{same: true}).render(p)
	jm := uitext.For(uitext.JA)
	if !strings.Contains(ja, jm.RbModels) || !strings.Contains(ja, "モデルの組 mixed") || !strings.Contains(ja, "添付はバケット bkt-b へアップロード") {
		t.Errorf("ja:\n%s", ja)
	}
}

// A configuration that does not load is said as the reason nothing can
// be shown.
func TestRenderModelsUnknown(t *testing.T) {
	tg, proj := opsTarget(t)
	tg.Env.ModelSets = nil
	p, err := tg.planSave("fix", fixRunbook(proj, `can = ["read_project"]`), 1000, 5)
	if err != nil {
		t.Fatal(err)
	}
	m := uitext.For(uitext.EN)
	if out := renderer(uitext.EN, fakeMCPView{}).render(p); !strings.Contains(out, m.RbModels+"\n  "+m.RbModelsUnknown) {
		t.Fatalf("%s", out)
	}
}
