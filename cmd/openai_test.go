package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
)

func resolved(t *testing.T, ps map[string]backend.Profile, uses map[backend.Purpose]backend.UseConfig) backend.Assignment {
	t.Helper()
	a, err := backend.Resolve(ps, uses)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

var (
	geminiProfile = backend.Profile{Name: "gemini", Kind: backend.Vertex, Project: "p", Location: "global", Safety: "default"}
	localProfile  = backend.Profile{Name: "local", Kind: backend.OpenAI, Provider: "lmstudio", BaseURL: "http://127.0.0.1:1/v1"}
)

// webOnly is a client with the two web calls, standing in for Vertex.
type webOnly struct {
	modelClient
	fakeSearcher
	fakeFetcher
}

func (w webOnly) SearchWeb(ctx context.Context, q string) (string, []llm.WebSource, llm.Usage, llm.Timing, error) {
	return w.fakeSearcher.SearchWeb(ctx, q)
}

func (w webOnly) FetchURL(ctx context.Context, p string) (string, string, llm.Usage, llm.Timing, error) {
	return w.fakeFetcher.FetchURL(ctx, p)
}

// noWeb is a client without them, as an OpenAI-compatible one is.
type noWeb struct{ modelClient }

// noServer is a session with no MCP server connected.
func noServer(string) bool { return false }

// Design §3.3: web_search follows main's profile and web_fetch summary's,
// each registered only on kind=vertex, and a tool left out is named with
// its stand-in.
func TestWebToolsFollowTheirUsesKind(t *testing.T) {
	ps := map[string]backend.Profile{"gemini": geminiProfile, "local": localProfile}
	for _, c := range []struct {
		name          string
		uses          map[backend.Purpose]backend.UseConfig
		main, summary modelClient
		want          []string
		notes         []string
	}{
		{"both on vertex", map[backend.Purpose]backend.UseConfig{backend.Main: {Backend: "gemini", Name: "g"}},
			webOnly{}, webOnly{}, []string{"web_search", "web_fetch"}, nil},
		{"main local, summary on vertex", map[backend.Purpose]backend.UseConfig{
			backend.Main: {Backend: "local", Name: "gemma"}, backend.Summary: {Backend: "gemini", Name: "g"}},
			noWeb{}, webOnly{}, []string{"web_fetch"}, []string{"web_search is not registered", `profile "local"`, "brave-search"}},
		{"all local", map[backend.Purpose]backend.UseConfig{backend.Main: {Backend: "local", Name: "gemma"}},
			noWeb{}, noWeb{}, nil, []string{"web_search is not registered", "web_fetch is not registered", "web-fetch"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, notes, err := webClients(resolved(t, ps, c.uses), c.main, c.summary, uitext.For(uitext.EN), noServer)
			if err != nil {
				t.Fatal(err)
			}
			reg, err := tools.New(t.TempDir(), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := registerWebTools(reg, s, f, "m", "s", nil, newUsageTally()); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"web_search", "web_fetch"} {
				_, got := reg.Get(name)
				if got != strings.Contains(strings.Join(c.want, " "), name) {
					t.Errorf("%s registered = %v, want %v", name, got, !got)
				}
			}
			joined := strings.Join(notes, "\n")
			for _, w := range c.notes {
				if !strings.Contains(joined, w) {
					t.Errorf("notes %q lack %q", notes, w)
				}
			}
			if len(c.notes) == 0 && len(notes) != 0 {
				t.Errorf("notes %q, want none", notes)
			}
		})
	}
	// A kind=vertex client without the calls is a wiring error.
	_, _, _, err := webClients(resolved(t, ps, map[backend.Purpose]backend.UseConfig{backend.Main: {Backend: "gemini", Name: "g"}}), noWeb{}, webOnly{}, uitext.For(uitext.EN), noServer)
	if err == nil {
		t.Error("a kind=vertex main without web search passed")
	}
}

// mlxModels serves mlx-serve's /v1/models with one model.
func mlxModels(t *testing.T, id string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"id": id, "context_length": 32768}}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// lagent ADR-0032 §4 (design §3.3): a risk slot on mlx-serve whose model
// the server does not list stops the start; any other slot, kind or
// provider is not asked.
func TestCheckRiskModelRefusesAnUnlistedMLXJudge(t *testing.T) {
	srv := mlxModels(t, "listed")
	mlx := backend.Profile{Name: "mlx", Kind: backend.OpenAI, Provider: llm.ProviderMLXServe, BaseURL: srv.URL + "/v1"}
	client := func(model string) windowAsker {
		o, err := llm.NewOpenAI(mlx.BaseURL, model, "", mlx.Provider, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	own := func(model string) backend.Use {
		return backend.Use{Purpose: backend.Risk, Profile: mlx, Model: model, Own: true}
	}
	if err := checkRiskModel(context.Background(), client("listed"), own("listed")); err != nil {
		t.Errorf("a listed judge: %v", err)
	}
	err := checkRiskModel(context.Background(), client("typo"), own("typo"))
	if err == nil || !strings.Contains(err.Error(), "[model.risk]") || !strings.Contains(err.Error(), `"mlx"`) {
		t.Errorf("an unlisted judge: err = %v", err)
	}
	notOwn := own("typo")
	notOwn.Own = false
	if err := checkRiskModel(context.Background(), client("typo"), notOwn); err != nil {
		t.Errorf("risk riding main is not checked here: %v", err)
	}
	lms := own("typo")
	lms.Profile.Provider = llm.ProviderLMStudio
	if err := checkRiskModel(context.Background(), client("typo"), lms); err != nil {
		t.Errorf("another provider is not checked: %v", err)
	}
}

// The identity line tells the model what it runs on (J-cmd-2 keeps
// gem-agent's prompt; this sentence is a fact of the session).
func TestSystemPromptNamesTheBackendKind(t *testing.T) {
	vertex := systemPromptOn(backend.Vertex, "/p", "", "", sessionDates{})
	openai := systemPromptOn(backend.OpenAI, "/p", "", "", sessionDates{})
	if !strings.Contains(vertex, "backed by Gemini on Vertex AI") || strings.Contains(openai, "Gemini") || !strings.Contains(openai, "OpenAI-compatible server") {
		t.Errorf("identity lines:\nvertex: %s\nopenai: %s", firstLine(vertex, "You are nagent"), firstLine(openai, "You are nagent"))
	}
	if vertex != buildSystemPrompt("/p", "", "", sessionDates{}) {
		t.Error("buildSystemPrompt is not the kind=vertex prompt")
	}
	if strings.Replace(openai, backedBy(backend.OpenAI), backedBy(backend.Vertex), 1) != vertex {
		t.Error("the two prompts differ in more than the identity line")
	}
}

func firstLine(s, prefix string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}

// The production constructor reaches a kind=openai profile, with the
// profile's items and the use's level, and its slots stay modelClients.
func TestNewModelClientBuildsAnOpenAIClient(t *testing.T) {
	use := backend.Use{Purpose: backend.Main, Profile: localProfile, Model: "gemma", Thinking: "none", Own: true}
	c, err := newModelClient(context.Background(), use, false)
	if err != nil {
		t.Fatal(err)
	}
	oc, ok := c.(openaiClient)
	if !ok || oc.Model() != "gemma" || oc.Provider() != "lmstudio" || c.Thinking() != "none" {
		t.Fatalf("client = %#v", c)
	}
	slot := c.WithModel("judge").WithThinking("low", "[model.risk].thinking")
	if sc, ok := slot.(openaiClient); !ok || sc.Model() != "judge" || slot.Thinking() != "low" || c.Thinking() != "none" {
		t.Errorf("slot = %#v, main thinking %q", slot, c.Thinking())
	}
	if _, ok := c.(webSearcher); ok {
		t.Error("a kind=openai client offers web search")
	}
	bad := use
	bad.Profile.BaseURL = "not a url"
	if _, err := newModelClient(context.Background(), bad, false); err == nil {
		t.Error("a bad base_url built a client")
	}
}

// A slot on another profile is a client of its own, and gets the retry
// record through onNew; a slot on main's profile shares main's and does
// not (pre-release review). Startup passes the hook for all three slots.
func TestASlotOnAnotherProfileRecordsItsRetries(t *testing.T) {
	other := localProfile
	other.Name = "other"
	main, err := newModelClient(context.Background(), backend.Use{Purpose: backend.Main, Profile: localProfile, Model: "m"}, false)
	if err != nil {
		t.Fatal(err)
	}
	mainUse := backend.Use{Purpose: backend.Main, Profile: localProfile, Model: "m"}
	called := 0
	onNew := func(c modelClient) {
		if c == nil {
			t.Error("onNew got no client")
		}
		called++
	}
	if _, err := slotClient(context.Background(), main, mainUse, backend.Use{Purpose: backend.Risk, Profile: localProfile, Model: "j", Own: true}, "k", onNew); err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Errorf("a slot on main's profile got a recorder of its own")
	}
	if _, err := slotClient(context.Background(), main, mainUse, backend.Use{Purpose: backend.Risk, Profile: other, Model: "j", Own: true}, "k", onNew); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Errorf("a slot on another profile: onNew called %d times, want 1", called)
	}
	// The slots are built in the model bundle, at startup and at /model
	// (design §30.6).
	src := cmdSource(t)["modelbundle.go"]
	if n := strings.Count(src, `"[model.summary].thinking", recordSlot)`) + strings.Count(src, `"[model.risk].thinking", recordSlot)`) + strings.Count(src, `"[model.librarian].thinking", recordSlot)`); n != 3 {
		t.Errorf("the model bundle passes the recorder to %d of the three slots", n)
	}
}

// A left-out web tool's note names the MCP server that stands in, and
// says nothing once that server is connected: the operator has nothing
// left to do (design §3.3). The note is in the operator's language.
func TestWebLeftOutNoteIsQuietWhenTheStandInIsConnected(t *testing.T) {
	ps := map[string]backend.Profile{"gemini": geminiProfile, "local": localProfile}
	allLocal := resolved(t, ps, map[backend.Purpose]backend.UseConfig{backend.Main: {Backend: "local", Name: "gemma"}})
	only := func(names ...string) func(string) bool {
		return func(s string) bool {
			for _, n := range names {
				if n == s {
					return true
				}
			}
			return false
		}
	}
	for _, c := range []struct {
		name      string
		connected func(string) bool
		want      []string // tools still named
	}{
		{"neither stand-in", noServer, []string{"web_search", "web_fetch"}},
		{"brave-search connected", only("brave-search"), []string{"web_fetch"}},
		{"both connected", only("brave-search", "web-fetch"), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, notes, err := webClients(allLocal, noWeb{}, noWeb{}, uitext.For(uitext.EN), c.connected)
			if err != nil {
				t.Fatal(err)
			}
			if len(notes) != len(c.want) {
				t.Fatalf("notes %q, want one each for %v", notes, c.want)
			}
			for i, tool := range c.want {
				if !strings.HasPrefix(notes[i], tool+" is not registered") {
					t.Errorf("note %d = %q, want %s's", i, notes[i], tool)
				}
			}
		})
	}
	_, _, notes, err := webClients(allLocal, noWeb{}, noWeb{}, uitext.For(uitext.JA), only("web-fetch"))
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "web_search は使えません") || !strings.Contains(notes[0], "brave-search") {
		t.Errorf("Japanese notes = %q", notes)
	}
}
