package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"NAGENT_PROJECT", "NAGENT_LOCATION", "NAGENT_MODEL",
		"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION",
		"NAGENT_PROVIDER", "NAGENT_BASE_URL", "NAGENT_API_KEY", "NAGENT_LLM_TRACE", "NAGENT_REASONING_EFFORT"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

func TestLoadFileWithDefaults(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "example-model"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Profile.Project != "example-project" {
		t.Errorf("project = %q", cfg.Uses.Main.Profile.Project)
	}
	if cfg.Uses.Main.Profile.Location != "global" {
		t.Errorf("default location = %q, want global (the Gemini 3 default; single regions 404 it)", cfg.Uses.Main.Profile.Location)
	}
	if !cfg.Sandbox.Enabled {
		t.Error("sandbox should default to enabled")
	}
	if cfg.Agent.MaxTurns != 50 || cfg.Agent.ShellTimeoutSec != 120 {
		t.Errorf("agent defaults = %+v", cfg.Agent)
	}
	if !cfg.MCP.Enabled || cfg.MCP.CallTimeoutSec != 60 {
		t.Errorf("mcp defaults = %+v", cfg.MCP)
	}
	if cfg.Background.NoticeTurns != 20 {
		t.Errorf("background.notice_turns default = %d, want 20", cfg.Background.NoticeTurns)
	}
	if cfg.TUI.Theme != "auto" {
		t.Errorf("tui theme default = %q, want auto", cfg.TUI.Theme)
	}
}

// TestImagesSettingIsValidated: the enumeration decides whether escapes are
// written to the operator's terminal at all, and it was the only enumerated
// [tui] value with no test — a typo in the accepted set, or a later default
// branch that let anything through, would have failed nothing.
func TestImagesSettingIsValidated(t *testing.T) {
	for _, v := range []string{"auto", "off", "iterm", "kitty"} {
		clearEnv(t)
		path := writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[tui]\nimages = \""+v+"\"\n")
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("%q should be accepted: %v", v, err)
		}
		if cfg.TUI.Images != v {
			t.Errorf("%q loaded as %q", v, cfg.TUI.Images)
		}
	}
	clearEnv(t)
	path := writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[tui]\nimages = \"sixel\"\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "[tui].images") {
		t.Fatalf("an unsupported protocol should be rejected by name, got %v", err)
	}
	// The default is what a file that says nothing gets.
	clearEnv(t)
	path = writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TUI.Images != "auto" {
		t.Errorf("default images = %q, want auto", cfg.TUI.Images)
	}
}

// TestNotifySettingIsValidated: [tui].notify decides which bytes reach the
// operator's terminal when a dialog waits (gem-agent ADR-0104). The default is
// "bell", and the source of the value is tracked for /settings.
func TestNotifySettingIsValidated(t *testing.T) {
	for _, v := range []string{"bell", "osc9", "off"} {
		clearEnv(t)
		path := writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[tui]\nnotify = \""+v+"\"\n")
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("%q should be accepted: %v", v, err)
		}
		if cfg.TUI.Notify != v {
			t.Errorf("%q loaded as %q", v, cfg.TUI.Notify)
		}
		if cfg.Source("tui.notify") == FromDefault {
			t.Errorf("%q set in the file must not be reported as the default", v)
		}
	}
	clearEnv(t)
	path := writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[tui]\nnotify = \"osc777\"\n")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "[tui].notify") {
		t.Fatalf("an unsupported value should be rejected by name, got %v", err)
	}
	clearEnv(t)
	path = writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TUI.Notify != "bell" {
		t.Errorf("default notify = %q, want bell", cfg.TUI.Notify)
	}
	if cfg.Source("tui.notify") != FromDefault {
		t.Errorf("default notify source = %q, want %q", cfg.Source("tui.notify"), FromDefault)
	}
}

func TestInvalidThemeRejected(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "p"

[model.main]
name = "m"

[tui]
theme = "solarized"
`)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "[tui].theme") {
		t.Fatalf("invalid theme should be rejected, got %v", err)
	}
}

func TestEnvPrecedence(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "file-project"

[model.main]
name = "file-model"
`)
	// GOOGLE_CLOUD_* beats file.
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gcloud-project")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Profile.Project != "gcloud-project" {
		t.Errorf("GOOGLE_CLOUD_PROJECT should beat file: got %q", cfg.Uses.Main.Profile.Project)
	}

	// NAGENT_* beats GOOGLE_CLOUD_*.
	t.Setenv("NAGENT_PROJECT", "tool-project")
	t.Setenv("NAGENT_MODEL", "tool-model")
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Profile.Project != "tool-project" {
		t.Errorf("NAGENT_PROJECT should beat GOOGLE_CLOUD_PROJECT: got %q", cfg.Uses.Main.Profile.Project)
	}
	if cfg.Uses.Main.Model != "tool-model" {
		t.Errorf("NAGENT_MODEL should beat file: got %q", cfg.Uses.Main.Model)
	}
}

func TestMissingFileEnvOnly(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "env-project")
	t.Setenv("NAGENT_MODEL", "env-model")
	cfg, err := Load(filepath.Join(t.TempDir(), "nonexistent.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Profile.Project != "env-project" || cfg.Uses.Main.Model != "env-model" {
		t.Errorf("env-only config = %+v", cfg)
	}
}

func TestFlagOverrideBeatsEnv(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "env-project")
	t.Setenv("NAGENT_MODEL", "env-model")
	cfg, err := LoadWithOverrides(filepath.Join(t.TempDir(), "nonexistent.toml"), Overrides{Model: "flag-model"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Model != "flag-model" {
		t.Errorf("flag should beat env: got %q", cfg.Uses.Main.Model)
	}
}

// gem-agent ADR-0039 §5: --mcp on|off overrides [mcp].enabled at the top of the
// precedence, with flag provenance; anything else is a loud error.
func TestMCPFlagOverride(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "p")
	t.Setenv("NAGENT_MODEL", "m")
	path := filepath.Join(t.TempDir(), "nonexistent.toml")

	cfg, err := LoadWithOverrides(path, Overrides{MCP: "off"})
	if err != nil || cfg.MCP.Enabled {
		t.Errorf("--mcp off: enabled=%v err=%v", cfg != nil && cfg.MCP.Enabled, err)
	}
	if cfg.Source("mcp.enabled") != FromFlag {
		t.Errorf("provenance = %v, want flag", cfg.Source("mcp.enabled"))
	}
	cfg, err = LoadWithOverrides(path, Overrides{MCP: "on"})
	if err != nil || !cfg.MCP.Enabled {
		t.Errorf("--mcp on: err=%v", err)
	}
	if _, err = LoadWithOverrides(path, Overrides{MCP: "maybe"}); err == nil ||
		!strings.Contains(err.Error(), "--mcp") {
		t.Errorf("invalid --mcp value: %v", err)
	}
}

// --auto arms auto-approve with flag provenance; not passing it leaves
// the config value alone (the flag is one-way — gem-agent ADR-0053).
func TestAutoFlagOverride(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "p")
	t.Setenv("NAGENT_MODEL", "m")
	path := filepath.Join(t.TempDir(), "nonexistent.toml")

	cfg, err := LoadWithOverrides(path, Overrides{Auto: true})
	if err != nil || !cfg.Agent.AutoApprove {
		t.Errorf("--auto: auto_approve=%v err=%v", cfg != nil && cfg.Agent.AutoApprove, err)
	}
	if cfg.Source("agent.auto_approve") != FromFlag {
		t.Errorf("provenance = %v, want flag", cfg.Source("agent.auto_approve"))
	}
	cfg, err = LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.Agent.AutoApprove {
		t.Errorf("flag not given must leave the default: auto_approve=%v err=%v",
			cfg != nil && cfg.Agent.AutoApprove, err)
	}
	if cfg.Source("agent.auto_approve") == FromFlag {
		t.Error("flag provenance recorded without the flag")
	}
}

func TestUnknownKeyIsError(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "p"
locaton = "typo"

[model.main]
name = "m"
`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("unknown key should be a strict-decode error, got: %v", err)
	}
}

func TestMissingRequiredFields(t *testing.T) {
	clearEnv(t)
	_, err := Load(filepath.Join(t.TempDir(), "nonexistent.toml"))
	if err == nil {
		t.Fatal("missing project/model should be an error")
	}
	// With no profile at all, the error names both ways to make one.
	if !strings.Contains(err.Error(), "[backend.<name>]") || !strings.Contains(err.Error(), "NAGENT_PROJECT") {
		t.Errorf("error should name the profile table and NAGENT_PROJECT: %v", err)
	}
	// A profile without its project, and main without its model, are
	// each named.
	_, err = Load(writeConfig(t, "[backend.gemini]\nkind = \"vertex\"\n[model.main]\nname = \"m\"\n"))
	if err == nil || !strings.Contains(err.Error(), "[backend.gemini].project") {
		t.Errorf("missing project: %v", err)
	}
	_, err = Load(writeConfig(t, "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n"))
	if err == nil || !strings.Contains(err.Error(), "[model.main].name") {
		t.Errorf("missing model name: %v", err)
	}
}

func TestCompactThresholdIsRangeChecked(t *testing.T) {
	clearEnv(t)
	for _, pct := range []int{0, 5, 100, 200, -1} {
		path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "p"
[model.main]
name = "m"
[agent]
compact_at_pct = `+itoa(pct)+`
`)
		if _, err := Load(path); err == nil {
			t.Errorf("compact_at_pct = %d accepted; it must be a usable share of the window", pct)
		}
	}
	// 100 would fire only after the request that already failed; 80 is
	// the default and must load.
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "p"
[model.main]
name = "m"
[agent]
compact_at_pct = 90
auto_compact = false
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Agent.CompactAtPct != 90 || cfg.Agent.AutoCompact {
		t.Errorf("agent config = %+v", cfg.Agent)
	}
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func TestLoadProjectReadsApprovalPolicyOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ProjectFileName), []byte(`
[approval.tools]
"write_file" = "always"
"mcp__tor-exit-lookup__*" = "never"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Approval.Tools["write_file"] != "always" ||
		cfg.Approval.Tools["mcp__tor-exit-lookup__*"] != "never" {
		t.Errorf("tools = %v", cfg.Approval.Tools)
	}
}

// A project file must not be able to reach settings that belong to the
// operator — the model, credentials, the sandbox switch.
func TestProjectFileRejectsAnythingButPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ProjectFileName), []byte(`
[sandbox]
enabled = false

[approval.tools]
"write_file" = "always"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadProject(dir)
	if err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("a project file disabled the sandbox: err = %v", err)
	}
}

func TestLoadProjectMissingFileIsNotAnError(t *testing.T) {
	cfg, err := LoadProject(t.TempDir())
	if err != nil || len(cfg.Approval.Tools) != 0 {
		t.Errorf("LoadProject on a project with no file: %+v %v", cfg, err)
	}
}

func TestTrustedProjectsMatchesExactPaths(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "p"
[model.main]
name = "m"
[approval]
trusted_projects = ["/work/mine"]
[approval.tools]
"shell_exec" = "always"
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.TrustsProject("/work/mine") {
		t.Error("listed project not trusted")
	}
	// No prefix matching: /work/mine-evil must not inherit the trust of
	// /work/mine.
	for _, other := range []string{"/work/mine-evil", "/work/mine/sub", "/work", ""} {
		if cfg.TrustsProject(other) {
			t.Errorf("TrustsProject(%q) = true", other)
		}
	}
	if cfg.Approval.Tools["shell_exec"] != "always" {
		t.Errorf("approval tools = %v", cfg.Approval.Tools)
	}
}

// Four precedence layers with nothing on screen assumes the operator
// remembers them. /settings shows this instead (gem-agent ADR-0009).
func TestConfigRecordsWhereEachValueCameFrom(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "file-project"
[model.main]
name = "file-model"
[agent]
max_turns = 7
`)
	t.Setenv("NAGENT_PROJECT", "env-project")
	cfg, err := LoadWithOverrides(path, Overrides{Model: "flag-model"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"model.main.name":         FromFlag,
		"backend.gemini.project":  FromEnv + ":NAGENT_PROJECT",
		"agent.max_turns":         FromFile,
		"agent.shell_timeout_sec": FromDefault,
		"tui.theme":               FromDefault,
	} {
		if got := cfg.Source(key); got != want {
			t.Errorf("Source(%q) = %q, want %q", key, got, want)
		}
	}
}

// Hooks entries parse from [[hooks.pre_tool_use]] and are validated:
// an unnamed matcher or empty command is a config error, not a hook
// that silently never fires (gem-agent ADR-0044).
func TestHooksConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	good := `
[backend.gemini]
kind = "vertex"
project = "p"
[model.main]
name = "m"
[[hooks.pre_tool_use]]
matcher = "shell_exec|Bash"
command = "python3 /Users/you/guards/guard.py"
timeout_sec = 5
`
	if err := os.WriteFile(path, []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("valid hooks config rejected: %v", err)
	}
	if len(cfg.Hooks.PreToolUse) != 1 || cfg.Hooks.PreToolUse[0].Matcher != "shell_exec|Bash" || cfg.Hooks.PreToolUse[0].TimeoutSec != 5 {
		t.Fatalf("hooks not loaded: %+v", cfg.Hooks)
	}

	// Context hooks (gem-agent ADR-0069) load beside them; a session_start hook
	// needs no matcher.
	ctxHooks := good + `
[[hooks.session_start]]
command = "/Users/you/hooks/session-context.sh"
[[hooks.session_start]]
matcher = "resume"
command = "/Users/you/hooks/on-resume.sh"
[[hooks.user_prompt_submit]]
command = "/Users/you/hooks/turn-context.sh"
timeout_sec = 3
[[hooks.session_end]]
command = "/Users/you/hooks/session-end.sh"
`
	if err := os.WriteFile(path, []byte(ctxHooks), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("valid context hooks rejected: %v", err)
	}
	if len(cfg.Hooks.SessionStart) != 2 || cfg.Hooks.SessionStart[0].Matcher != "" || cfg.Hooks.SessionStart[1].Matcher != "resume" {
		t.Fatalf("session_start hooks not loaded: %+v", cfg.Hooks.SessionStart)
	}
	if len(cfg.Hooks.UserPromptSubmit) != 1 || cfg.Hooks.UserPromptSubmit[0].TimeoutSec != 3 {
		t.Fatalf("user_prompt_submit hooks not loaded: %+v", cfg.Hooks.UserPromptSubmit)
	}
	if len(cfg.Hooks.SessionEnd) != 1 {
		t.Fatalf("session_end hooks not loaded: %+v", cfg.Hooks.SessionEnd)
	}

	for name, frag := range map[string]string{
		"empty matcher":    "[[hooks.pre_tool_use]]\ncommand = \"x\"\n",
		"empty command":    "[[hooks.pre_tool_use]]\nmatcher = \"*\"\n",
		"negative timeout": "[[hooks.pre_tool_use]]\nmatcher = \"*\"\ncommand = \"x\"\ntimeout_sec = -1\n",
		// Context hooks (gem-agent ADR-0069): session_start's matcher is optional
		// (it selects the source); user_prompt_submit takes none.
		"session_start without command":  "[[hooks.session_start]]\nmatcher = \"resume\"\n",
		"session_start negative timeout": "[[hooks.session_start]]\ncommand = \"x\"\ntimeout_sec = -1\n",
		"prompt hook with matcher":       "[[hooks.user_prompt_submit]]\nmatcher = \"*\"\ncommand = \"x\"\n",
		"prompt hook without command":    "[[hooks.user_prompt_submit]]\ntimeout_sec = 3\n",
		"session_end with matcher":       "[[hooks.session_end]]\nmatcher = \"*\"\ncommand = \"x\"\n",
		"session_end without command":    "[[hooks.session_end]]\ntimeout_sec = 3\n",
	} {
		bad := "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n" + frag
		if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// gem-agent ADR-0072 §4.5: a project config is untrusted input read before the
// trust prompt; an oversized one is refused, never parsed.
func TestLoadProjectRefusesOversizeFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ProjectFileName), make([]byte, ProjectFileCap+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProject(dir); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("oversize project config accepted: %v", err)
	}
}

// gem-agent ADR-0084 §1: the scratch-cache table ships with Go's row, a file
// adds rows to it and removes one with an empty value, and the
// table refuses what is not a cache — loader variables, the variables
// laneEnv decides, and directories that are not one name.
func TestScratchCachesTable(t *testing.T) {
	clearEnv(t)
	t.Setenv("NAGENT_PROJECT", "p")
	t.Setenv("NAGENT_MODEL", "m")
	cfg, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Sandbox.Caches(); len(got) != 1 || got["GOCACHE"] != "go-build" {
		t.Errorf("default table = %v", got)
	}
	path := writeConfig(t, "[sandbox.scratch_caches]\nGOCACHE = \"\"\nPIP_CACHE_DIR = \"pip\"\nUV_CACHE_DIR = \"uv\"\n")
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Sandbox.Caches(); len(got) != 2 || got["PIP_CACHE_DIR"] != "pip" || got["UV_CACHE_DIR"] != "uv" {
		t.Errorf("table with Go removed = %v", got)
	}
	if cfg.Source("sandbox.scratch_caches") != FromFile {
		t.Errorf("provenance = %q", cfg.Source("sandbox.scratch_caches"))
	}
	for _, bad := range []string{
		"DYLD_INSERT_LIBRARIES = \"x\"", "LD_PRELOAD = \"x\"", "TMPDIR = \"t\"", "PATH = \"p\"",
		"\"not a name\" = \"x\"", "GOCACHE = \"../out\"", "GOCACHE = \"a/b\"", "GOCACHE = \".\"",
	} {
		if _, err := Load(writeConfig(t, "[sandbox.scratch_caches]\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), "sandbox.scratch_caches") {
			t.Errorf("%s: accepted (err=%v)", bad, err)
		}
	}
}

// [tui.diagram] is read from the user config, with its source recorded,
// and never validated: a display font that does not load is a banner
// line, not a refusal to start (gem-agent ADR-0092 §6). A leading ~ is the home.
func TestDiagramFontSetting(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[tui.diagram]\nfont = \"~/fonts/Body.ttc\"\nfont_name = \"Body-W3\"\nbold_font_name = \"no bold_font\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("a [tui.diagram] table, even an inconsistent one, must load: %v", err)
	}
	d := cfg.TUI.Diagram
	if d.Font != "~/fonts/Body.ttc" || d.FontName != "Body-W3" || d.BoldFontName != "no bold_font" || d.BoldFont != "" {
		t.Errorf("loaded %+v", d)
	}
	home, _ := os.UserHomeDir()
	if font, bold := d.Files(); font != home+"/fonts/Body.ttc" || bold != "" {
		t.Errorf("Files() = %q, %q", font, bold)
	}
	if cfg.Source("tui.diagram.font") != FromFile || cfg.Source("tui.diagram.bold_font") != FromDefault {
		t.Errorf("sources: font %s, bold_font %s", cfg.Source("tui.diagram.font"), cfg.Source("tui.diagram.bold_font"))
	}
}

// A repository cannot add a directory for itself (gem-agent ADR-0099 §3): the
// project file's loader refuses the table like any other unknown key,
// and the global file reads it with ~ resolved.
func TestDirectoriesAreGlobalOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".nagent.toml"), []byte("[directories]\nwrite = [\"~\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProject(dir); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("a project file added a directory: err = %v", err)
	}
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "example-model"

[directories]
write = ["~/notes"]
read = ["/Volumes/A"]
`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	w, r := cfg.Directories.Paths()
	if len(w) != 1 || w[0] != filepath.Join(home, "notes") || len(r) != 1 || r[0] != "/Volumes/A" {
		t.Errorf("Paths() = %v %v", w, r)
	}
}

// [background].notice_turns: 0 is a setting (never start a turn), a
// negative count is not (design §20.14).
func TestBackgroundNoticeTurns(t *testing.T) {
	for _, tc := range []struct {
		body    string
		want    int
		wantErr bool
	}{
		{"[background]\nnotice_turns = 0\n", 0, false},
		{"[background]\nnotice_turns = 3\n", 3, false},
		{"[background]\nnotice_turns = -1\n", 0, true},
		{"[background]\nnotice_turn = 3\n", 0, true},
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NAGENT_PROJECT", "test-project")
		t.Setenv("NAGENT_MODEL", "test-model")
		cfg, err := LoadWithOverrides(path, Overrides{})
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: accepted", tc.body)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.body, err)
			continue
		}
		if cfg.Background.NoticeTurns != tc.want {
			t.Errorf("%q: notice_turns = %d, want %d", tc.body, cfg.Background.NoticeTurns, tc.want)
		}
		if got := cfg.Source("background.notice_turns"); got != FromFile {
			t.Errorf("%q: source = %q", tc.body, got)
		}
	}
}

// [background].max_jobs: 0 turns the background form off; a negative
// count is not a setting. job_timeout_sec must be positive (design §20.14).
func TestBackgroundJobs(t *testing.T) {
	t.Setenv("NAGENT_PROJECT", "test-project")
	t.Setenv("NAGENT_MODEL", "test-model")
	for _, tc := range []struct {
		body             string
		jobs, timeoutSec int
		wantErr          bool
	}{
		{"", 4, 3600, false},
		{"[background]\nmax_jobs = 0\n", 0, 3600, false},
		{"[background]\nmax_jobs = 2\njob_timeout_sec = 60\n", 2, 60, false},
		{"[background]\nmax_jobs = -1\n", 0, 0, true},
		{"[background]\njob_timeout_sec = 0\n", 0, 0, true},
		{"[background]\njob_timeout_sec = -5\n", 0, 0, true},
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := LoadWithOverrides(path, Overrides{})
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: accepted", tc.body)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.body, err)
			continue
		}
		if cfg.Background.MaxJobs != tc.jobs || cfg.Background.JobTimeoutSec != tc.timeoutSec {
			t.Errorf("%q: %+v", tc.body, cfg.Background)
		}
	}
}

// A config file that is named must exist; only the default location may
// be absent. Loading a missing path is still not an error — that is how
// the default location is read — so the check is NamedPath's.
func TestNamedPathMustExist(t *testing.T) {
	dir := t.TempDir()
	there := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(there, []byte("[tui]\nlanguage = \"en\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := NamedPath(there); err != nil || got != there {
		t.Errorf("NamedPath(%s) = %q, %v", there, got, err)
	}
	typo := filepath.Join(dir, "confg.toml")
	got, err := NamedPath(typo)
	if err == nil || got != "" {
		t.Fatalf("NamedPath of a missing file = %q, %v; want an error", got, err)
	}
	for _, want := range []string{typo, "does not exist", "named"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	// The loader itself still reads a missing file as an empty one.
	// With a project and a model in the environment that is a complete
	// config: the session a mistyped --config used to start.
	t.Setenv("NAGENT_PROJECT", "from-the-environment")
	t.Setenv("NAGENT_MODEL", "a-model")
	if cfg, err := Load(typo); err != nil || cfg.Model.Main.Name != "a-model" {
		t.Errorf("Load of a missing path: %v", err)
	}
	// A path that is there and cannot be decoded is the loader's error,
	// not this check's.
	if _, err := NamedPath(dir); err != nil {
		t.Errorf("NamedPath of a directory: %v", err)
	}
}

// ReadFileTrust is what `nagent trust` asks of the configuration: the
// file's own list and whether content is compared, whatever else a start
// would need. A file that cannot be read or decoded is an error — read
// as listing nothing, it answered for a project the file trusts without
// a word (design §22).
func TestReadFileTrust(t *testing.T) {
	// Nothing in the environment completes a configuration here.
	clearEnv(t)
	// A file that is whole but for the model: a start refuses it by
	// itself and takes it with --model, a flag `nagent trust` has not.
	noModel := writeConfig(t, "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n\n[approval]\ntrusted_projects = [\"/work/mine\"]\n")
	if _, err := Load(noModel); err == nil || !strings.Contains(err.Error(), "[model.main].name") {
		t.Fatalf("the fixture must want only a model: %v", err)
	}
	if _, err := LoadWithOverrides(noModel, Overrides{Model: "a-model"}); err != nil {
		t.Fatalf("a start with --model must take the fixture: %v", err)
	}
	if got, err := ReadFileTrust(noModel, "/work/mine"); err != nil || !got.Listed || !got.Pins {
		t.Errorf("a listed project: %+v, %v", got, err)
	}
	if got, err := ReadFileTrust(noModel, "/work/other"); err != nil || got.Listed {
		t.Errorf("a project that is not listed: %+v, %v", got, err)
	}
	// A value a start refuses is not this reader's to judge.
	badValue := writeConfig(t, "[model.main]\nthinking = \"no-such-level\"\n\n[approval]\ntrusted_projects = [\"/work/mine\"]\n")
	if got, err := ReadFileTrust(badValue, "/work/mine"); err != nil || !got.Listed {
		t.Errorf("a file with a value a start refuses: %+v, %v", got, err)
	}
	// The environment does not reach it: a variable that stops the whole
	// load leaves this reading as it was.
	openai := writeConfig(t, "[backend.local]\nkind = \"openai\"\nbase_url = \"http://127.0.0.1:9/v1\"\n\n[model.main]\nname = \"m\"\n\n[approval]\ntrusted_projects = [\"/work/mine\"]\n")
	t.Setenv("NAGENT_REASONING_EFFORT", "no-such-level")
	if _, err := Load(openai); err == nil || !strings.Contains(err.Error(), "NAGENT_REASONING_EFFORT") {
		t.Fatalf("the variable must stop the whole load: %v", err)
	}
	if got, err := ReadFileTrust(openai, "/work/mine"); err != nil || !got.Listed {
		t.Errorf("with a variable that stops the whole load: %+v, %v", got, err)
	}
	t.Setenv("NAGENT_REASONING_EFFORT", "")
	// pin_trusted_files is read from the file; it is on unless the file
	// turns it off.
	pinsOff := writeConfig(t, "[approval]\npin_trusted_files = false\n")
	if got, err := ReadFileTrust(pinsOff, "/work/mine"); err != nil || got.Pins || got.Listed {
		t.Errorf("pin_trusted_files = false: %+v, %v", got, err)
	}
	// A file that is not there is the defaults.
	if got, err := ReadFileTrust(filepath.Join(t.TempDir(), "config.toml"), "/work/mine"); err != nil || got.Listed || !got.Pins {
		t.Errorf("no file: %+v, %v", got, err)
	}
	// What cannot be read or decoded is said, naming the file.
	unknown := writeConfig(t, "[approval]\ntrusted_projects = [\"/work/mine\"]\n\n[modle]\nx = 1\n")
	broken := writeConfig(t, "[approval\ntrusted_projects = [\"/work/mine\"]\n")
	dir := t.TempDir()
	loop := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ path, want string }{
		"an unknown key":   {unknown, "unknown key(s) in " + unknown + ": modle"},
		"broken TOML":      {broken, "parse " + broken},
		"a directory":      {dir, dir},
		"a link to itself": {loop, "read " + loop},
	} {
		got, err := ReadFileTrust(c.path, "/work/mine")
		if err == nil || got.Listed || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %+v, %v; want an error holding %q", name, got, err, c.want)
		}
		// The whole load says the same of the same file.
		if _, lerr := Load(c.path); lerr == nil || lerr.Error() != err.Error() {
			t.Errorf("%s: the whole load says %v, this reading %v", name, lerr, err)
		}
	}
}
