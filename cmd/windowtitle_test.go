package cmd

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/session"
)

// termLog keeps what the window title writes.
type termLog struct {
	mu  sync.Mutex
	out []string
}

func (l *termLog) write(s string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.out = append(l.out, s)
	return nil
}

func (l *termLog) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.out, "")
}

func TestWindowTitleSavesOnceThenWrites(t *testing.T) {
	var l termLog
	w := newWindowTitle(l.write)
	w.Show("one")
	w.Show("two")
	want := "\x1b[22;0t" + "\x1b]0;one\a" + "\x1b]0;two\a"
	if got := l.all(); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// The end: an empty title, then the restore, in that order (measured,
// design §26.2) — and only when something was saved.
func TestWindowTitleRestore(t *testing.T) {
	var l termLog
	w := newWindowTitle(l.write)
	w.Show("one")
	w.Restore()
	if got, want := l.all(), "\x1b[22;0t\x1b]0;one\a"+"\x1b]0;\a\x1b[23;0t"; got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
	// After the end, a late title writes nothing over the restore.
	w.Show("late")
	w.Restore()
	if got := l.all(); strings.Contains(got, "late") || strings.Count(got, "\x1b[23;0t") != 1 {
		t.Errorf("after Restore: %q", got)
	}
}

func TestWindowTitleWithNothingSavedWritesNothing(t *testing.T) {
	var l termLog
	w := newWindowTitle(l.write)
	w.Show("")
	w.Restore()
	if got := l.all(); got != "" {
		t.Errorf("wrote %q with nothing saved", got)
	}
}

// /clear's empty title gives the window back its title, and the next
// title saves again (design §26.8; verification finding 14).
func TestWindowTitleAcrossClear(t *testing.T) {
	var l termLog
	w := newWindowTitle(l.write)
	w.Show("old")
	w.Show("")
	w.Show("new")
	w.Restore()
	want := "\x1b[22;0t\x1b]0;old\a" + "\x1b]0;\a\x1b[23;0t" + "\x1b[22;0t\x1b]0;new\a" + "\x1b]0;\a\x1b[23;0t"
	if got := l.all(); got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// From a model's answer to the OSC body: nothing that drives a terminal
// gets through (design §26.11). The title is tidied where it is born,
// and the window title adds nothing of its own.
func TestWindowTitleCarriesNoControlsFromTheModel(t *testing.T) {
	hostile := "evil\x1b]0;owned\a\x1b[2J\x9c\u202e\nmore\x07"
	b := &titleBackend{answer: hostile}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var l termLog
	w := newWindowTitle(l.write)
	h := &sessionTitle{}
	h.attach(&titleRecords{})
	h.bind(ctx, w.Show)
	gen, gctx, _ := h.begin()
	titleRun{backend: b, title: h, tally: newUsageTally()}.run(gctx, gen, "q", "a")
	out := l.all()
	body, ok := strings.CutPrefix(out, "\x1b[22;0t\x1b]0;")
	if !ok || !strings.HasSuffix(body, "\a") {
		t.Fatalf("wrote %q", out)
	}
	body = strings.TrimSuffix(body, "\a")
	if body == "" {
		t.Fatal("no title was written")
	}
	for _, r := range body {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '\u202e' {
			t.Fatalf("the OSC body holds %U: %q", r, body)
		}
	}
	// And from a hand-edited transcript, the same.
	var l2 termLog
	w2 := newWindowTitle(l2.write)
	h2 := &sessionTitle{}
	h2.load(session.NormalizeTitle(hostile))
	w2.Show(h2.Get())
	for _, r := range strings.TrimSuffix(strings.TrimPrefix(l2.all(), "\x1b[22;0t\x1b]0;"), "\a") {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '\u202e' {
			t.Errorf("a read-back title wrote %U: %q", r, l2.all())
		}
	}
}

// Only the TUI builds the window title: the plain REPL and -p write none
// (design §26.8). Pinned on the source, where the writer is made.
func TestOnlyTheTUIWritesTheWindowTitle(t *testing.T) {
	names, src := cmdSources(t)
	fset := token.NewFileSet()
	var in []string
	for _, name := range names {
		f, err := parser.ParseFile(fset, name, src[name], 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "newWindowTitle" {
						in = append(in, fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	if len(in) != 1 || in[0] != "runTUI" {
		t.Errorf("newWindowTitle is called from %v, want runTUI alone", in)
	}
}

// A change of title reaches the window and the footer through the one
// callback the TUI binds.
func TestTitleChangeReachesTheWindow(t *testing.T) {
	var l termLog
	w := newWindowTitle(l.write)
	h := &sessionTitle{}
	h.bind(t.Context(), w.Show)
	_, _ = h.Set("by hand", session.TitleManual)
	h.Reset(nil)
	if got, want := l.all(), "\x1b[22;0t\x1b]0;by hand\a"+"\x1b]0;\a\x1b[23;0t"; got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// paneTitle is the title the session's tmux pane holds: OSC 0 sets it.
func (r *tuiRun) paneTitle() string {
	out, _ := exec.Command("tmux", "-L", r.sock, "display-message", "-p", "-t", "s", "#{pane_title}").Output()
	return strings.TrimSpace(string(out))
}

func (r *tuiRun) waitPaneTitle(want func(string) bool, timeout time.Duration) (string, bool) {
	deadline := time.Now().Add(timeout)
	got := r.paneTitle()
	for time.Now().Before(deadline) {
		if got = r.paneTitle(); want(got) {
			return got, true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return got, false
}

// The whole TUI under tmux: --title shows in the footer and in the pane's
// title, /title changes both, and at the end the pane has its title back.
func TestWindowTitleInTheTUI(t *testing.T) {
	// The base configuration ends in [tui]: the key lands there.
	e := newCharEnvWith(t, "window_title = true\n")
	r := startTUI(t, e, []scriptTurn{{Text: "Hello."}}, "--no-sandbox", "--title", "parser fix")
	before := "parser fix"
	if !r.waitFor("parser fix · ", 5*time.Second) {
		t.Fatalf("the footer does not show the title:\n%s", r.screen())
	}
	if got, ok := r.waitPaneTitle(func(s string) bool { return s == before }, 5*time.Second); !ok {
		t.Fatalf("pane title = %q, want %q", got, before)
	}
	r.typeLine("/title release prep")
	if !r.waitFor("release prep · ", 5*time.Second) {
		t.Fatalf("the footer did not follow /title:\n%s", r.screen())
	}
	if got, ok := r.waitPaneTitle(func(s string) bool { return s == "release prep" }, 5*time.Second); !ok {
		t.Fatalf("pane title after /title = %q", got)
	}
	r.typeLine("/quit")
	if !r.waitExit(10 * time.Second) {
		t.Fatalf("the session did not end:\n%s", r.screen())
	}
	if got, ok := r.waitPaneTitle(func(s string) bool { return s != "release prep" && s != before }, 5*time.Second); !ok {
		t.Errorf("the pane kept the session's title after the end: %q", got)
	}
}

// Off (the default), the window title is never written.
func TestWindowTitleOffByDefault(t *testing.T) {
	e := newCharEnv(t)
	r := startTUI(t, e, []scriptTurn{{Text: "Hello."}}, "--no-sandbox", "--title", "parser fix")
	if !r.waitFor("parser fix · ", 5*time.Second) {
		t.Fatalf("the footer does not show the title:\n%s", r.screen())
	}
	if got := r.paneTitle(); got == "parser fix" {
		t.Errorf("the window title was written with window_title off")
	}
}

// The restore is the statement right after prog.Run, under no condition
// but that the window title is on: an error from Run — a signal, a panic
// Bubble Tea recovered — restores too (design §26.8).
func TestWindowTitleRestoresWhateverEndedTheProgram(t *testing.T) {
	_, src := cmdSources(t)
	f, err := parser.ParseFile(token.NewFileSet(), "frontends.go", src["frontends.go"], 0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runTUI" {
			continue
		}
		for i, st := range fn.Body.List {
			as, ok := st.(*ast.AssignStmt)
			if !ok || len(as.Rhs) != 1 {
				continue
			}
			call, ok := as.Rhs[0].(*ast.CallExpr)
			if !ok {
				continue
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Run" {
				continue
			}
			found = true
			if i+1 >= len(fn.Body.List) {
				t.Fatal("nothing follows prog.Run")
			}
			ifs, ok := fn.Body.List[i+1].(*ast.IfStmt)
			if !ok || ifs.Else != nil || len(ifs.Body.List) != 1 {
				t.Fatalf("the statement after prog.Run is not the restore")
			}
			cond, ok := ifs.Cond.(*ast.BinaryExpr)
			if !ok || cond.Op != token.NEQ || cond.X.(*ast.Ident).Name != "win" {
				t.Fatalf("the restore is under a condition other than win != nil")
			}
			es, ok := ifs.Body.List[0].(*ast.ExprStmt)
			c, ok2 := es.X.(*ast.CallExpr)
			if !ok || !ok2 || c.Fun.(*ast.SelectorExpr).Sel.Name != "Restore" {
				t.Fatalf("the statement after prog.Run does not call Restore")
			}
		}
	}
	if !found {
		t.Fatal("prog.Run not found in runTUI")
	}
}
