package importer

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
)

const projectToml = "[approval.tools]\nshell_exec = \"never\"\n\n[mcp]\nexclude = [\"obsidian\"]\n"

// The project's older file becomes .nagent.toml, which loads, and the
// older file is left as it was (design §4.4).
func TestProjectImportCopiesTheOlderFile(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, ".gem-agent.toml"), projectToml)
	p, err := BuildProject(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, p)
	pc, err := config.LoadProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if pc.Approval.Tools["shell_exec"] != "never" || len(pc.MCP.Exclude) != 1 {
		t.Errorf("project config = %+v", pc)
	}
	if read(t, filepath.Join(dir, ".gem-agent.toml")) != projectToml {
		t.Error("the older file changed")
	}
	if out := rendered(p, false); !strings.Contains(out, "asks whether to trust it") {
		t.Errorf("the list does not say the next start asks:\n%s", out)
	}
}

func TestProjectImportLeavesAnExistingNagentFile(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, ".lagent.toml"), projectToml)
	put(t, filepath.Join(dir, ".nagent.toml"), "# mine\n")
	p, err := BuildProject(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, p)
	if read(t, filepath.Join(dir, ".nagent.toml")) != "# mine\n" || p.Writes() != 0 {
		t.Error(".nagent.toml was replaced")
	}
}

// Both older files: the operator names one; named, that one is copied.
func TestProjectImportWithBothFilesNeedsAName(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, ".gem-agent.toml"), projectToml)
	put(t, filepath.Join(dir, ".lagent.toml"), "[mcp]\nexclude = [\"x\"]\n")
	if _, err := BuildProject(dir, "", ""); err == nil || !strings.Contains(err.Error(), "name the one") {
		t.Fatalf("err = %v", err)
	}
	p, err := BuildProject(dir, Lagent, "")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, p)
	if read(t, filepath.Join(dir, ".nagent.toml")) != "[mcp]\nexclude = [\"x\"]\n" {
		t.Error("the named file was not the one copied")
	}
}

// What nagent would not load is not written, and a link out of the
// project is not read: the file comes from a checked-out repository.
func TestProjectImportRefusesWhatNagentWouldNotLoad(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, ".gem-agent.toml"), "[model]\nname = \"x\"\n")
	p, err := BuildProject(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, p)
	if present(filepath.Join(dir, ".nagent.toml")) {
		t.Error("an unloadable file was written")
	}
	if out := rendered(p, false); !strings.Contains(out, "would not load") {
		t.Errorf("no reason listed:\n%s", out)
	}

	dir2 := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere.toml")
	put(t, outside, projectToml)
	if err := os.Symlink(outside, filepath.Join(dir2, ".lagent.toml")); err != nil {
		t.Fatal(err)
	}
	p, err = BuildProject(dir2, "", "")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, p)
	if present(filepath.Join(dir2, ".nagent.toml")) {
		t.Error("a link leaving the project was followed")
	}
}

// The startup line: there when an older file is and .nagent.toml is not.
func TestProjectNotice(t *testing.T) {
	dir := t.TempDir()
	if n := ProjectNotice(dir); n != "" {
		t.Errorf("empty project: %q", n)
	}
	put(t, filepath.Join(dir, ".lagent.toml"), projectToml)
	if n := ProjectNotice(dir); !strings.Contains(n, ".lagent.toml") || !strings.Contains(n, "nagent import --project") {
		t.Errorf("notice = %q", n)
	}
	put(t, filepath.Join(dir, ".gem-agent.toml"), projectToml)
	if n := ProjectNotice(dir); !strings.Contains(n, ".gem-agent.toml and .lagent.toml") {
		t.Errorf("notice = %q", n)
	}
	put(t, filepath.Join(dir, ".nagent.toml"), projectToml)
	if n := ProjectNotice(dir); n != "" {
		t.Errorf("with .nagent.toml: %q", n)
	}
}

// A FIFO under the project file's name is refused at once, not opened
// and waited on (pre-release review).
func TestProjectImportRefusesAFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, ".gem-agent.toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan *Plan, 1)
	go func() {
		p, _ := BuildProject(dir, "", "")
		done <- p
	}()
	select {
	case p := <-done:
		if out := rendered(p, false); !strings.Contains(out, "not a regular file") {
			t.Errorf("the FIFO is not refused by name:\n%s", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the import waited on the FIFO")
	}
}

// With both older files, the notice names the command that works.
func TestTheNoticeForBothFilesNamesAWorkingCommand(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, ".gem-agent.toml"), projectToml)
	put(t, filepath.Join(dir, ".lagent.toml"), projectToml)
	if n := ProjectNotice(dir); !strings.Contains(n, "`nagent import --project gem-agent` (or `lagent`) copies one") {
		t.Errorf("notice = %q", n)
	}
}

// A link inside the project is followed as before; the root still
// refuses one that leaves it (pre-release review, second pass).
func TestProjectImportFollowsALinkInsideTheProject(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "shared.toml"), projectToml)
	if err := os.Symlink("shared.toml", filepath.Join(dir, ".gem-agent.toml")); err != nil {
		t.Fatal(err)
	}
	p, err := BuildProject(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	apply(t, p)
	if read(t, filepath.Join(dir, ".nagent.toml")) != projectToml {
		t.Error("a link inside the project was refused")
	}
}
