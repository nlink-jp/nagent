package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
)

// Without [model.summary], the summary use is main's client, observer
// and all. Titling runs between turns and alongside the next one, so its
// stream must not reach the TUI as main's (independent verification, F1).
func TestTitleClientShowsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, p := range []string{
			`{"choices":[{"index":0,"delta":{"reasoning_content":"thinking"},"finish_reason":null}]}`,
			`{"choices":[{"index":0,"delta":{"content":"a title"},"finish_reason":"stop"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", p)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	o, err := llm.NewOpenAI(srv.URL+"/v1", "m", "", llm.ProviderLMStudio, "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	main := openaiClient{o}
	var events atomic.Int32
	main.SetObserver(func(llm.StreamEvent) { events.Add(1) })
	call := func(c modelClient) {
		t.Helper()
		if _, err := c.ChatStream(context.Background(), "", []llm.Message{{Role: llm.RoleUser, Content: "hi"}}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	// The test can see a stream: main's own call reaches its observer.
	call(main)
	if events.Load() == 0 {
		t.Fatal("main's call reached no observer: the test sees nothing")
	}
	events.Store(0)
	call(titleClient(main, main, backend.Use{Purpose: backend.Summary, Model: "m"}))
	if n := events.Load(); n != 0 {
		t.Errorf("the titling call's stream reached main's observer: %d events", n)
	}
	// A slot of its own is used as it is.
	own := openaiClient{o.WithModel("s")}
	if got := titleClient(main, own, backend.Use{Purpose: backend.Summary, Model: "s", Own: true}); got != modelClient(own) {
		t.Error("a [model.summary] slot of its own was not used")
	}
	// And the session uses it, derived when the turn ends.
	if !strings.Contains(cmdSource(t)["autotitle.go"], "backend: titleClient(sess.backend, md.summaryBackend, sess.cfg.Uses.Summary)") {
		t.Error("the session's titling does not go through titleClient")
	}
}

// Riding main, titling sends main's dial as it is when the turn ends:
// /thinking moves it, as it moves summarize_file's (independent
// verification round 2, F-A).
func TestTitleClientFollowsTheLiveDial(t *testing.T) {
	var mu sync.Mutex
	var efforts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Effort string `json:"reasoning_effort"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		efforts = append(efforts, body.Effort)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"t\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	o, err := llm.NewOpenAI(srv.URL+"/v1", "m", "", llm.ProviderLMStudio, "", "high", false)
	if err != nil {
		t.Fatal(err)
	}
	main := openaiClient{o}
	use := backend.Use{Purpose: backend.Summary, Model: "m", Thinking: "high"} // resolved at start
	for _, level := range []string{"low", ""} {
		main.SetThinking(level)
		if _, err := titleClient(main, main, use).ChatStream(context.Background(), "", []llm.Message{{Role: llm.RoleUser, Content: "hi"}}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(efforts, ",") != "low," {
		t.Errorf("titling sent efforts %q, want main's live dial: low, then none", efforts)
	}
}

// funcLitsByKey returns the function literals given as the value of a
// field named key in a composite literal, across the cmd sources.
func funcLitsByKey(t *testing.T, key string) []*ast.FuncLit {
	t.Helper()
	names, src := cmdSources(t)
	var out []*ast.FuncLit
	for _, name := range names {
		f, err := parser.ParseFile(token.NewFileSet(), name, src[name], 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && id.Name == key {
					if fl, ok := kv.Value.(*ast.FuncLit); ok {
						out = append(out, fl)
					}
				}
			}
			return true
		})
	}
	return out
}

// funcDecl is the declaration of the function named name.
func funcDecl(t *testing.T, files map[string]*ast.File, name string) *ast.FuncDecl {
	t.Helper()
	for _, f := range files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == name && fn.Recv == nil {
				return fn
			}
		}
	}
	t.Fatalf("no function %s", name)
	return nil
}

// callsNamedSel is the positions of the method calls x.name(...) in n.
func callsNamedSel(n ast.Node, name string) []token.Pos {
	var at []token.Pos
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
				at = append(at, c.Pos())
			}
		}
		return true
	})
	return at
}

// callsNamed is the positions of the calls to a function named name in n.
func callsNamed(n ast.Node, name string) []token.Pos {
	var at []token.Pos
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == name {
				at = append(at, c.Pos())
			}
		}
		return true
	})
	return at
}

// turnDoneSends is the positions of the sends of a tui.TurnDone in n.
func turnDoneSends(n ast.Node) []token.Pos {
	var at []token.Pos
	ast.Inspect(n, func(n ast.Node) bool {
		if cl, ok := n.(*ast.CompositeLit); ok {
			if sel, ok := cl.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "TurnDone" {
				at = append(at, cl.Pos())
			}
		}
		return true
	})
	return at
}

// Which turns may title the session (design §26.5): an operator turn —
// StartTurn, and StartWith, an operator turn carrying notices
// (independent verification, F2) — and each before its TurnDone, so the
// history is read before the next turn can start. A notice turn,
// /compact, /riskbook learn and a slash turn never do.
func TestOnlyOperatorTurnsTitleBeforeTurnDone(t *testing.T) {
	for _, key := range []string{"StartTurn", "StartWith"} {
		lits := funcLitsByKey(t, key)
		if len(lits) != 1 {
			t.Fatalf("%s: %d function literals, want 1", key, len(lits))
		}
		calls, dones := callsNamed(lits[0], "afterTurn"), turnDoneSends(lits[0])
		if len(calls) != 1 || len(dones) != 1 {
			t.Errorf("%s: %d afterTurn calls and %d TurnDone sends, want one of each", key, len(calls), len(dones))
			continue
		}
		if calls[0] > dones[0] {
			t.Errorf("%s titles after TurnDone: the next turn can be running", key)
		}
	}
	names, src := cmdSources(t)
	files := map[string]*ast.File{}
	for _, name := range names {
		f, err := parser.ParseFile(token.NewFileSet(), name, src[name], 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = f
	}
	// The TUI's: StartTurn's call, and StartWith's, which is the TUI's
	// afterTurn handed to tuiNotices — no other runner (the notice turn,
	// /compact, /riskbook learn, a `!` line, a slash turn) has one.
	if n := len(callsNamed(funcDecl(t, files, "runTUI"), "afterTurn")); n != 1 {
		t.Errorf("runTUI calls afterTurn %d times, want once (StartTurn)", n)
	}
	if n := len(callsNamed(funcDecl(t, files, "tuiNotices"), "afterTurn")); n != 1 {
		t.Errorf("tuiNotices calls afterTurn %d times, want once (StartWith)", n)
	}
	passed := false
	ast.Inspect(funcDecl(t, files, "runTUI"), func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "tuiNotices" {
				last, ok := c.Args[len(c.Args)-1].(*ast.Ident)
				passed = ok && last.Name == "afterTurn"
			}
		}
		return true
	})
	if !passed {
		t.Error("runTUI does not hand its afterTurn to tuiNotices: turns sent with notices title nothing")
	}
	// The plain REPL's: each call takes the error of the operator turn run
	// just before it.
	plain := funcDecl(t, files, "runPlain")
	calls := 0
	ast.Inspect(plain, func(n ast.Node) bool {
		blk, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		for i, st := range blk.List {
			es, ok := st.(*ast.ExprStmt)
			if !ok {
				continue
			}
			c, ok := es.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			if id, ok := c.Fun.(*ast.Ident); !ok || id.Name != "afterTurn" {
				continue
			}
			calls++
			arg, _ := c.Args[0].(*ast.Ident)
			var prev *ast.AssignStmt
			if i > 0 {
				prev, _ = blk.List[i-1].(*ast.AssignStmt)
			}
			ranTurn := prev != nil && arg != nil && len(prev.Lhs) == 1 && prev.Lhs[0].(*ast.Ident).Name == arg.Name
			if ranTurn {
				rc, ok := prev.Rhs[0].(*ast.CallExpr)
				ranTurn = ok && len(callsNamedSel(rc, "turn")) == 1
				if id, ok := rc.Fun.(*ast.Ident); !ok || id.Name != "runTurnWith" {
					ranTurn = false
				}
			}
			if !ranTurn {
				t.Errorf("plain calls afterTurn at %d without the error of the operator turn just run", c.Pos())
			}
		}
		return true
	})
	if calls == 0 || calls != len(callsNamed(plain, "afterTurn")) {
		t.Errorf("plain: %d afterTurn calls checked of %d", calls, len(callsNamed(plain, "afterTurn")))
	}
	// afterOperatorTurn is reached only through a front end's afterTurn.
	sites := 0
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			fl, ok := as.Rhs[0].(*ast.FuncLit)
			if !ok {
				return true
			}
			if id, ok := as.Lhs[0].(*ast.Ident); ok && id.Name == "afterTurn" {
				sites += len(callsNamed(fl, "afterOperatorTurn"))
			}
			return true
		})
		sites -= len(callsNamed(f, "afterOperatorTurn"))
	}
	if sites != 0 {
		t.Errorf("afterOperatorTurn is called outside a front end's afterTurn (%d)", -sites)
	}
}

// The plain REPL cancels titling before it waits, and waits a bounded
// time (independent verification, F5).
func TestPlainEndsTitlingBeforeItWaits(t *testing.T) {
	src := cmdSource(t)["frontends.go"]
	if !strings.Contains(src, "defer func() { stopTitle(); waitRunners(&titles, runnerGrace) }()") {
		t.Error("runPlain does not cancel titling, then wait for it a bounded time")
	}
}

// A -p run and a worker's child can be resumed interactively and titled,
// so the listing reads their titles too (independent verification, F3).
func TestListingReadsEveryOriginsTitle(t *testing.T) {
	dir := t.TempDir()
	for _, origin := range []string{"", session.OriginOneShot, session.OriginWorker} {
		id, _ := seedOrigin(t, dir, "/proj", origin, time.Now())
		// Resumed interactively and titled, as --resume <id> --title does.
		lg, err := openSessionLog(dir, id, "/proj", "m", "global", "v0.0.0-test", "", "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = lg.Log(session.KindTitle, session.TitleRecord{Title: "titled-" + origin, Source: session.TitleFlag})
		_ = lg.Close()
	}
	// As runSessions gathers them: the worker's children are kept apart.
	metas, _, err := session.List(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	worker, _, err := session.ListWorker(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	metas = append(metas, worker...)
	if len(metas) != 3 {
		t.Fatalf("listed %d sessions, want 3", len(metas))
	}
	var errOut strings.Builder
	titles := sessionTrails(metas, &errOut)
	for _, m := range metas {
		if titles[m.Path].Title != "titled-"+m.Header.Origin {
			t.Errorf("origin %q: title %q", m.Header.Origin, titles[m.Path].Title)
		}
	}
}

// Two changes at once leave the front end on the title the holder has
// (independent verification, F4): announcements run one at a time and
// carry the title as it is when they run.
func TestTitleAnnouncementsEndOnTheHoldersTitle(t *testing.T) {
	// The interleaving that lost, made to happen: the automatic title's
	// announcement is held while /title changes the title, then let go
	// (independent verification round 2, F-B — the loop below found it
	// only under -race).
	var mu sync.Mutex
	last := ""
	entered, release := make(chan struct{}), make(chan struct{})
	first := true
	h := &sessionTitle{}
	h.bind(t.Context(), func(s string) {
		mu.Lock()
		hold := first
		first = false
		mu.Unlock()
		if hold {
			close(entered)
			<-release
		}
		mu.Lock()
		last = s
		mu.Unlock()
	})
	gen, _, ok := h.begin()
	if !ok {
		t.Fatal("begin refused")
	}
	var wg sync.WaitGroup
	wg.Go(func() { h.SetAuto(gen, "automatic") })
	<-entered
	wg.Go(func() { _, _ = h.Set("by hand", session.TitleManual) })
	for h.Get() != "by hand" {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if last != "by hand" {
		t.Errorf("the front end shows %q, the holder has %q", last, h.Get())
	}
	for i := range 300 {
		var mu sync.Mutex
		last := ""
		h := &sessionTitle{}
		h.bind(t.Context(), func(s string) {
			mu.Lock()
			last = s
			mu.Unlock()
		})
		gen, _, ok := h.begin()
		if !ok {
			t.Fatal("begin refused")
		}
		var wg sync.WaitGroup
		wg.Go(func() { h.SetAuto(gen, "automatic") })
		wg.Go(func() { _, _ = h.Set("by hand", session.TitleManual) })
		wg.Wait()
		if last != h.Get() {
			t.Fatalf("run %d: the front end shows %q, the holder has %q", i, last, h.Get())
		}
	}
}

// The panel's rows say the value in force, read-only, with where it came
// from (design §26.9). The defaults are the config package's test.
func TestTitleSettingsRows(t *testing.T) {
	for _, want := range []bool{true, false} {
		s := newStore(t)
		s.cfg.Session.AutoTitle, s.cfg.TUI.WindowTitle = want, !want
		s.cfg.Sources = map[string]string{"session.auto_title": config.FromFile, "tui.window_title": config.FromFile}
		d := s.data()
		for label, v := range map[string]bool{"session.auto_title": want, "tui.window_title": !want} {
			row, ok := rowFor(d, label)
			if !ok {
				t.Fatalf("no %s row", label)
			}
			if row.Value != fmt.Sprint(v) || len(row.Values) != 0 || row.Detail == "" || row.Source != config.FromFile {
				t.Errorf("%s row = %+v, want value %v, read-only, with a reason and its source", label, row, v)
			}
		}
	}
}

// The numbers the documents give (design §26.5), written as numbers: an
// automatic title is cut at 40 characters, each text sent at 1,000, and
// the call has 60 seconds.
func TestAutoTitleNumbers(t *testing.T) {
	b := &titleBackend{answer: strings.Repeat("題", 50)}
	h, _, tr, _ := titleCase(t, b)
	runTitle(t, h, tr, strings.Repeat("x", 1500), strings.Repeat("y", 1500))
	if got := []rune(h.Get()); len(got) != 40 {
		t.Errorf("automatic title of %d characters, want 40", len(got))
	}
	for _, r := range []string{"x", "y"} {
		if !strings.Contains(b.content, strings.Repeat(r, 1000)) || strings.Contains(b.content, strings.Repeat(r, 1001)) {
			t.Errorf("%q was not cut at 1,000 characters", r)
		}
	}
	if autoTitleTimeout != 60*time.Second {
		t.Errorf("the call's time limit is %v, want 60s", autoTitleTimeout)
	}
}
