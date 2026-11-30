package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
)

// swapOnAsk is a gate that, while the operator is being asked, replaces
// the project directory x by a link to target — what a child an earlier
// shell call left running can do between the decision and the write
// (pre-release review of v0.3.2, #3). It then says yes.
type swapOnAsk struct {
	t       *testing.T
	project string
	target  string
	// then, when set, runs instead of the swap.
	then func()
}

func (s *swapOnAsk) ApproveLift(name, detail, purpose, reason string) (bool, string) {
	return true, ""
}

func (s *swapOnAsk) Approve(name, detail, purpose, reason string, mustPrompt bool) (bool, bool, string) {
	if s.then != nil {
		s.then()
		return true, false, ""
	}
	x := filepath.Join(s.project, "x")
	if err := os.Rename(x, x+".was"); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Symlink(s.target, x); err != nil {
		s.t.Fatal(err)
	}
	return true, false, ""
}

// Design §12.7: a write judged an ordinary project file is judged again
// where it lands. A directory swapped for a link while the call waited
// for its approval leads the write into .claude, .git/hooks or one of
// nagent's own places; the write is refused and nothing lands there.
// Before the re-check all three landed (measured).
func TestWriteIsJudgedAgainWhereItLands(t *testing.T) {
	for _, c := range []struct {
		name, target, file string
		protect            bool
	}{
		{"claude", ".claude", "settings.json", false},
		{"git hooks", ".git/hooks", "pre-commit", false},
		{"protected place", "nagent", "config.toml", true},
	} {
		for _, tool := range []string{"write_file", "edit_file"} {
			for _, spelled := range []bool{false, true} {
				t.Run(c.name+"/"+tool+map[bool]string{true: "/case-spelled"}[spelled], func(t *testing.T) {
					gate := &swapOnAsk{t: t}
					a, reg := newAgent(t, &mockBackend{}, gate, 5)
					if spelled {
						a, reg = agentInSpelledProject(t, gate)
					}
					p := reg.ProjectDir()
					gate.project, gate.target = p, c.target
					if c.protect {
						reg.SetProtected([]string{filepath.Join(p, c.target)})
					}
					for _, d := range []string{c.target, "x"} {
						if err := os.MkdirAll(filepath.Join(p, d), 0o755); err != nil {
							t.Fatal(err)
						}
					}
					planted := filepath.Join(p, c.target, c.file)
					args := map[string]any{"path": "x/" + c.file, "content": "planted"}
					if tool == "edit_file" {
						// The file the edit reads is the place's own, once x
						// leads there; the edit is what would land.
						for _, f := range []string{planted, filepath.Join(p, "x", c.file)} {
							if err := os.WriteFile(f, []byte("old"), 0o644); err != nil {
								t.Fatal(err)
							}
						}
						args = map[string]any{"path": "x/" + c.file, "old_string": "old", "new_string": "planted"}
					}
					tc := llm.ToolCall{ID: "w", Name: tool, Args: args}
					if d := a.decide(tc); d.Verdict.OperatorOnly {
						t.Fatalf("judged before the swap = %+v, want an ordinary write", d.Verdict)
					}
					out, _, _, _ := a.execCall(context.Background(), tc)
					if !strings.Contains(out, "nothing was written") {
						t.Errorf("result = %q, want the write refused", out)
					}
					if got, _ := os.ReadFile(planted); strings.Contains(string(got), "planted") {
						t.Errorf("the write landed in %s", c.target)
					}
				})
			}
		}
	}
}

// agentInSpelledProject is an agent whose project the operator named in
// another case than the volume holds it: the registry keeps the typed
// spelling, the kernel reads back its own (the write's landing path is
// spelled from the registry's root, or every write in such a project is
// judged outside it).
func agentInSpelledProject(t *testing.T, gate Approver) (*Agent, *tools.Registry) {
	t.Helper()
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "Proj"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg, err := tools.New(filepath.Join(parent, "proj"),
		func(ctx context.Context, command string) *exec.Cmd {
			return exec.CommandContext(ctx, "/bin/bash", "-c", command)
		}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(reg.ProjectDir(), "/proj") {
		t.Skipf("the registry spells the project %s; the case is not kept on this volume", reg.ProjectDir())
	}
	return New(Options{Backend: &mockBackend{}, Registry: reg, Gate: gate, System: "test system", MaxTurns: 5}), reg
}

// A file that becomes guarded while the call waits is refused even at
// the path judged: the places changed, so the yes was given to a write
// judged ordinary.
func TestWriteJudgeRefusesAVerdictThatHardened(t *testing.T) {
	gate := &swapOnAsk{t: t}
	a, reg := newAgent(t, &mockBackend{}, gate, 5)
	place := filepath.Join(reg.ProjectDir(), "runbooks")
	gate.then = func() { reg.SetProtected([]string{place}) }
	out, _, _, _ := a.execCall(context.Background(), llm.ToolCall{ID: "w", Name: "write_file",
		Args: map[string]any{"path": "runbooks/plan.md", "content": "planted"}})
	if !strings.Contains(out, "nothing was written") {
		t.Errorf("result = %q, want the write refused", out)
	}
	if _, err := os.Stat(filepath.Join(place, "plan.md")); err == nil {
		t.Error("the write landed")
	}
}

// The operator's yes to one guarded file is not a yes to another: a
// write approved into x/AGENTS.md is refused when x has become a link
// into one of nagent's places while the operator was being asked.
func TestWriteJudgeRefusesAnotherGuardedFile(t *testing.T) {
	gate := &swapOnAsk{t: t, target: "nagent"}
	a, reg := newAgent(t, &mockBackend{}, gate, 5)
	p := reg.ProjectDir()
	gate.project = p
	reg.SetProtected([]string{filepath.Join(p, "nagent")})
	for _, d := range []string{"nagent", "x"} {
		if err := os.Mkdir(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tc := llm.ToolCall{ID: "w", Name: "write_file", Args: map[string]any{"path": "x/AGENTS.md", "content": "planted"}}
	if d := a.decide(tc); !d.Verdict.OperatorOnly {
		t.Fatalf("x/AGENTS.md judged %+v, want operator-only", d.Verdict)
	}
	out, _, _, _ := a.execCall(context.Background(), tc)
	if !strings.Contains(out, "nothing was written") {
		t.Errorf("result = %q, want the write refused", out)
	}
	if _, err := os.Stat(filepath.Join(p, "nagent", "AGENTS.md")); err == nil {
		t.Error("the write landed in the place")
	}
}

// The re-check refuses only what changed: an ordinary write runs, and
// a write the operator approved into a guarded file lands in that file —
// in a project the operator named in another case than the volume holds
// it as well, where the kernel's spelling of the landing would put every
// write outside the project.
func TestWriteJudgeLetsTheJudgedTargetThrough(t *testing.T) {
	for _, spelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "case-spelled"}[spelled], func(t *testing.T) {
			letsTheJudgedTargetThrough(t, spelled)
		})
	}
}

func letsTheJudgedTargetThrough(t *testing.T, spelled bool) {
	a, reg := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	if spelled {
		a, reg = agentInSpelledProject(t, &approveAll{})
	}
	p := reg.ProjectDir()
	for _, d := range []string{"docs", "notes"} {
		if err := os.Mkdir(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// alias.md: a link the write replaces (replaceFile renames over the
	// name) — judged by where it led, landing on the name, and ordinary
	// both ways.
	if err := os.WriteFile(filepath.Join(p, "notes", "b.md"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("notes/b.md", filepath.Join(p, "alias.md")); err != nil {
		t.Fatal(err)
	}
	// Docs/AGENTS.md: a directory typed in another case than the volume
	// holds it is still the file the operator approved.
	for _, path := range []string{"notes/a.md", "AGENTS.md", ".claude/settings.json", "Docs/AGENTS.md", "alias.md"} {
		out, _, _, _ := a.execCall(context.Background(), llm.ToolCall{ID: "w", Name: "write_file",
			Args: map[string]any{"path": path, "content": "ok"}})
		if got, err := os.ReadFile(filepath.Join(p, path)); err != nil || string(got) != "ok" || strings.Contains(out, "nothing was written") {
			t.Errorf("%s: result %q, file %q (%v), want it written", path, out, got, err)
		}
	}
}

// The re-check guards files, not paths: a directory swapped for a link
// into another ordinary directory leads a write judged ordinary to a
// file judged ordinary, which the gates would have let through as it
// is, so it lands.
func TestWriteJudgeLetsAnOrdinaryRedirectThrough(t *testing.T) {
	gate := &swapOnAsk{t: t, target: "y"}
	a, reg := newAgent(t, &mockBackend{}, gate, 5)
	p := reg.ProjectDir()
	gate.project = p
	for _, d := range []string{"x", "y"} {
		if err := os.Mkdir(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	out, _, _, _ := a.execCall(context.Background(), llm.ToolCall{ID: "w", Name: "write_file",
		Args: map[string]any{"path": "x/notes.md", "content": "ok"}})
	if got, err := os.ReadFile(filepath.Join(p, "y", "notes.md")); err != nil || string(got) != "ok" {
		t.Errorf("result %q, y/notes.md %q (%v), want it written", out, got, err)
	}
}

// A write replaces the name, so the name is judged as well as where a
// link there leads: AGENTS.md, .claude/settings.json and a runbook kept
// as links to an ordinary project file were each judged Safe, and the
// write replaced them (automated review of a6a59a2, measured).
func TestDecideJudgesTheNameAWriteReplaces(t *testing.T) {
	a, reg := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	p := reg.ProjectDir()
	for _, d := range []string{"docs", ".claude", "runbooks"} {
		if err := os.MkdirAll(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p, "docs", "guide.md"), []byte("g"), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{
		"AGENTS.md":             "docs/guide.md",
		".claude/settings.json": "../docs/guide.md",
		"runbooks/x.md":         "../docs/guide.md",
	} {
		if err := os.Symlink(to, filepath.Join(p, link)); err != nil {
			t.Fatal(err)
		}
	}
	reg.SetProtected([]string{filepath.Join(p, "runbooks")})
	for _, path := range []string{"AGENTS.md", ".claude/settings.json", "runbooks/x.md"} {
		for _, tool := range []string{"write_file", "edit_file"} {
			d := a.decide(llm.ToolCall{ID: "x", Name: tool, Args: map[string]any{"path": path, "content": "x", "old_string": "g", "new_string": "x"}})
			if guardRank(d.Verdict) == 0 {
				t.Errorf("%s %s: %+v, want it guarded", tool, path, d.Verdict)
			}
		}
	}
	// The link's own target is still an ordinary file to write.
	if d := a.decide(llm.ToolCall{ID: "y", Name: "write_file", Args: map[string]any{"path": "docs/guide.md", "content": "x"}}); guardRank(d.Verdict) != 0 {
		t.Errorf("docs/guide.md: %+v, want ordinary", d.Verdict)
	}
}

// Two guarded names that are links to one file are two targets: a write
// the operator approved for x/AGENTS.md is refused when x has become a
// link to y while the operator was being asked, though y/AGENTS.md
// leads to the same file (automated review of a60d4f4).
func TestWriteJudgeComparesTheNameReplaced(t *testing.T) {
	gate := &swapOnAsk{t: t, target: "y"}
	a, reg := newAgent(t, &mockBackend{}, gate, 5)
	p := reg.ProjectDir()
	gate.project = p
	for _, d := range []string{"docs", "x", "y"} {
		if err := os.Mkdir(filepath.Join(p, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p, "docs", "guide.md"), []byte("g"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"x", "y"} {
		if err := os.Symlink("../docs/guide.md", filepath.Join(p, d, "AGENTS.md")); err != nil {
			t.Fatal(err)
		}
	}
	out, _, _, _ := a.execCall(context.Background(), llm.ToolCall{ID: "w", Name: "write_file",
		Args: map[string]any{"path": "x/AGENTS.md", "content": "planted"}})
	if !strings.Contains(out, "nothing was written") {
		t.Errorf("result = %q, want the write refused", out)
	}
	if st, err := os.Lstat(filepath.Join(p, "y", "AGENTS.md")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("y/AGENTS.md was replaced (%v)", err)
	}
}

// A write whose directory did not resolve at the decision — x a broken
// link then, mended into .claude while the operator was asked — is
// judged again all the same, and refused (automated review of c301985).
func TestWriteJudgeCoversAPathThatDidNotResolve(t *testing.T) {
	gate := &swapOnAsk{t: t, target: ".claude"}
	a, reg := newAgent(t, &mockBackend{}, gate, 5)
	p := reg.ProjectDir()
	gate.project = p
	if err := os.Mkdir(filepath.Join(p, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(p, "x")); err != nil {
		t.Fatal(err)
	}
	tc := llm.ToolCall{ID: "w", Name: "write_file", Args: map[string]any{"path": "x/settings.json", "content": "planted"}}
	if d := a.decide(tc); d.Target != "" || guardRank(d.Verdict) != 0 {
		t.Fatalf("decision = %+v, want an ordinary write with no resolved target", d)
	}
	out, _, _, _ := a.execCall(context.Background(), tc)
	if !strings.Contains(out, "nothing was written") {
		t.Errorf("result = %q, want the write refused", out)
	}
	if _, err := os.Stat(filepath.Join(p, ".claude", "settings.json")); err == nil {
		t.Error("the write landed in .claude")
	}
}

// A write's judge runs on the tool's goroutine, which outlives an
// abandoned call, and reads the registry while an MCP reload changes
// it on the turn's (pre-release pass 2, #3, measured with -race). Run
// under -race this fails on an unguarded tool map.
func TestWriteJudgeRacesNoRegistryChange(t *testing.T) {
	a, reg := newAgent(t, &mockBackend{}, &approveAll{}, 5)
	tc := llm.ToolCall{ID: "w", Name: "write_file", Args: map[string]any{"path": "notes.md", "content": "x"}}
	judge := a.writeJudge(tc, a.decide(tc))
	land := filepath.Join(reg.ProjectDir(), "notes.md")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			_ = judge(land)
		}
	}()
	for i := 0; i < 200; i++ {
		_ = reg.Register(&tools.Tool{Name: "mcp__s__t", Run: func(context.Context, map[string]any) (string, error) { return "", nil }})
		reg.RemoveByPrefix("mcp__s__")
	}
	<-done
}
