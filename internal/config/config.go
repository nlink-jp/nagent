// Package config loads nagent configuration following the org-standard
// Vertex AI schema: ~/.config/nagent/config.toml with env precedence
// NAGENT_* > GOOGLE_CLOUD_* > config file > built-in defaults.
package config

import (
	"github.com/nlink-jp/nagent/internal/backend"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/pathid"
	"regexp"

	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/nlink-jp/toml"
)

// Config is the nagent configuration.
type Config struct {
	// Backend holds the [backend.<name>] profiles and Model the
	// [model.<use>] tables (design §2.1). Uses is their resolved
	// assignment, filled by LoadWithOverrides (internal/backend).
	Backend map[string]BackendConfig `toml:"backend"`
	Model   ModelConfig              `toml:"model"`
	// Models are the named model sets, [models.<set>.<use>] (design
	// §14.2): each complete in itself, resolved against the profiles as
	// written, never the environment's.
	Models    map[string]ModelConfig `toml:"models"`
	Sandbox   SandboxConfig          `toml:"sandbox"`
	Agent     AgentConfig            `toml:"agent"`
	MCP       MCPConfig              `toml:"mcp"`
	TUI       TUIConfig              `toml:"tui"`
	Telemetry TelemetryConfig        `toml:"telemetry"`
	Approval  ApprovalConfig         `toml:"approval"`
	Hooks     HooksConfig            `toml:"hooks"`
	// Directories are the operator's added roots (gem-agent ADR-0099 §3).
	Directories DirectoriesConfig `toml:"directories"`
	// Worker is the Phase 3 worker's own settings (design §10.6).
	Worker WorkerConfig `toml:"worker"`
	// Background is what runs behind the conversation (design §20.14).
	Background BackgroundConfig `toml:"background"`

	// Sources records where each setting's effective value came from,
	// keyed by its TOML path ("model.main.name"). Four precedence layers with
	// nothing on screen is a design that assumes the operator remembers
	// them; /settings shows this instead (gem-agent ADR-0009).
	Sources map[string]string `toml:"-"`

	// Uses is the resolved assignment of profiles to the four uses.
	Uses backend.Assignment `toml:"-"`

	// SetUses is each named model set's resolved assignment (design
	// §14.2); UseModelSet puts one in place of Uses.
	SetUses map[string]backend.Assignment `toml:"-"`

	// asWritten is the profiles before the environment touched them: the
	// named sets resolve against it (design §14.2, D2).
	asWritten map[string]backend.Profile

	// Notes are facts startup reports and nothing else does: an
	// environment variable that was set but did not apply (design §2.4).
	Notes []string `toml:"-"`
}

// Provenance values used in Sources.
const (
	FromFlag    = "flag"
	FromEnv     = "env"
	FromFile    = "config.toml"
	FromDefault = "default"
)

func (c *Config) note(key, source string) {
	if c.Sources == nil {
		c.Sources = map[string]string{}
	}
	c.Sources[key] = source
}

// Source returns where a setting came from, for display.
func (c *Config) Source(key string) string {
	if s, ok := c.Sources[key]; ok {
		return s
	}
	return FromDefault
}

// ApprovalConfig carries the per-tool approval policy (gem-agent ADR-0008).
type ApprovalConfig struct {
	// Tools maps a tool name — or a trailing-wildcard prefix such as
	// "mcp__tor-exit-lookup__*" — to "always" or "never".
	Tools map[string]string `toml:"tools"`
	// TrustedProjects lists project directories whose own
	// .nagent.toml may REMOVE approvals. Everywhere else a project
	// file may only add them: a directory's contents are not necessarily
	// written by the operator, and cloning a repository must not be able
	// to switch the gate off (gem-agent ADR-0008 §4).
	TrustedProjects []string `toml:"trusted_projects"`
	// PinTrustedFiles keys project trust on content (gem-agent ADR-0074): the
	// agent-facing files are digested when trusted and a changed one
	// asks again before it is loaded. Default true; false restores the
	// gem-agent ADR-0023 behaviour (a trusted directory stays trusted whatever
	// its files come to contain).
	PinTrustedFiles bool `toml:"pin_trusted_files"`
}

// ProjectConfig is <project>/.nagent.toml — the project-scoped half
// of gem-agent ADR-0008. Deliberately tiny: it carries policy, nothing else. Model
// names, credentials and sandbox settings stay in the operator's own
// config, where a checked-out repository cannot reach them.
type ProjectConfig struct {
	Approval ProjectApproval `toml:"approval"`
	MCP      ProjectMCP      `toml:"mcp"`
}

// ProjectMCP is the project file's [mcp] table. It carries `exclude`
// and nothing else: a project may only REMOVE tools from the session
// (gem-agent ADR-0077 §2), which is why it needs no trust condition — narrowing
// is the only composition available to it.
type ProjectMCP struct {
	Exclude []string `toml:"exclude"`
}

// ProjectApproval is the project file's [approval] table.
type ProjectApproval struct {
	Tools map[string]string `toml:"tools"`
}

// ProjectFileName is the project-scoped config file.
const ProjectFileName = ".nagent.toml"

// LoadProject reads <dir>/.nagent.toml. A missing file is not an
// error. Unknown keys are, for the same reason as in the main config:
// a policy that does not do what it says is worse than no policy.
func LoadProject(dir string) (*ProjectConfig, error) {
	path := filepath.Join(dir, ProjectFileName)
	var cfg ProjectConfig
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return &cfg, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	// Untrusted input read before the trust prompt (gem-agent ADR-0072 §4.5): a
	// bounded read, then the decode — never the file whole.
	raw, err := readCapped(path, ProjectFileCap)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	_, err = toml.Decode(string(raw), &cfg)
	var unknown *toml.UnknownKeysError
	if err != nil && !errors.As(err, &unknown) {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if unknown != nil {
		undecoded := unknown.Keys
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("unknown key(s) in %s: %s (this file carries [approval.tools] and [mcp].exclude only)",
			path, strings.Join(keys, ", "))
	}
	return &cfg, nil
}

// TrustsProject reports whether the operator listed dir as a project
// whose own policy file may remove approvals. Both sides are compared
// as resolved paths (gem-agent ADR-0021): dir arrives symlink-resolved (/tmp is
// /private/tmp on macOS), so raw string equality made a trust entry
// under a symlinked path silently never match — and the startup note
// told the operator to add exactly the path that would not work.
func (c *Config) TrustsProject(dir string) bool {
	canon := canonicalPath(dir)
	for _, p := range c.Approval.TrustedProjects {
		// By the volume's sense of a name, not spelling (gem-agent ADR-0101): an
		// entry typed in one Unicode form still names the directory the
		// kernel spells in the other.
		if pathid.Same(canonicalPath(expandHome(p)), canon) {
			return true
		}
	}
	return false
}

// canonicalPath cleans and symlink-resolves; a path that does not
// resolve (not yet existing) falls back to the cleaned form.
func canonicalPath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// expandHome resolves a leading ~ so trusted_projects entries may be
// written the way operators write paths.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// DirectoriesConfig lists the directories the operator adds as roots
// beside the project (gem-agent ADR-0099): Write ones the file tools and the write
// and operator lanes write like the project, Read ones nothing writes.
// Nothing in them is loaded — no instructions, servers, policy or
// skills. Global config only: the project file refuses the table (its
// loader takes [approval.tools] and [mcp].exclude alone), so a
// repository cannot grant itself writes outside itself.
// WorkerConfig is [worker]: env replaces what `nagent worker install`
// reads from the login shell, for the variables it reads — never a
// secret, since the plist it goes into is readable by anyone (design
// §10.6).
type WorkerConfig struct {
	Env map[string]string `toml:"env"`
	// Runbooks is the runbook set's directory (design §11.2); "~" is
	// the home directory. Empty: DefaultRunbooks (design §12.7); when
	// that does not exist either, the worker runs and starts nothing.
	Runbooks string `toml:"runbooks"`
	// Notify is where the worker tells what it stopped (design §16.4).
	// Only this file sets it: a project's .nagent.toml has no [worker].
	Notify NotifyConfig `toml:"notify"`
}

// NotifyConfig is [worker.notify].
type NotifyConfig struct {
	// Desktop says whether Notification Center is used; true when left
	// out.
	Desktop *bool `toml:"desktop"`
	// Command is a command the operator wrote, as an argument array
	// (no shell), handed each notice as JSON on its stdin.
	Command []string `toml:"command"`
}

// DesktopOn is Desktop with its default.
func (n NotifyConfig) DesktopOn() bool { return n.Desktop == nil || *n.Desktop }

// validateNotify refuses a command the worker could not start as
// written: an empty one, or a program not named by an absolute path,
// which would be searched for in PATH (design §16.4, J2). Where the
// file lies is checked when the worker uses it.
func validateNotify(n NotifyConfig) error {
	if n.Command == nil {
		return nil
	}
	if len(n.Command) == 0 || n.Command[0] == "" {
		return errors.New("worker.notify.command is empty: name a program by its absolute path, or leave the key out")
	}
	if !filepath.IsAbs(n.Command[0]) {
		return fmt.Errorf("worker.notify.command: %q is not an absolute path; the worker does not search PATH for it", n.Command[0])
	}
	return nil
}

// RunbooksDir is Runbooks with a leading ~ resolved, or DefaultRunbooks
// when none is set ("" when the home directory is unknown).
func (w WorkerConfig) RunbooksDir() string {
	if w.Runbooks == "" {
		return DefaultRunbooks()
	}
	return expandHome(w.Runbooks)
}

// DefaultRunbooks is the runbook set used when [worker].runbooks names
// none: runbooks/ beside the default configuration file (design §12.7,
// RFP addendum A.2).
func DefaultRunbooks() string {
	p, err := DefaultPath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "runbooks")
}

// validateRunbooks refuses a relative [worker].runbooks: it would be
// read against whatever directory the reader started in — the worker
// under launchd, a session in its project — so the worker and the
// places a session protects (design §12.7) could name two directories.
func validateRunbooks(p string) error {
	if p == "" {
		return nil
	}
	if d := (WorkerConfig{Runbooks: p}).RunbooksDir(); !filepath.IsAbs(d) {
		return fmt.Errorf("worker.runbooks must be an absolute path or start with ~/ (got %q)", p)
	}
	return nil
}

// WorkerRunbooks reads only [worker].runbooks from the file at path, with
// a leading ~ resolved: DefaultRunbooks when the file does not exist or
// names none.
// It does not validate the rest of the file, so the places nagent
// protects (design §12.7, G1) do not depend on a backend being
// configured.
func WorkerRunbooks(path string) (string, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return DefaultRunbooks(), nil
	}
	var only struct {
		Worker struct {
			Runbooks string `toml:"runbooks"`
		} `toml:"worker"`
	}
	if _, err := toml.DecodeFile(path, &only, toml.AllowUnknownKeys()); err != nil {
		return "", err
	}
	if err := validateRunbooks(only.Worker.Runbooks); err != nil {
		return "", err
	}
	return WorkerConfig{Runbooks: only.Worker.Runbooks}.RunbooksDir(), nil
}

type DirectoriesConfig struct {
	Write []string `toml:"write"`
	Read  []string `toml:"read"`
}

// Paths returns the lists with a leading ~ resolved, the way operators
// write paths. RefuseRoot resolves and judges them.
func (d DirectoriesConfig) Paths() (write, read []string) {
	for _, p := range d.Write {
		write = append(write, expandHome(p))
	}
	for _, p := range d.Read {
		read = append(read, expandHome(p))
	}
	return write, read
}

// BackgroundConfig is [background] (design §20.14).
type BackgroundConfig struct {
	// NoticeTurns bounds the turns notices may start between two of
	// the operator's own turns (design §20.6). 0: a notice never starts
	// a turn; it waits for the operator's next input.
	NoticeTurns int `toml:"notice_turns"`
	// MaxJobs is how many background jobs may run at once (design
	// §20.8). 0: shell_exec has no background form. Read at start: it
	// decides the declaration, which does not change in a session.
	MaxJobs int `toml:"max_jobs"`
	// JobTimeoutSec is a background job's time limit, counted while the
	// machine is awake (design §20.8).
	JobTimeoutSec int `toml:"job_timeout_sec"`
}

// TUIConfig controls the interactive UI appearance.
type TUIConfig struct {
	// Theme: "auto" (detect background before startup), "dark", "light",
	// or "plain" (no colors at all — the escape hatch for terminal
	// themes that fight any styling).
	Theme string `toml:"theme"`
	// Language: "auto" (LC_ALL → LC_MESSAGES → LANG, POSIX-style),
	// "ja", or "en" — the language of the interactive chrome
	// (gem-agent ADR-0029). Resolved once at startup.
	Language string `toml:"language"`
	// ShowThoughts streams the model's thought summaries into the live
	// area (gem-agent ADR-0033 §3). Display-only — never stored or replayed.
	ShowThoughts bool `toml:"show_thoughts"`
	// Images: "auto" (ask the terminal once, before the UI starts),
	// "off", or a protocol forced by name — "iterm" or "kitty" — for the
	// case where the probe is wrong (gem-agent ADR-0089 §7). Inside a multiplexer
	// "auto" resolves to off — because the one measured rendering a
	// payload stranded a frame for every image, not because passthrough
	// is someone else's configuration, which is the reason that ADR
	// refuses.
	Images string `toml:"images"`
	// Notify: how a dialog left waiting on the operator is told to the
	// terminal (gem-agent ADR-0104) — "bell" (one BEL, the default), "osc9" (an
	// OSC 9 desktop notification with a fixed body, then a BEL), or
	// "off". Read once at start; the TUI only.
	Notify string `toml:"notify"`
	// Diagram picks the font mermaid diagrams are drawn in where Images
	// draws (gem-agent ADR-0092 §6). User config only: the project config has no
	// [tui] table. Deliberately not validated here — a display font is
	// not worth a session, so a bad setting is a banner line at start,
	// never a refusal to start.
	Diagram DiagramConfig `toml:"diagram"`
}

// DiagramConfig is [tui.diagram]. Every field empty means Hiragino Sans
// W3 / W6.
type DiagramConfig struct {
	// Font is a .ttf, .otf or .ttc file for body text; FontName picks a
	// face in it by full or PostScript name (empty: the first face).
	Font     string `toml:"font"`
	FontName string `toml:"font_name"`
	// BoldFont is the bold face's file (entity names, frame titles);
	// empty means the body face.
	BoldFont     string `toml:"bold_font"`
	BoldFontName string `toml:"bold_font_name"`
}

// Files returns Font and BoldFont with a leading ~ expanded.
func (d DiagramConfig) Files() (font, bold string) {
	x := func(p string) string {
		if p == "" {
			return ""
		}
		return expandHome(p)
	}
	return x(d.Font), x(d.BoldFont)
}

// TelemetryConfig is the audit log (gem-agent ADR-0035, design §6.1): three
// destinations, each on or off, all writing the same events. Deliberately
// absent from ProjectConfig: an exporter is an egress channel, and a
// cloned repository must not be able to enable it or redirect it.
type TelemetryConfig struct {
	Local        LocalTelemetry        `toml:"local"`
	OTLP         OTLPTelemetry         `toml:"otlp"`
	CloudLogging CloudLoggingTelemetry `toml:"cloud_logging"`
}

// LocalTelemetry is the log on this machine (design §6.2): one JSON line
// per event under the state root, a file per day, on by default.
type LocalTelemetry struct {
	Enabled bool `toml:"enabled"`
	// MaxFileBytes caps one day's file; past it the day's events are
	// dropped and counted.
	MaxFileBytes int64 `toml:"max_file_bytes"`
	// RetainDays is how many days of files are kept; older ones are
	// removed at startup.
	RetainDays int `toml:"retain_days"`
}

// OTLPTelemetry sends to an OpenTelemetry collector (gem-agent's
// backend = "otlp-grpc" | "otlp-http").
type OTLPTelemetry struct {
	Enabled  bool   `toml:"enabled"`
	Protocol string `toml:"protocol"` // grpc | http
	Endpoint string `toml:"endpoint"`
	Insecure bool   `toml:"insecure"`
	// HeadersFile: JSON file of OTLP auth headers (mode 0600). A file
	// survives launchd/cron/fresh shells; the env variable does not.
	HeadersFile string `toml:"headers_file"`
}

// CloudLoggingTelemetry sends to Cloud Logging through the same ADC as
// Vertex (gem-agent's backend = "gcp").
type CloudLoggingTelemetry struct {
	Enabled bool `toml:"enabled"`
	// Project is the project written; empty resolves from the profiles
	// (design §6.1) into ResolvedProject.
	Project         string `toml:"project"`
	ResolvedProject string `toml:"-"`
}

// MCPConfig controls the MCP client. Server definitions live in the
// project's .mcp.json (Claude Code format), not here — drop-in
// compatibility is the point.
type MCPConfig struct {
	Enabled        bool `toml:"enabled"`
	CallTimeoutSec int  `toml:"call_timeout_sec"`
	// StartupTimeoutSec bounds a server's start — spawn and opening it
	// (the server/discover probe and, for an earlier server, initialize)
	// — separately from a tool call. They
	// are different things: a call's budget is how long the work may
	// take, a handshake's is how long a server may take to say hello,
	// and the servers that are slow to greet are slow because of
	// something off this machine (a remote MCP over HTTPS). It is a
	// separate number rather than a smaller one on purpose: cutting a
	// slow server off at startup does not save time overall, because the
	// session then has to reconnect it.
	StartupTimeoutSec int `toml:"startup_timeout_sec"`
	// Exclude names MCP servers, or single functions of them
	// ("obsidian/patch_vault_file"), that this session does not have
	// (gem-agent ADR-0077). An excluded server is never started. Everything not
	// named here is declared, so an operator who sets nothing sees
	// today's behaviour and .mcp.json keeps the meaning it has.
	Exclude []string `toml:"exclude"`
	// Advertise decides what the model is shown of the connected
	// servers (gem-agent ADR-0083): "all" (the default — every registered tool is
	// declared, today's behaviour) or "on-request" (tools are declared
	// only once loaded: by the model through find_tools / mcp_load, or
	// by the operator through Preload, --allow, or /mcp load).
	Advertise string `toml:"advertise"`
	// Preload names servers advertised from the start under
	// "on-request" — what the operator uses every session. Ignored
	// under "all", where everything is advertised anyway.
	Preload []string `toml:"preload"`
}

// OnRequest reports whether MCP tools are advertised on request
// (gem-agent ADR-0083) rather than all at once.
func (m MCPConfig) OnRequest() bool { return m.Advertise == "on-request" }

// BackendConfig is one [backend.<name>] table (design §2.1). Which items
// apply depends on Kind; an item of the other kind is a startup error.
type BackendConfig struct {
	Kind string `toml:"kind"`
	// kind = "vertex".
	Project  string `toml:"project"`
	Location string `toml:"location"`
	// Safety selects the configurable content-filter thresholds:
	// "default" (the provider's own), "relaxed" (block only high-
	// confidence hits), or "off". Security work trips the dangerous-
	// content filter on ordinary material, so the escape hatch is
	// explicit rather than silent — and some filters cannot be turned
	// off at any setting.
	Safety string `toml:"safety"`
	// Bucket, when set, routes audio/video attachments through this
	// GCS bucket as gs:// URIs (gem-agent ADR-0027). Empty = inline media
	// only, under the inline size cap.
	Bucket string `toml:"bucket"`
	// kind = "openai".
	Provider string `toml:"provider"`
	BaseURL  string `toml:"base_url"`
	APIKey   string `toml:"api_key"`
	// APIKeyFile names a file holding the key, for a worker under
	// launchd, where NAGENT_API_KEY does not exist (design §10.6,
	// decision P5). It must be the user's, mode 0600 or stricter, and
	// sit where the sandbox already denies reads (credential material,
	// e.g. ~/.config/nagent/keys/), so read-lane commands cannot read it.
	APIKeyFile string `toml:"api_key_file"`
	Trace      string `toml:"trace"`
}

// UseTable is one [model.<use>] table. The model name is always
// config-driven — model IDs churn, so there is no built-in default and
// hardcoding one anywhere else is a bug.
type UseTable struct {
	Backend  string `toml:"backend"`
	Name     string `toml:"name"`
	Thinking string `toml:"thinking"`
	// ContextWindow overrides the context window size shown in the TUI
	// footer. 0 (default) auto-detects from the model metadata.
	ContextWindow int `toml:"context_window"`
}

// ModelConfig holds the four [model.<use>] tables: the main model, the
// model tier (risk evaluation and progress review, gem-agent ADR-0082),
// the summary model of summarize_file and web_fetch (gem-agent ADR-0014),
// and the find_tools librarian (gem-agent ADR-0083). How an unwritten use
// resolves is internal/backend's.
type ModelConfig struct {
	Main      UseTable `toml:"main"`
	Risk      UseTable `toml:"risk"`
	Summary   UseTable `toml:"summary"`
	Librarian UseTable `toml:"librarian"`
}

func (m ModelConfig) table(p backend.Purpose) *UseTable {
	switch p {
	case backend.Risk:
		return &m.Risk
	case backend.Summary:
		return &m.Summary
	case backend.Librarian:
		return &m.Librarian
	}
	return &m.Main
}

// thinkingLevels are the words a thinking-level key accepts, lowest
// first (gem-agent ADR-0025, gem-agent ADR-0118). Which of them a model takes is the API's
// call, so there is no table of models here.
//
// The list lives in internal/backend, which also knows the kind-specific
// words ("none" and "max", kind=openai only — design §2.3, §21.3).

// ThinkingLevels returns the level words every kind takes, lowest first.
// The predicate, the validation errors, and the words /thinking and the
// /settings row take are backend.ThinkingWords(kind): this list, and on
// kind=openai the two words around it.
func ThinkingLevels() []string { return backend.ThinkingLevels() }

// ValidThinking reports whether s is an accepted thinking-level value on a
// profile of kind k: one of backend.ThinkingWords(k), or empty for the
// model's own default.
func ValidThinking(k backend.Kind, s string) bool { return backend.ValidThinking(k, s) }

// SandboxConfig controls the sandbox-exec wrapper for shell_exec.
type SandboxConfig struct {
	Enabled bool `toml:"enabled"`
	// ReadLaneDenyExec adds programs the read lane may not launch, by
	// name or absolute path, to sandbox.DefaultDenyExec (gem-agent ADR-0073).
	ReadLaneDenyExec []string `toml:"read_lane_deny_exec"`
	// ReadLanePrompts keeps the approval prompt for read-lane commands
	// (gem-agent ADR-0073 §5 — the opt-out from "runs unasked"): the kernel cage
	// still applies, the operator is asked as for any other call.
	ReadLanePrompts bool `toml:"read_lane_prompts"`
	// ScratchCaches is the table of toolchain caches redirected into
	// session directories (gem-agent ADR-0084 §1): environment variable → a
	// directory name. Every shell_exec runs with each variable pointing
	// at that name — in the scratch for the read lane, in the session's
	// separate approved cache for the others (gem-agent ADR-0109) — so a build cache no lane
	// may write under ~/Library stops sending inspection to the write
	// lane. Only regenerable caches belong here; the default row is
	// Go's. An empty value removes a row (the default one included).
	// Global config only: a project file could otherwise aim a loader
	// variable at a directory the read lane writes.
	ScratchCaches map[string]string `toml:"scratch_caches"`
}

// Caches is the scratch-cache table with removed rows dropped and the
// values as directory names: what laneEnv consumes.
func (s SandboxConfig) Caches() map[string]string {
	out := map[string]string{}
	for name, dir := range s.ScratchCaches {
		if dir != "" {
			out[name] = dir
		}
	}
	return out
}

// scratchCacheName is the shape of an environment variable name.
var scratchCacheName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// scratchCacheReserved are variables the table may not set: the ones
// laneEnv already decides, and the loader variables, which would turn
// a directory the read lane writes into code the approved lanes load.
var scratchCacheReserved = map[string]bool{"PATH": true, "HOME": true, "TMPDIR": true, "TMP": true, "TEMP": true, "SHELL": true, "USER": true}

func validateScratchCaches(caches map[string]string) error {
	for name, dir := range caches {
		switch {
		case !scratchCacheName.MatchString(name):
			return fmt.Errorf("sandbox.scratch_caches: %q is not an environment variable name", name)
		case scratchCacheReserved[name], strings.HasPrefix(name, "DYLD_"), strings.HasPrefix(name, "LD_"):
			return fmt.Errorf("sandbox.scratch_caches: %s cannot be redirected (not a cache)", name)
		case dir == "":
			// A removed row.
		case dir == "." || dir == ".." || strings.ContainsAny(dir, `/\`):
			return fmt.Errorf("sandbox.scratch_caches: %s = %q must be a single directory name under the scratch", name, dir)
		}
	}
	return nil
}

// AgentConfig holds agent-loop tunables.
type AgentConfig struct {
	MaxTurns        int `toml:"max_turns"`
	ShellTimeoutSec int `toml:"shell_timeout_sec"`
	// AutoApprove starts sessions in auto-approve mode (gem-agent ADR-0004).
	// Default false: weakening the primary defense is opt-in.
	AutoApprove bool `toml:"auto_approve"`
	// AutoCompact summarises older history when the context window fills
	// (gem-agent ADR-0006). Default true — unlike auto-approve this weakens no
	// defense, and a session that dies at the window is not a fallback.
	AutoCompact bool `toml:"auto_compact"`
	// CompactAtPct is the share of the model's input window at which
	// compaction fires.
	CompactAtPct int `toml:"compact_at_pct"`
	// ReadOnly starts the session with its lane ceiling in force
	// (gem-agent ADR-0080 §1), on an axis of its own: auto-approve decides who
	// answers the gate, this decides what the session may reach at all.
	ReadOnly bool `toml:"read_only"`
	// ReadOnlyAuto arms the watcher that may raise the ceiling from what
	// the operator types. Independent of ReadOnly: arming it restricts
	// nothing yet, and a ceiling that is lifted leaves it armed.
	ReadOnlyAuto bool `toml:"read_only_auto"`
}

// HooksConfig holds operator hooks: pre-tool (gem-agent ADR-0044) and the two
// context events, session start and prompt submit (gem-agent ADR-0069). Global
// config only: a project-level hook would let a cloned repository
// execute an arbitrary command on every tool call or turn (gem-agent ADR-0044 §5).
type HooksConfig struct {
	PreToolUse       []HookEntry `toml:"pre_tool_use"`
	SessionStart     []HookEntry `toml:"session_start"`
	UserPromptSubmit []HookEntry `toml:"user_prompt_submit"`
	SessionEnd       []HookEntry `toml:"session_end"`
}

// HookEntry is one configured hook. For pre_tool_use, Matcher is an
// exact tool name, a "a|b" alternation, or "*", matched against both
// nagent's and Claude Code's vocabulary; for session_start it
// selects the source (startup, resume, clear) and may be omitted;
// user_prompt_submit takes none. Command runs via sh -c with the Claude
// Code JSON payload of its event on stdin.
type HookEntry struct {
	Matcher    string `toml:"matcher"`
	Command    string `toml:"command"`
	TimeoutSec int    `toml:"timeout_sec"` // 0 = default
}

// DefaultPath returns the org-standard per-tool config path.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "nagent", "config.toml"), nil
}

// NamedPath returns path, the config file an operator named (--config),
// after checking that it is there. Only the default location may be
// absent — env vars alone can carry a complete config — because nobody
// named it. A named file that is not there is a mistyped path. Read as
// an empty file, it started the session on the defaults and the
// environment without a word, or stopped it far from the cause ("no
// backend profile"), and `nagent trust` answered from the policy file
// beside that path alone.
func NamedPath(path string) (string, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return "", fmt.Errorf("config file %s does not exist: a config file that is named must exist (only the default location may be absent)", path)
	}
	// Any other failure to read it is the loader's to report.
	return path, nil
}

func defaults() Config {
	return Config{
		Sandbox:    SandboxConfig{Enabled: true, ScratchCaches: map[string]string{"GOCACHE": "go-build"}},
		Approval:   ApprovalConfig{PinTrustedFiles: true},
		Agent:      AgentConfig{MaxTurns: 50, ShellTimeoutSec: 120, AutoCompact: true, CompactAtPct: 80},
		MCP:        MCPConfig{Enabled: true, CallTimeoutSec: 60, StartupTimeoutSec: 30, Advertise: "all"},
		TUI:        TUIConfig{Theme: "auto", Language: "auto", ShowThoughts: true, Images: "auto", Notify: "bell"},
		Background: BackgroundConfig{NoticeTurns: 20, MaxJobs: 4, JobTimeoutSec: 3600},
		Telemetry: TelemetryConfig{
			Local: LocalTelemetry{Enabled: true, MaxFileBytes: 16 << 20, RetainDays: 30},
			OTLP:  OTLPTelemetry{Protocol: "grpc", Endpoint: "localhost:4317"},
		},
	}
}

// Overrides carries CLI-flag values, which sit at the top of the
// precedence order: flags > NAGENT_* > GOOGLE_CLOUD_* > file > defaults.
type Overrides struct {
	Model string
	// Thinking overrides [model.main].thinking for this run. The literal
	// "default" clears a configured level back to the model default —
	// the empty string already means "flag not given", so clearing
	// needs its own word.
	Thinking string
	// MCP overrides [mcp].enabled for this run: "on" or "off"
	// (gem-agent ADR-0039). "off" is the one-shot pipeline case — no server
	// child is spawned; "on" forces MCP against a config that
	// disables it. Empty means the flag was not given.
	MCP string
	// ReadOnly overrides [agent].read_only for this run (gem-agent ADR-0080):
	// "on" or "off", empty when neither flag was given. Unlike Auto this
	// is not one-way — --writable exists precisely so a run can step out
	// of a configured ceiling, per invocation and visibly.
	ReadOnly string
	// ReadOnlyAuto overrides [agent].read_only_auto: "on" or "off",
	// empty when no flag moved it. Not one-way — --writable means "this
	// run is writable", which includes not being watched, or a
	// configured watcher would re-tighten what the flag just released.
	ReadOnlyAuto string
	// Auto arms auto-approve for this run (gem-agent ADR-0053). One-way: the
	// flag can only arm, so false simply means "flag not given" and
	// the config value stands.
	Auto bool
}

// Load reads the config with no CLI overrides.
func Load(path string) (*Config, error) {
	return LoadWithOverrides(path, Overrides{})
}

// LoadWithOverrides reads the config file at path (missing file is not an
// error — env vars alone can carry a complete config; a path the operator
// named goes through NamedPath first, which is one), applies env and
// flag overrides, and validates. Unknown keys in the file are an error
// (strict decode): a typo like [modle] silently ignored would surface as
// a confusing runtime failure far from its cause.
func LoadWithOverrides(path string, ov Overrides) (*Config, error) {
	return loadWith(path, ov, os.Getenv)
}

// LoadAsWorker reads the config as the worker under launchd does (design
// §14.3): with none of the NAGENT_* and GOOGLE_CLOUD_* variables, which
// launchd does not give it, and no flag. The process's environment is
// read, never changed.
func LoadAsWorker(path string) (*Config, error) {
	return LoadAsWorkerWithOverrides(path, Overrides{})
}

// LoadAsWorkerWithOverrides is LoadAsWorker with the flags a worker's
// child runs with (design §14.3, D2).
func LoadAsWorkerWithOverrides(path string, ov Overrides) (*Config, error) {
	return loadWith(path, ov, WorkerGetenv(os.Getenv))
}

// WorkerGetenv is getenv with the NAGENT_* and GOOGLE_CLOUD_* names
// unset, as launchd starts the worker (manual 15.13).
func WorkerGetenv(getenv func(string) string) func(string) string {
	return func(k string) string {
		if strings.HasPrefix(k, "NAGENT_") || strings.HasPrefix(k, "GOOGLE_CLOUD_") {
			return ""
		}
		return getenv(k)
	}
}

func loadWith(path string, ov Overrides, getenv func(string) string) (*Config, error) {
	cfg, err := decodeFile(path)
	if err != nil {
		return nil, err
	}

	cfg.applyProfileDefaults()
	cfg.asWritten = cfg.profiles()
	if err := applyEnv(&cfg, getenv); err != nil {
		return nil, err
	}

	if ov.Model != "" {
		cfg.Model.Main.Name = ov.Model
		cfg.note("model.main.name", FromFlag)
	}
	if ov.Thinking != "" {
		if ov.Thinking == "default" {
			cfg.Model.Main.Thinking = ""
		} else {
			cfg.Model.Main.Thinking = ov.Thinking
		}
		cfg.note("model.main.thinking", FromFlag)
	}
	switch ov.MCP {
	case "":
	case "on", "off":
		cfg.MCP.Enabled = ov.MCP == "on"
		cfg.note("mcp.enabled", FromFlag)
	default:
		return nil, fmt.Errorf("--mcp must be on or off (got %q)", ov.MCP)
	}
	if ov.Auto {
		cfg.Agent.AutoApprove = true
		cfg.note("agent.auto_approve", FromFlag)
	}
	switch ov.ReadOnly {
	case "":
	case "on", "off":
		cfg.Agent.ReadOnly = ov.ReadOnly == "on"
		cfg.note("agent.read_only", FromFlag)
	default:
		return nil, fmt.Errorf(`read-only override must be "on" or "off" (got %q)`, ov.ReadOnly)
	}
	switch ov.ReadOnlyAuto {
	case "":
	case "on", "off":
		cfg.Agent.ReadOnlyAuto = ov.ReadOnlyAuto == "on"
		cfg.note("agent.read_only_auto", FromFlag)
	default:
		return nil, fmt.Errorf(`read-only-auto override must be "on" or "off" (got %q)`, ov.ReadOnlyAuto)
	}

	if err := cfg.settle(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// decodeFile is the defaults with the file at path decoded over them,
// strictly. A file that is not there is the defaults; one that cannot
// be read or decoded, or holds a key nagent does not know, is an error.
// Nothing else is applied: no environment, no flag, no validation.
func decodeFile(path string) (Config, error) {
	cfg := defaults()
	if _, err := os.Stat(path); err == nil {
		md, err := toml.DecodeFile(path, &cfg)
		if err := cfg.decoded(md, err, path); err != nil {
			return Config{}, err
		}
	} else if !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	}
	return cfg, nil
}

// FileTrust is what `nagent trust` reads of a config file.
type FileTrust struct {
	// Listed: [approval].trusted_projects lists the project.
	Listed bool
	// Pins: [approval].pin_trusted_files. A start compares the trusted
	// files' content only when it is true, which is the default.
	Pins bool
}

// ReadFileTrust reads the config file at path for the two things `nagent
// trust` asks of the configuration: whether trusted_projects lists dir,
// and whether a start compares the trusted files' content. It reads the
// file alone: whether the file, the environment and the flags of a start
// make a whole configuration, and whether its values are valid, is the
// start's to say, and `nagent trust` takes none of those flags — a file
// that leaves the model to --model would otherwise fail here. A file
// that is not there is the defaults: nothing listed, content compared.
// One that cannot be read or decoded is an error: read as listing
// nothing, it answered "undecided" for a project the file trusts,
// without a word.
func ReadFileTrust(path, dir string) (FileTrust, error) {
	cfg, err := decodeFile(path)
	if err != nil {
		return FileTrust{}, err
	}
	return FileTrust{Listed: cfg.TrustsProject(dir), Pins: cfg.Approval.PinTrustedFiles}, nil
}

// decoded finishes a decode of the file at path into c: the keys the
// file set are recorded as its own, and an unknown key is an error.
func (c *Config) decoded(md toml.MetaData, err error, path string) error {
	var unknown *toml.UnknownKeysError
	if err != nil && !errors.As(err, &unknown) {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	// IsDefined tells us exactly which keys the file set, which is
	// the only honest way to say "this came from the file" rather
	// than "this happens to differ from the default".
	for _, key := range trackedKeys {
		if md.IsDefined(strings.Split(key, ".")...) {
			c.note(key, FromFile)
		}
	}
	for name := range c.Backend {
		for _, field := range backendFields {
			if md.IsDefined("backend", name, field) {
				c.note("backend."+name+"."+field, FromFile)
			}
		}
	}
	if unknown != nil {
		undecoded := unknown.Keys
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return fmt.Errorf("unknown key(s) in %s: %s%s", path, strings.Join(keys, ", "), oldShapeHint(keys))
	}
	return nil
}

// oldShapeHint names gem-agent's [telemetry] shape when the unknown keys
// are its, so the error says what to write instead.
func oldShapeHint(keys []string) string {
	for _, k := range keys {
		switch k {
		case "telemetry.enabled", "telemetry.backend", "telemetry.endpoint", "telemetry.insecure", "telemetry.headers_file":
			return " — that is gem-agent's [telemetry]; nagent's has the tables [telemetry.local], [telemetry.otlp] and [telemetry.cloud_logging] (`nagent import gem-agent` converts it)"
		}
	}
	return ""
}

// settle validates c and resolves the uses to their profiles: [model.*]
// against the profiles as the environment left them, each named set
// against the profiles as written (design §14.2).
func (c *Config) settle() error {
	if err := c.validate(); err != nil {
		return err
	}
	uses, err := backend.Resolve(c.profiles(), c.Model.useConfigs())
	if err != nil {
		return err
	}
	c.Uses = uses
	if err := c.validateUses(); err != nil {
		return err
	}
	return c.settleSets()
}

// modelSetName is what a model set's name may be (design §14.2).
var modelSetName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// DefaultModelSet is the reserved name of [model.*] (design §14.4).
const DefaultModelSet = "default"

// settleSets resolves every named set; one that does not resolve is a
// configuration error naming it (decision Q14-3).
func (c *Config) settleSets() error {
	profiles := c.asWritten
	if profiles == nil {
		profiles = c.profiles()
	}
	c.SetUses = map[string]backend.Assignment{}
	keys := map[string]string{}
	for _, name := range c.ModelSetNames() {
		table := "models." + name
		switch {
		case name == DefaultModelSet:
			return fmt.Errorf("[models.%s]: %q is reserved for [model.*] and cannot name a model set", name, DefaultModelSet)
		case !modelSetName.MatchString(name):
			return fmt.Errorf("[models.%s]: a model set's name takes lowercase letters, digits and -, at most 32", name)
		case c.Models[name].Main == (UseTable{}):
			return fmt.Errorf("[%s] has no main: a model set is complete in itself and takes nothing from [model.*] — write [%s.main]", table, table)
		}
		uses, err := backend.ResolveTable(table, profiles, c.Models[name].useConfigs())
		if err != nil {
			return err
		}
		if err := c.setKeys(&uses, keys); err != nil {
			return err
		}
		if err := checkContextWindow(table, uses); err != nil {
			return err
		}
		c.SetUses[name] = uses
	}
	return nil
}

// setKeys gives a set's uses on a profile with api_key_file the file's
// key. The profiles a set resolves against are copied before the
// environment and before validation reads the file, so the key would be
// empty; and NAGENT_API_KEY, which wins for [model.*], never reaches a
// set (design §14.2, D2). keys caches each profile's key.
func (c *Config) setKeys(a *backend.Assignment, keys map[string]string) error {
	for _, u := range []*backend.Use{&a.Main, &a.Risk, &a.Summary, &a.Librarian} {
		b := c.Backend[u.Profile.Name]
		if u.Profile.Kind != backend.OpenAI || b.APIKeyFile == "" {
			continue
		}
		k, ok := keys[u.Profile.Name]
		if !ok {
			var err error
			if k, err = readAPIKeyFile(b.APIKeyFile); err != nil {
				return fmt.Errorf("[backend.%s].api_key_file: %w", u.Profile.Name, err)
			}
			keys[u.Profile.Name] = k
		}
		u.Profile.APIKey = k
	}
	return nil
}

// ModelSetNames are the named sets, sorted.
func (c *Config) ModelSetNames() []string {
	names := make([]string, 0, len(c.Models))
	for name := range c.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ModelSet is the resolved assignment of a set: [model.*]'s for
// "default", false for a name the configuration does not define.
func (c *Config) ModelSet(name string) (backend.Assignment, bool) {
	if name == DefaultModelSet {
		return c.Uses, true
	}
	a, ok := c.SetUses[name]
	return a, ok
}

// UseModelSet puts the set's uses in place of [model.*]'s (design §14.6).
// Everything else stays as loaded, Cloud Logging's project included
// (decision Q14-5b); "default" changes nothing.
func (c *Config) UseModelSet(name string) error {
	a, ok := c.ModelSet(name)
	if !ok {
		return fmt.Errorf("the configuration defines no model set %q", name)
	}
	c.Uses = a
	return nil
}

func (m ModelConfig) useConfigs() map[backend.Purpose]backend.UseConfig {
	return map[backend.Purpose]backend.UseConfig{
		backend.Main:      m.Main.useConfig(),
		backend.Risk:      m.Risk.useConfig(),
		backend.Summary:   m.Summary.useConfig(),
		backend.Librarian: m.Librarian.useConfig(),
	}
}

// CheckText reports whether text, as a config.toml, would load: the
// same decode, profile defaults, validation and use resolution as Load,
// without the environment and the flags, which belong to a run and not
// to a file. nagent import checks the file it is about to write with it
// (design §4.2), so what it writes is a file nagent starts with.
func CheckText(text, name string) error {
	cfg := defaults()
	md, err := toml.Decode(text, &cfg)
	if err := cfg.decoded(md, err, name); err != nil {
		return err
	}
	cfg.applyProfileDefaults()
	return cfg.settle()
}

// CheckProjectText reports whether text would load as a .nagent.toml:
// the same strict decode as LoadProject.
func CheckProjectText(text string) error {
	var cfg ProjectConfig
	_, err := toml.Decode(text, &cfg)
	var unknown *toml.UnknownKeysError
	if err != nil && !errors.As(err, &unknown) {
		return fmt.Errorf("parse: %w", err)
	}
	if unknown != nil {
		keys := make([]string, len(unknown.Keys))
		for i, k := range unknown.Keys {
			keys[i] = k.String()
		}
		return fmt.Errorf("unknown key(s): %s (%s carries [approval.tools] and [mcp].exclude only)",
			strings.Join(keys, ", "), ProjectFileName)
	}
	return nil
}

func (u UseTable) useConfig() backend.UseConfig {
	return backend.UseConfig{Backend: u.Backend, Name: u.Name, Thinking: u.Thinking, ContextWindow: u.ContextWindow}
}

// backendFields are the keys a [backend.<name>] table may set, for
// provenance and for the per-kind check.
var backendFields = []string{"kind", "project", "location", "safety", "bucket", "provider", "base_url", "api_key", "api_key_file", "trace"}

// implicitProfile is the profile name an environment-only Vertex AI
// configuration gets (design §2.2): gem-agent started with NAGENT_PROJECT
// and NAGENT_MODEL alone, and nagent keeps that working.
const implicitProfile = "default"

// applyProfileDefaults fills each profile's defaults by kind. "global":
// Vertex AI serves the Gemini 3 and 4 families from the global endpoint
// and the "us" / "eu" multi-regions; single regions such as us-central1
// 404 them (measured 2026-08 with gemini-3-flash-preview and
// gemini-3.7-flash, re-measured 2026-09-04 with gemini-3.8-flash).
// Gemini 2.5 users set a regional location. An explicit empty value is
// left empty and refused by validate, so it does not read as the default.
func (c *Config) applyProfileDefaults() {
	for name, b := range c.Backend {
		if b.Kind == string(backend.Vertex) {
			if c.Source("backend."+name+".location") == FromDefault && b.Location == "" {
				b.Location = "global"
			}
			if c.Source("backend."+name+".safety") == FromDefault && b.Safety == "" {
				b.Safety = "default"
			}
		}
		// lagent's [llm] defaults, now per profile (lagent 8c9ad65
		// internal/config/config.go:436): LM Studio on its own port.
		if b.Kind == string(backend.OpenAI) {
			if c.Source("backend."+name+".provider") == FromDefault && b.Provider == "" {
				b.Provider = "lmstudio"
			}
			if c.Source("backend."+name+".base_url") == FromDefault && b.BaseURL == "" {
				b.BaseURL = "http://localhost:1234/v1"
			}
		}
		c.Backend[name] = b
	}
}

// mainProfileName is the profile main resolves to before validation, for
// the environment overrides: the named one, or the only one. Empty when
// it cannot be told yet (validation reports why).
func (c *Config) mainProfileName() string {
	if c.Model.Main.Backend != "" {
		return c.Model.Main.Backend
	}
	if len(c.Backend) == 1 {
		for name := range c.Backend {
			return name
		}
	}
	return ""
}

// profiles converts the tables for internal/backend.
func (c *Config) profiles() map[string]backend.Profile {
	out := map[string]backend.Profile{}
	for name, b := range c.Backend {
		out[name] = backend.Profile{
			Name: name, Kind: backend.Kind(b.Kind),
			Project: b.Project, Location: b.Location, Safety: b.Safety, Bucket: b.Bucket,
			Provider: b.Provider, BaseURL: b.BaseURL, APIKey: b.APIKey, Trace: b.Trace,
		}
	}
	return out
}

// applyEnv applies the org-standard precedence: NAGENT_<FIELD> beats
// GOOGLE_CLOUD_<FIELD>, which beats the file value (design §2.4). The
// backend variables set main's profile, and only when its kind is the one
// they belong to; a variable that does not apply is reported in Notes.
// With no profile at all, a Vertex AI project in the environment makes an
// implicit kind=vertex profile, so an environment-only configuration
// works as it did in gem-agent. NAGENT_REASONING_EFFORT is lagent's
// variable for main's level (lagent 8c9ad65 LAGENT_REASONING_EFFORT); it
// applies to a kind=openai main only, and a word the level does not take
// is an error naming the variable, not the key it would have set.
func applyEnv(cfg *Config, getenv func(string) string) error {
	if v := getenv("NAGENT_MODEL"); v != "" {
		cfg.Model.Main.Name = v
		cfg.note("model.main.name", FromEnv+":NAGENT_MODEL")
	}
	project := firstEnv(getenv, "NAGENT_PROJECT", "GOOGLE_CLOUD_PROJECT")
	if len(cfg.Backend) == 0 && project != "" {
		cfg.Backend = map[string]BackendConfig{implicitProfile: {Kind: string(backend.Vertex), Location: "global", Safety: "default"}}
	}
	name := cfg.mainProfileName()
	b, ok := cfg.Backend[name]
	for _, e := range []struct {
		env, field string
		kind       backend.Kind
		set        func(*BackendConfig, string)
	}{
		{"GOOGLE_CLOUD_PROJECT", "project", backend.Vertex, func(b *BackendConfig, v string) { b.Project = v }},
		{"GOOGLE_CLOUD_LOCATION", "location", backend.Vertex, func(b *BackendConfig, v string) { b.Location = v }},
		{"NAGENT_PROJECT", "project", backend.Vertex, func(b *BackendConfig, v string) { b.Project = v }},
		{"NAGENT_LOCATION", "location", backend.Vertex, func(b *BackendConfig, v string) { b.Location = v }},
		{"NAGENT_PROVIDER", "provider", backend.OpenAI, func(b *BackendConfig, v string) { b.Provider = v }},
		{"NAGENT_BASE_URL", "base_url", backend.OpenAI, func(b *BackendConfig, v string) { b.BaseURL = v }},
		{"NAGENT_API_KEY", "api_key", backend.OpenAI, func(b *BackendConfig, v string) { b.APIKey = v }},
		{"NAGENT_LLM_TRACE", "trace", backend.OpenAI, func(b *BackendConfig, v string) { b.Trace = v }},
	} {
		v := getenv(e.env)
		if v == "" {
			continue
		}
		if !ok || b.Kind != string(e.kind) {
			what := "no main profile could be told"
			if ok {
				what = fmt.Sprintf("main's profile %q is kind=%s", name, b.Kind)
			}
			cfg.Notes = append(cfg.Notes, fmt.Sprintf("%s is set but not used: it sets a kind=%s profile, and %s", e.env, e.kind, what))
			continue
		}
		e.set(&b, v)
		cfg.note("backend."+name+"."+e.field, FromEnv+":"+e.env)
	}
	if ok {
		cfg.Backend[name] = b
	}
	if v := getenv("NAGENT_REASONING_EFFORT"); v != "" {
		switch {
		case !ok || b.Kind != string(backend.OpenAI):
			what := "no main profile could be told"
			if ok {
				what = fmt.Sprintf("main's profile %q is kind=%s", name, b.Kind)
			}
			cfg.Notes = append(cfg.Notes, fmt.Sprintf("NAGENT_REASONING_EFFORT is set but not used: it sets main's level on a kind=openai profile, and %s", what))
		case !backend.ValidThinking(backend.OpenAI, v):
			return fmt.Errorf("NAGENT_REASONING_EFFORT = %q: the level must be one of %s, or unset", v, strings.Join(backend.ThinkingWords(backend.OpenAI), ", "))
		default:
			cfg.Model.Main.Thinking = v
			cfg.note("model.main.thinking", FromEnv+":NAGENT_REASONING_EFFORT")
		}
	}
	return nil
}

func firstEnv(getenv func(string) string, names ...string) string {
	out := ""
	for _, n := range names {
		if v := getenv(n); v != "" {
			out = v
		}
	}
	return out
}

// trackedKeys are the settings /settings displays with provenance.
var trackedKeys = []string{
	"model.main.backend", "model.main.name", "model.main.thinking", "model.main.context_window",
	"model.risk.backend", "model.risk.name", "model.risk.thinking",
	"model.summary.backend", "model.summary.name", "model.summary.thinking",
	"model.librarian.backend", "model.librarian.name", "model.librarian.thinking",
	"sandbox.enabled", "sandbox.read_lane_deny_exec", "sandbox.read_lane_prompts",
	"sandbox.scratch_caches",
	"approval.pin_trusted_files",
	"agent.max_turns", "agent.shell_timeout_sec", "agent.auto_approve",
	"agent.auto_compact", "agent.compact_at_pct",
	"agent.read_only", "agent.read_only_auto",
	"mcp.enabled", "mcp.call_timeout_sec", "mcp.startup_timeout_sec", "mcp.advertise", "mcp.preload",
	"tui.theme", "tui.language", "tui.show_thoughts", "tui.notify",
	"background.notice_turns", "background.max_jobs", "background.job_timeout_sec",
	"tui.diagram.font", "tui.diagram.font_name", "tui.diagram.bold_font", "tui.diagram.bold_font_name",
	"telemetry.local.enabled", "telemetry.local.max_file_bytes", "telemetry.local.retain_days",
	"telemetry.otlp.enabled", "telemetry.otlp.protocol", "telemetry.otlp.endpoint",
	"telemetry.otlp.insecure", "telemetry.otlp.headers_file",
	"telemetry.cloud_logging.enabled", "telemetry.cloud_logging.project",
}

func (c *Config) validate() error {
	if err := validateScratchCaches(c.Sandbox.ScratchCaches); err != nil {
		return err
	}
	if err := validateRunbooks(c.Worker.Runbooks); err != nil {
		return err
	}
	if err := validateNotify(c.Worker.Notify); err != nil {
		return err
	}
	for i, h := range c.Hooks.PreToolUse {
		if strings.TrimSpace(h.Matcher) == "" {
			return fmt.Errorf("hooks.pre_tool_use[%d]: matcher is required (a tool name, \"a|b\", or \"*\")", i)
		}
		if strings.TrimSpace(h.Command) == "" {
			return fmt.Errorf("hooks.pre_tool_use[%d]: command is required", i)
		}
		if h.TimeoutSec < 0 {
			return fmt.Errorf("hooks.pre_tool_use[%d]: timeout_sec must be >= 0", i)
		}
	}
	for i, h := range c.Hooks.SessionStart {
		if strings.TrimSpace(h.Command) == "" {
			return fmt.Errorf("hooks.session_start[%d]: command is required", i)
		}
		if h.TimeoutSec < 0 {
			return fmt.Errorf("hooks.session_start[%d]: timeout_sec must be >= 0", i)
		}
	}
	for i, h := range c.Hooks.SessionEnd {
		if strings.TrimSpace(h.Matcher) != "" {
			return fmt.Errorf("hooks.session_end[%d]: takes no matcher — every session end runs it", i)
		}
		if strings.TrimSpace(h.Command) == "" {
			return fmt.Errorf("hooks.session_end[%d]: command is required", i)
		}
		if h.TimeoutSec < 0 {
			return fmt.Errorf("hooks.session_end[%d]: timeout_sec must be >= 0", i)
		}
	}
	for i, h := range c.Hooks.UserPromptSubmit {
		if strings.TrimSpace(h.Matcher) != "" {
			return fmt.Errorf("hooks.user_prompt_submit[%d]: takes no matcher — every prompt runs it", i)
		}
		if strings.TrimSpace(h.Command) == "" {
			return fmt.Errorf("hooks.user_prompt_submit[%d]: command is required", i)
		}
		if h.TimeoutSec < 0 {
			return fmt.Errorf("hooks.user_prompt_submit[%d]: timeout_sec must be >= 0", i)
		}
	}
	if err := c.validateProfiles(); err != nil {
		return err
	}
	if c.Agent.MaxTurns <= 0 {
		return fmt.Errorf("[agent].max_turns must be positive")
	}
	if c.Agent.ShellTimeoutSec <= 0 {
		return fmt.Errorf("[agent].shell_timeout_sec must be positive")
	}
	if c.Background.NoticeTurns < 0 {
		return fmt.Errorf("[background].notice_turns must be 0 or more")
	}
	if c.Background.MaxJobs < 0 {
		return fmt.Errorf("[background].max_jobs must be 0 or more")
	}
	if c.Background.JobTimeoutSec <= 0 {
		return fmt.Errorf("[background].job_timeout_sec must be positive")
	}
	if c.MCP.StartupTimeoutSec <= 0 {
		return fmt.Errorf("[mcp].startup_timeout_sec must be positive")
	}
	if c.MCP.CallTimeoutSec <= 0 {
		return fmt.Errorf("[mcp].call_timeout_sec must be positive")
	}
	switch c.MCP.Advertise {
	case "all", "on-request":
	default:
		return fmt.Errorf("[mcp].advertise must be all or on-request (got %q)", c.MCP.Advertise)
	}
	// Below ~10% compaction would fire constantly and summarise nothing
	// useful; at 100% it would fire after the request that already
	// failed, which is too late to help.
	if c.Agent.CompactAtPct < 10 || c.Agent.CompactAtPct > 99 {
		return fmt.Errorf("[agent].compact_at_pct must be between 10 and 99 (got %d)", c.Agent.CompactAtPct)
	}
	switch c.TUI.Theme {
	case "auto", "dark", "light", "plain":
	default:
		return fmt.Errorf("[tui].theme must be auto, dark, light, or plain (got %q)", c.TUI.Theme)
	}
	switch c.TUI.Language {
	case "auto", "ja", "en":
	default:
		return fmt.Errorf("[tui].language must be auto, ja, or en (got %q)", c.TUI.Language)
	}
	switch c.TUI.Images {
	case "auto", "off", "iterm", "kitty":
	default:
		return fmt.Errorf("[tui].images must be auto, off, iterm, or kitty (got %q)", c.TUI.Images)
	}
	switch c.TUI.Notify {
	case "bell", "osc9", "off":
	default:
		return fmt.Errorf("[tui].notify must be bell, osc9, or off (got %q)", c.TUI.Notify)
	}
	if l := c.Telemetry.Local; l.Enabled {
		if l.MaxFileBytes < 4096 {
			return fmt.Errorf("[telemetry.local].max_file_bytes must be at least 4096 (got %d)", l.MaxFileBytes)
		}
		if l.RetainDays < 1 {
			return fmt.Errorf("[telemetry.local].retain_days must be at least 1 (got %d)", l.RetainDays)
		}
	}
	if o := c.Telemetry.OTLP; o.Enabled {
		switch o.Protocol {
		case "grpc", "http":
		default:
			return fmt.Errorf("[telemetry.otlp].protocol must be grpc or http (got %q)", o.Protocol)
		}
		if o.Endpoint == "" {
			return fmt.Errorf("[telemetry.otlp].endpoint is required when it is enabled")
		}
	}
	for _, p := range backend.Purposes() {
		if c.Model.table(p).ContextWindow < 0 {
			return fmt.Errorf("[model.%s].context_window must not be negative", p)
		}
	}
	return nil
}

// validateProfiles checks each [backend.<name>] table against its kind.
func (c *Config) validateProfiles() error {
	names := make([]string, 0, len(c.Backend))
	for name := range c.Backend {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		b := c.Backend[name]
		key := "[backend." + name + "]"
		var other []string
		switch backend.Kind(b.Kind) {
		case backend.Vertex:
			other = []string{"provider", "base_url", "api_key", "api_key_file", "trace"}
			if b.Project == "" {
				// The variables set main's profile alone: naming them for
				// another profile sent the operator to a fix that does not
				// work (pre-release review).
				if name == c.mainProfileName() {
					return fmt.Errorf("missing required config: %s.project (or NAGENT_PROJECT / GOOGLE_CLOUD_PROJECT)", key)
				}
				return fmt.Errorf("missing required config: %s.project — write it in the file (the environment variables set main's profile only)", key)
			}
			// An explicit `location = ""` in the file used to surface as
			// a backend-shaped error far from its cause (gem-agent review
			// round 2) — the exact failure the strict decode exists to
			// prevent.
			if b.Location == "" {
				return fmt.Errorf("%s.location must not be empty — \"global\" is the default; delete the key to use it", key)
			}
			switch b.Safety {
			case "default", "relaxed", "off":
			default:
				return fmt.Errorf("%s.safety must be default, relaxed, or off (got %q)", key, b.Safety)
			}
		case backend.OpenAI:
			other = []string{"project", "location", "safety", "bucket"}
			if b.APIKeyFile != "" {
				if c.Source("backend."+name+".api_key") == FromFile {
					return fmt.Errorf("%s: write api_key or api_key_file, not both", key)
				}
				// The environment's key wins, as NAGENT_API_KEY does over
				// the file's api_key; the file is read only without it.
				if !strings.HasPrefix(c.Source("backend."+name+".api_key"), FromEnv) {
					k, err := readAPIKeyFile(b.APIKeyFile)
					if err != nil {
						return fmt.Errorf("%s.api_key_file: %w", key, err)
					}
					b.APIKey = k
					c.Backend[name] = b
				}
			}
			// lagent's checks, per profile (lagent 8c9ad65
			// internal/config/config.go:647-657): an explicit base_url = ""
			// overwrites the default and would surface as a dial error
			// far from its cause.
			switch b.Provider {
			case "lmstudio", "mlxserve", "ollama", "openai":
			default:
				return fmt.Errorf("%s.provider must be lmstudio, mlxserve, ollama, or openai (got %q)", key, b.Provider)
			}
			if u, err := url.Parse(b.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("%s.base_url must be an absolute http(s) URL (got %q; delete the key for the default)", key, backend.ShownURL(b.BaseURL))
			}
		case "":
			return fmt.Errorf("%s.kind is required: \"vertex\" or \"openai\"", key)
		default:
			return fmt.Errorf("%s.kind must be vertex or openai (got %q)", key, b.Kind)
		}
		// Written is the test, not a value: `bucket = ""` in a kind=openai
		// profile is a key of the other kind all the same (pre-release
		// review), and the manual says such a key stops the start.
		for _, f := range other {
			if c.Source("backend."+name+"."+f) != FromDefault {
				return fmt.Errorf("%s.%s does not apply to a kind=%s profile", key, f, b.Kind)
			}
		}
	}
	return nil
}

// validateUses checks what depends on the resolved assignment.
func (c *Config) validateUses() error {
	// A plain OpenAI-compatible server has no endpoint that reports the
	// context length, so main's window must be written (lagent 8c9ad65
	// internal/config/config.go:708). Only main's: the window is what
	// compaction and the gauge measure, and they measure main.
	if err := checkContextWindow("model", c.Uses); err != nil {
		return err
	}
	return c.resolveCloudLogging()
}

// checkContextWindow is validateUses's rule for one table's uses: each
// named set is held to it too (design §14.2, D4).
func checkContextWindow(table string, a backend.Assignment) error {
	if m := a.Main; m.Profile.Kind == backend.OpenAI && m.Profile.Provider == "openai" && m.ContextWindow == 0 {
		return fmt.Errorf("[%s.main].context_window is required when main's profile %q has provider = \"openai\": that server has no endpoint to ask", table, m.Profile.Name)
	}
	return nil
}

// resolveCloudLogging finds the project Cloud Logging writes to when
// [telemetry.cloud_logging].project is not written (design §6.1): main's
// profile's when it is kind=vertex, else the one vertex profile's.
func (c *Config) resolveCloudLogging() error {
	cl := &c.Telemetry.CloudLogging
	if !cl.Enabled {
		return nil
	}
	if cl.Project != "" {
		cl.ResolvedProject = cl.Project
		return nil
	}
	if m := c.Uses.Main.Profile; m.Kind == backend.Vertex && m.Project != "" {
		cl.ResolvedProject = m.Project
		return nil
	}
	var vertex []string
	for name, b := range c.Backend {
		if b.Kind == string(backend.Vertex) {
			vertex = append(vertex, name)
		}
	}
	if len(vertex) == 1 && c.Backend[vertex[0]].Project != "" {
		cl.ResolvedProject = c.Backend[vertex[0]].Project
		return nil
	}
	return fmt.Errorf("[telemetry.cloud_logging] is enabled and names no project, and none follows from the profiles (main is not kind=vertex, and there is not exactly one vertex profile) — write [telemetry.cloud_logging].project")
}

// ProjectFileCap bounds a project-supplied config file (.nagent.toml,
// .mcp.json): both are read before the operator has said whether to
// trust the directory, so their size is not the directory's to choose.
const ProjectFileCap = 1 << 20

// readCapped reads path up to cap bytes and refuses a longer file.
func readCapped(path string, cap int64) ([]byte, error) {
	// Through an os.Root at the file's directory: a link leaving the
	// directory is refused, as the instruction loader refuses it — the
	// pins digest the same view (gem-agent ADR-0074, review F1).
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, more, err := bounded.ReadAll(f, int(cap))
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("larger than %d bytes", cap)
	}
	return data, nil
}
