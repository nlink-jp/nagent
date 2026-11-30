package cmd

import (
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/memory"
)

// From lagent 8c9ad65 cmd/memory_test.go (design B-cmd-20): /remember
// saves a project memory by default and a global one with the keyword;
// /forget removes; /memory lists what is on disk and names /forget; the
// fact keeps the operator's spacing.
func TestMemorySlashCommands(t *testing.T) {
	base, project := t.TempDir(), t.TempDir()
	if _, _, handled := memorySlash("/skills", base, project); handled {
		t.Fatal("an unrelated command was handled")
	}
	if _, _, handled := memorySlash("/memory", base, project); handled {
		t.Fatal("/memory is slashOutput's")
	}
	out, isErr, handled := memorySlash("/remember staging-host The staging   host is quokka-7", base, project)
	if !handled || isErr || !strings.Contains(out, `remembered project memory "staging-host"`) {
		t.Fatalf("remember: %q err=%v handled=%v", out, isErr, handled)
	}
	out, isErr, _ = memorySlash("/remember global lang The user writes in Japanese", base, project)
	if isErr || !strings.Contains(out, `remembered global memory "lang"`) {
		t.Fatalf("remember global: %q err=%v", out, isErr)
	}
	mems, _ := memory.Load(base, project, memory.DefaultLimits())
	if len(mems) != 2 || mems[0].Scope != memory.ScopeGlobal || mems[1].Content != "The staging   host is quokka-7" {
		t.Fatalf("stored: %+v", mems)
	}
	out, isErr, _ = memorySlash("/remember staging-host The staging host is quokka-8", base, project)
	if isErr || !strings.Contains(out, "updated project memory") {
		t.Fatalf("update: %q err=%v", out, isErr)
	}
	listing := memoryListing(base, project)
	for _, want := range []string{"[project] staging-host", "[global]  lang", "quokka-8", "/forget", "/clear"} {
		if !strings.Contains(listing, want) {
			t.Errorf("listing missing %q:\n%s", want, listing)
		}
	}
	if out, isErr, _ := memorySlash("/forget staging-host", base, project); isErr || !strings.Contains(out, "forgot project memory") {
		t.Fatalf("forget: %q err=%v", out, isErr)
	}
	if _, isErr, _ := memorySlash("/forget staging-host", base, project); !isErr {
		t.Error("forgetting a missing memory must be an error")
	}
	for _, bad := range []string{"/remember", "/remember onlyname", "/forget", "/forget a b", "/remember Bad-Name fact"} {
		if _, isErr, handled := memorySlash(bad, base, project); !handled || !isErr {
			t.Errorf("%q: handled=%v isErr=%v, want a usage error", bad, handled, isErr)
		}
	}
	if out, isErr, handled := memorySlash("/remember x y", "", project); !handled || !isErr || !strings.Contains(out, "disabled") {
		t.Errorf("memory off: %q %v %v", out, isErr, handled)
	}
}

// /clear re-reads the memories into the system prompt (design B-cmd-20):
// a fact /remember saved mid-session is recalled by the next
// conversation.
func TestClearReloadsTheMemories(t *testing.T) {
	sess := &liveSession{projectContent: &projectContent{memBase: t.TempDir()}}
	sess.projectDir = t.TempDir()
	sess.reloadMemory()
	if strings.Contains(sess.memorySection, "quokka") {
		t.Fatal("a memory before it was saved")
	}
	if _, isErr, _ := memorySlash("/remember staging-host The staging host is quokka-7", sess.memBase, sess.projectDir); isErr {
		t.Fatal("remember failed")
	}
	sess.reloadMemory()
	if !strings.Contains(sess.memorySection, "quokka-7") {
		t.Errorf("section after the reload = %q", sess.memorySection)
	}
	off := &liveSession{projectContent: &projectContent{memorySection: "kept"}}
	off.reloadMemory()
	if off.memorySection != "kept" {
		t.Error("memory off changed the section")
	}
}
