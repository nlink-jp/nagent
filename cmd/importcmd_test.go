package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runImportArgs runs `nagent import …` through the root command with
// the home and the state root in a temporary directory.
func runImportArgs(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("NAGENT_STATE_DIR", filepath.Join(home, "nstate"))
	t.Setenv("GEMAGENT_STATE_DIR", "")
	t.Setenv("LAGENT_STATE_DIR", "")
	// cobra keeps a flag's value from one Execute to the next.
	flagImportDryRun, flagImportProject = false, false
	t.Cleanup(func() { flagImportDryRun, flagImportProject = false, false })
	buf := &bytes.Buffer{}
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs(append([]string{"import"}, args...))
	err := rootCmd.Execute()
	return buf.String(), err
}

// The command: a dry run lists and writes nothing, the real run writes,
// and a runtime it does not know is an error.
func TestImportCommand(t *testing.T) {
	home := t.TempDir()
	src := filepath.Join(home, ".config", "lagent")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "config.toml"), []byte("[llm]\nmodel = \"m\"\n\n[model]\ncontext_window = 8192\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(home, ".config", "nagent", "config.toml")
	out, err := runImportArgs(t, home, "lagent", "--dry-run")
	if err != nil || !strings.Contains(out, "dry run, nothing written") || !strings.Contains(out, "convert") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if _, err := os.Stat(dst); err == nil {
		t.Fatal("the dry run wrote config.toml")
	}
	out, err = runImportArgs(t, home, "lagent")
	if err != nil || !strings.Contains(out, "done: 1 item(s) written") {
		t.Fatalf("run: %v\n%s", err, out)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
	// import.done reached the local log, as counts (design §6.3).
	logs, _ := filepath.Glob(filepath.Join(home, "nstate", "telemetry", "*.jsonl"))
	if len(logs) != 1 {
		t.Fatalf("telemetry files = %v", logs)
	}
	data, _ := os.ReadFile(logs[0])
	if !strings.Contains(string(data), `"event":"import.done"`) || !strings.Contains(string(data), `"from":"lagent"`) || !strings.Contains(string(data), `"convert":1`) {
		t.Errorf("import.done = %s", data)
	}
	if _, err := runImportArgs(t, home, "claude"); err == nil {
		t.Error("an unknown runtime was accepted")
	}
	if _, err := runImportArgs(t, home); err == nil {
		t.Error("an import with nothing named was accepted")
	}
}

// --project works on the current directory.
func TestImportProjectCommand(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".lagent.toml"), []byte("[mcp]\nexclude = [\"x\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	out, err := runImportArgs(t, home, "--project")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(project, ".nagent.toml")); err != nil {
		t.Fatalf("no .nagent.toml:\n%s", out)
	}
}
