package runbook

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func (f *fixture) confirmNow(name string) *Set {
	f.t.Helper()
	set, err := Load(f.set, f.canEnv())
	if err != nil {
		f.t.Fatal(err)
	}
	rb, _ := set.Find(name)
	out, err := Apply(f.set, f.canEnv(), Write{Want: map[string]string{name: rb.Hash}, Confirm: []string{name}})
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) mustLoad() *Set {
	f.t.Helper()
	set, err := Load(f.set, f.canEnv())
	if err != nil {
		f.t.Fatal(err)
	}
	return set
}

// .confirmed records what the operator confirmed; the set's fingerprint
// follows it, and Apply returns the fingerprint a fresh load gives
// (design §14.13.4, V9).
func TestConfirmations(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	f.write("tidy.md", idle())
	before := f.mustLoad()
	if len(before.Confirmed) != 0 || len(before.Unconfirmed()) != 2 {
		t.Fatalf("%+v", before.Confirmed)
	}
	got := f.confirmNow("label")
	fresh := f.mustLoad()
	rb, _ := fresh.Find("label")
	if !fresh.IsConfirmed(rb) || got.Fingerprint != fresh.Fingerprint || fresh.Fingerprint == before.Fingerprint {
		t.Fatalf("returned %s, fresh %s, before %s", got.Fingerprint, fresh.Fingerprint, before.Fingerprint)
	}
	c := fresh.Confirmed["label"]
	if c.Fingerprint != rb.Hash || c.Elements.File != RawHash(rb.Raw) || c.Elements.FingerprintVersion != FingerprintVersion || c.ConfirmedAt.IsZero() {
		t.Fatalf("%+v", c)
	}
	if u := fresh.Unconfirmed(); len(u) != 1 || u[0].Name != "tidy" {
		t.Fatalf("%+v", u)
	}
	if st, _ := os.Lstat(filepath.Join(f.set, ConfirmedFile)); st == nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v", st)
	}

	// A write that does not confirm leaves the record; a change to the
	// file makes the runbook unconfirmed again.
	next := f.text(strings.Replace(taskWith(`can = ["read_project"]`), "Do the work.", "Do the work well.", 1))
	out, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": next}}, Prev: map[string]string{"label": RawHash(rb.Raw)}})
	if err != nil {
		t.Fatal(err)
	}
	if nrb, _ := out.Find("label"); out.IsConfirmed(nrb) || out.Confirmed["label"].Fingerprint != rb.Hash || out.Fingerprint != f.mustLoad().Fingerprint {
		t.Fatal("a write without Confirm changed the record, or the fingerprints differ")
	}
	// What changed: the body.
	nrb, _ := out.Find("label")
	if ch := Changes(out.Confirmed["label"].Elements, nrb.Elements); len(ch) != 1 || ch[0].What != "body" {
		t.Fatalf("%+v", ch)
	}
	// Removing drops the name.
	out, err = Apply(f.set, f.canEnv(), Write{Overlay: Overlay{Runbooks: map[string][]byte{"label": nil}}, Prev: map[string]string{"label": RawHash(next)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.Confirmed["label"]; ok || out.Fingerprint != f.mustLoad().Fingerprint {
		t.Fatalf("%+v", out.Confirmed)
	}
	if _, ok := f.mustLoad().Confirmed["label"]; ok {
		t.Fatal("the removed runbook's confirmation stayed on disk")
	}
	// A budget change keeps the fingerprint a fresh load gives.
	f.confirmNow("tidy")
	out, err = Apply(f.set, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(2000, 9)}, PrevSet: RawHash([]byte(setTOML))})
	if err != nil {
		t.Fatal(err)
	}
	if fr := f.mustLoad(); out.Fingerprint != fr.Fingerprint || len(fr.Confirmed) != 1 {
		t.Fatalf("%s %s %+v", out.Fingerprint, fr.Fingerprint, fr.Confirmed)
	}
}

// Confirm needs the shown fingerprint, and refuses one that went stale.
func TestConfirmRefusesAStaleRender(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	if _, err := Apply(f.set, f.canEnv(), Write{Confirm: []string{"label"}}); err == nil {
		t.Fatal("confirmed without a shown fingerprint")
	}
	if _, err := Apply(f.set, f.canEnv(), Write{Want: map[string]string{"label": "stale"}, Confirm: []string{"label"}}); err == nil {
		t.Fatal("confirmed a stale render")
	}
	if _, err := os.Lstat(filepath.Join(f.set, ConfirmedFile)); err == nil {
		t.Fatal("a refused confirm wrote")
	}
}

// A file that does not decode counts as nothing and is rewritten; a link,
// another link to it, or a loose mode make the set invalid (V8).
func TestConfirmedFileFaults(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	p := filepath.Join(f.set, ConfirmedFile)
	for _, bad := range []string{"not json", `{"version": 9, "runbooks": {}}`, `{"version": 1, "runbooks": {}}` + strings.Repeat(" ", MaxConfirmedBytes)} {
		if err := os.WriteFile(p, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		set := f.mustLoad()
		if len(set.Confirmed) != 0 || set.ConfirmedNote == "" {
			t.Fatalf("%q: %+v %q", bad[:min(len(bad), 20)], set.Confirmed, set.ConfirmedNote)
		}
	}
	// Any write rewrites it, a budget change too.
	if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(1000, 6)}, PrevSet: RawHash([]byte(setTOML))}); err != nil {
		t.Fatal(err)
	}
	if set := f.mustLoad(); set.ConfirmedNote != "" {
		t.Fatalf("not rewritten: %q", set.ConfirmedNote)
	}
	f.confirmNow("label")
	if set := f.mustLoad(); set.ConfirmedNote != "" || len(set.Confirmed) != 1 {
		t.Fatalf("not recorded: %q", set.ConfirmedNote)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	f.mustLoad()
	for _, tc := range []struct {
		name  string
		setup func()
		undo  func()
		want  string
	}{
		{"loose", func() { _ = os.Chmod(p, 0o664) }, func() { _ = os.Chmod(p, 0o600) }, "writable by group"},
		{"hard link", func() { _ = os.Link(p, filepath.Join(f.root, "other")) }, func() { _ = os.Remove(filepath.Join(f.root, "other")) }, "more than one link"},
		{"symlink", func() {
			_ = os.Rename(p, filepath.Join(f.root, "real"))
			_ = os.Symlink(filepath.Join(f.root, "real"), p)
		}, func() { _ = os.Remove(p); _ = os.Rename(filepath.Join(f.root, "real"), p) }, "symbolic link"},
	} {
		tc.setup()
		if _, err := Load(f.set, f.canEnv()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if _, err := Apply(f.set, f.canEnv(), Write{Overlay: Overlay{SetTOML: SetTOML(1, 1)}, PrevSet: RawHash([]byte(setTOML))}); err == nil {
			t.Errorf("%s: Apply wrote over it", tc.name)
		}
		tc.undo()
	}
}

// Two confirmations at once are both kept: the record is read and
// written under the lock.
func TestConfirmationsAtOnce(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	f.write("tidy.md", idle())
	set := f.mustLoad()
	var wg sync.WaitGroup
	for _, n := range []string{"label", "tidy"} {
		rb, _ := set.Find(n)
		wg.Add(1)
		go func(n, h string) {
			defer wg.Done()
			if _, err := Apply(f.set, f.canEnv(), Write{Want: map[string]string{n: h}, Confirm: []string{n}, Now: time.Now()}); err != nil {
				t.Error(err)
			}
		}(n, rb.Hash)
	}
	wg.Wait()
	if got := f.mustLoad(); len(got.Unconfirmed()) != 0 {
		t.Fatalf("%+v", got.Confirmed)
	}
}

func TestChanges(t *testing.T) {
	was := Elements{FingerprintVersion: "1", ModelSet: "default", Dests: map[string]string{"main": "a"}, MCP: map[string]string{"gh": "x"}, Body: "b", File: "f"}
	now := Elements{FingerprintVersion: "2", ModelSet: "local", Dests: map[string]string{"main": "b"}, MCP: map[string]string{"gh": "y", "jira": "z"}, Body: "b", File: "g"}
	var got []string
	for _, c := range Changes(was, now) {
		got = append(got, c.What+":"+c.Key+":"+c.Was+">"+c.Now)
	}
	if strings.Join(got, ",") != "fingerprint_version::1>2,model_set::default>local,dest:main:a>b,mcp:gh:x>y,mcp:jira:>z" {
		t.Fatalf("%v", got)
	}
	if ch := Changes(Elements{File: "a", Body: "b"}, Elements{File: "c", Body: "b"}); len(ch) != 1 || ch[0].What != "file" {
		t.Fatalf("%+v", ch)
	}
	// The declaration is said beside the body, not folded into it
	// (pre-release pass 2, #4).
	if ch := Changes(Elements{Head: "h1", Body: "b1", File: "f1"}, Elements{Head: "h2", Body: "b2", File: "f2"}); len(ch) != 2 || ch[0].What != "head" || ch[1].What != "body" {
		t.Fatalf("%+v", ch)
	}
	// A compact entry on either side is compared by its digest.
	full := Elements{ModelSet: "a", Tools: []string{"x"}}
	full.Rest = restDigest(full)
	moved := Elements{ModelSet: "b", Tools: []string{"x"}}
	moved.Rest = restDigest(moved)
	compact := Elements{Rest: full.Rest, Compact: true}
	if ch := Changes(compact, moved); len(ch) != 1 || ch[0].What != "rest" {
		t.Fatalf("%+v", ch)
	}
	if ch := Changes(compact, full); len(ch) != 0 {
		t.Fatalf("%+v", ch)
	}
}

// A set's 64 runbooks, entries at their bound or past it, all stay
// confirmed: an entry past its bound as written is compact, and the file
// stays within its cap (design §14.13.4, pre-release pass 2, #1, where
// 51 ordinary runbooks passed the 64 KiB the file had and every
// confirmation was lost).
func TestConfirmedHoldsAFullSet(t *testing.T) {
	f := newFixture(t)
	env := f.canEnv()
	env.MCPDefinition = func(project, server string) []byte { return []byte(`{"command":"` + server + `"}`) }
	decl := func(servers int) string {
		var tools []string
		for i := 0; i < servers; i++ {
			tools = append(tools, fmt.Sprintf(`"mcp__server-with-a-long-name-%02d__*"`, i))
		}
		return "tools = [" + strings.Join(tools, ", ") + "]"
	}
	name := func(i int) string { return fmt.Sprintf("runbook-with-a-name-as-long-as-a-name-may-be-%019d", i) }
	if len(name(0)) != maxNameLen {
		t.Fatalf("%d", len(name(0)))
	}
	// Probe the bound one server at a time: an entry is never written
	// past it, and the largest one kept whole is near it.
	at, largest := 0, 0
	for n := 20; n <= 80; n++ {
		f.write(name(0)+".md", taskWith(decl(n)))
		set, err := Load(f.set, env)
		if err != nil {
			t.Fatal(err)
		}
		rb, _ := set.Find(name(0))
		// Measured as written, not through entryBytes, which is what is
		// under test.
		raw, err := encodeConfirmed(map[string]Confirmation{rb.Name: {Fingerprint: rb.Hash, ConfirmedAt: latest, Elements: rb.Elements}})
		if err != nil {
			t.Fatal(err)
		}
		size := len(raw)
		if size > MaxConfirmationBytes || rb.Elements.Rest == "" || rb.Elements.Head == "" {
			t.Fatalf("%d servers: %d bytes, %+v", n, size, rb.Elements)
		}
		if !rb.Elements.Compact {
			at, largest = n, size
		}
	}
	if at == 0 || at == 80 || largest < MaxConfirmationBytes-400 {
		t.Fatalf("kept whole up to %d servers, %d bytes", at, largest)
	}
	// One in four is past the bound; the rest are at it, which 64 KiB
	// could not hold.
	compact := func(i int) bool { return i%4 == 0 }
	want := map[string]string{}
	var names []string
	for i := 0; i < MaxRunbooks; i++ {
		servers := at
		if compact(i) {
			servers = 80
		}
		f.write(name(i)+".md", taskWith(decl(servers)))
		names = append(names, name(i))
	}
	set, err := Load(f.set, env)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range names {
		rb, _ := set.Find(n)
		want[n] = rb.Hash
		if rb.Elements.Compact != compact(i) || (len(rb.Elements.MCP) == 0) != compact(i) {
			t.Fatalf("%s: compact %v: %+v", n, compact(i), rb.Elements)
		}
	}
	if _, err := Apply(f.set, env, Write{Want: want, Confirm: names}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(f.set, ConfirmedFile))
	if err != nil || st.Size() > MaxConfirmedBytes || st.Size() <= 64<<10 {
		t.Fatalf("%v %v", st.Size(), err)
	}
	got, err := Load(f.set, env)
	if err != nil {
		t.Fatal(err)
	}
	if u := got.Unconfirmed(); len(u) != 0 || got.ConfirmedNote != "" {
		t.Fatalf("%d unconfirmed: %s", len(u), got.ConfirmedNote)
	}
}

// The digest a compact entry keeps moves with each element it stands for.
func TestRestDigestTakesEachElement(t *testing.T) {
	base := Elements{ModelSet: "a", Dests: map[string]string{"main": "x"}, Tools: []string{"t"}, ShellLane: "read", MCP: map[string]string{"s": "h"}}
	for name, e := range map[string]Elements{
		"model_set":  {ModelSet: "b", Dests: base.Dests, Tools: base.Tools, ShellLane: base.ShellLane, MCP: base.MCP},
		"dest":       {ModelSet: "a", Dests: map[string]string{"main": "y"}, Tools: base.Tools, ShellLane: base.ShellLane, MCP: base.MCP},
		"tools":      {ModelSet: "a", Dests: base.Dests, Tools: []string{"t", "u"}, ShellLane: base.ShellLane, MCP: base.MCP},
		"shell_lane": {ModelSet: "a", Dests: base.Dests, Tools: base.Tools, ShellLane: "write", MCP: base.MCP},
		"mcp":        {ModelSet: "a", Dests: base.Dests, Tools: base.Tools, ShellLane: base.ShellLane, MCP: map[string]string{"s": "i"}},
	} {
		if restDigest(e) == restDigest(base) {
			t.Errorf("%s does not move the digest", name)
		}
	}
}

// An ordinary runbook keeps every element, so what changed is said by
// name.
func TestAnOrdinaryEntryKeepsItsElements(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	rb, _ := f.mustLoad().Find("label")
	if e := rb.Elements; e.Compact || len(e.Tools) == 0 || e.Rest != restDigest(e) {
		t.Fatalf("%+v", e)
	}
	// The declaration's hash moves with the declaration and not with
	// the body; the body's the other way round.
	text := taskWith(`can = ["read_project"]`)
	f.write("label.md", strings.Replace(text, `max_awake = "20m"`, `max_awake = "25m"`, 1))
	moved, _ := f.mustLoad().Find("label")
	f.write("label.md", strings.Replace(text, "Do the work.", "Do other work.", 1))
	body, _ := f.mustLoad().Find("label")
	if moved.Elements.Head == rb.Elements.Head || moved.Elements.Body != rb.Elements.Body ||
		body.Elements.Head != rb.Elements.Head || body.Elements.Body == rb.Elements.Body {
		t.Fatalf("%+v\n%+v\n%+v", rb.Elements, moved.Elements, body.Elements)
	}
}

// Only runbook.Apply writes .confirmed: no other code of the tree names
// the file (design §14.13.4, V12). The worker and its children read the
// set through Load and never reach Apply.
func TestOnlyApplyWritesConfirmed(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"internal/runbook/confirm.go": true, "internal/runbook/store.go": true}
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "dist" || d.Name() == "docs") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if (strings.Contains(string(b), "ConfirmedFile") || strings.Contains(string(b), `".confirmed"`)) && !allowed[rel] {
			t.Errorf("%s names .confirmed", rel)
		}
		// Apply is reached only through the operator's plans (the TUI's
		// and the confirm command's), never from the worker or a child.
		if strings.Contains(string(b), "runbook.Apply(") && rel != "cmd/runbookops.go" {
			t.Errorf("%s calls runbook.Apply", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// And within the runbook package, only Apply writes it.
	b, _ := os.ReadFile("store.go")
	if n := strings.Count(string(b), "replace(root, ConfirmedFile"); n != 1 {
		t.Fatalf("%d writes of .confirmed in store.go", n)
	}
}

// A digest of elements without perspective destinations is the one
// v0.5.0 wrote (pre-release pass 1 of step 3, #11): a compact
// confirmation from then still compares.
func TestRestDigestKeepsTheEarlierForm(t *testing.T) {
	e := Elements{ModelSet: "a", Dests: map[string]string{"main": "x"}, Tools: []string{"t"}, ShellLane: "read", MCP: map[string]string{"s": "h"}}
	h := sha256.New()
	put := func(s string) { fmt.Fprintf(h, "%d:%s;", len(s), s) }
	put(e.ModelSet)
	put("main")
	put("x")
	put("tools")
	put("t")
	put(e.ShellLane)
	put("s")
	put("h")
	if restDigest(e) != hex.EncodeToString(h.Sum(nil)) {
		t.Fatal("the digest moved for elements without intake destinations")
	}
	e.Intake = map[string]string{"scope": "pro x"}
	if restDigest(e) == hex.EncodeToString(h.Sum(nil)) {
		t.Fatal("intake destinations do not move the digest")
	}
}
