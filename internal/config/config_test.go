package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/configtest"
)

// writeConfig writes content as a configuration — config.toml, and the
// model settings files its model tables stand for (configtest.Split) —
// and returns config.toml's path.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	return configtest.Write(t, t.TempDir(), content)
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range append(RemovedEnvNames(), "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION") {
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
	if cfg.Background.NoticeTurns != 200 {
		t.Errorf("background.notice_turns default = %d, want 200", cfg.Background.NoticeTurns)
	}
	if cfg.Background.MaxAlarms != 32 {
		t.Errorf("background.max_alarms default = %d, want 32", cfg.Background.MaxAlarms)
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

// The title settings (design §26.9): auto_title on and window_title
// off by default, and either set in the file is reported as the file's.
func TestTitleSettingsDefaultsAndSources(t *testing.T) {
	clearEnv(t)
	base := "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n"
	cfg, err := Load(writeConfig(t, base))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Session.AutoTitle || cfg.TUI.WindowTitle {
		t.Errorf("defaults: auto_title %v, window_title %v; want true, false", cfg.Session.AutoTitle, cfg.TUI.WindowTitle)
	}
	for _, k := range []string{"session.auto_title", "tui.window_title"} {
		if cfg.Source(k) != FromDefault {
			t.Errorf("%s: source %q, want the default", k, cfg.Source(k))
		}
	}
	clearEnv(t)
	cfg, err = Load(writeConfig(t, base+"\n[tui]\nwindow_title = true\n\n[session]\nauto_title = false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Session.AutoTitle || !cfg.TUI.WindowTitle {
		t.Errorf("from the file: auto_title %v, window_title %v; want false, true", cfg.Session.AutoTitle, cfg.TUI.WindowTitle)
	}
	for _, k := range []string{"session.auto_title", "tui.window_title"} {
		if cfg.Source(k) == FromDefault {
			t.Errorf("%s set in the file is reported as the default", k)
		}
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

// The model settings come from the files alone (RFP addendum F-Q2):
// GOOGLE_CLOUD_PROJECT and GOOGLE_CLOUD_LOCATION, which other tools set,
// are not read and say nothing.
func TestGoogleCloudVariablesAreNotRead(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
[backend.gemini]
kind = "vertex"
project = "file-project"

[model.main]
name = "file-model"
`)
	plain, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "gcloud-project")
	t.Setenv("GOOGLE_CLOUD_LOCATION", "gcloud-location")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if m := cfg.Uses.Main; m.Profile.Project != "file-project" || m.Profile.Location != "global" || m != plain.Uses.Main {
		t.Errorf("the variables reached main: %+v", m)
	}
	if got := cfg.Source("backend.gemini.project"); got != ModelSetSource(configtest.Main) {
		t.Errorf("Source = %q", got)
	}
}

// With no file at the default location nothing names a model settings
// file: the start stops there and says what to write, and where.
func TestMissingFileNamesNoModelSettings(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	_, err := Load(path)
	if err == nil {
		t.Fatal("a missing file loaded")
	}
	for _, want := range []string{path + " does not exist", `[model] set = "<name>"`, filepath.Join(filepath.Dir(path), "models"), "examples/models/"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to say %q", err, want)
		}
	}
}

// gem-agent ADR-0039 §5: --mcp on|off overrides [mcp].enabled at the top of the
// precedence, with flag provenance; anything else is a loud error.
func TestMCPFlagOverride(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, cfgBase)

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
	path := writeConfig(t, cfgBase)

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
	// A model settings file with no profile at all: the error names the
	// table to write, and the file.
	noProfile := writeConfig(t, "[model.main]\nname = \"m\"\n")
	_, err := Load(noProfile)
	if err == nil {
		t.Fatal("a model settings file without a profile loaded")
	}
	if !strings.Contains(err.Error(), "[backend.<name>]") || !strings.Contains(err.Error(), ModelSetPath(noProfile, configtest.Main)) {
		t.Errorf("error should name the profile table and the file: %v", err)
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

// Where a value came from — a file, a flag, the default — is recorded for
// /settings to show (gem-agent ADR-0009); a model settings file's keys
// name that file.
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
	cfg, err := LoadWithOverrides(path, Overrides{Thinking: "high"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"model.main.thinking":     FromFlag,
		"model.main.name":         ModelSetSource(configtest.Main),
		"backend.gemini.project":  ModelSetSource(configtest.Main),
		"backend.gemini.location": FromDefault,
		"model.set":               FromFile,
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
	configtest.WriteAt(t, path, good)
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
	configtest.WriteAt(t, path, ctxHooks)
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
		configtest.WriteAt(t, path, bad)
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
	cfg, err := Load(writeConfig(t, cfgBase))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Sandbox.Caches(); len(got) != 1 || got["GOCACHE"] != "go-build" {
		t.Errorf("default table = %v", got)
	}
	path := writeConfig(t, cfgBase+"[sandbox.scratch_caches]\nGOCACHE = \"\"\nPIP_CACHE_DIR = \"pip\"\nUV_CACHE_DIR = \"uv\"\n")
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
		if _, err := Load(writeConfig(t, cfgBase+"[sandbox.scratch_caches]\n"+bad+"\n")); err == nil || !strings.Contains(err.Error(), "sandbox.scratch_caches") {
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
		path := writeConfig(t, cfgBase+tc.body)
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

// [background].max_alarms: at least 1; the alarm tool is always offered,
// so there is no 0 (design §20.14).
func TestBackgroundMaxAlarms(t *testing.T) {
	for _, tc := range []struct {
		body    string
		want    int
		wantErr bool
	}{
		{"[background]\nmax_alarms = 1\n", 1, false},
		{"[background]\nmax_alarms = 100\n", 100, false},
		{"[background]\nmax_alarms = 0\n", 0, true},
		{"[background]\nmax_alarms = -1\n", 0, true},
	} {
		path := writeConfig(t, cfgBase+tc.body)
		cfg, err := LoadWithOverrides(path, Overrides{})
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "max_alarms") {
				t.Errorf("%q: err = %v", tc.body, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.body, err)
			continue
		}
		if cfg.Background.MaxAlarms != tc.want {
			t.Errorf("%q: max_alarms = %d, want %d", tc.body, cfg.Background.MaxAlarms, tc.want)
		}
		if got := cfg.Source("background.max_alarms"); got != FromFile {
			t.Errorf("%q: source = %q", tc.body, got)
		}
	}
}

// [background].max_jobs: 0 turns the background form off; a negative
// count is not a setting. job_timeout_sec must be positive (design §20.14).
func TestBackgroundJobs(t *testing.T) {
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
		path := writeConfig(t, cfgBase+tc.body)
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
	// The loader itself reads a missing file as the defaults — that is
	// how the default location is read — and stops where they name no
	// model settings file, saying the file is not there.
	if _, err := Load(typo); err == nil || !strings.Contains(err.Error(), typo+" does not exist") {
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
	clearEnv(t)
	// A file that names no model settings file: a start refuses it.
	noSet := writeConfig(t, "[approval]\ntrusted_projects = [\"/work/mine\"]\n")
	if _, err := Load(noSet); err == nil || !strings.Contains(err.Error(), "names no model settings file") {
		t.Fatalf("the fixture must want only a model settings file: %v", err)
	}
	if got, err := ReadFileTrust(noSet, "/work/mine"); err != nil || !got.Listed || !got.Pins {
		t.Errorf("a listed project: %+v, %v", got, err)
	}
	if got, err := ReadFileTrust(noSet, "/work/other"); err != nil || got.Listed {
		t.Errorf("a project that is not listed: %+v, %v", got, err)
	}
	// The model settings file is not this reader's (design §23.3): named
	// and not there, or there and broken, the answer is the same.
	named := "[model]\nset = \"gone\"\n\n[approval]\ntrusted_projects = [\"/work/mine\"]\n"
	gone := writeConfig(t, named)
	if _, err := Load(gone); err == nil {
		t.Fatal("the fixture must not load: its model settings file is not there")
	}
	broken := writeConfig(t, named)
	configtest.WriteModels(t, broken, "gone", "[backend.g\n")
	if _, err := Load(broken); err == nil || !strings.Contains(err.Error(), ModelSetPath(broken, "gone")) {
		t.Fatalf("the fixture must not load, and say which file is broken: %v", err)
	}
	for name, path := range map[string]string{"no file": gone, "a broken file": broken} {
		if got, err := ReadFileTrust(path, "/work/mine"); err != nil || !got.Listed {
			t.Errorf("model settings, %s: %+v, %v", name, got, err)
		}
	}
	// A value a start refuses is not this reader's to judge.
	badValue := writeConfig(t, "[tui]\ntheme = \"no-such-theme\"\n\n[approval]\ntrusted_projects = [\"/work/mine\"]\n")
	if got, err := ReadFileTrust(badValue, "/work/mine"); err != nil || !got.Listed {
		t.Errorf("a file with a value a start refuses: %+v, %v", got, err)
	}
	// A file of the shape before the model settings had their own is not
	// read: the error is the start's, with what to do about it.
	old := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(old, []byte(cfgBase+"\n[approval]\ntrusted_projects = [\"/work/mine\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadFileTrust(old, "/work/mine"); err == nil || got.Listed || !strings.Contains(err.Error(), "nagent migrate") {
		t.Errorf("an old-shape file: %+v, %v", got, err)
	}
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
	brokenTOML := writeConfig(t, "[approval\ntrusted_projects = [\"/work/mine\"]\n")
	dir := t.TempDir()
	loop := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ path, want string }{
		"an unknown key":   {unknown, "unknown key(s) in " + unknown + ": modle"},
		"broken TOML":      {brokenTOML, "parse " + brokenTOML},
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
