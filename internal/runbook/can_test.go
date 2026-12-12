package runbook

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// canEnv is the fixture's env with every tool a can word names built in.
func (f *fixture) canEnv() Env {
	env := f.env()
	for _, w := range canWords {
		for _, t := range w.Tools {
			env.Builtins[t] = true
		}
	}
	delete(env.Requires, "search")
	env.ReadOnlyRefused = map[string]bool{"write_file": true, "edit_file": true, "web_search": true, "web_fetch": true}
	return env
}

func (f *fixture) loadCan() (*Set, error) { return Load(f.set, f.canEnv()) }

func (f *fixture) mustLoadCan() *Set {
	f.t.Helper()
	set, err := f.loadCan()
	if err != nil {
		f.t.Fatal(err)
	}
	return set
}

func (f *fixture) canProblem(substr string) {
	f.t.Helper()
	_, err := f.loadCan()
	if err == nil || !strings.Contains(err.Error(), substr) {
		f.t.Fatalf("want a problem with %q, got %v", substr, err)
	}
}

// taskWith is a task runbook whose declaration of what it may do is decl.
func taskWith(decl string) string {
	return head(
		`kind = "task"`, `description = "label"`, `project = "PROJ"`, decl,
		"[limits]", `max_awake = "20m"`,
		"[budget]", "tokens_per_run = 2000",
		"[done]", `criteria = "labelled"`,
	)
}

func discoveryWith(decl string) string {
	return head(
		`kind = "discovery"`, `description = "find"`, `project = "PROJ"`, decl, `feeds = ["label"]`,
		"[trigger]", `every = "30m"`, "[limits]", `max_awake = "10m"`,
		"[budget]", "tokens_per_run = 1000",
	)
}

func quoted(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// Each word turns into its tools and its lane.
func TestCanWordsResolve(t *testing.T) {
	for _, w := range canWords {
		t.Run(w.Word, func(t *testing.T) {
			f := newFixture(t)
			f.write("label.md", taskWith(`can = ["`+w.Word+`"]`))
			rb, _ := f.mustLoadCan().Find("label")
			want := append([]string(nil), w.Tools...)
			sort.Strings(want)
			if !reflect.DeepEqual(rb.Tools, want) {
				t.Fatalf("tools %v, want %v", rb.Tools, want)
			}
			if rb.ShellLane != w.ShellLane {
				t.Fatalf("lane %q, want %q", rb.ShellLane, w.ShellLane)
			}
		})
	}
}

// A runbook written with can and one naming the same tools in tools
// load to the same tools and lane (A.4, G13).
func TestCanAndToolsLoadAlike(t *testing.T) {
	read, _ := canWord(CanReadProject)
	byTools := append(append([]string(nil), read.Tools...), ShellTool)
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project", "run_commands"]`))
	g := newFixture(t)
	g.write("label.md", taskWith(`tools = `+quoted(byTools)))
	a, _ := f.mustLoadCan().Find("label")
	b, _ := g.mustLoadCan().Find("label")
	if !reflect.DeepEqual(a.Tools, b.Tools) || a.ShellLane != b.ShellLane || a.ShellLane != LaneWrite {
		t.Fatalf("can %v %q, tools %v %q", a.Tools, a.ShellLane, b.Tools, b.ShellLane)
	}
}

func TestCanLanes(t *testing.T) {
	cases := []struct {
		decl, lane string
	}{
		{`can = ["run_read_commands"]`, LaneRead},
		{`can = ["run_commands"]`, LaneWrite},
		{`can = ["run_read_commands", "run_commands"]`, LaneWrite},
		{"can = [\"run_read_commands\"]\ntools = [\"shell_exec\"]", LaneWrite},
		{`can = ["read_project"]`, ""},
	}
	for _, tc := range cases {
		f := newFixture(t)
		f.write("label.md", taskWith(tc.decl))
		rb, _ := f.mustLoadCan().Find("label")
		if rb.ShellLane != tc.lane {
			t.Errorf("%s: lane %q, want %q", tc.decl, rb.ShellLane, tc.lane)
		}
	}
}

func TestCanRefusals(t *testing.T) {
	for _, w := range []string{CanEditProject, CanRunCommands, CanSearchWeb, CanFetchWeb} {
		f := newFixture(t)
		f.write("find.md", discoveryWith(`can = ["`+w+`"]`))
		f.write("label.md", taskWith(`can = ["read_project"]`))
		f.canProblem(`can "` + w + `" is refused`)
	}
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_everything"]`))
	f.canProblem(`"read_everything" is not one of read_project`)
	g := newFixture(t)
	g.write("label.md", taskWith(`can = ["read_project", "read_project"]`))
	g.canProblem(`can lists "read_project" twice`)
}

// A discovery may run read-only commands, and its shell is held to the
// read lane even when it names shell_exec itself (step 2's rule).
func TestCanDiscoveryShell(t *testing.T) {
	for _, decl := range []string{`can = ["read_project", "run_read_commands"]`, `tools = ["read_file", "shell_exec"]`} {
		f := newFixture(t)
		f.write("find.md", discoveryWith(decl))
		f.write("label.md", taskWith(`can = ["read_project"]`))
		rb, _ := f.mustLoadCan().Find("find")
		if rb.ShellLane != LaneRead {
			t.Errorf("%s: lane %q", decl, rb.ShellLane)
		}
	}
}

// can and tools may overlap; a tool is given once.
func TestCanOverlapsTools(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith("can = [\"read_project\"]\ntools = [\"read_file\", \"mcp__gh__issue_read\"]"))
	rb, _ := f.mustLoadCan().Find("label")
	n := 0
	for _, x := range rb.Tools {
		if x == "read_file" {
			n++
		}
	}
	if n != 1 || !contains(rb.Tools, "mcp__gh__issue_read") || !contains(rb.Tools, "agentic_file_search") {
		t.Fatalf("tools %v", rb.Tools)
	}
}

// A tool a resolved tool needs must be there, wherever it came from.
func TestCanRequiresOverResolved(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`tools = ["search"]`))
	env := f.canEnv()
	env.Builtins["search"] = true
	env.Requires = map[string][]string{"search": {"read_file", "list_tree"}}
	if _, err := Load(f.set, env); err == nil || !strings.Contains(err.Error(), "search uses read_file") {
		t.Fatalf("got %v", err)
	}
	f.write("label.md", taskWith("can = [\"read_project\"]\ntools = [\"search\"]"))
	if _, err := Load(f.set, env); err != nil {
		t.Fatal(err)
	}
}

// The fingerprint follows power, not only the bytes (§12.2a, G9, G4).
func TestFingerprintFollowsPower(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith("can = [\"read_project\"]\ntools = [\"mcp__gh__issue_read\"]"))
	env := f.canEnv()
	def := "global command=gh-mcp env GH_TOKEN=secret-value-1"
	env.MCPDefinition = func(project, server string) []byte {
		if server != "gh" || project != f.proj {
			t.Errorf("asked for %q in %q", server, project)
		}
		return []byte(def)
	}
	fp := func() (string, *Set) {
		t.Helper()
		set, err := Load(f.set, env)
		if err != nil {
			t.Fatal(err)
		}
		rb, _ := set.Find("label")
		return rb.Hash, set
	}
	first, set := fp()
	if len(first) != 64 {
		t.Fatalf("fingerprint %q", first)
	}
	if again, _ := fp(); again != first {
		t.Fatal("the same runbook gave two fingerprints")
	}
	if dump := fmt.Sprintf("%+v", *set); strings.Contains(dump, "secret-value-1") {
		t.Fatal("a definition's value is kept in the loaded set")
	}
	def = "project command=other-mcp env GH_TOKEN=secret-value-1"
	if changed, _ := fp(); changed == first {
		t.Fatal("a server replaced in .mcp.json left the fingerprint")
	}
	def = "global command=gh-mcp env GH_TOKEN=secret-value-1"
	// A change to the list in a later version, with the file unchanged.
	saved := canWords[0].Tools
	canWords[0].Tools = append(append([]string(nil), saved...), "write_file")
	listChanged, _ := fp()
	canWords[0].Tools = saved
	if listChanged == first {
		t.Fatal("a change to the can list left the fingerprint")
	}
	if back, _ := fp(); back != first {
		t.Fatal("restoring the list did not restore the fingerprint")
	}
	// A change of the shell's lane alone, with the file unchanged.
	f.write("label.md", taskWith("can = [\"read_project\", \"run_read_commands\"]\ntools = [\"mcp__gh__issue_read\"]"))
	readLane, _ := fp()
	i := indexOfWord(CanRunReadCommands)
	canWords[i].ShellLane = LaneWrite
	writeLane, _ := fp()
	canWords[i].ShellLane = LaneRead
	if readLane == writeLane {
		t.Fatal("a change of the shell's lane left the fingerprint")
	}
}

func indexOfWord(w string) int {
	for i, cw := range canWords {
		if cw.Word == w {
			return i
		}
	}
	panic(w)
}

// A set with only set.toml is valid; the set's own dot entries are
// neither read nor counted (§12.6, G12).
func TestLoadEmptySetAndDotEntries(t *testing.T) {
	f := newFixture(t)
	if err := os.Mkdir(filepath.Join(f.set, ".history"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(".lock", "")
	f.write(".draft.md", "not a runbook")
	set := f.mustLoadCan()
	if len(set.Runbooks) != 0 || set.Skipped != 0 || set.Fingerprint == "" {
		t.Fatalf("runbooks %d skipped %d fingerprint %q", len(set.Runbooks), set.Skipped, set.Fingerprint)
	}
}

func TestLoadEnabled(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	f.write("other.md", taskWith("can = [\"read_project\"]\nenabled = false"))
	set := f.mustLoadCan()
	label, _ := set.Find("label")
	other, _ := set.Find("other")
	if label.Disabled || !other.Disabled {
		t.Fatalf("label %v other %v", label.Disabled, other.Disabled)
	}
}

// The set's fingerprint follows set.toml and every runbook.
func TestSetFingerprint(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	first := f.mustLoadCan().Fingerprint
	f.write(SetFile, strings.Replace(setTOML, "50", "51", 1))
	budget := f.mustLoadCan().Fingerprint
	f.write(SetFile, setTOML)
	f.write("label.md", taskWith(`can = ["read_project", "use_skills"]`))
	changed := f.mustLoadCan().Fingerprint
	if first == budget || first == changed || budget == changed {
		t.Fatalf("fingerprints %s %s %s", first, budget, changed)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// A runbook naming an MCP server no definition names is refused
// (design §11.3): the child would start without it. Asked once per
// server, against the runbook's project; a file that cannot be read is
// refused too, since nothing can tell; no hook asks nothing.
func TestAnUndefinedMCPServerIsRefused(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith("can = [\"read_project\"]\ntools = [\"mcp__gh__issue_read\", \"mcp__gh__add_labels\", \"mcp__ghx__issue_read\"]"))
	env := f.canEnv()
	if _, err := Load(f.set, env); err != nil {
		t.Fatalf("without the hook the names are checked by form only: %v", err)
	}
	asked := map[string]int{}
	defined := map[string]bool{"gh": true}
	var readErr error
	env.MCPDefined = func(project, server string) (bool, error) {
		if project != f.proj {
			t.Errorf("asked about %q in %q", server, project)
		}
		asked[server]++
		return defined[server], readErr
	}
	_, err := Load(f.set, env)
	if err == nil || !strings.Contains(err.Error(), `no MCP server "ghx" is defined`) || strings.Contains(err.Error(), `"gh" is`) {
		t.Fatalf("an undefined server was not refused alone: %v", err)
	}
	if asked["gh"] != 1 || asked["ghx"] != 1 {
		t.Fatalf("each server is asked once: %v", asked)
	}
	defined["ghx"] = true
	if _, err := Load(f.set, env); err != nil {
		t.Fatalf("defined servers were refused: %v", err)
	}
	readErr = fmt.Errorf("parse mcp.json: bad")
	defined = map[string]bool{}
	if _, err := Load(f.set, env); err == nil || !strings.Contains(err.Error(), `cannot tell whether the MCP server "gh" is defined: parse mcp.json: bad`) {
		t.Fatalf("an unreadable list passed: %v", err)
	}
}

func TestUnusableTools(t *testing.T) {
	vertex := func(use string) UseDest { return UseDest{Use: use, Kind: "vertex"} }
	openai := func(use string) UseDest { return UseDest{Use: use, Kind: "openai"} }
	web := []string{"read_file", "web_search", "web_fetch"}
	for _, c := range []struct {
		name  string
		tools []string
		dests []UseDest
		want  []string
	}{
		{"all vertex", web, []UseDest{vertex("main"), vertex("summary")}, nil},
		{"all openai", web, []UseDest{openai("main"), openai("summary")}, []string{"web_search:main:search_web", "web_fetch:summary:fetch_web"}},
		{"main alone on vertex", web, []UseDest{vertex("main"), openai("summary")}, []string{"web_fetch:summary:fetch_web"}},
		{"summary alone on vertex", web, []UseDest{openai("main"), vertex("summary")}, []string{"web_search:main:search_web"}},
		{"no web tools", []string{"read_file"}, []UseDest{openai("main"), openai("summary")}, nil},
		{"destinations unknown", web, nil, nil},
	} {
		var got []string
		for _, u := range UnusableTools(Runbook{Tools: c.tools, Dests: c.dests}) {
			got = append(got, u.Tool+":"+u.Use+":"+u.Word)
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	// Each word named is the can word that brings the tool.
	for _, u := range webNeeds {
		found := false
		for _, w := range CanWords() {
			if w.Word == u.Word && slices.Contains(w.Tools, u.Tool) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is not brought by the word %s", u.Tool, u.Word)
		}
	}
}
