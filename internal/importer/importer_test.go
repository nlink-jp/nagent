package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/statedir"
)

// world is one machine: a home with the older runtimes' directories,
// and nagent's two homes, all under one temporary directory.
type world struct {
	home string
	to   Dirs
}

func newWorld(t *testing.T) world {
	t.Helper()
	home := t.TempDir()
	return world{home: home, to: Dirs{Config: filepath.Join(home, ".config", "nagent"), State: filepath.Join(home, "nstate")}}
}

func (w world) from(rt Runtime) Dirs {
	return SourceDirs(rt, w.home, func(string) string { return "" })
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func noEnv(string) string { return "" }

const gemConfig = `# the operator's comment
[gcp]
project = "my-project"
location = "us"
bucket = "my-bucket"

[model]
name = "gemini-3.8-flash"
thinking = "high"
context_window = 1048576
safety = "off"
risk = "gemini-3.7-flash"
risk_thinking = "low"
summary = "gemini-3.7-flash"

[agent]
max_turns = 30

[approval]
trusted_projects = ["/work/a"]

[approval.tools]
"mcp__tor-exit-lookup__*" = "always"

[[hooks.pre_tool_use]]
matcher = "shell_exec"
command = "echo \"quoted\" \\ back"

[telemetry]
enabled = true
backend = "otlp-http"
endpoint = "localhost:4318"
`

const lagentConfig = `[llm]
model = "qwen3"
api_key = "secret-token"

[model]
context_window = 32768

[approval]
model_tier = "shell"
`

// seed writes one runtime's whole set of things to import.
func seed(t *testing.T, w world, rt Runtime, cfg string) Dirs {
	t.Helper()
	d := w.from(rt)
	put(t, filepath.Join(d.Config, "config.toml"), cfg)
	put(t, filepath.Join(d.Config, "mcp.json"), `{"mcpServers":{}}`)
	put(t, filepath.Join(d.Config, "AGENTS.md"), "be careful ("+string(rt)+")\n")
	put(t, filepath.Join(d.Config, "skills", "alpha", "SKILL.md"), "---\nname: alpha\n---\n")
	put(t, filepath.Join(d.Config, "skills", "alpha", "scripts", "run.sh"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(d.Config, "skills", "alpha", "scripts", "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(d.Config, "risk-rules.md"), "never delete /data\n")
	project := "/work/proj"
	esc := statedir.EscapeProject(project)
	if rt == GemAgent {
		put(t, filepath.Join(d.State, "risk-rules", "projects", esc, statedir.Marker), project+"\n")
		put(t, filepath.Join(d.State, "risk-rules", "projects", esc, "rules.md"), "ask before deploy\n")
	}
	put(t, filepath.Join(d.Config, "policy.toml"), `[projects."/work/proj"]
trust = "granted"
pinned_at = "2026-11-01T00:00:00Z"

[projects."/work/proj".pins]
"`+rt.ProjectFile()+`" = "sha256:aa"
".mcp.json" = "sha256:bb"
`)
	put(t, filepath.Join(d.State, "memory", "global", "tone.md"), "short answers\n")
	put(t, filepath.Join(d.State, "memory", "projects", esc, statedir.Marker), project+"\n")
	put(t, filepath.Join(d.State, "memory", "projects", esc, "build.md"), "make build only\n")
	put(t, filepath.Join(d.State, esc, statedir.Marker), project+"\n")
	put(t, filepath.Join(d.State, esc, "persistent.json"), `{".gitignore":"sha256:cc"}`)
	put(t, filepath.Join(d.State, esc, "added-persistent.json"), `{}`)
	// Not imported: a transcript and a work directory.
	put(t, filepath.Join(d.State, "sessions", "x.jsonl"), "{}\n")
	put(t, filepath.Join(d.State, esc, "work", "w1", "f"), "scratch\n")
	return d
}

func apply(t *testing.T, p *Plan) {
	t.Helper()
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
}

func rendered(p *Plan, dry bool) string {
	var b bytes.Buffer
	p.Render(&b, dry)
	return b.String()
}

// Every item of design §4.1 lands where nagent reads it.
func TestImportGemAgentCopiesEveryItem(t *testing.T) {
	w := newWorld(t)
	from := seed(t, w, GemAgent, gemConfig)
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)

	cfgPath := filepath.Join(w.to.Config, "config.toml")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("the converted config does not load: %v\n%s", err, read(t, cfgPath))
	}
	main := cfg.Uses.Main
	if main.Profile.Name != "gemini" || main.Profile.Project != "my-project" || main.Profile.Location != "us" ||
		main.Profile.Bucket != "my-bucket" || main.Profile.Safety != "off" || main.Model != "gemini-3.8-flash" ||
		main.Thinking != "high" || main.ContextWindow != 1048576 {
		t.Errorf("main = %+v", main)
	}
	if r := cfg.Uses.Risk; !r.Own || r.Model != "gemini-3.7-flash" || r.Thinking != "low" {
		t.Errorf("risk = %+v", r)
	}
	if s := cfg.Uses.Summary; !s.Own || s.Model != "gemini-3.7-flash" || s.Thinking != "" {
		t.Errorf("summary = %+v, want a slot of its own at the model's default", s)
	}
	if l := cfg.Uses.Librarian; l.Own || l.Follows != "risk" {
		t.Errorf("librarian = %+v, want it riding risk as it did in gem-agent", l)
	}
	if cfg.Agent.MaxTurns != 30 || cfg.Approval.Tools["mcp__tor-exit-lookup__*"] != "always" ||
		len(cfg.Approval.TrustedProjects) != 1 || len(cfg.Hooks.PreToolUse) != 1 ||
		cfg.Hooks.PreToolUse[0].Command != `echo "quoted" \ back` ||
		!cfg.Telemetry.OTLP.Enabled || cfg.Telemetry.OTLP.Protocol != "http" || cfg.Telemetry.OTLP.Endpoint != "localhost:4318" ||
		cfg.Telemetry.CloudLogging.Enabled || !cfg.Telemetry.Local.Enabled {
		t.Errorf("a section did not carry over: %+v", cfg)
	}
	// The two files (design §23.9): config.toml names the model settings
	// file and holds none of its tables, and the model settings file
	// holds nothing else.
	modelPath := config.ModelSetPath(cfgPath, "gemini")
	if cfg.SetName != "gemini" || cfg.SetPath != modelPath {
		t.Errorf("in use: %q at %s", cfg.SetName, cfg.SetPath)
	}
	if text := read(t, cfgPath); strings.Contains(text, "[backend") || strings.Contains(text, "[model.") || !strings.Contains(text, "[model]\nset = \"gemini\"\n") {
		t.Errorf("config.toml =\n%s", text)
	}
	if text := read(t, modelPath); strings.Contains(text, "[agent]") || strings.Contains(text, "set =") || !strings.Contains(text, "[backend.gemini]") {
		t.Errorf("the model settings file =\n%s", text)
	}
	for _, path := range []string{cfgPath, modelPath} {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600 (the model settings file can hold an api_key)", path, info.Mode().Perm())
		}
	}
	if out := rendered(p, false); !strings.Contains(out, "convert  "+filepath.Join("~", ".config", "gem-agent", "config.toml")+" → "+filepath.Join("~", ".config", "nagent", "models", "gemini.toml")) ||
		!strings.Contains(out, `[model] set = "gemini" names `) {
		t.Errorf("the list does not name the two files:\n%s", out)
	}

	for rel, want := range map[string]string{
		"mcp.json":                    `{"mcpServers":{}}`,
		"AGENTS.md":                   "be careful (gem-agent)\n",
		"skills/alpha/SKILL.md":       "---\nname: alpha\n---\n",
		"skills/alpha/scripts/run.sh": "#!/bin/sh\n",
		"risk-rules.md":               "never delete /data\n",
	} {
		if got := read(t, filepath.Join(w.to.Config, rel)); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	if info, _ := os.Stat(filepath.Join(w.to.Config, "skills/alpha/scripts/run.sh")); info.Mode().Perm()&0o100 == 0 {
		t.Errorf("a skill's script lost its execute bit: %v", info.Mode())
	}
	if info, _ := os.Lstat(filepath.Join(w.to.Config, "skills", "alpha")); info.Mode()&fs.ModeSymlink != 0 {
		t.Error("the skill was linked, not copied (gem-agent ADR-0076)")
	}

	esc := statedir.EscapeProject("/work/proj")
	if got := read(t, filepath.Join(w.to.State, "risk-rules", "projects", esc, "rules.md")); got != "ask before deploy\n" {
		t.Errorf("project risk rules = %q", got)
	}
	if ok, _ := statedir.MarkerMatches(filepath.Join(w.to.State, "risk-rules", "projects", esc), "/work/proj"); !ok {
		t.Error("the project risk rules' directory lacks its marker")
	}
	pf, err := config.LoadPolicyFile(filepath.Join(w.to.Config, "policy.toml"))
	if err != nil {
		t.Fatal(err)
	}
	entry := pf.Projects["/work/proj"]
	if entry.Trust != "granted" || entry.Pins[".mcp.json"] != "sha256:bb" {
		t.Errorf("policy entry = %+v", entry)
	}
	if _, ok := entry.Pins[".gem-agent.toml"]; ok {
		t.Error("the pin on .gem-agent.toml was carried; nagent never computes it, so it reads as a removed file")
	}
	if got := read(t, filepath.Join(w.to.State, "memory", "global", "tone.md")); got != "short answers\n" {
		t.Errorf("global memory = %q", got)
	}
	if got := read(t, filepath.Join(w.to.State, "memory", "projects", esc, "build.md")); got != "make build only\n" {
		t.Errorf("project memory = %q", got)
	}
	for _, name := range snapshotFiles {
		if !present(filepath.Join(w.to.State, esc, name)) {
			t.Errorf("snapshot %s not copied", name)
		}
	}
	if present(filepath.Join(w.to.State, "sessions")) || present(filepath.Join(w.to.State, esc, "work")) {
		t.Error("a transcript or a work directory was imported")
	}
	out := rendered(p, false)
	if strings.Contains(out, w.home) {
		t.Errorf("the list names the home directory instead of ~:\n%s", out)
	}
	for _, want := range []string{"[gcp].project → [backend.gemini].project", "[model].risk_thinking → [model.risk].thinking", `[telemetry] backend = "otlp-http" → [telemetry.otlp]`, "an audit log on this machine", "not imported: transcripts"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
}

// design §4.2 for lagent: the defaults nagent does not share are
// written, deferred becomes on-request, model_tier is named and left.
func TestImportLagentConvertsAndMakesItsDefaultsExplicit(t *testing.T) {
	w := newWorld(t)
	from := seed(t, w, Lagent, lagentConfig+"\n[mcp]\nadvertise = \"deferred\"\n")
	p := Build(Lagent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfg, err := config.Load(filepath.Join(w.to.Config, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	main := cfg.Uses.Main
	if main.Profile.Name != "local" || main.Profile.Kind != "openai" || main.Model != "qwen3" || main.ContextWindow != 32768 || main.Profile.APIKey != "secret-token" {
		t.Errorf("main = %+v", main)
	}
	if r := cfg.Uses.Risk; !r.Own || r.Thinking != "none" || r.Model != "qwen3" {
		t.Errorf("risk = %+v, want lagent's judge: main's model at none", r)
	}
	if cfg.MCP.Advertise != "on-request" {
		t.Errorf("advertise = %q", cfg.MCP.Advertise)
	}
	out := rendered(p, false)
	for _, want := range []string{`[approval].model_tier = "shell" not carried`, `risk_reasoning_effort = "none"`, `"deferred" → "on-request"`, "through mcp_call — not measured with a local model as main", "(set; not shown)"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-token") {
		t.Errorf("the list printed the api_key:\n%s", out)
	}
	if present(filepath.Join(w.to.State, "risk-rules")) {
		t.Error("lagent has no project risk rules, yet some were written")
	}
}

// Unwritten values in lagent: advertise changes to nagent's "all" and
// the list says so; model_tier's default is named; an empty judge
// effort keeps the judge off main's thinking.
func TestImportLagentNamesWhatChangesWhenNothingWasWritten(t *testing.T) {
	w := newWorld(t)
	from := w.from(Lagent)
	put(t, filepath.Join(from.Config, "config.toml"), "[llm]\nmodel = \"qwen3\"\nreasoning_effort = \"high\"\nrisk_reasoning_effort = \"\"\n\n[model]\ncontext_window = 8192\n")
	p := Build(Lagent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfg, err := config.Load(filepath.Join(w.to.Config, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MCP.Advertise != "all" {
		t.Errorf("advertise = %q", cfg.MCP.Advertise)
	}
	if r := cfg.Uses.Risk; !r.Own || r.Thinking != "" {
		t.Errorf("risk = %+v, want a slot of its own at the model's default, not main's high", r)
	}
	out := rendered(p, false)
	for _, want := range []string{`nagent's is "all"`, `default "off"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
}

// A reasoning effort nagent has no level for is not carried.
func TestImportLagentRefusesAnUnknownEffort(t *testing.T) {
	w := newWorld(t)
	from := w.from(Lagent)
	put(t, filepath.Join(from.Config, "config.toml"), "[llm]\nmodel = \"m\"\nreasoning_effort = \"turbo\"\n\n[model]\ncontext_window = 8192\n")
	p := Build(Lagent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfg, err := config.Load(filepath.Join(w.to.Config, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Thinking != "" {
		t.Errorf("thinking = %q", cfg.Uses.Main.Thinking)
	}
	out := rendered(p, false)
	if !strings.Contains(out, `reasoning_effort = "turbo" not carried`) {
		t.Errorf("the refusal is not listed:\n%s", out)
	}
	// One of the four texts that read the kind's list.
	if !strings.Contains(out, "nagent's thinking levels are none, minimal, low, medium, high, xhigh, max") {
		t.Errorf("the refusal does not list kind=openai's words:\n%s", out)
	}
}

// lagent's reasoning_effort = "max" is carried: it is a word a kind=openai
// profile takes (design §21.3), where the importer once said it was not.
func TestImportLagentCarriesMaxEffort(t *testing.T) {
	w := newWorld(t)
	from := w.from(Lagent)
	put(t, filepath.Join(from.Config, "config.toml"), "[llm]\nmodel = \"m\"\nreasoning_effort = \"max\"\n\n[model]\ncontext_window = 8192\n")
	p := Build(Lagent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfg, err := config.Load(filepath.Join(w.to.Config, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Thinking != "max" {
		t.Errorf("thinking = %q, want max", cfg.Uses.Main.Thinking)
	}
	if out := rendered(p, false); strings.Contains(out, "not carried: nagent's thinking levels") {
		t.Errorf("max was refused:\n%s", out)
	}
}

// tree digests every file and link under dir, with its mode.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, _ := d.Info()
		rel, _ := filepath.Rel(dir, path)
		entry := info.Mode().String()
		if info.Mode().IsRegular() {
			data, _ := os.ReadFile(path)
			sum := sha256.Sum256(data)
			entry += " " + hex.EncodeToString(sum[:])
		}
		out[rel] = entry
		return nil
	})
	return out
}

func sameTree(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Errorf("%s: %d entries before, %d after", what, len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s: %s changed: %q → %q", what, k, v, after[k])
		}
	}
}

// The older directories are only read: with them made read-only the
// import still runs, and nothing in them changes (design §4.3).
func TestImportNeverWritesTheOlderDirectories(t *testing.T) {
	w := newWorld(t)
	from := seed(t, w, GemAgent, gemConfig)
	var dirs []string
	for _, root := range []string{from.Config, from.State} {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				dirs = append(dirs, path)
			}
			return nil
		})
	}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, d := range dirs {
			_ = os.Chmod(d, 0o755)
		}
	})
	beforeC, beforeS := tree(t, from.Config), tree(t, from.State)
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	sameTree(t, "config", beforeC, tree(t, from.Config))
	sameTree(t, "state", beforeS, tree(t, from.State))
	if !present(filepath.Join(w.to.Config, "config.toml")) {
		t.Error("the import did not run against read-only sources")
	}
}

// A dry run is the plan alone: building it writes nothing anywhere.
func TestBuildingThePlanWritesNothing(t *testing.T) {
	w := newWorld(t)
	from := seed(t, w, GemAgent, gemConfig)
	before := tree(t, w.home)
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	if p.Writes() == 0 {
		t.Fatal("the plan writes nothing, so the test proves nothing")
	}
	sameTree(t, "home", before, tree(t, w.home))
	if !strings.Contains(rendered(p, true), "dry run, nothing written") {
		t.Error("the dry-run list does not say so")
	}
}

// What nagent has is not replaced, and the list names it.
func TestImportNeverReplacesWhatNagentHas(t *testing.T) {
	w := newWorld(t)
	from := seed(t, w, GemAgent, gemConfig)
	esc := statedir.EscapeProject("/work/proj")
	mine := map[string]string{
		filepath.Join(w.to.Config, "mcp.json"):                               "mine",
		filepath.Join(w.to.Config, "AGENTS.md"):                              "mine",
		filepath.Join(w.to.Config, "skills", "alpha", "SKILL.md"):            "mine",
		filepath.Join(w.to.Config, "risk-rules.md"):                          "mine",
		filepath.Join(w.to.Config, "policy.toml"):                            "",
		filepath.Join(w.to.State, "memory", "global", "tone.md"):             "mine",
		filepath.Join(w.to.State, esc, "persistent.json"):                    "{}",
		filepath.Join(w.to.State, esc, "added-persistent.json"):              "{}",
		filepath.Join(w.to.State, "risk-rules", "projects", esc, "rules.md"): "mine",
	}
	for path, content := range mine {
		put(t, path, content)
	}
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	for path, content := range mine {
		if got := read(t, path); got != content {
			t.Errorf("%s replaced: %q", path, got)
		}
	}
	if present(filepath.Join(w.to.Config, "skills", "alpha", "scripts")) {
		t.Error("a skill nagent had was merged into")
	}
	out := rendered(p, false)
	if n := strings.Count(out, "\nskip "); n < 8 {
		t.Errorf("%d skip lines, want one per item nagent had:\n%s", n, out)
	}
	if !strings.Contains(out, "nagent has a memory by that name") || !strings.Contains(out, "nagent has its snapshot") {
		t.Errorf("the list does not name the memory and snapshot it left:\n%s", out)
	}
}

// Both imports (design §4.3, §23.9): the second finds config.toml there
// and leaves it, writes its model settings file beside the first one's,
// and says how to use it.
func TestImportingBothKeepsBothModelSettingsFiles(t *testing.T) {
	w := newWorld(t)
	gem := seed(t, w, GemAgent, gemConfig)
	apply(t, Build(GemAgent, gem, w.to, w.home, noEnv))
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	first := read(t, cfgPath)
	firstModel := read(t, config.ModelSetPath(cfgPath, "gemini"))
	lag := seed(t, w, Lagent, lagentConfig)
	p := Build(Lagent, lag, w.to, w.home, noEnv)
	apply(t, p)
	if read(t, cfgPath) != first || read(t, config.ModelSetPath(cfgPath, "gemini")) != firstModel {
		t.Error("the second import changed what the first wrote")
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Uses.Main.Profile.Name != "gemini" || cfg.Agent.MaxTurns != 30 {
		t.Errorf("the first import's settings moved: main=%+v max_turns=%d", cfg.Uses.Main, cfg.Agent.MaxTurns)
	}
	if got := strings.Join(cfg.ModelSetNames(), ","); got != "gemini,local" {
		t.Errorf("model settings files: %s", got)
	}
	local, err := cfg.ModelSet("local")
	if err != nil {
		t.Fatalf("the second import's model settings file does not resolve: %v", err)
	}
	if local.Main.Profile.Name != "local" || local.Main.Model != "qwen3" || local.Main.Profile.APIKey != "secret-token" {
		t.Errorf("local main = %+v", local.Main)
	}
	if read(t, filepath.Join(w.to.Config, "AGENTS.md")) != "be careful (gem-agent)\n" {
		t.Error("the second import replaced the first one's AGENTS.md")
	}
	out := rendered(p, false)
	for _, want := range []string{
		"convert  " + filepath.Join("~", ".config", "lagent", "config.toml") + " → " + filepath.Join("~", ".config", "nagent", "models", "local.toml"),
		"config.toml exists and is not replaced, so the rest of",
		`to use these models, write set = "local" in the [model] table of`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret-token") {
		t.Errorf("the list prints the key:\n%s", out)
	}
	// A third run finds both there, and writes neither.
	again := Build(Lagent, lag, w.to, w.home, noEnv)
	if out := rendered(again, false); !strings.Contains(out, "exist; neither is replaced") {
		t.Errorf("a repeated import is not refused by name:\n%s", out)
	}
	apply(t, again)
	if read(t, cfgPath) != first {
		t.Error("a repeated import changed config.toml")
	}
}

// A model settings file that would not resolve is not written, beside a
// config.toml that is there: a plain "openai" provider needs main's
// window written (lagent took it from its own [model] table).
func TestASecondModelSettingsFileThatWouldNotLoadIsNotWritten(t *testing.T) {
	w := newWorld(t)
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	handWritten := "[model]\nset = \"mine\"\n"
	put(t, cfgPath, handWritten)
	from := w.from(Lagent)
	put(t, filepath.Join(from.Config, "config.toml"), "[llm]\nmodel = \"m\"\nprovider = \"openai\"\n")
	p := Build(Lagent, from, w.to, w.home, noEnv)
	apply(t, p)
	if read(t, cfgPath) != handWritten {
		t.Error("config.toml changed")
	}
	if present(config.ModelSetPath(cfgPath, "local")) {
		t.Error("a model settings file that does not resolve was written")
	}
	if out := rendered(p, false); !strings.Contains(out, "would not load") || !strings.Contains(out, "context_window") {
		t.Errorf("the reason is not listed:\n%s", out)
	}
}

// config.toml is written beside a model settings file that was there
// before the import: the file is not replaced, the list says it is not
// the import's, and a pair that does not load is said (design §23.9).
func TestConfigIsWrittenBesideAModelSettingsFileThatWasThere(t *testing.T) {
	for name, tc := range map[string]struct {
		model string
		want  []string
		loads bool
	}{
		"one that resolves":     {"[backend.mine]\nkind = \"vertex\"\nproject = \"q\"\n\n[model.main]\nname = \"other\"\n", nil, true},
		"one that does not":     {"[model.main]\nname = \"other\"\n", []string{"nagent does not start with it as it is", "[backend.<name>]"}, false},
		"one that is not TOML":  {"[backend.mine\n", []string{"nagent does not start with it as it is", "parse"}, false},
		"one with a system key": {"[agent]\nmax_turns = 3\n", []string{"nagent does not start with it as it is", "unknown key"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			cfgPath := filepath.Join(w.to.Config, "config.toml")
			modelPath := config.ModelSetPath(cfgPath, "gemini")
			put(t, modelPath, tc.model)
			p := Build(GemAgent, seed(t, w, GemAgent, gemConfig), w.to, w.home, noEnv)
			apply(t, p)
			if read(t, modelPath) != tc.model {
				t.Error("the model settings file was replaced")
			}
			if text := read(t, cfgPath); !strings.Contains(text, "set = \"gemini\"") || !strings.Contains(text, "max_turns = 30") {
				t.Errorf("config.toml =\n%s", text)
			}
			out := rendered(p, false)
			for _, want := range append(tc.want, "models", "exists and is not replaced: this import did not write it") {
				if !strings.Contains(out, want) {
					t.Errorf("the list lacks %q:\n%s", want, out)
				}
			}
			cfg, err := config.Load(cfgPath)
			if (err == nil) != tc.loads {
				t.Fatalf("Load: %v", err)
			}
			if tc.loads && (cfg.Uses.Main.Model != "other" || cfg.Agent.MaxTurns != 30) {
				t.Errorf("main = %+v", cfg.Uses.Main)
			}
			if tc.loads && strings.Contains(out, "does not start") {
				t.Errorf("a pair that loads is called one that does not:\n%s", out)
			}
		})
	}
}

// A failed write stops the import with an error, the exit status the
// command gives (design §4.3).
func TestAFailedWriteIsAnError(t *testing.T) {
	w := newWorld(t)
	from := seed(t, w, GemAgent, gemConfig)
	if err := os.MkdirAll(w.to.Config, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(w.to.Config, 0o755) })
	if err := Build(GemAgent, from, w.to, w.home, noEnv).Apply(); err == nil {
		t.Error("a write into a read-only directory reported success")
	}
}

// The older runtime's own variables are named, never their values.
func TestTheOlderRuntimesVariablesAreNamed(t *testing.T) {
	w := newWorld(t)
	env := map[string]string{"LAGENT_API_KEY": "sk-live", "LAGENT_MODEL": "m", "NAGENT_MODEL": "x"}
	p := Build(Lagent, w.from(Lagent), w.to, w.home, func(k string) string { return env[k] })
	out := rendered(p, true)
	if !strings.Contains(out, "LAGENT_MODEL, LAGENT_API_KEY") || strings.Contains(out, "sk-live") ||
		strings.Contains(out, "NAGENT_MODEL") || strings.Contains(out, "LAGENT_PROVIDER") {
		t.Errorf("variables listed wrongly:\n%s", out)
	}
	// The state root moves with the runtime's own variable.
	if d := SourceDirs(GemAgent, w.home, func(k string) string {
		if k == "GEMAGENT_STATE_DIR" {
			return "/elsewhere/"
		}
		return ""
	}); d.State != "/elsewhere" {
		t.Errorf("state = %q", d.State)
	}
}

// A link inside a skill is not followed; a skill reached through a link
// is copied from where it points.
func TestSkillLinks(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	elsewhere := filepath.Join(w.home, "shared", "beta")
	put(t, filepath.Join(elsewhere, "SKILL.md"), "beta\n")
	put(t, filepath.Join(w.home, "secret"), "do not copy\n")
	if err := os.MkdirAll(filepath.Join(from.Config, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(from.Config, "skills", "beta")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.home, "secret"), filepath.Join(elsewhere, "leak")); err != nil {
		t.Fatal(err)
	}
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	dst := filepath.Join(w.to.Config, "skills", "beta")
	if read(t, filepath.Join(dst, "SKILL.md")) != "beta\n" {
		t.Error("the linked skill was not copied")
	}
	if info, err := os.Lstat(dst); err != nil || info.Mode()&fs.ModeSymlink != 0 {
		t.Error("the copy is a link")
	}
	if present(filepath.Join(dst, "leak")) {
		t.Error("a link inside the skill was followed")
	}
	if out := rendered(p, false); !strings.Contains(out, "not followed, a link: leak") {
		t.Errorf("the unfollowed link is not listed:\n%s", out)
	}
}

// writeTOML writes what reads back the same, quoting what needs it.
func TestWriteTOMLRoundTrips(t *testing.T) {
	doc := map[string]any{
		"approval": map[string]any{
			"trusted_projects": []any{"/a b", `c"d`},
			"tools":            map[string]any{"mcp__x__*": "always", "plain": "never"},
		},
		"hooks": map[string]any{"pre_tool_use": []any{
			map[string]any{"matcher": "shell_exec", "command": "a\tb\\c\n\x01", "timeout_sec": int64(5)},
		}},
		"agent": map[string]any{"auto_compact": false, "max_turns": int64(7)},
		"empty": map[string]any{},
	}
	text, err := writeTOML(doc, []string{"agent"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "[agent]\n") {
		t.Errorf("order not kept:\n%s", text)
	}
	var back map[string]any
	if _, err := tomlDecode(text, &back); err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	hook := back["hooks"].(map[string]any)["pre_tool_use"].([]any)[0].(map[string]any)
	if hook["command"] != "a\tb\\c\n\x01" || hook["timeout_sec"] != int64(5) {
		t.Errorf("hook = %#v", hook)
	}
	if back["approval"].(map[string]any)["tools"].(map[string]any)["mcp__x__*"] != "always" {
		t.Errorf("quoted key lost:\n%s", text)
	}
	if _, err := writeTOML(map[string]any{"x": 1.5}, nil); err == nil {
		t.Error("an unsupported value was written")
	}
}

// What nagent would not start with is not written, neither file: the
// thinking level "none" is kind=openai's alone (design §2.3).
func TestAConvertedConfigThatWouldNotLoadIsNotWritten(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	put(t, filepath.Join(from.Config, "config.toml"), "[gcp]\nproject = \"p\"\n\n[model]\nname = \"m\"\nthinking = \"none\"\n")
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	if present(cfgPath) || present(config.ModelSetPath(cfgPath, "gemini")) {
		t.Error("an unloadable configuration was written")
	}
	if out := rendered(p, false); !strings.Contains(out, "what it converts to would not load") || !strings.Contains(out, "[model.main].thinking") {
		t.Errorf("no reason listed:\n%s", out)
	}
	if p.Writes() != 0 {
		t.Errorf("%d writes planned", p.Writes())
	}
}

// A model settings file that appears between the plan and the write is
// not replaced, and config.toml, written after it, is not written
// either: the import stops there.
func TestAModelSettingsFileThatAppearsAfterThePlanIsLeftAlone(t *testing.T) {
	w := newWorld(t)
	p := Build(GemAgent, seed(t, w, GemAgent, gemConfig), w.to, w.home, noEnv)
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	modelPath := config.ModelSetPath(cfgPath, "gemini")
	put(t, modelPath, "# written meanwhile\n")
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "appeared while importing") {
		t.Errorf("err = %v", err)
	}
	if read(t, modelPath) != "# written meanwhile\n" {
		t.Error("the file that appeared was replaced")
	}
	if present(cfgPath) {
		t.Error("config.toml was written after the model settings file was refused")
	}
}

// gem-agent's telemetry on Cloud Logging becomes [telemetry.cloud_logging]
// with [gcp]'s project written in it (design §23.6).
func TestImportGemAgentCloudLoggingTelemetry(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	put(t, filepath.Join(from.Config, "config.toml"), "[gcp]\nproject = \"p\"\n\n[model]\nname = \"m\"\n\n[telemetry]\nenabled = true\nendpoint = \"x:1\"\n")
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfg, err := config.Load(filepath.Join(w.to.Config, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cl := cfg.Telemetry.CloudLogging; !cl.Enabled || cl.Project != "p" || cfg.Telemetry.OTLP.Enabled {
		t.Errorf("telemetry = %+v", cfg.Telemetry)
	}
	out := rendered(p, false)
	if !strings.Contains(out, "[telemetry].endpoint not carried: it is for an otlp backend") {
		t.Errorf("the dropped key is not listed:\n%s", out)
	}
	if !strings.Contains(out, `[gcp].project → [telemetry.cloud_logging].project = "p"`) {
		t.Errorf("the project's new place is not listed:\n%s", out)
	}
}

// gem-agent could take its project from the environment, and its Cloud
// Logging followed it: with neither written, the file is still converted
// and the list names both keys to write (design §23.9).
func TestImportGemAgentCloudLoggingWithoutAProject(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	put(t, filepath.Join(from.Config, "config.toml"), "[model]\nname = \"m\"\n\n[telemetry]\nenabled = true\n")
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	text := read(t, cfgPath)
	if !strings.Contains(text, "[telemetry.cloud_logging]") || strings.Contains(text, "placeholder") {
		t.Errorf("the converted file:\n%s", text)
	}
	if model := read(t, config.ModelSetPath(cfgPath, "gemini")); !strings.Contains(model, "[backend.gemini]") || strings.Contains(model, "placeholder") {
		t.Errorf("the model settings file:\n%s", model)
	}
	out := rendered(p, false)
	for _, want := range []string{
		"[telemetry.cloud_logging].project is not written", "nagent starts once you write it in " + filepath.Join("~", ".config", "nagent", "config.toml"),
		"[backend.gemini].project is not written", "nagent starts once you write it in " + filepath.Join("~", ".config", "nagent", "models", "gemini.toml"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the list does not say %q:\n%s", want, out)
		}
	}
}

// gem-agent can take the project and the model from its environment: a
// config.toml that names neither is still converted, the two left
// unwritten with where to write them — and no variable offered, since
// nagent reads none (design §23.5, §23.9) — instead of the whole file
// being skipped (pre-release review).
func TestAConfigRelyingOnTheEnvironmentIsStillConverted(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	put(t, filepath.Join(from.Config, "config.toml"), "[agent]\nmax_turns = 12\n")
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	text := read(t, cfgPath)
	if !strings.Contains(text, "max_turns = 12") || strings.Contains(text, "placeholder") {
		t.Errorf("config.toml =\n%s", text)
	}
	model := read(t, config.ModelSetPath(cfgPath, "gemini"))
	if !strings.Contains(model, "[backend.gemini]") || strings.Contains(model, "placeholder") || strings.Contains(model, "project") {
		t.Errorf("the model settings file =\n%s", model)
	}
	out := rendered(p, false)
	for _, want := range []string{"[backend.gemini].project is not written", "[model.main].name is not written", "nagent starts once you write it in"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "NAGENT_") || strings.Contains(out, " or set ") {
		t.Errorf("the list offers a variable nagent does not read:\n%s", out)
	}
	// Something else wrong is still not written.
	w2 := newWorld(t)
	from2 := w2.from(GemAgent)
	put(t, filepath.Join(from2.Config, "config.toml"), "[agent]\nmax_turns = -1\n")
	apply(t, Build(GemAgent, from2, w2.to, w2.home, noEnv))
	cfg2 := filepath.Join(w2.to.Config, "config.toml")
	if present(cfg2) || present(config.ModelSetPath(cfg2, "gemini")) {
		t.Error("a file that is wrong for another reason was written")
	}
}

// What cannot be read is named, never dropped in silence (pre-release
// review): an unreadable snapshot.
func TestAnUnreadableSnapshotIsListed(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	esc := statedir.EscapeProject("/work/proj")
	put(t, filepath.Join(from.State, esc, statedir.Marker), "/work/proj\n")
	snap := filepath.Join(from.State, esc, "persistent.json")
	put(t, snap, "{}")
	if err := os.Chmod(snap, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(snap, 0o644) })
	out := rendered(Build(GemAgent, from, w.to, w.home, noEnv), true)
	if !strings.Contains(out, "not copied, "+filepath.Join(esc, "persistent.json")) {
		t.Errorf("the unreadable snapshot is not listed:\n%s", out)
	}
}

// A marker naming no absolute clean path names no project: its directory
// cannot steer the destination out of the state root (pre-release
// review).
func TestAMarkerThatIsNotAnAbsolutePathIsRefused(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	for _, marker := range []string{"..", ".", "work/proj", "/work/../proj"} {
		dir := filepath.Join(from.State, "-x"+strings.ReplaceAll(marker, "/", "_"))
		put(t, filepath.Join(dir, statedir.Marker), marker+"\n")
		put(t, filepath.Join(dir, "persistent.json"), "{}")
		if got := projectOf(dir); got != "" {
			t.Errorf("marker %q gave project %q", marker, got)
		}
	}
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	if out := rendered(p, true); !strings.Contains(out, "names no absolute path") {
		t.Errorf("the reason does not say the marker is invalid:\n%s", out)
	}
	apply(t, p)
	entries, _ := os.ReadDir(w.to.State)
	for _, e := range entries {
		t.Errorf("a snapshot was written for a marker that names no project: %s", e.Name())
	}
}

// Without hard links, a new file is still made, and still never over an
// existing one (pre-release review).
func TestWritingWithoutHardLinks(t *testing.T) {
	saved := linkFile
	linkFile = func(string, string) error { return &os.LinkError{Op: "link", Err: errNoLinks} }
	t.Cleanup(func() { linkFile = saved })
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := writeNew(path, []byte("one"), 0o600, 0o755); err != nil {
		t.Fatal(err)
	}
	if read(t, path) != "one" {
		t.Error("the content is wrong")
	}
	if err := writeNew(path, []byte("two"), 0o600, 0o755); err == nil || read(t, path) != "one" {
		t.Errorf("an existing file was replaced: %v", err)
	}
}

var errNoLinks = errors.New("operation not supported")

// A skill file that turns into a link after the plan is not followed and
// not written empty: the skill is left out whole (pre-release review).
func TestASkillThatChangesWhileImportingIsLeftOut(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	skill := filepath.Join(from.Config, "skills", "s")
	put(t, filepath.Join(skill, "SKILL.md"), "s\n")
	put(t, filepath.Join(skill, "run.sh"), "x\n")
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	if err := os.Remove(filepath.Join(skill, "run.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.home, "elsewhere"), filepath.Join(skill, "run.sh")); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(); err == nil || !strings.Contains(err.Error(), "changed while importing") {
		t.Errorf("err = %v", err)
	}
	if present(filepath.Join(w.to.Config, "skills", "s")) {
		t.Error("the skill was copied with a file it no longer had")
	}
}

// The second import of a gem-agent config that named no project writes
// its model settings file without one and says where to write it; no
// variable is offered (design §23.9).
func TestASecondImportWithoutAProjectSaysWhereToWriteIt(t *testing.T) {
	w := newWorld(t)
	apply(t, Build(Lagent, seed(t, w, Lagent, lagentConfig), w.to, w.home, noEnv))
	from := w.from(GemAgent)
	put(t, filepath.Join(from.Config, "config.toml"), "[model]\nname = \"gemini-3.8-flash\"\n\n[telemetry]\nenabled = true\n")
	cfgPath := filepath.Join(w.to.Config, "config.toml")
	before := read(t, cfgPath)
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	apply(t, p)
	if read(t, cfgPath) != before {
		t.Error("config.toml changed")
	}
	model := read(t, config.ModelSetPath(cfgPath, "gemini"))
	if !strings.Contains(model, `kind = "vertex"`) || strings.Contains(model, "placeholder") {
		t.Errorf("the model settings file =\n%s", model)
	}
	out := rendered(p, false)
	for _, want := range []string{"[backend.gemini].project is not written", "nagent starts once you write it in " + filepath.Join("~", ".config", "nagent", "models", "gemini.toml"), `write set = "gemini"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
	// config.toml is not this import's to write, so its Cloud Logging
	// project is not this import's to ask for.
	if strings.Contains(out, "[telemetry.cloud_logging].project is not written") || strings.Contains(out, "NAGENT_") {
		t.Errorf("the list asks for what it does not write:\n%s", out)
	}
}

// A skill file replaced by a link to a real file after the plan is not
// followed: the skill is left out, the file's target not copied
// (pre-release review, second pass).
func TestASkillFileTurnedIntoALinkToAFileIsNotFollowed(t *testing.T) {
	w := newWorld(t)
	from := w.from(GemAgent)
	skill := filepath.Join(from.Config, "skills", "s")
	put(t, filepath.Join(skill, "SKILL.md"), "s\n")
	put(t, filepath.Join(skill, "run.sh"), "x\n")
	secret := filepath.Join(w.home, "secret.txt")
	put(t, secret, "SECRET\n")
	p := Build(GemAgent, from, w.to, w.home, noEnv)
	if err := os.Remove(filepath.Join(skill, "run.sh")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(skill, "run.sh")); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(); err == nil {
		t.Error("the import followed the link")
	}
	if present(filepath.Join(w.to.Config, "skills", "s")) {
		t.Error("the skill was copied")
	}
}
