package runbook

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const setTOML = "[budget]\ndaily_tokens = 1000000\ndaily_runs = 50\n"

func head(lines ...string) string {
	return "+++\n" + strings.Join(lines, "\n") + "\n+++\nDo the work.\n"
}

func discovery(extra ...string) string {
	return head(append([]string{
		`kind = "discovery"`, `description = "find"`, `project = "PROJ"`,
		`tools = ["read_file", "mcp__gh__issue_read"]`, `feeds = ["label"]`,
		"[trigger]", `every = "30m"`, "[limits]", `max_awake = "10m"`,
		"[budget]", "tokens_per_run = 1000",
	}, extra...)...)
}

func task(extra ...string) string {
	return head(append([]string{
		`kind = "task"`, `description = "label"`, `project = "PROJ"`,
		`tools = ["read_file", "write_file", "mcp__gh__*"]`,
		"[limits]", `max_awake = "20m"`, "max_attempts = 2",
		"[budget]", "tokens_per_run = 2000",
		"[done]", `criteria = "labelled"`,
	}, extra...)...)
}

func idle(extra ...string) string {
	return head(append([]string{
		`kind = "idle"`, `description = "tidy"`, `project = "PROJ"`,
		`tools = ["list_tree"]`,
		"[trigger]", `idle_after = "15m"`, "[limits]", `max_awake = "5m"`,
		"[budget]", "tokens_per_run = 500",
	}, extra...)...)
}

type fixture struct {
	t    *testing.T
	root string
	set  string
	proj string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, set: filepath.Join(root, "runbooks"), proj: filepath.Join(root, "proj")}
	for _, d := range []string{f.set, f.proj} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.write(SetFile, setTOML)
	return f
}

func (f *fixture) write(name, text string) {
	f.t.Helper()
	text = strings.ReplaceAll(text, "PROJ", f.proj)
	if err := os.WriteFile(filepath.Join(f.set, name), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) env() Env {
	return Env{
		Builtins:        map[string]bool{"read_file": true, "write_file": true, "list_tree": true, "shell_exec": true, "ask_user": true, "search": true},
		Requires:        map[string][]string{"search": {"read_file", "list_tree"}},
		Waiting:         map[string]bool{"ask_user": true, "request_directory": true},
		ReadOnlyRefused: map[string]bool{"write_file": true},
		DefaultMaxTurns: 50,
		ParseCron: func(s string) error {
			if len(strings.Fields(s)) != 5 {
				return errors.New("not five fields")
			}
			return nil
		},
		SharedRoots: []string{},
		RefuseRoot: func(p string, write bool) (string, error) {
			return filepath.EvalSymlinks(p)
		},
	}
}

func (f *fixture) load() (*Set, error) { return Load(f.set, f.env()) }

func (f *fixture) problems() []string {
	f.t.Helper()
	_, err := f.load()
	var inv *Invalid
	if !errors.As(err, &inv) {
		f.t.Fatalf("want an invalid set, got %v", err)
	}
	return inv.Problems
}

func (f *fixture) wantProblem(substr string) {
	f.t.Helper()
	for _, p := range f.problems() {
		if strings.Contains(p, substr) {
			return
		}
	}
	f.t.Fatalf("no problem mentions %q: %q", substr, f.problems())
}

func TestLoadValidSet(t *testing.T) {
	f := newFixture(t)
	f.write("find.md", discovery())
	f.write("label.md", task())
	f.write("tidy.md", idle())
	f.write("notes.txt", "ignored")
	set, err := f.load()
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Runbooks) != 3 || set.Skipped != 1 {
		t.Fatalf("runbooks %d skipped %d", len(set.Runbooks), set.Skipped)
	}
	if set.Decl.Budget.DailyTokens != 1000000 || set.Decl.Budget.DailyRuns != 50 {
		t.Fatalf("set decl %+v", set.Decl)
	}
	find, _ := set.Find("find")
	if find.Every != 30*time.Minute || !find.CatchUp || find.MaxTasks != DefaultMaxTasks || find.Awake != 10*time.Minute || find.MaxTurns != 50 || find.Project != f.proj {
		t.Fatalf("find %+v", find)
	}
	if !find.Timed() || find.Body != "Do the work." || len(find.Hash) != 64 {
		t.Fatalf("find body/hash %q %q", find.Body, find.Hash)
	}
	label, _ := set.Find("label")
	if label.Attempts != 2 || label.Timed() {
		t.Fatalf("label %+v", label)
	}
	tidy, _ := set.Find("tidy")
	if tidy.Idle != 15*time.Minute || tidy.Attempts != 1 {
		t.Fatalf("tidy %+v", tidy)
	}
}

// Every check of design §11.3, one per row: a set with that one fault
// is invalid and says so.
func TestLoadRefusesEachFault(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no kind", map[string]string{"t.md": head(`description = "d"`, `project = "PROJ"`, `tools = ["read_file"]`)}, "kind is required"},
		{"unknown kind", map[string]string{"t.md": strings.Replace(task(), `kind = "task"`, `kind = "chore"`, 1)}, `kind "chore"`},
		{"no description", map[string]string{"label.md": strings.Replace(task(), `description = "label"`, `description = " "`, 1)}, "description is required"},
		{"no project", map[string]string{"label.md": strings.Replace(task(), `project = "PROJ"`, ``, 1)}, "project is required"},
		{"a relative project", map[string]string{"label.md": strings.Replace(task(), `project = "PROJ"`, `project = "."`, 1)}, `project: "." is not an absolute path`},
		{"a relative directory", map[string]string{"label.md": strings.Replace(task(), `[limits]`, "read_dirs = [\"docs\"]\n[limits]", 1)}, `read_dirs: "docs" is not an absolute path`},
		{"no tools", map[string]string{"label.md": strings.Replace(task(), `tools = ["read_file", "write_file", "mcp__gh__*"]`, `tools = []`, 1)}, "tools is required"},
		{"misspelt builtin", map[string]string{"label.md": strings.Replace(task(), `"write_file"`, `"write_files"`, 1)}, `"write_files" is not a built-in`},
		{"waiting tool", map[string]string{"label.md": strings.Replace(task(), `"write_file"`, `"ask_user"`, 1)}, "cannot run in the worker's child"},
		{"a write in a discovery", map[string]string{"find.md": strings.Replace(discovery(), `"read_file", `, `"read_file", "write_file", `, 1), "label.md": task()}, "runs read-only, where write_file is refused"},
		{"implicit tool declared", map[string]string{"label.md": strings.Replace(task(), `"write_file"`, `"report_result"`, 1)}, "without being declared"},
		{"duplicate tool", map[string]string{"label.md": strings.Replace(task(), `"write_file"`, `"read_file"`, 1)}, "listed twice"},
		{"bad mcp shape", map[string]string{"label.md": strings.Replace(task(), `"mcp__gh__*"`, `"mcp__gh"`, 1)}, "is not mcp__"},
		{"bare star", map[string]string{"label.md": strings.Replace(task(), `"mcp__gh__*"`, `"*"`, 1)}, `"*" is not a built-in`},
		{"discovery mcp wildcard", map[string]string{"find.md": strings.Replace(discovery(), "mcp__gh__issue_read", "mcp__gh__*", 1), "label.md": task()}, "one by one"},
		{"cron and every", map[string]string{"find.md": discovery(), "label.md": task("[trigger]", `cron = "0 * * * *"`, `every = "1h"`)}, "not both"},
		{"bad cron", map[string]string{"find.md": strings.Replace(discovery(), `every = "30m"`, `cron = "0 * *"`, 1), "label.md": task()}, "[trigger].cron"},
		{"every too short", map[string]string{"find.md": strings.Replace(discovery(), `"30m"`, `"30s"`, 1), "label.md": task()}, "at least 1m"},
		{"every not a duration", map[string]string{"find.md": strings.Replace(discovery(), `"30m"`, `"often"`, 1), "label.md": task()}, "[trigger].every"},
		{"discovery untimed", map[string]string{"find.md": strings.Replace(discovery(), `every = "30m"`, ``, 1), "label.md": task()}, "needs [trigger].cron, every or external = true"},
		{"min_interval without external", map[string]string{"label.md": task("[trigger]", `min_interval = "10m"`)}, "min_interval needs external = true"},
		{"external without min_interval", map[string]string{"label.md": task("[trigger]", "external = true")}, "needs [trigger].min_interval"},
		{"min_interval too short", map[string]string{"label.md": task("[trigger]", "external = true", `min_interval = "30s"`)}, "min_interval must be 1m0s to 24h0m0s"},
		{"min_interval too long", map[string]string{"label.md": task("[trigger]", "external = true", `min_interval = "25h"`)}, "min_interval must be 1m0s to 24h0m0s"},
		{"min_interval not a duration", map[string]string{"label.md": task("[trigger]", "external = true", `min_interval = "often"`)}, "[trigger].min_interval"},
		{"external on idle", map[string]string{"tidy.md": strings.Replace(idle(), `idle_after = "15m"`, `idle_after = "15m"`+"\nexternal = true\n"+`min_interval = "10m"`, 1)}, "not from outside (external)"},
		{"catch_up untimed", map[string]string{"label.md": task("[trigger]", "catch_up = false")}, "catch_up needs"},
		{"idle with cron", map[string]string{"tidy.md": strings.Replace(idle(), `idle_after = "15m"`, `idle_after = "15m"`+"\n"+`cron = "0 * * * *"`, 1)}, "started by idleness"},
		{"idle without idle_after", map[string]string{"tidy.md": strings.Replace(idle(), `idle_after = "15m"`, ``, 1)}, "needs [trigger].idle_after"},
		{"idle_after too short", map[string]string{"tidy.md": strings.Replace(idle(), `"15m"`, `"10s"`, 1)}, "at least 1m"},
		{"idle_after on task", map[string]string{"label.md": task("[trigger]", `idle_after = "5m"`)}, "idle_after is for idle"},
		{"no max_awake", map[string]string{"label.md": strings.Replace(task(), `max_awake = "20m"`, ``, 1)}, "max_awake is required"},
		{"max_awake too long", map[string]string{"label.md": strings.Replace(task(), `"20m"`, `"5h"`, 1)}, "max_awake must be"},
		{"max_awake too short", map[string]string{"label.md": strings.Replace(task(), `"20m"`, `"30s"`, 1)}, "max_awake must be"},
		{"max_turns zero", map[string]string{"label.md": strings.Replace(task(), "max_attempts = 2", "max_attempts = 2\nmax_turns = 0", 1)}, "max_turns must be positive"},
		{"max_attempts on discovery", map[string]string{"find.md": strings.Replace(discovery(), `max_awake = "10m"`, `max_awake = "10m"`+"\nmax_attempts = 2", 1), "label.md": task()}, "max_attempts is for task"},
		{"max_attempts too many", map[string]string{"label.md": strings.Replace(task(), "max_attempts = 2", "max_attempts = 6", 1)}, "max_attempts must be 1 to"},
		{"no budget", map[string]string{"label.md": strings.Replace(task(), "tokens_per_run = 2000", "", 1)}, "tokens_per_run must be"},
		{"zero budget", map[string]string{"label.md": strings.Replace(task(), "tokens_per_run = 2000", "tokens_per_run = 0", 1)}, "tokens_per_run must be"},
		{"discovery without feeds", map[string]string{"find.md": strings.Replace(discovery(), `feeds = ["label"]`, ``, 1), "label.md": task()}, "must list feeds"},
		{"feeds unknown", map[string]string{"find.md": strings.Replace(discovery(), `["label"]`, `["nope"]`, 1), "label.md": task()}, `"nope", which the set does not have`},
		{"feeds an idle runbook", map[string]string{"find.md": strings.Replace(discovery(), `["label"]`, `["tidy"]`, 1), "tidy.md": idle()}, "not a task"},
		{"feeds on a task", map[string]string{"label.md": strings.Replace(task(), `[limits]`, `feeds = ["label"]`+"\n[limits]", 1)}, "feeds and max_tasks are for discovery"},
		{"max_tasks too many", map[string]string{"find.md": strings.Replace(discovery(), `feeds = ["label"]`, `feeds = ["label"]`+"\nmax_tasks = 101", 1), "label.md": task()}, "max_tasks must be"},
		{"max_tasks zero", map[string]string{"find.md": strings.Replace(discovery(), `feeds = ["label"]`, `feeds = ["label"]`+"\nmax_tasks = 0", 1), "label.md": task()}, "max_tasks must be"},
		{"task without done", map[string]string{"label.md": strings.Replace(task(), `criteria = "labelled"`, ``, 1)}, "must declare [done].criteria"},
		{"done on discovery", map[string]string{"find.md": discovery("[done]", `criteria = "x"`), "label.md": task()}, "[done] is for task"},
		{"unknown key", map[string]string{"label.md": strings.Replace(task(), `[limits]`, `colour = "red"`+"\n[limits]", 1)}, "colour"},
		{"empty body", map[string]string{"label.md": strings.Replace(task(), "Do the work.\n", "", 1)}, "body (the instructions) is empty"},
		{"no opening line", map[string]string{"label.md": "kind = \"task\"\n"}, `must open with a "+++" line`},
		{"no closing line", map[string]string{"label.md": "+++\nkind = \"task\"\n"}, `no closing "+++"`},
		{"bad name", map[string]string{"Label.md": task()}, "may hold only lowercase"},
		{"neither can nor tools", map[string]string{"label.md": strings.Replace(task(), `tools = ["read_file", "write_file", "mcp__gh__*"]`, ``, 1)}, "can or tools is required"},
		{"a tool that brings others", map[string]string{"label.md": strings.Replace(task(), `"write_file"`, `"search"`, 1)}, "search uses list_tree inside it"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			for n, text := range tc.files {
				f.write(n, text)
			}
			f.wantProblem(tc.want)
		})
	}
}

func TestLoadNeedsTheDailyBudget(t *testing.T) {
	for name, text := range map[string]string{
		"no set.toml":       "",
		"no daily_runs":     "[budget]\ndaily_tokens = 10\n",
		"no daily_tokens":   "[budget]\ndaily_runs = 10\n",
		"zero daily_tokens": "[budget]\ndaily_tokens = 0\ndaily_runs = 1\n",
		"zero daily_runs":   "[budget]\ndaily_tokens = 10\ndaily_runs = 0\n",
		"unknown key":       setTOML + "colour = 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.write("label.md", task())
			if text == "" {
				if err := os.Remove(filepath.Join(f.set, SetFile)); err != nil {
					t.Fatal(err)
				}
			} else {
				f.write(SetFile, text)
			}
			if _, err := f.load(); err == nil {
				t.Fatal("a set without a well-formed daily budget loaded")
			}
		})
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", strings.Replace(strings.Replace(task(), "tokens_per_run = 2000", "", 1), `"20m"`, `"9h"`, 1))
	if got := len(f.problems()); got != 2 {
		t.Fatalf("want 2 problems, got %d: %q", got, f.problems())
	}
}

func TestLoadRefusesTamperableFiles(t *testing.T) {
	t.Run("symlinked runbook", func(t *testing.T) {
		f := newFixture(t)
		target := filepath.Join(f.root, "elsewhere.md")
		if err := os.WriteFile(target, []byte(strings.ReplaceAll(task(), "PROJ", f.proj)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(f.set, "label.md")); err != nil {
			t.Fatal(err)
		}
		f.wantProblem("symbolic link")
	})
	t.Run("group-writable runbook", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", task())
		if err := os.Chmod(filepath.Join(f.set, "label.md"), 0o620); err != nil {
			t.Fatal(err)
		}
		f.wantProblem("writable by group or others")
	})
	t.Run("world-writable directory", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", task())
		if err := os.Chmod(f.set, 0o702); err != nil {
			t.Fatal(err)
		}
		f.wantProblem("writable by group or others")
	})
	t.Run("not owned", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", task())
		env := f.env()
		env.UID = os.Getuid() + 1
		_, err := Load(f.set, env)
		if err == nil || !strings.Contains(err.Error(), "not owned by you") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("oversized", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", task()+strings.Repeat("x", MaxRunbookBytes))
		f.wantProblem("larger than")
	})
	t.Run("not utf-8", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", task()+"\xff")
		f.wantProblem("not UTF-8")
	})
	t.Run("a fifo", func(t *testing.T) {
		f := newFixture(t)
		if err := mkfifo(filepath.Join(f.set, "label.md")); err != nil {
			t.Skip(err)
		}
		f.wantProblem("not a regular file")
	})
	t.Run("too many runbooks", func(t *testing.T) {
		f := newFixture(t)
		for i := 0; i <= MaxRunbooks; i++ {
			f.write(fmt.Sprintf("t%02d.md", i), task())
		}
		f.wantProblem("at most 64")
	})
}

// F6: a set where a child could write it is refused.
func TestLoadRefusesAWritableSet(t *testing.T) {
	t.Run("inside a shared root", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", task())
		env := f.env()
		env.SharedRoots = []string{f.root}
		_, err := Load(f.set, env)
		if err == nil || !strings.Contains(err.Error(), "every sandboxed command may write") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("inside a runbook's project", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", strings.ReplaceAll(task(), `project = "PROJ"`, `project = "`+f.root+`"`))
		f.wantProblem("could rewrite its own instructions")
	})
	t.Run("inside a runbook's add_dirs", func(t *testing.T) {
		f := newFixture(t)
		f.write("label.md", strings.Replace(task(), `[limits]`, `add_dirs = ["`+f.root+`"]`+"\n[limits]", 1))
		f.wantProblem("could rewrite its own instructions")
	})
}

// F6: the real RefuseRoot keeps the state directory out of a project,
// which today's project check (broadRoot) would not.
func TestLoadProjectHoldingTheStateDirIsRefused(t *testing.T) {
	f := newFixture(t)
	state := filepath.Join(f.proj, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	f.write("label.md", task())
	env := f.env()
	env.RefuseRoot = nil
	env.SharedRoots = []string{}
	env.StateDir = state
	_, err := Load(f.set, env)
	if err == nil || !strings.Contains(err.Error(), "state directory") {
		t.Fatalf("got %v", err)
	}
}

func TestSplitHead(t *testing.T) {
	for _, tc := range []struct{ in, head, body string }{
		{"+++\na = 1\n+++\nbody\n", "a = 1\n", "body"},
		{"+++\r\na = 1\r\n+++\r\nbody\r\n", "a = 1\n", "body"},
		{"+++\n+++\nbody", "", "body"},
		{"+++\na = 1\n+++", "a = 1\n", ""},
	} {
		h, b, err := SplitHead([]byte(tc.in))
		if err != nil || h != tc.head || b != tc.body {
			t.Fatalf("%q: %q %q %v", tc.in, h, b, err)
		}
	}
}

func mkfifo(p string) error { return syscall.Mkfifo(p, 0o600) }

// A set reached by a spelling in another case is judged on the kernel's
// name, so it is still found inside a project that can write it (the
// default volume folds case; review of c8c0a30).
func TestLoadJudgesTheSetOnItsKernelName(t *testing.T) {
	f := newFixture(t)
	box := filepath.Join(f.root, "Box")
	set := filepath.Join(box, "runbooks")
	if err := os.MkdirAll(set, 0o700); err != nil {
		t.Fatal(err)
	}
	f.set = set
	f.write(SetFile, setTOML)
	f.write("label.md", strings.ReplaceAll(task(), `project = "PROJ"`, `project = "`+box+`"`))
	other := filepath.Join(f.root, "BOX", "runbooks")
	if _, err := os.Stat(other); err != nil {
		t.Skip("this volume is case-sensitive")
	}
	_, err := Load(other, f.env())
	if err == nil || !strings.Contains(err.Error(), "could rewrite its own instructions") {
		t.Fatalf("got %v", err)
	}
}

// With the real RefuseRoot, Env.Protected reaches it: a task's add_dirs
// inside one of nagent's places is a fault of the set (design §12.7;
// pre-release review of v0.3.2, #5).
func TestRunbookRootsKeepOffTheProtectedPlaces(t *testing.T) {
	// Outside TMPDIR, which RefuseRoot refuses as a root (TMPDIR goes to
	// a fresh directory beside it for the test), and not in the real
	// home, so a test killed before its cleanup leaves nothing there.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, shared := range []string{"/private/tmp", "/private/var/tmp"} {
		if base == shared || strings.HasPrefix(base, shared+"/") {
			t.Fatalf("the test's temporary directory %s lies in the shared %s, which the sandbox treats as scratch: run the tests with TMPDIR set to a per-user directory", base, shared)
		}
	}
	if err := os.Mkdir(filepath.Join(base, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(base, "tmp"))
	base = filepath.Join(base, "roots")
	if err := os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: base, set: filepath.Join(base, "runbooks"), proj: filepath.Join(base, "proj")}
	guarded := filepath.Join(base, "guarded")
	for _, d := range []string{f.set, f.proj, filepath.Join(guarded, "sub")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.write(SetFile, setTOML)
	f.write("label.md", strings.Replace(task(), `[limits]`, `add_dirs = ["`+filepath.Join(guarded, "sub")+`"]`+"\n[limits]", 1))
	env := f.env()
	env.RefuseRoot = nil
	env.Home = filepath.Join(filepath.Dir(base), "home") // read only, beside the roots
	env.Protected = []string{guarded}
	_, err = Load(f.set, env)
	if err == nil || !strings.Contains(err.Error(), "nagent protects") {
		t.Errorf("Load = %v, want the add_dirs inside a protected place refused", err)
	}
	env.Protected = nil
	if _, err := Load(f.set, env); err != nil {
		t.Errorf("without places the set must load: %v", err)
	}
}
