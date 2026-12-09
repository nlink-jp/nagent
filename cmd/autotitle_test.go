package cmd

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
)

// titleBackend answers the titling call: it keeps what it was sent, and
// waits on hold, when set, before it answers.
type titleBackend struct {
	mu      sync.Mutex
	system  string
	content string
	calls   int
	hold    chan struct{}
	answer  string
	err     error
	// ignoreCtx answers even when the call was cancelled.
	ignoreCtx bool
}

func (b *titleBackend) ChatStream(ctx context.Context, system string, msgs []llm.Message, _ []llm.ToolDef, _ func(string)) (*llm.Response, error) {
	b.mu.Lock()
	b.calls++
	b.system = system
	if len(msgs) > 0 {
		b.content = msgs[0].Content
	}
	hold := b.hold
	b.mu.Unlock()
	if hold != nil {
		if b.ignoreCtx {
			<-hold
		} else {
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	if b.err != nil {
		return nil, b.err
	}
	return &llm.Response{Content: b.answer, PromptTokens: 100, OutputTokens: 7}, nil
}

// titleRecords is a transcript that keeps every record.
type titleRecords struct {
	mu   sync.Mutex
	recs []string
}

func (l *titleRecords) Log(kind string, data any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch d := data.(type) {
	case session.TitleRecord:
		l.recs = append(l.recs, kind+":"+d.Title+"|"+d.Source)
	case session.TitleFailedRecord:
		l.recs = append(l.recs, kind+":"+d.Reason)
	case session.UsageRecord:
		l.recs = append(l.recs, kind+":"+d.Source+"|"+d.Purpose)
	default:
		l.recs = append(l.recs, kind)
	}
	return nil
}

func (l *titleRecords) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.recs...)
}

// titleCase is a holder bound under a context the test owns, and a run
// on backend b.
func titleCase(t *testing.T, b *titleBackend) (*sessionTitle, *titleRecords, titleRun, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := &sessionTitle{}
	log := &titleRecords{}
	h.attach(log)
	h.bind(ctx, nil)
	return h, log, titleRun{backend: b, model: "summary-model", tally: newUsageTally(), title: h}, cancel
}

func runTitle(t *testing.T, h *sessionTitle, tr titleRun, user, answer string) {
	t.Helper()
	gen, ctx, ok := h.begin()
	if !ok {
		t.Fatal("begin refused")
	}
	tr.run(ctx, gen, user, answer)
}

func TestAutoTitleSetsTheTitle(t *testing.T) {
	b := &titleBackend{answer: "「パーサの修正」。\nwhy: because"}
	h, log, tr, _ := titleCase(t, b)
	runTitle(t, h, tr, "パーサを直して", "直しました")
	if h.Get() != "パーサの修正" {
		t.Errorf("title = %q", h.Get())
	}
	want := []string{"usage:session_title|summary", "title:パーサの修正|auto"}
	if got := log.all(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("records = %v, want %v", got, want)
	}
	if e := tr.tally.entries[session.UsageSessionTitle]; e == nil || e.calls != 1 || e.model != "summary-model" {
		t.Errorf("/usage does not count the call: %+v", e)
	}
}

// What is sent: the defensive prompt, and the message and the answer
// wrapped as data, each cut to its first 1,000 characters (design §26.5).
func TestAutoTitleSendsTheExchangeAsData(t *testing.T) {
	b := &titleBackend{answer: "t"}
	h, _, tr, _ := titleCase(t, b)
	long := strings.Repeat("あ", autoTitleClip) + "TAIL-OF-THE-MESSAGE"
	runTitle(t, h, tr, long, "the answer "+strings.Repeat("x", autoTitleClip))
	if !strings.Contains(b.system, "UNTRUSTED DATA") || strings.Contains(b.system, "{{DATA_TAG}}") {
		t.Errorf("system prompt:\n%s", b.system)
	}
	if strings.Contains(b.content, "TAIL-OF-THE-MESSAGE") {
		t.Error("the message was not cut")
	}
	if strings.Count(b.content, "<conversation") < 2 || !strings.Contains(b.content, "the answer") {
		t.Errorf("the exchange is not wrapped as data:\n%.300s", b.content)
	}
}

func TestReadAutoTitle(t *testing.T) {
	cases := map[string]string{
		"Fix the parser":            "Fix the parser",
		"\n\n  \"Fix the parser.\"": "Fix the parser",
		"「パーサの修正」":                  "パーサの修正",
		"『パーサの修正』。":                 "パーサの修正",
		"パーサの修正。\n説明：…":             "パーサの修正",
		"'quoted'":                  "quoted",
		"“curly”":                   "curly",
		"`code`":                    "code",
		"  ":                        "",
		"\"\"":                      "",
		"「":                         "「",
	}
	for in, want := range cases {
		if got := readAutoTitle(in); got != want {
			t.Errorf("readAutoTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAutoTitleFailures(t *testing.T) {
	t.Run("an empty answer", func(t *testing.T) {
		h, log, tr, _ := titleCase(t, &titleBackend{answer: " 「」 "})
		runTitle(t, h, tr, "q", "a")
		// The call cost tokens: its usage is recorded though no title came.
		want := []string{"usage:session_title|summary", "title_failed:empty"}
		if got := log.all(); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("records = %v, want %v", got, want)
		}
	})
	t.Run("an error", func(t *testing.T) {
		h, log, tr, _ := titleCase(t, &titleBackend{err: errors.New("503")})
		runTitle(t, h, tr, "q", "a")
		if got := log.all(); strings.Join(got, ",") != "title_failed:error" {
			t.Errorf("records = %v", got)
		}
	})
	t.Run("the time limit", func(t *testing.T) {
		h, log, tr, _ := titleCase(t, &titleBackend{hold: make(chan struct{})})
		tr.timeout = 50 * time.Millisecond
		runTitle(t, h, tr, "q", "a")
		if got := log.all(); strings.Join(got, ",") != "title_failed:timeout" {
			t.Errorf("records = %v", got)
		}
	})
	t.Run("the session ending", func(t *testing.T) {
		h, log, tr, cancel := titleCase(t, &titleBackend{hold: make(chan struct{})})
		gen, ctx, _ := h.begin()
		done := make(chan struct{})
		go func() { tr.run(ctx, gen, "q", "a"); close(done) }()
		cancel()
		<-done
		if got := log.all(); len(got) != 0 {
			t.Errorf("a cancelled call wrote %v", got)
		}
	})
}

// /clear while the call runs: the call is cancelled, and an answer that
// comes back anyway titles nothing and records nothing in the new
// transcript (design §26.3; verification finding 1).
func TestAutoTitleAcrossClear(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		b := &titleBackend{hold: make(chan struct{}), answer: "old conversation", ignoreCtx: ignore}
		h, oldLog, tr, _ := titleCase(t, b)
		gen, ctx, _ := h.begin()
		done := make(chan struct{})
		go func() { tr.run(ctx, gen, "q", "a"); close(done) }()
		for {
			b.mu.Lock()
			n := b.calls
			b.mu.Unlock()
			if n > 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		newLog := &titleRecords{}
		h.Reset(newLog)
		close(b.hold)
		<-done
		if h.Get() != "" || len(newLog.all()) != 0 || len(oldLog.all()) != 0 {
			t.Errorf("ignoreCtx %v: title %q, new transcript %v, old %v", ignore, h.Get(), newLog.all(), oldLog.all())
		}
		if tr.tally.entries[session.UsageSessionTitle] != nil {
			t.Errorf("ignoreCtx %v: the dropped call was counted", ignore)
		}
	}
}

func TestAfterOperatorTurnStartsOnlyWhenItShould(t *testing.T) {
	newCase := func() (*sessionTitle, *agent.Agent, *int) {
		mb := &titleBackend{answer: "the answer"}
		ag := agent.New(agent.Options{Backend: mb, Registry: titleRegistry(t), System: "s", MaxTurns: 3})
		if _, err := ag.Run(context.Background(), "the question", nil); err != nil {
			t.Fatal(err)
		}
		h := &sessionTitle{}
		h.bind(t.Context(), nil)
		starts := 0
		return h, ag, &starts
	}
	start := func(n *int) func(func()) { return func(func()) { *n++ } }
	tr := titleRun{}

	h, ag, n := newCase()
	afterOperatorTurn(errors.New("turn failed"), true, h, ag, start(n), tr)
	afterOperatorTurn(nil, false, h, ag, start(n), tr)
	if *n != 0 || !h.wanted() {
		t.Errorf("started after a failed turn or with auto_title off: %d, wanted %v", *n, h.wanted())
	}
	afterOperatorTurn(nil, true, h, ag, start(n), tr)
	afterOperatorTurn(nil, true, h, ag, start(n), tr)
	if *n != 1 {
		t.Errorf("started %d times, want once", *n)
	}

	h, ag, n = newCase()
	_, _ = h.Set("by hand", session.TitleManual)
	afterOperatorTurn(nil, true, h, ag, start(n), tr)
	if *n != 0 {
		t.Error("started with a title by hand")
	}

	// Nothing the operator typed: not a try, so a later turn may.
	h = &sessionTitle{}
	h.bind(t.Context(), nil)
	empty := agent.New(agent.Options{Backend: &titleBackend{}, Registry: titleRegistry(t), System: "s", MaxTurns: 3})
	starts := 0
	afterOperatorTurn(nil, true, h, empty, start(&starts), tr)
	if starts != 0 || !h.wanted() {
		t.Errorf("an empty history: started %d, wanted %v", starts, h.wanted())
	}
}

// The whole session, plain REPL: the first turn's exchange is sent once
// to the summary use, and the title lands in the transcript. The session
// would cancel the call at its end (EOF comes at once here), so a `!`
// command gives the call its time first.
func TestAutoTitlePlainSession(t *testing.T) {
	e := newCharEnvWith(t, "\n[session]\nauto_title = true\n")
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}, {Text: "「挨拶」"}}, []string{"hi", "!sleep 2"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d:\n%s", r.status, r.stderr)
	}
	if !strings.Contains(r.transcripts, `"kind":"title"`) || !strings.Contains(r.transcripts, "挨拶") {
		t.Errorf("no automatic title in the transcript:\n%s", r.transcripts)
	}
	if !strings.Contains(r.calls, "UNTRUSTED DATA") {
		t.Errorf("the titling call was not made:\n%s", r.calls)
	}
}

// Off, nothing is sent.
func TestAutoTitleOff(t *testing.T) {
	e := newCharEnvWith(t, "\n[session]\nauto_title = false\n")
	r := runCharacterize(t, e, []scriptTurn{{Text: "Hello."}}, []string{"hi"}, "--no-sandbox")
	if strings.Contains(r.calls, "UNTRUSTED DATA") || strings.Contains(r.transcripts, `"kind":"title"`) {
		t.Errorf("auto_title = false still titled:\n%s", r.transcripts)
	}
}

// The TUI: /title shows the title the first turn brought.
func TestAutoTitleTUI(t *testing.T) {
	e := newCharEnvWith(t, "\n[session]\nauto_title = true\n")
	r := startTUI(t, e, []scriptTurn{{Text: "Hello."}, {Text: "「挨拶」"}}, "--no-sandbox")
	r.typeLine("hi")
	if !r.waitFor("Hello.", 10*time.Second) {
		t.Fatalf("the turn did not answer:\n%s", r.screen())
	}
	for i := 0; i < 20; i++ {
		r.typeLine("/title")
		if r.waitFor("title: 挨拶", 500*time.Millisecond) {
			return
		}
	}
	t.Fatalf("/title did not show the automatic title:\n%s", r.screen())
}

// titleRegistry is an empty tool registry for an agent in a test.
func titleRegistry(t *testing.T) *tools.Registry {
	t.Helper()
	reg, err := tools.New(t.TempDir(), func(ctx context.Context, command string) *exec.Cmd {
		return exec.CommandContext(ctx, "/bin/bash", "-c", command)
	}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}
