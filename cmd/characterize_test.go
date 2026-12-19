package cmd

// Characterization of the whole startup (gem-agent ADR-0124 §2.6): the session is
// run in a child process — the test binary itself, re-entered through
// TestMain — against a scripted model, and everything it leaves behind is
// compared byte for byte with a reference recorded before the
// restructure: stdout, stderr, the exit status, the transcripts, and the
// system prompt, tool declarations and messages the model received. A
// child process because the session writes the process environment,
// reads os.Stdin's terminal state and binds package-level flags; one run
// per process keeps each run what a real start is.
//
// Run with -update to rewrite the references. Do that only when a change
// is MEANT to alter what a session does — never inside a refactor step.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/nlink-jp/nagent/internal/configtest"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/statedir"
)

var updateCharacterization = flag.Bool("update", false, "rewrite the characterization references")

const (
	charChildEnv  = "NAGENT_CHARACTERIZE_CHILD"
	charScriptEnv = "NAGENT_CHARACTERIZE_SCRIPT"
	charRecordEnv = "NAGENT_CHARACTERIZE_RECORD"
	charArgsEnv   = "NAGENT_CHARACTERIZE_ARGS"
	charExitEnv   = "NAGENT_CHARACTERIZE_EXIT"
	charFailEnv   = "NAGENT_CHARACTERIZE_MODEL_FAILS"
	charVersion   = "v0.0.0-characterize"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeMCPEnv) != "" {
		os.Exit(runFakeMCP())
	}
	if os.Getenv(charChildEnv) != "" {
		os.Exit(runCharacterizeChild())
	}
	os.Exit(runWithAHomeOfItsOwn(m))
}

// runWithAHomeOfItsOwn runs the package's tests with a home and a TMPDIR
// of their own, side by side in the system's temporary directory. The
// lanes' startup check makes its outside probe under the home, and many
// tests start the lanes: with the real home, a test killed mid-check
// left a probe file there (pre-release pass 2 of v0.7.1). The home is
// beside TMPDIR, not in it, as the real one is: the lanes treat TMPDIR
// as scratch.
func runWithAHomeOfItsOwn(m *testing.M) int {
	base, err := os.MkdirTemp("", "nagent-cmd-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmd tests:", err)
		return 2
	}
	defer func() { _ = os.RemoveAll(base) }()
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	home, tmp := filepath.Join(base, "home"), filepath.Join(base, "tmp")
	for _, d := range []string{home, tmp} {
		if err := os.Mkdir(d, 0o700); err != nil {
			fmt.Fprintln(os.Stderr, "cmd tests:", err)
			return 2
		}
	}
	pinGoEnv()
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("TMPDIR", tmp)
	if err := goTelemetryOff(); err != nil {
		fmt.Fprintln(os.Stderr, "cmd tests:", err)
		return 2
	}
	return m.Run()
}

// goTelemetryOff turns the go command's telemetry off in the tests' home.
// Left on, a go command run by a test starts a telemetry child that
// outlives it and writes under the home's configuration directory after
// the home was removed (pre-release pass 2 of v0.7.2).
func goTelemetryOff() error {
	conf, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(conf, "go", "telemetry")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "mode"), []byte("off"), 0o600)
}

// systemTempDir is the system's TMPDIR before the tests took one of their
// own, which is removed when they end: package variables are set before
// TestMain runs. What a failing test leaves for the reader goes there.
var systemTempDir = os.TempDir()

// characterizeGotDir is where a characterization that no longer matches
// leaves what it got, for the reader to compare after the run.
func characterizeGotDir() string { return filepath.Join(systemTempDir, "nagent-characterize") }

// goEnvPinned are the go command's settings whose defaults lie under the
// home. The tests that build a binary run `go build` under the test's
// home; left to their defaults these would put a module cache there,
// downloaded afresh each run and left behind read-only (pre-release
// pass 1 of v0.7.2).
var goEnvPinned = []string{"GOENV", "GOPATH", "GOMODCACHE", "GOCACHE"}

// pinGoEnv sets goEnvPinned to what the go command reports under the real
// home, before the home is replaced. Without a go command nothing is
// set: the tests that need one fail on their own.
func pinGoEnv() {
	out, err := exec.Command("go", append([]string{"env", "-json"}, goEnvPinned...)...).Output()
	if err != nil {
		return
	}
	var env map[string]string
	if json.Unmarshal(out, &env) != nil {
		return
	}
	for _, k := range goEnvPinned {
		if v := env[k]; v != "" {
			_ = os.Setenv(k, v)
		}
	}
}

// runCharacterizeChild is the session under test: the root command with
// the scripted model in place of Vertex, nothing else replaced.
func runCharacterizeChild() int {
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(charArgsEnv)), &args); err != nil {
		fmt.Fprintln(os.Stderr, "characterize: bad args:", err)
		return 2
	}
	script, err := loadScript(os.Getenv(charScriptEnv))
	if err != nil {
		fmt.Fprintln(os.Stderr, "characterize:", err)
		return 2
	}
	rec := &scriptRecorder{path: os.Getenv(charRecordEnv)}
	// kind=vertex: the scripted client in place of Vertex. kind=openai:
	// the production client, aimed at a server in this process that plays
	// the same script in the OpenAI-compatible wire shape (design §7.2) —
	// so the session runs through internal/llm/openai.go as it would
	// against LM Studio.
	production := newModelClient
	var wire *httptest.Server
	newModelClient = func(ctx context.Context, use backend.Use, show bool) (modelClient, error) {
		if os.Getenv(charFailEnv) != "" {
			return nil, errors.New("the scripted model refuses to start")
		}
		if use.Profile.Kind == backend.OpenAI {
			if wire == nil {
				wire = httptest.NewServer(scriptedWire(script, rec))
			}
			use.Profile.BaseURL = wire.URL + "/v1"
			return production(ctx, use, show)
		}
		// The level the use was built with, as the production client
		// starts at it.
		return &scriptedModel{script: script, rec: rec, model: use.Model, thinking: use.Thinking, meter: &atomic.Pointer[func(llm.Spend)]{}}, nil
	}
	if path := os.Getenv(charExitEnv); path != "" {
		cleanupTrace = func(name string) {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
			if err != nil {
				panic(err)
			}
			defer func() { _ = f.Close() }()
			if _, err := f.WriteString(name + "\n"); err != nil {
				panic(err)
			}
		}
	}
	appVersion = charVersion
	rootCmd.Version = charVersion
	rootCmd.SetArgs(args)
	if err := rootCmd.Execute(); err != nil {
		return 1
	}
	return 0
}

// scriptTurn is one answer of the scripted model.
type scriptTurn struct {
	Text  string         `json:"text"`
	Tool  string         `json:"tool,omitempty"`
	Args  map[string]any `json:"args,omitempty"`
	Usage int            `json:"usage,omitempty"`
	// NoUsage answers without saying what it spent (design §16.2).
	NoUsage bool `json:"no_usage,omitempty"`
	// CallMS answers with these times, in milliseconds: the call,
	// one less for the attempt and none for a first chunk (design
	// §19.5). Unset, the answer carries no times, as the recorded
	// references expect.
	CallMS int `json:"call_ms,omitempty"`
	// CacheWrite answers with this many tokens written to the
	// destination's prompt cache (design §21.4): over the wire as
	// prompt_tokens_details.cache_write_tokens, which is left out when
	// unset, as a server on this machine leaves it out.
	CacheWrite int `json:"cache_write,omitempty"`
}

type script struct {
	mu    sync.Mutex
	turns []scriptTurn
}

func loadScript(path string) (*script, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var turns []scriptTurn
	if err := json.Unmarshal(raw, &turns); err != nil {
		return nil, err
	}
	return &script{turns: turns}, nil
}

// next pops the next answer. Past the end of the script the model says so
// in plain text: a call the script did not expect shows up in the
// recorded output instead of failing somewhere less visible.
func (s *script) next() scriptTurn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.turns) == 0 {
		return scriptTurn{Text: "(script exhausted)"}
	}
	t := s.turns[0]
	s.turns = s.turns[1:]
	return t
}

// scriptRecorder appends one JSON line per model call: what the model was
// given, which is part of what a session does.
type scriptRecorder struct {
	mu   sync.Mutex
	path string
}

type recordedCall struct {
	Model    string        `json:"model"`
	Thinking string        `json:"thinking"`
	System   string        `json:"system"`
	Tools    []llm.ToolDef `json:"tools"`
	Messages []llm.Message `json:"messages"`
}

func (r *scriptRecorder) add(c any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	line, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(append(line, '\n')); err != nil {
		panic(err)
	}
}

type scriptedModel struct {
	script   *script
	rec      *scriptRecorder
	model    string
	thinking string
	// meter is shared by the copies, as the production clients' is.
	meter *atomic.Pointer[func(llm.Spend)]
}

func (m *scriptedModel) ChatStream(ctx context.Context, system string, messages []llm.Message, tools []llm.ToolDef, onText func(string)) (*llm.Response, error) {
	// A cancelled context fails the call, as a production client's
	// request does.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.rec.add(recordedCall{Model: m.model, Thinking: m.thinking, System: system, Tools: tools, Messages: messages})
	t := m.script.next()
	resp := &llm.Response{Content: t.Text, FinishReason: "STOP"}
	if t.Tool != "" {
		resp.ToolCalls = []llm.ToolCall{{ID: "call-1", Name: t.Tool, Args: t.Args}}
	}
	if t.Text != "" && onText != nil {
		onText(t.Text)
	}
	u := t.Usage
	if u == 0 {
		u = 100
	}
	resp.PromptTokens, resp.OutputTokens, resp.TotalTokens = u, 10, u+10
	if t.NoUsage {
		resp.PromptTokens, resp.OutputTokens, resp.TotalTokens = 0, 0, 0
	}
	if t.CallMS > 0 {
		resp.Timing = llm.Timing{Call: time.Duration(t.CallMS) * time.Millisecond, Attempt: time.Duration(t.CallMS-1) * time.Millisecond}
	}
	resp.CacheWriteTokens = t.CacheWrite
	if fn := m.meter.Load(); fn != nil {
		(*fn)(llm.Spend{Usage: resp.Usage()})
	}
	return resp, nil
}

func (m *scriptedModel) SearchWeb(context.Context, string) (string, []llm.WebSource, llm.Usage, llm.Timing, error) {
	return "", nil, llm.Usage{}, llm.Timing{}, errors.New("web search is not scripted")
}

func (m *scriptedModel) FetchURL(context.Context, string) (string, string, llm.Usage, llm.Timing, error) {
	return "", "", llm.Usage{}, llm.Timing{}, errors.New("fetch is not scripted")
}

func (m *scriptedModel) Thinking() string         { return m.thinking }
func (m *scriptedModel) SetThinking(level string) { m.thinking = level }

func (m *scriptedModel) WithModel(name string) modelClient {
	return &scriptedModel{script: m.script, rec: m.rec, model: name, thinking: m.thinking, meter: m.meter}
}

func (m *scriptedModel) WithThinking(level, _ string) modelClient {
	return &scriptedModel{script: m.script, rec: m.rec, model: m.model, thinking: level, meter: m.meter}
}

func (m *scriptedModel) SetObserver(func(llm.StreamEvent))     {}
func (m *scriptedModel) SetRetryRecorder(func(llm.RetryEvent)) {}
func (m *scriptedModel) SetMeter(fn func(llm.Spend))           { m.meter.Store(&fn) }

// ContextWindow answers as Vertex's publisher metadata does (no limit),
// so the session takes its documented estimate.
func (m *scriptedModel) ContextWindow(context.Context) (int, error) { return 0, nil }

// wireCall is what a kind=openai request carried, as the server read it.
type wireCall struct {
	Model           string          `json:"model"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	Messages        json.RawMessage `json:"messages"`
	Tools           json.RawMessage `json:"tools,omitempty"`
}

// scriptedWire plays the script as an OpenAI-compatible server would:
// each chat request is recorded and answered with the next turn as SSE
// deltas — text, or one tool call with its arguments in two pieces — a
// finish reason and a usage chunk. The model lookup answers as LM Studio
// does, so the session knows its window.
func scriptedWire(s *script, rec *scriptRecorder) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v0/models/") {
			_ = json.NewEncoder(w).Encode(map[string]int{"loaded_context_length": 32768})
			return
		}
		var call wireCall
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rec.add(call)
		t := s.next()
		u := t.Usage
		if u == 0 {
			u = 100
		}
		chunk := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		delta := func(d map[string]any, finish any) map[string]any {
			return map[string]any{"choices": []any{map[string]any{"index": 0, "delta": d, "finish_reason": finish}}}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		finish := "stop"
		if t.Text != "" {
			chunk(delta(map[string]any{"role": "assistant", "content": t.Text}, nil))
		}
		if t.Tool != "" {
			finish = "tool_calls"
			args, _ := json.Marshal(t.Args)
			half := len(args) / 2
			chunk(delta(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call-1", "type": "function",
				"function": map[string]any{"name": t.Tool, "arguments": string(args[:half])}}}}, nil))
			chunk(delta(map[string]any{"tool_calls": []any{map[string]any{"index": 0,
				"function": map[string]any{"arguments": string(args[half:])}}}}, nil))
		}
		chunk(delta(map[string]any{}, finish))
		if !t.NoUsage {
			usage := map[string]any{"prompt_tokens": u, "completion_tokens": 10, "total_tokens": u + 10}
			if t.CacheWrite > 0 {
				usage["prompt_tokens_details"] = map[string]int{"cached_tokens": 0, "cache_write_tokens": t.CacheWrite, "audio_tokens": 0}
			}
			chunk(map[string]any{"choices": []any{}, "usage": usage})
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
}

// charEnv is a fresh machine for the child: its own HOME and state root,
// and nothing inherited from a nagent this test may itself run under.
type charEnv struct {
	root, home, project, config string
}

func newCharEnv(t *testing.T) charEnv { return newCharEnvWith(t, "") }

// The profile a characterization runs main on.
const (
	vertexCharProfile = `[backend.gemini]
kind = "vertex"
project = "characterize-project"
location = "global"
`
	// The base URL is replaced in the child by its own server's.
	openaiCharProfile = `[backend.local]
kind = "openai"
provider = "lmstudio"
base_url = "http://127.0.0.1:9/v1"
`
)

// expandExtra fills the temporary root into extra config.
func expandExtra(extra, root string) string {
	return strings.ReplaceAll(extra, "%[1]s", root)
}

// newCharEnvWith adds extra to the config file; "%[1]s" in it is the
// temporary root.
func newCharEnvWith(t *testing.T, extra string) charEnv {
	t.Helper()
	return newCharEnvOn(t, vertexCharProfile, extra)
}

// newCharEnvOn is newCharEnvWith with main on the given profile.
func newCharEnvOn(t *testing.T, profile, extra string) charEnv {
	t.Helper()
	// EvalSymlinks: /var is a link to /private/var on macOS, and the
	// session resolves its project directory.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := charEnv{
		root:    root,
		home:    filepath.Join(root, "home"),
		project: filepath.Join(root, "project"),
		config:  filepath.Join(root, "home", ".config", "nagent", "config.toml"),
	}
	files := map[string]string{
		filepath.Join(e.project, "AGENTS.md"):                             "# Project rules\n\nAnswer briefly.\n",
		filepath.Join(e.project, "notes.txt"):                             "first line\nsecond line\n",
		filepath.Join(e.project, ".mcp.json"):                             "{\"mcpServers\": {}}\n",
		filepath.Join(e.project, ".claude", "skills", "demo", "SKILL.md"): "---\nname: demo\ndescription: A demonstration skill.\n---\n\nSay hello.\n",
	}
	// The configuration is written as one text and lands as config.toml
	// and the model settings files it stands for (configtest.Split): main
	// is the one config.toml names, and a [models.<set>.<use>] table of
	// extra is the model settings file <set>.
	// Automatic titling is off unless a test turns it on (design §26.5):
	// its call runs beside the session, so where it takes its answer
	// from the script, and where its record lands, would vary from run
	// to run. TestAutoTitle* turn it on.
	if !strings.Contains(extra, "[session]") {
		extra += "\n[session]\nauto_title = false\n"
	}
	configtest.WriteAt(t, e.config, profile+fmt.Sprintf(`
[model.main]
name = "scripted-main"

[sandbox]
enabled = false

[approval]
trusted_projects = [%q]

[tui]
language = "en"
`, e.project)+expandExtra(extra, root))
	for p, body := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The directory is trusted by the config; its content is pinned the
	// way an operator pins it, so the session loads the instruction file,
	// the skill and .mcp.json — the paths a characterization must cover.
	if r := runCharacterize(t, e, nil, nil, "trust", "--accept"); r.status != 0 {
		t.Fatalf("trust --accept: status %d\n%s%s", r.status, r.stdout, r.stderr)
	}
	return e
}

type charResult struct {
	stdout, stderr string
	status         int
	calls          string
	transcripts    string
	// exit is the teardown as it ran, one step name per line. Kept out of
	// render: the references predate the names, and the order is checked
	// against gem-agent ADR-0124 §2.5 directly.
	exit []string
}

func runCharacterize(t *testing.T, e charEnv, turns []scriptTurn, stdin []string, args ...string) charResult {
	t.Helper()
	scriptPath := filepath.Join(e.root, "script.json")
	recordPath := filepath.Join(e.root, "calls.jsonl")
	exitPath := filepath.Join(e.root, "exit.txt")
	_ = os.Remove(exitPath)
	raw, err := json.Marshal(turns)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	argv, err := json.Marshal(append([]string{"--config", e.config}, args...))
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^$")
	cmd.Dir = e.project
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if (strings.HasPrefix(k, "NAGENT_") && k != charFailEnv) || k == "HOME" || k == "LANG" || k == "LC_ALL" {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env,
		"HOME="+e.home,
		"LANG=C",
		charChildEnv+"=1",
		charScriptEnv+"="+scriptPath,
		charRecordEnv+"="+recordPath,
		charExitEnv+"="+exitPath,
		charArgsEnv+"="+string(argv),
	)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	stderr := &promptWriter{prompts: make(chan struct{}, 64)}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// One line per prompt: the plain REPL joins whatever is already
	// buffered into one input (a paste), so a line is written only after
	// the prompt that reads it. EOF after the last one.
	go func() {
		defer func() { _ = in.Close() }()
		for _, line := range stdin {
			select {
			case <-stderr.prompts:
			case <-time.After(30 * time.Second):
				return
			}
			if _, err := io.WriteString(in, line+"\n"); err != nil {
				return
			}
		}
		if len(stdin) > 0 {
			select {
			case <-stderr.prompts:
			case <-time.After(30 * time.Second):
			}
		}
	}()
	runErr := cmd.Wait()
	status := 0
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		status = exit.ExitCode()
	} else if runErr != nil {
		t.Fatal(runErr)
	}
	calls, _ := os.ReadFile(recordPath)
	exitRaw, _ := os.ReadFile(exitPath)
	return charResult{
		stdout:      stdout.String(),
		stderr:      stderr.String(),
		status:      status,
		calls:       prettyCalls(t, calls),
		transcripts: readTranscripts(t, filepath.Join(e.home, ".local", "state", "nagent", "sessions")),
		exit:        strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(exitRaw)), " ", "_")),
	}
}

// promptWriter collects the child's stderr and signals each REPL prompt.
// askPrompt ends a question the plain REPL asks (plainAsk).
const askPrompt = "(empty = decline): "

type promptWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	prompts chan struct{}
}

// Write counts the prompts in what it was just given (with the two bytes
// before it, for a prompt split across writes) and signals each without
// blocking: once the feeder has fed its lines nobody drains the channel,
// and a write that waited on it would hold the child's stderr forever.
func (w *promptWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	before := w.buf.Len()
	n, err := w.buf.Write(p)
	// The REPL's prompt, and a question's (plainAsk): /model asks there
	// (design §30.5). A marker counts once, when the write that ends it
	// arrives.
	for range endsIn(w.buf.Bytes(), before, "\n> ") + endsIn(w.buf.Bytes(), before, askPrompt) {
		select {
		case w.prompts <- struct{}{}:
		default:
		}
	}
	return n, err
}

// endsIn counts the markers in buf that end after byte before.
func endsIn(buf []byte, before int, marker string) int {
	from := max(before-len(marker)+1, 0)
	return strings.Count(string(buf[from:]), marker)
}

func (w *promptWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// prettyCalls renders the call log one indented JSON document per call,
// so a difference in the reference reads as a line, not as a 40 KB line.
func prettyCalls(t *testing.T, raw []byte) string {
	t.Helper()
	var b strings.Builder
	for i, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var v any
		if err := json.Unmarshal(line, &v); err != nil {
			t.Fatal(err)
		}
		out, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "--- call %d\n%s\n", i+1, out)
	}
	return b.String()
}

// readTranscripts concatenates every transcript under the sessions root,
// ordered by their first record's position in the run (file names carry
// random ids, so they are numbered instead).
func readTranscripts(t *testing.T, root string) string {
	t.Helper()
	var files []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			files = append(files, p)
		}
		return nil
	})
	type tr struct {
		first string
		body  string
	}
	var all []tr
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(string(raw), "\n")
		all = append(all, tr{first: first, body: string(raw)})
	}
	// The first record of each starts with its time; sort by it. Times are
	// normalized afterwards, so only their order survives.
	sort.Slice(all, func(i, j int) bool { return all[i].first < all[j].first })
	var b strings.Builder
	for i, x := range all {
		fmt.Fprintf(&b, "--- transcript %d\n%s", i+1, x.body)
	}
	return b.String()
}

var (
	uuidRe     = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	timeRe     = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)
	nonceRe    = regexp.MustCompile(`(\b|_)[0-9a-f]{16,64}\b`)
	durationRe = regexp.MustCompile(`\b\d+(\.\d+)?(ms|µs|s)\b`)
	weekdayRe  = regexp.MustCompile(`\b(Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday), \d{1,2} (January|February|March|April|May|June|July|August|September|October|November|December) \d{4}\b`)
	dateRe     = regexp.MustCompile(`\b\d{4}-\d\d-\d\d\b`)
	// A weekday on its own, as the session's facts write the start day
	// ("(Wednesday, JST)"): it changes at midnight like the date beside it.
	bareDayRe = regexp.MustCompile(`\b(Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday)\b`)
	// The host's OS version and architecture, as /version names them: they
	// belong to the machine that ran the test, not to the session.
	platformRe = regexp.MustCompile(`\bmacOS \d+(\.\d+)* \([a-z0-9]+/[a-z0-9]+\)`)
)

// normalize replaces what differs between two runs of the same session —
// the temporary root, ids, times, nonces — and nothing else.
func normalize(e charEnv, s string) string {
	// The state directory names the project flattened (gem-agent ADR-0022); first,
	// before the plain path is replaced inside it.
	s = strings.ReplaceAll(s, statedir.EscapeProject(e.project), "<PROJECT-ESCAPED>")
	s = strings.ReplaceAll(s, e.project, "<PROJECT>")
	s = strings.ReplaceAll(s, e.home, "<HOME>")
	s = strings.ReplaceAll(s, e.root, "<ROOT>")
	s = timeRe.ReplaceAllString(s, "<TIME>")
	s = weekdayRe.ReplaceAllString(s, "<DAY>")
	s = dateRe.ReplaceAllString(s, "<DATE>")
	s = bareDayRe.ReplaceAllString(s, "<WEEKDAY>")
	s = platformRe.ReplaceAllString(s, "<PLATFORM>")
	ids := map[string]string{}
	s = uuidRe.ReplaceAllStringFunc(s, func(id string) string {
		if n, ok := ids[id]; ok {
			return n
		}
		ids[id] = fmt.Sprintf("<ID%d>", len(ids)+1)
		return ids[id]
	})
	s = nonceRe.ReplaceAllString(s, "${1}<HEX>")
	s = durationRe.ReplaceAllString(s, "<DUR>")
	// A record's measured times, and the sizes of the prompt parts that
	// hold the date and the temporary root (design §19.3, §19.4).
	s = recordMSRe.ReplaceAllString(s, `"$1":<MS>`)
	s = datedBytesRe.ReplaceAllString(s, `"$1":<BYTES>`)
	return s
}

var (
	recordMSRe   = regexp.MustCompile(`"(call_ms|attempt_ms|first_chunk_ms|since_prev_ms)":\d+`)
	datedBytesRe = regexp.MustCompile(`"(system_bytes|base)":\d+`)
)

// cageNoteRe is the startup note for a file-read cage that could not be
// proven here. Whether the probe passes, and the exit status it reports
// when it does not, depend on this machine's sandbox and on where the
// temporary HOME lies — not on what a session does — so the note is left
// out of what the references compare.
var cageNoteRe = regexp.MustCompile(`(?m)^warning: file reads run in this process, not in a sandbox \(.*\n`)

func (r charResult) render(e charEnv) string {
	return normalize(e, fmt.Sprintf("=== status\n%d\n=== stdout\n%s\n=== stderr\n%s\n=== model calls\n%s\n=== transcripts\n%s",
		r.status, r.stdout, cageNoteRe.ReplaceAllString(r.stderr, ""), r.calls, r.transcripts))
}

func checkCharacterization(t *testing.T, name, got string) {
	t.Helper()
	ref := filepath.Join("testdata", "characterize", name+".txt")
	if *updateCharacterization {
		if err := os.MkdirAll(filepath.Dir(ref), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ref, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("%v — record the reference with -update on code known to be right", err)
	}
	if got != string(want) {
		// Outside t.TempDir and the tests' own TMPDIR, which are removed
		// when the tests end: the file is what the reader compares.
		dir := characterizeGotDir()
		_ = os.MkdirAll(dir, 0o755)
		gotPath := filepath.Join(dir, name+".got.txt")
		_ = os.WriteFile(gotPath, []byte(got), 0o644)
		t.Fatalf("the session no longer does what %s records (gem-agent ADR-0124: a refactor changes nothing observable).\ncompare: diff %s %s", ref, ref, gotPath)
	}
}

// One-shot: a tool call and an answer, under -p.
func TestCharacterizeOneShot(t *testing.T) {
	e := newCharEnv(t)
	turns := []scriptTurn{
		{Tool: "read_file", Args: map[string]any{"path": "notes.txt", "purpose": "read the notes"}},
		{Text: "The notes have two lines."},
	}
	r := runCharacterize(t, e, turns, nil, "--no-sandbox", "-p", "What do the notes say?")
	checkCharacterization(t, "oneshot", r.render(e))
	// gem-agent ADR-0124 §2.5 without what this run does not set up: no TUI, no
	// exit summary under -p; telemetry is the local log alone (design §6.2).
	checkExitSequence(t, r.exit, []string{
		"report the added roots' persistent files",
		"report the project's persistent files",
		"run the session-end hooks",
		"end the telemetry session",
		"flush telemetry",
		"close the MCP clients",
		"close the skills' roots",
		"remove the work directory if empty",
		"remove the fallback scratch",
		"close the transcript",
	})
}

// checkExitSequence compares the teardown as it ran with gem-agent ADR-0124 §2.5's
// order (the direct-shell hook, its step 13, is no longer state to undo:
// runDirectShell takes it as an argument).
func checkExitSequence(t *testing.T, got, want []string) {
	t.Helper()
	norm := make([]string, len(want))
	for i, w := range want {
		norm[i] = strings.ReplaceAll(w, " ", "_")
	}
	if strings.Join(got, "\n") != strings.Join(norm, "\n") {
		t.Fatalf("the exit sequence changed (gem-agent ADR-0124 §2.5)\ngot:\n  %s\nwant:\n  %s",
			strings.Join(got, "\n  "), strings.Join(norm, "\n  "))
	}
}

// The plain REPL: piped stdin without -p is the operator's own input.
// A turn, the read-only slash commands, /clear (a new session), the two
// reloads, a turn in the new session, EOF.
func TestCharacterizePlainREPL(t *testing.T) {
	e := newCharEnv(t)
	turns := []scriptTurn{
		{Text: "Hello."},
		{Text: "Hello again."},
	}
	stdin := []string{
		"hi",
		"/help",
		"/usage",
		"/skills",
		// From lagent's script (step 7): /tools' approval markers have no
		// other test.
		"/tools",
		"/dirs",
		"/version",
		"/clear",
		"/skills reload",
		"/mcp reload",
		"hi again",
	}
	r := runCharacterize(t, e, turns, stdin, "--no-sandbox")
	checkCharacterization(t, "plain", r.render(e))
	checkExitSequence(t, r.exit, []string{
		"report the added roots' persistent files",
		"report the project's persistent files",
		"run the session-end hooks",
		"end the telemetry session",
		"flush telemetry",
		"close the MCP clients",
		"close the skills' roots",
		"remove the work directory if empty",
		"remove the fallback scratch",
		"close the transcript",
		"print the exit summary",
	})
}

// /clear starts a new session (gem-agent ADR-0071 §2): what a child process sees
// of the session — the exported environment, read by a `!` command
// before and after — and what the hooks are handed — the session_start
// payload rides the next turn as data, the session_end payload is
// appended to a file — show the identity, transcript and work directory
// changing over.
//
// The session_start hook records its payload and prints a line. It was
// `cat`, whose stdout is the payload itself — a JSON object, which the
// runner reads as a hook verdict, so nothing was ever attached and the
// reference held no session_start at all (step 7; lagent's version
// records the payloads).
func TestCharacterizeClear(t *testing.T) {
	e := newCharEnvWith(t, `
[[hooks.session_start]]
command = "cat >> %[1]s/session_start.jsonl; echo >> %[1]s/session_start.jsonl; echo 'context from the session_start hook'"

[[hooks.session_end]]
command = "cat >> %[1]s/session_end.jsonl; echo >> %[1]s/session_end.jsonl"
`)
	turns := []scriptTurn{
		{Text: "Hello."},
		{Text: "Hello again."},
	}
	stdin := []string{
		"hi",
		"!env | grep '^NAGENT_' | sort",
		"/clear",
		"!env | grep '^NAGENT_' | sort",
		"hi again",
	}
	r := runCharacterize(t, e, turns, stdin, "--no-sandbox")
	started, _ := os.ReadFile(filepath.Join(e.root, "session_start.jsonl"))
	ended, _ := os.ReadFile(filepath.Join(e.root, "session_end.jsonl"))
	checkCharacterization(t, "clear", r.render(e)+normalize(e, "=== session_start hook payloads\n"+string(started)+"=== session_end hook payloads\n"+string(ended)))
	// One payload per start: startup, then clear (lagent).
	if n := strings.Count(string(started), `"source":`); n != 2 || !strings.Contains(string(started), `"source":"startup"`) || !strings.Contains(string(started), `"source":"clear"`) {
		t.Errorf("session_start payloads = %q, want startup then clear", started)
	}
	// The plain REPL's /clear says what the hook attached before it
	// says the history was cleared (lagent's TestPlainClearCarriesTheHookNotice).
	notice := strings.Index(r.stderr, "session_start hook (clear) attached")
	cleared := strings.Index(r.stderr, "history cleared")
	if notice < 0 || cleared < 0 || notice > cleared {
		t.Errorf("the hook's notice (%d) must come before \"history cleared\" (%d):\n%s", notice, cleared, r.stderr)
	}
	// The teardown after a /clear is the ordinary one (lagent).
	checkExitSequence(t, r.exit, []string{
		"report the added roots' persistent files",
		"report the project's persistent files",
		"run the session-end hooks",
		"end the telemetry session",
		"flush telemetry",
		"close the MCP clients",
		"close the skills' roots",
		"remove the work directory if empty",
		"remove the fallback scratch",
		"close the transcript",
		"print the exit summary",
	})
}

// From lagent's TestExitSummaryIsLastAfterASessionEndHook: in the plain
// REPL a failing session_end hook's notice comes before the exit summary,
// which is the last thing printed.
func TestExitSummaryIsLastAfterAFailingSessionEndHook(t *testing.T) {
	e := newCharEnvWith(t, `
[[hooks.session_end]]
command = "echo 'the end hook failed' >&2; exit 3"
`)
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}}, []string{"hi"}, "--no-sandbox")
	lines := strings.Split(strings.TrimRight(r.stderr, "\n"), "\n")
	hook := -1
	for i, l := range lines {
		if strings.Contains(l, "session_end") || strings.Contains(l, "the end hook failed") {
			hook = i
		}
	}
	summary := -1
	for i, l := range lines {
		if strings.Contains(l, "rounds") || strings.Contains(l, "tokens") {
			summary = i
			break
		}
	}
	if hook < 0 {
		t.Fatalf("no notice of the failing session_end hook:\n%s", r.stderr)
	}
	if summary < 0 || hook > summary {
		t.Errorf("the hook's notice (line %d) must come before the exit summary (line %d):\n%s", hook, summary, r.stderr)
	}
}

// The one-shot and the plain REPL with main on a kind=openai profile
// (development plan, Phase 2 step 4): the same scripts, through the
// production OpenAI-compatible client and the wire, so what differs from
// oneshot.txt and plain.txt is what the kind changes — the banner's uses
// line, the identity line of the prompt, the web tools left out and the
// note that says so, the request shape — and nothing else.
func TestCharacterizeOneShotOpenAI(t *testing.T) {
	e := newCharEnvOn(t, openaiCharProfile, "")
	turns := []scriptTurn{
		{Tool: "read_file", Args: map[string]any{"path": "notes.txt", "purpose": "read the notes"}},
		{Text: "The notes have two lines."},
	}
	r := runCharacterize(t, e, turns, nil, "--no-sandbox", "-p", "What do the notes say?")
	checkCharacterization(t, "oneshot-openai", r.render(e))
}

func TestCharacterizePlainREPLOpenAI(t *testing.T) {
	e := newCharEnvOn(t, openaiCharProfile, "")
	turns := []scriptTurn{
		{Text: "Hello."},
		{Text: "Hello again."},
	}
	stdin := []string{"hi", "/usage", "/clear", "hi again"}
	r := runCharacterize(t, e, turns, stdin, "--no-sandbox")
	checkCharacterization(t, "plain-openai", r.render(e))
}

// A start that fails undoes what it set up and nothing else (gem-agent ADR-0124
// §2.5): each case fails in a different phase, and the teardown that ran
// is what the phases before it pushed.
func TestExitSequenceOnStartupFailure(t *testing.T) {
	after := []string{"remove the work directory if empty", "remove the fallback scratch", "close the transcript"}
	cases := []struct {
		name   string
		env    string
		args   []string
		reason string // in stderr: the start failed where the case says
		want   []string
	}{
		{"resolveRun: a bad thinking level", "", []string{"--thinking", "loud"}, "loud", nil},
		{"admitProject: a bare * in --allow", "", []string{"--allow", "*"}, `"*"`, nil},
		{"openTranscript: nothing to continue", "", []string{"--continue"}, "no previous session", nil},
		// HOME is the child's: --add-dir refuses the operator's home.
		{"buildConfinement: --add-dir names a home directory", "", []string{"--add-dir", "HOME"}, "home directory", after},
		{"buildModels: the model client fails", charFailEnv + "=1", nil, "refuses to start", append([]string{
			"end the telemetry session", "flush telemetry", "close the MCP clients", "close the skills' roots"}, after...)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newCharEnv(t)
			args := []string{"--no-sandbox", "-p", "hi"}
			for _, a := range c.args {
				if a == "HOME" {
					a = e.home
				}
				args = append(args, a)
			}
			if c.env != "" {
				k, v, _ := strings.Cut(c.env, "=")
				t.Setenv(k, v)
			}
			r := runCharacterize(t, e, nil, nil, args...)
			if r.status == 0 || !strings.Contains(r.stderr, c.reason) {
				t.Fatalf("want a failed start naming %q, got status %d:\n%s", c.reason, r.status, r.stderr)
			}
			checkExitSequence(t, r.exit, c.want)
		})
	}
}

// With audit logging on, the exit says it is flushing before the wait
// (gem-agent ADR-0065 §4) and the summary still comes last: the resume command is
// the last thing in the scrollback. Nothing listens at the collector's
// address, so the flush fails at once and the session carries on.
func TestExitSummaryIsLastWithTelemetry(t *testing.T) {
	e := newCharEnvWith(t, `
[telemetry.otlp]
enabled = true
protocol = "http"
endpoint = "127.0.0.1:9"
insecure = true
`)
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}}, []string{"hi"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d:\n%s", r.status, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stderr, "\n"), "\n")
	flushing := -1
	for i, l := range lines {
		if strings.Contains(l, "sending audit events") {
			flushing = i
		}
	}
	if flushing < 0 {
		t.Fatalf("no flush notice:\n%s", r.stderr)
	}
	tail := lines[flushing+1:]
	if len(tail) != 2 || !strings.Contains(tail[0], "resume: nagent -c") || !strings.Contains(tail[1], "1 rounds") {
		t.Fatalf("after the flush notice want exactly the exit summary, got %q\n%s", tail, r.stderr)
	}
	checkExitSequence(t, r.exit, []string{
		"report the added roots' persistent files",
		"report the project's persistent files",
		"run the session-end hooks",
		"end the telemetry session",
		"flush telemetry",
		"close the MCP clients",
		"close the skills' roots",
		"remove the work directory if empty",
		"remove the fallback scratch",
		"close the transcript",
		"print the exit summary",
	})
}

// A refusal to show an image reads its reason. The restructure's rename
// of locals into fields reached into these two strings ("inline
// fe.images", "no ld.screen"), and no scenario called /show: the model
// read the mangled text as show_image's result.
func TestShowRefusalReadsItsReason(t *testing.T) {
	e := newCharEnv(t)
	// A 1×1 PNG: admitted as an image, refused because the plain REPL
	// draws none.
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\xa7\x35\x81\x84\x00\x00\x00\x00IEND\xaeB`\x82")
	if err := os.WriteFile(filepath.Join(e.project, "dot.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	r := runCharacterize(t, e, nil, []string{"/show dot.png"}, "--no-sandbox")
	if !strings.Contains(r.stderr, "this terminal cannot draw inline images (see [tui].images and /settings)") {
		t.Fatalf("/show's refusal:\n%s", r.stderr)
	}
}

// A project gem-agent configured and nagent has not: the start says so
// once, with the command that copies the file (design §4.4), and the
// file stays unread — its policy does not apply.
func TestTheStartNamesAnOlderProjectFile(t *testing.T) {
	e := newCharEnv(t)
	if err := os.WriteFile(filepath.Join(e.project, ".gem-agent.toml"), []byte("[approval.tools]\nread_file = \"never\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}}, nil, "--no-sandbox", "-p", "hi")
	want := "note: this project has .gem-agent.toml, which nagent does not read — `nagent import --project` copies it to .nagent.toml"
	if n := strings.Count(r.stderr, want); n != 1 {
		t.Errorf("the notice appears %d times, want once:\n%s", n, r.stderr)
	}
}

// The local audit log (design §6.2, §7.7) gets the session's events and
// none of its text: not the prompt, not what a tool read, not the reply.
func TestTheLocalAuditLogCarriesNoText(t *testing.T) {
	e := newCharEnv(t)
	const fileMark, replyMark, promptMark = "FILE-MARK-6c1f", "REPLY-MARK-b07e", "PROMPT-MARK-93d2"
	if err := os.WriteFile(filepath.Join(e.project, "secret.txt"), []byte("the body is "+fileMark+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	turns := []scriptTurn{
		{Tool: "read_file", Args: map[string]any{"path": "secret.txt", "purpose": "read the note"}},
		{Text: "It says " + replyMark + "."},
	}
	r := runCharacterize(t, e, turns, nil, "--no-sandbox", "-p", "What does secret.txt say? "+promptMark)
	if r.status != 0 {
		t.Fatalf("status %d:\n%s", r.status, r.stderr)
	}
	dir := filepath.Join(e.home, ".local", "state", "nagent", "telemetry")
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("log directory: %v %v", info, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, time.Now().Format("2006-01-02")+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	for _, event := range []string{`"event":"session.start"`, `"event":"tool.call"`, `"event":"model.usage"`, `"event":"telemetry.dropped"`, `"event":"session.end"`, `"tool":"read_file"`, `"main.backend":"gemini"`} {
		if !strings.Contains(log, event) {
			t.Errorf("the log lacks %s:\n%s", event, log)
		}
	}
	for _, mark := range []string{fileMark, replyMark, promptMark} {
		if strings.Contains(log, mark) {
			t.Errorf("the log carries %s:\n%s", mark, log)
		}
	}
}
