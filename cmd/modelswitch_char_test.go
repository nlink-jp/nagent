package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/configtest"
)

// newSwitchEnv is a characterization environment with a second model
// settings file, local, on an OpenAI-compatible server the harness plays
// the script through (design §7.2). Written on its own: a file beside the
// main one holds only its own profile.
func newSwitchEnv(t *testing.T) charEnv { return newSwitchEnvWith(t, "") }

// newSwitchEnvWith is newSwitchEnv with extra config.toml text.
func newSwitchEnvWith(t *testing.T, extra string) charEnv {
	t.Helper()
	e := newCharEnvWith(t, extra)
	configtest.WriteModels(t, e.config, "local", `
[backend.local]
kind = "openai"
provider = "lmstudio"
base_url = "http://127.0.0.1:9/v1"

[model.main]
name = "scripted-local"
`)
	return e
}

// /model moves the conversation to another model settings file in the
// plain REPL (design §30.5): the new destination is asked about, the next
// turn goes to the new server, the transcript records the switch, and
// /model and /usage say where the session is.
func TestModelSwitchesTheConversation(t *testing.T) {
	e := newSwitchEnv(t)
	turns := []scriptTurn{
		{Text: "Hello from Vertex."},
		{Text: "Hello from the local server."},
	}
	stdin := []string{"hi", "/model local", "2", "hi again", "/model", "/usage"}
	r := runCharacterize(t, e, turns, stdin, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	for _, want := range []string{
		"would go to destinations it has not been sent to (model settings local)",
		"OpenAI-compatible server http://127.0.0.1:9",
		"switched to model settings local:",
		"main, risk, summary, librarian: local (openai) scripted-local",
		"tools left out now: web_fetch, web_search",
		"model settings local (",
		"main loop (scripted-main → scripted-local)",
	} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}
	if !strings.Contains(r.stdout, "Hello from the local server.") {
		t.Errorf("the second turn's answer:\n%s", r.stdout)
	}
	// The two servers share one script: which model each request named is
	// what shows the turn reached the new one.
	if m := calledModel(t, r.calls, "hi again"); m != "scripted-local" {
		t.Errorf("the turn after the switch went to %q", m)
	}
	if m := calledModel(t, r.calls, "hi"); m != "scripted-main" {
		t.Errorf("the turn before the switch went to %q", m)
	}
	for _, want := range []string{`"kind":"model_switch"`, `"cause":"switch"`, `"set":"local"`, `"origin":"http://127.0.0.1:9"`} {
		if !strings.Contains(r.transcripts, want) {
			t.Errorf("the transcript lacks %s:\n%s", want, r.transcripts)
		}
	}
	// The audit event names the file and the uses, not the address
	// (design §30.11).
	ev := localTelemetry(t, e)
	if !strings.Contains(ev, `"model.switch"`) || !strings.Contains(ev, `"switched"`) || strings.Contains(ev, "127.0.0.1") {
		t.Errorf("telemetry:\n%s", ev)
	}
}

// localTelemetry is what the local audit log holds (design §6.2).
func localTelemetry(t *testing.T, e charEnv) string {
	t.Helper()
	var b strings.Builder
	_ = filepath.WalkDir(filepath.Join(e.home, ".local", "state", "nagent", "telemetry"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			raw, _ := os.ReadFile(p)
			b.Write(raw)
		}
		return nil
	})
	return b.String()
}

// Declining leaves the session where it was: nothing is recorded, and
// the next turn goes to the model it was on (design §30.5, step 3).
func TestModelSwitchDeclined(t *testing.T) {
	e := newSwitchEnv(t)
	turns := []scriptTurn{{Text: "Still on Vertex."}}
	stdin := []string{"/model local", "1", "hi"}
	r := runCharacterize(t, e, turns, stdin, "--no-sandbox")
	if !strings.Contains(r.stderr, "not switched: the conversation stays on model settings main") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
	if strings.Contains(r.transcripts, "model_switch") {
		t.Errorf("a declined switch was recorded:\n%s", r.transcripts)
	}
	if !strings.Contains(r.stdout, "Still on Vertex.") {
		t.Errorf("stdout:\n%s", r.stdout)
	}
	if ev := localTelemetry(t, e); !strings.Contains(ev, `"declined"`) {
		t.Errorf("telemetry:\n%s", ev)
	}
}

// A resume onto a destination the conversation has not been sent to,
// with nobody at a terminal to ask, is refused with nothing appended and
// no event (design §30.4, §30.11).
func TestResumeOntoANewDestinationIsRefusedUnattended(t *testing.T) {
	e := newSwitchEnv(t)
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}}, []string{"hi"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("first run: %d\n%s", r.status, r.stderr)
	}
	before := r.transcripts
	configtest.WriteAt(t, e.config, strings.Replace(readFile(t, e.config), `set = "main"`, `set = "local"`, 1))
	r = runCharacterize(t, e, nil, []string{"hi again"}, "--no-sandbox", "-c")
	if r.status == 0 || !strings.Contains(r.stderr, "refusing to resume session") {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if r.transcripts != before {
		t.Errorf("a refused resume wrote to the transcript")
	}
	if ev := localTelemetry(t, e); strings.Contains(ev, "model.switch") {
		t.Errorf("a refused resume emitted an event:\n%s", ev)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The same assignment is no switch, and a name with no file changes
// nothing (design §30.5, steps 1 and 2).
func TestModelSwitchRefusals(t *testing.T) {
	e := newSwitchEnv(t)
	stdin := []string{"/model main", "/model nowhere", "/model a b"}
	r := runCharacterize(t, e, nil, stdin, "--no-sandbox")
	for _, want := range []string{"already on this assignment (model settings main)", "not switched: ", "nowhere", "usage: /model"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.transcripts, "model_switch") {
		t.Errorf("a refused switch was recorded:\n%s", r.transcripts)
	}
}

// calledModel is the model of the first recorded main-loop request whose
// last user message is text.
func calledModel(t *testing.T, calls, text string) string {
	t.Helper()
	for _, c := range strings.Split(calls, "--- call ")[1:] {
		_, body, _ := strings.Cut(c, "\n")
		var call struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(body), &call); err != nil {
			t.Fatal(err)
		}
		last := ""
		for _, m := range call.Messages {
			if m.Role == "user" {
				last = fmt.Sprint(m.Content)
			}
		}
		if last == text {
			return call.Model
		}
	}
	return ""
}

// A level given with --thinking is the operator's: /model says it is not
// carried over (design §30.8).
func TestModelSwitchSaysAFlaggedThinkingIsNotCarried(t *testing.T) {
	e := newSwitchEnv(t)
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}}, []string{"hi", "/model local", "2"}, "--no-sandbox", "--thinking", "high")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if !strings.Contains(r.stderr, "thinking of main: high → default") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

// After /model, /clear starts the new transcript on the switched file,
// and config.toml is not rewritten (design §30.5).
func TestModelSwitchThenClear(t *testing.T) {
	e := newSwitchEnv(t)
	before := readFile(t, e.config)
	turns := []scriptTurn{{Text: "One."}, {Text: "Two."}}
	r := runCharacterize(t, e, turns, []string{"hi", "/model local", "2", "/clear", "hi again"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if after := readFile(t, e.config); after != before {
		t.Errorf("config.toml was rewritten:\n%s", after)
	}
	headers := 0
	for _, l := range strings.Split(r.transcripts, "\n") {
		if strings.Contains(l, `"kind":"session"`) && strings.Contains(l, `"set":"local"`) && strings.Contains(l, `"model":"scripted-local"`) {
			headers++
		}
	}
	if headers != 1 {
		t.Errorf("the transcript after /clear does not start on local:\n%s", r.transcripts)
	}
	if m := calledModel(t, r.calls, "hi again"); m != "scripted-local" {
		t.Errorf("the turn after /clear went to %q", m)
	}
}

// Going back to a file the conversation was on asks nothing — it was sent
// there already — and brings the web tools back (design §30.3, §30.6).
func TestModelSwitchAndBack(t *testing.T) {
	e := newSwitchEnv(t)
	turns := []scriptTurn{{Text: "One."}, {Text: "Two."}}
	r := runCharacterize(t, e, turns, []string{"hi", "/model local", "2", "/model default", "hi again"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if !strings.Contains(r.stderr, "tools added now: web_fetch, web_search") {
		t.Errorf("going back did not bring the web tools:\n%s", r.stderr)
	}
	if n := strings.Count(r.stderr, "would go to destinations it has not been sent to"); n != 1 {
		t.Errorf("asked %d times:\n%s", n, r.stderr)
	}
	if m := calledModel(t, r.calls, "hi again"); m != "scripted-main" {
		t.Errorf("the turn after going back went to %q", m)
	}
}

// With automatic compaction off, a conversation over the new model's
// length is refused, and the session stays where it was (design §30.7).
func TestModelSwitchRefusedOverTheLengthChangesNothing(t *testing.T) {
	e := newSwitchEnvWith(t, "\n[agent]\nauto_compact = false\n")
	long := strings.Repeat("word ", 40_000)
	r := runCharacterize(t, e, []scriptTurn{{Text: "Long."}, {Text: "Still Vertex."}}, []string{long, "/model local", "2", "hi again", "/model"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if !strings.Contains(r.stderr, "not switched: the conversation is about") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
	if m := calledModel(t, r.calls, "hi again"); m != "scripted-main" {
		t.Errorf("the turn after a refused switch went to %q", m)
	}
	if strings.Contains(r.transcripts, `"kind":"model_switch"`) {
		t.Errorf("a refused switch was recorded")
	}
	if !strings.Contains(r.stderr, "model settings main (") {
		t.Errorf("/model after the refusal:\n%s", r.stderr)
	}
}

// A conversation whose latest turn alone is over the new length is
// refused for that reason, not for the fixed part (design §30.7).
func TestModelSwitchRefusedForTheLatestTurnsSaysSo(t *testing.T) {
	e := newSwitchEnv(t)
	long := strings.Repeat("word ", 40_000)
	r := runCharacterize(t, e, []scriptTurn{{Text: "Long."}}, []string{long, "/model local", "2"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	if !strings.Contains(r.stderr, "compaction keeps the latest turns as they are") || strings.Contains(r.stderr, "tool declarations alone take") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
}

// /model's agent waits for no length lookup: the lookup ran already, and
// an unknown length must not hold the first round (design §30.6).
func TestSwitchModelSpecWaitsForNoLookup(t *testing.T) {
	uses := backend.Assignment{Main: backend.Use{Purpose: backend.Main, Model: "m", Profile: backend.Profile{Kind: backend.OpenAI}}}
	if agentModelSpec(uses, &models{}, 0).WindowLookup != true {
		t.Fatal("the startup spec lost its lookup")
	}
	if switchModelSpec(uses, &models{}, 0).WindowLookup {
		t.Error("/model's spec waits for a lookup nobody runs")
	}
}
