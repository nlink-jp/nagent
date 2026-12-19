package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/configtest"
)

// newSwitchEnv is a characterization environment with a second model
// settings file, local, on an OpenAI-compatible server the harness plays
// the script through (design §7.2). Written on its own: a file beside the
// main one holds only its own profile.
func newSwitchEnv(t *testing.T) charEnv {
	t.Helper()
	e := newCharEnv(t)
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
