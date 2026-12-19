package cmd

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"sync"
	"testing"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// titleLog is a transcript that keeps the title records it is given.
type titleLog struct {
	mu   sync.Mutex
	recs []string // kind: title|reason
}

func (l *titleLog) Log(kind string, data any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch d := data.(type) {
	case session.TitleRecord:
		l.recs = append(l.recs, kind+":"+d.Title+"|"+d.Source)
	case session.TitleFailedRecord:
		l.recs = append(l.recs, kind+":"+d.Reason)
	default:
		l.recs = append(l.recs, kind)
	}
	return nil
}

func (l *titleLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.recs...)
}

// boundTitle is a holder bound as a front end binds it, counting the
// changes it announces.
func boundTitle(t *testing.T) (*sessionTitle, *titleLog, *[]string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var changes []string
	var mu sync.Mutex
	h := &sessionTitle{}
	log := &titleLog{}
	h.attach(log)
	h.bind(ctx, func(s string) {
		mu.Lock()
		defer mu.Unlock()
		changes = append(changes, s)
	})
	return h, log, &changes
}

func TestTitleByHandIsRecordedAndAnnounced(t *testing.T) {
	h, log, changes := boundTitle(t)
	got, err := h.Set("  a\ttitle ", session.TitleManual)
	if err != nil || got != "a title" || h.Get() != "a title" {
		t.Fatalf("Set = %q, %v; Get = %q", got, err, h.Get())
	}
	if want := []string{"title:a title|manual"}; strings.Join(log.all(), ",") != strings.Join(want, ",") {
		t.Errorf("records = %v, want %v", log.all(), want)
	}
	if len(*changes) != 1 || (*changes)[0] != "a title" {
		t.Errorf("changes = %v", *changes)
	}
}

func TestTitleByHandRefusesWithoutRecording(t *testing.T) {
	h, log, changes := boundTitle(t)
	if _, err := h.Set(" \x1b ", session.TitleManual); err == nil {
		t.Error("an empty title was set")
	}
	if _, err := h.Set(strings.Repeat("x", session.MaxTitleRunes+1), session.TitleManual); err == nil {
		t.Error("a title past the limit was set")
	}
	if len(log.all()) != 0 || len(*changes) != 0 || h.Get() != "" {
		t.Errorf("a refused title left records %v, changes %v, title %q", log.all(), *changes, h.Get())
	}
}

func TestAutoTitleNeverOverwritesOneByHand(t *testing.T) {
	h, log, _ := boundTitle(t)
	gen, _, ok := h.begin()
	if !ok {
		t.Fatal("begin refused with no title")
	}
	_, _ = h.Set("by hand", session.TitleManual)
	if h.SetAuto(gen, "by the model") {
		t.Error("an automatic title overwrote one by hand")
	}
	if h.Get() != "by hand" || len(log.all()) != 1 {
		t.Errorf("title %q, records %v", h.Get(), log.all())
	}
}

func TestAutoTitleIsTriedOncePerSession(t *testing.T) {
	h, _, _ := boundTitle(t)
	if !h.wanted() {
		t.Fatal("not wanted with no title")
	}
	if _, _, ok := h.begin(); !ok {
		t.Fatal("first begin refused")
	}
	if h.wanted() {
		t.Error("still wanted after a try")
	}
	if _, _, ok := h.begin(); ok {
		t.Error("a second try in one session")
	}
}

func TestAutoTitleWaitsForAFrontEnd(t *testing.T) {
	h := &sessionTitle{}
	if h.wanted() {
		t.Error("wanted before a front end bound the holder")
	}
	if _, _, ok := h.begin(); ok {
		t.Error("begun before a front end bound the holder")
	}
}

func TestAutoTitleIsCutTidiedAndRecorded(t *testing.T) {
	h, log, changes := boundTitle(t)
	gen, _, _ := h.begin()
	if !h.SetAuto(gen, strings.Repeat("題", 60)+"\x1b") {
		t.Fatal("SetAuto refused")
	}
	if n := len([]rune(h.Get())); n != autoTitleRunes {
		t.Errorf("automatic title is %d characters, want %d", n, autoTitleRunes)
	}
	if recs := log.all(); len(recs) != 1 || !strings.HasSuffix(recs[0], "|auto") {
		t.Errorf("records = %v", recs)
	}
	if len(*changes) != 1 {
		t.Errorf("changes = %v", *changes)
	}
}

// /clear: a call still running for the old session is cancelled, and
// what it brings back titles nothing and records nothing (design §26.3).
func TestResetDropsTheOldGeneration(t *testing.T) {
	h, oldLog, changes := boundTitle(t)
	gen, ctx, _ := h.begin()
	_, _ = h.Set("old", session.TitleManual)
	newLog := &titleLog{}
	h.Reset(newLog)
	if ctx.Err() == nil {
		t.Error("the old generation's context was not cancelled")
	}
	if h.Get() != "" {
		t.Errorf("title after Reset = %q", h.Get())
	}
	if h.SetAuto(gen, "late answer") {
		t.Error("an answer from before /clear titled the new session")
	}
	h.fail(gen, titleFailedError)
	h.record(gen, func(l agent.SessionLog) { _ = l.Log("usage", nil) })
	if recs := newLog.all(); len(recs) != 0 {
		t.Errorf("the old generation wrote to the new transcript: %v", recs)
	}
	if recs := oldLog.all(); len(recs) != 1 {
		t.Errorf("old transcript = %v, want the one title by hand", recs)
	}
	// The change to no title is announced, so the footer and the window follow.
	if got := strings.Join(*changes, ","); got != "old," {
		t.Errorf("changes = %q", got)
	}
	// The new session may be titled automatically.
	gen2, ctx2, ok := h.begin()
	if !ok || gen2 == gen || ctx2.Err() != nil {
		t.Fatalf("begin after Reset: gen %d (old %d), ok %v, ctx %v", gen2, gen, ok, ctx2.Err())
	}
	if !h.SetAuto(gen2, "new") || len(newLog.all()) != 1 {
		t.Errorf("new session's title: %q, records %v", h.Get(), newLog.all())
	}
}

func TestResetWithoutATitleAnnouncesNothing(t *testing.T) {
	h, _, changes := boundTitle(t)
	h.Reset(&titleLog{})
	if len(*changes) != 0 {
		t.Errorf("changes = %v", *changes)
	}
}

func TestTitleFailureIsRecordedAndShownByTitle(t *testing.T) {
	h, log, changes := boundTitle(t)
	gen, _, _ := h.begin()
	h.fail(gen, titleFailedTimeout)
	if recs := log.all(); len(recs) != 1 || recs[0] != "title_failed:timeout" {
		t.Errorf("records = %v", recs)
	}
	if len(*changes) != 0 {
		t.Errorf("a failure was announced: %v", *changes)
	}
	msgs := uitext.For(uitext.EN)
	out, isErr := h.command("/title", msgs)
	if isErr || !strings.Contains(out, msgs.TitleNone) || !strings.Contains(out, msgs.TitleFailedTimeout) {
		t.Errorf("/title = %q (err %v)", out, isErr)
	}
}

func TestTitleCommand(t *testing.T) {
	h, _, _ := boundTitle(t)
	msgs := uitext.For(uitext.EN)
	if out, _ := h.command("/title", msgs); !strings.Contains(out, msgs.TitleNone) {
		t.Errorf("bare /title with none = %q", out)
	}
	if out, isErr := h.command("/title  fix   the parser ", msgs); isErr || !strings.Contains(out, "fix the parser") {
		t.Errorf("/title <text> = %q (err %v)", out, isErr)
	}
	if out, _ := h.command("/title", msgs); !strings.Contains(out, "fix the parser") {
		t.Errorf("bare /title = %q", out)
	}
	if _, isErr := h.command("/title "+strings.Repeat("x", session.MaxTitleRunes+1), msgs); !isErr {
		t.Error("a title past the limit was accepted")
	}
	if _, isErr := h.command("/title \x1b\x07", msgs); !isErr {
		t.Error("a title of controls only was accepted")
	}
	if h.Get() != "fix the parser" {
		t.Errorf("a refused title replaced the title: %q", h.Get())
	}
	if !isTitleCommand("/title") || !isTitleCommand("/title x") || isTitleCommand("/titles") {
		t.Error("isTitleCommand")
	}
}

func TestTitleFlag(t *testing.T) {
	if got, err := titleFlag("", true); err != nil || got != "" {
		t.Errorf("not given: %q, %v", got, err)
	}
	if _, err := titleFlag("x", true); err == nil || !strings.Contains(err.Error(), "-p") {
		t.Errorf("with -p: %v", err)
	}
	if _, err := titleFlag(" \t ", false); err == nil {
		t.Error("spaces only were accepted")
	}
	if _, err := titleFlag(strings.Repeat("x", session.MaxTitleRunes+1), false); err == nil {
		t.Error("a title past the limit was accepted")
	}
	if got, err := titleFlag(" release  prep ", false); err != nil || got != "release prep" {
		t.Errorf("titleFlag = %q, %v", got, err)
	}
}

func TestTitleFlagGivenEmptyIsRefused(t *testing.T) {
	cmd := rootCmd
	f := cmd.Flags().Lookup("title")
	if f == nil {
		t.Fatal("no --title flag")
	}
	if err := cmd.Flags().Set("title", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Changed = false; _ = f.Value.Set("") })
	if err := emptyFlag(cmd); err == nil || !strings.Contains(err.Error(), "--title") {
		t.Errorf("emptyFlag = %v", err)
	}
}

// --resume reads the resumed session's title under the flock, and
// --title on resume renames it.
func TestResumeReadsTheTitle(t *testing.T) {
	dir := sessionsDir(t)
	lg, err := openSessionLog(dir, "", "/proj", "m", "global", "v0.0.0-test", "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = lg.Log(session.KindMessage, llm.Message{Role: llm.RoleUser, Content: "hello"})
	_ = lg.Log(session.KindTitle, session.TitleRecord{Title: "kept\x1b]0;x\a", Source: session.TitleAuto})
	id := lg.ID()
	_ = lg.Close()

	t.Setenv(session.EnvVar, "")
	sess := newLiveSession()
	sess.stderr = &strings.Builder{}
	sess.version = "v0.0.0-test"
	sess.projectDir = "/proj"
	sess.cfg = &config.Config{}
	sess.cfg.Uses.Main = backend.Use{Purpose: backend.Main, Model: "m", Own: true,
		Profile: backend.Profile{Name: "gemini", Kind: backend.Vertex, Location: "global"}}
	cl := &cleanups{}
	defer cl.run()
	if _, err := openTranscript(sess, cl, runFlags{resume: id}); err != nil {
		t.Fatal(err)
	}
	if got := sess.title.Get(); got != "kept]0;x" {
		t.Errorf("resumed title = %q", got)
	}
	if _, err := sess.title.Set("renamed", session.TitleFlag); err != nil {
		t.Fatal(err)
	}
	if got, _ := session.LastTitle(sess.sessionPath); got != "renamed" {
		t.Errorf("the transcript's title after --title on resume = %q", got)
	}
}

func TestListingShowsTheTitle(t *testing.T) {
	dir := t.TempDir()
	titled := seed(t, dir, "/proj", "m", llm.Message{Role: llm.RoleUser, Content: "first message"})
	plain := seed(t, dir, "/proj", "m", llm.Message{Role: llm.RoleUser, Content: "untitled one"})
	metas, _, err := session.List(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range metas {
		if m.ID == titled {
			lg, err := session.Reopen(dir, "/proj", m.ID)
			if err != nil {
				t.Fatal(err)
			}
			_ = lg.Log(session.KindTitle, session.TitleRecord{Title: "the parser fix", Source: session.TitleManual})
			_ = lg.Close()
		}
	}
	var errOut strings.Builder
	titles := sessionTrails(metas, &errOut)
	var b strings.Builder
	writeSessions(&b, metas, titles, false)
	out := b.String()
	if !strings.Contains(out, "the parser fix") || strings.Contains(out, "first message") {
		t.Errorf("the titled session's row:\n%s", out)
	}
	if !strings.Contains(out, "untitled one") || !strings.Contains(out, session.Short(plain)) {
		t.Errorf("the untitled session's row:\n%s", out)
	}
	if errOut.Len() != 0 {
		t.Errorf("warnings: %s", errOut.String())
	}
}

func TestSlashCompletesTitle(t *testing.T) {
	got := slashCompletions(nil)("/tit")
	if len(got) != 1 || got[0] != "/title" {
		t.Errorf("completions = %v", got)
	}
}

// /clear resets the title only once a new transcript is open: the two
// ways where none could be opened continue in the same transcript, and
// keep its title (design §26.3). Pinned on the source, since /clear runs
// only inside an assembled session.
func TestClearResetsTheTitleOnlyWithANewTranscript(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "live.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var body []ast.Stmt
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "clear" && fn.Recv != nil {
			body = fn.Body.List
		}
	}
	if body == nil {
		t.Fatal("no liveSession.clear")
	}
	mentionsTitle := func(n ast.Node) bool {
		found := false
		ast.Inspect(n, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && s.Sel.Name == "title" {
				found = true
			}
			return !found
		})
		return found
	}
	opened, resets := false, 0
	for _, st := range body {
		if a, ok := st.(*ast.AssignStmt); ok && len(a.Lhs) == 2 {
			if id, ok := a.Lhs[0].(*ast.Ident); ok && id.Name == "newLog" {
				opened = true
				continue
			}
		}
		if is, ok := st.(*ast.IfStmt); ok {
			if mentionsTitle(is) {
				t.Errorf("%s: the title is touched on a way that may keep the old transcript", fset.Position(is.Pos()))
			}
			continue
		}
		if mentionsTitle(st) {
			if !opened {
				t.Errorf("%s: the title is reset before the new transcript is opened", fset.Position(st.Pos()))
			}
			call, ok := st.(*ast.ExprStmt)
			if !ok {
				t.Errorf("%s: not a call to Reset", fset.Position(st.Pos()))
				continue
			}
			c := call.X.(*ast.CallExpr)
			if sel, ok := c.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Reset" || len(c.Args) != 1 {
				t.Errorf("%s: not Reset(newLog)", fset.Position(st.Pos()))
			} else if id, ok := c.Args[0].(*ast.Ident); !ok || id.Name != "newLog" {
				t.Errorf("%s: Reset is not given the new transcript", fset.Position(st.Pos()))
			}
			resets++
		}
	}
	if resets != 1 {
		t.Errorf("Reset is called %d times in clear, want 1", resets)
	}
}
