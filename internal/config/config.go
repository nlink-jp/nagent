// Package config loads nagent's configuration: the system settings in
// ~/.config/nagent/config.toml, and the model settings in the file that
// one names, models/<name>.toml beside it (design §23). Nothing but the
// files and the flags decides a value: no environment variable is read
// for one.
package config

import (
	"github.com/nlink-jp/nagent/internal/backend"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/pathid"
	"regexp"

	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nlink-jp/toml"
)

// Config is the nagent configuration.
type Config struct {
	// Model names the model settings file this configuration uses
	// ([model].set, design §23.2). The backends and the uses are written
	// in that file, never here.
	Model   ModelRef      `toml:"model"`
	Sandbox SandboxConfig `toml:"sandbox"`
	Agent   AgentConfig   `toml:"agent"`
	MCP     MCPConfig     `toml:"mcp"`
	TUI     TUIConfig     `toml:"tui"`
	// Session is what an interactive session does for itself (design §26.9).
	Session   SessionConfig   `toml:"session"`
	Telemetry TelemetryConfig `toml:"telemetry"`
	Approval  ApprovalConfig  `toml:"approval"`
	Hooks     HooksConfig     `toml:"hooks"`
	// Directories are the operator's added roots (gem-agent ADR-0099 §3).
	Directories DirectoriesConfig `toml:"directories"`
	// Worker is the Phase 3 worker's own settings (design §10.6).
	Worker WorkerConfig `toml:"worker"`
	// Background is what runs behind the conversation (design §20.14).
	Background BackgroundConfig `toml:"background"`

	// Sources records where each setting's effective value came from,
	// keyed by its TOML path ("model.main.name"): a file, a flag, or the
	// default. /settings shows it (gem-agent ADR-0009).
	Sources map[string]string `toml:"-"`

	// Backend and Uses are the model settings in use: the profiles of a
	// model settings file and their assignment to the four uses. They are
	// those of the file [model].set names, or of the one UseModelSet put
	// in their place; SetName is that file's name and SetPath its path.
	// A configuration loaded by LoadSystemWithOverrides has none until
	// UseModelSet gives it one.
	Backend map[string]BackendConfig `toml:"-"`
	Uses    backend.Assignment       `toml:"-"`
	SetName string                   `toml:"-"`
	SetPath string                   `toml:"-"`
	// setSource is model.set's source as loaded, kept for /model to put
	// back when it returns to that file; "" until the first choice.
	setSource string

	// path is the configuration file as it was named; the model settings
	// files are in models/ beside it. missing says no file is there.
	path    string
	missing bool
	// sets holds each model settings file read by name, as written.
	sets *setCache
}

// ModelRef is config.toml's [model] table: the name of the model settings
// file (design §23.2). It takes this key and no other.
type ModelRef struct {
	Set string `toml:"set"`
}

// Provenance values used in Sources. A key of a model settings file has
// ModelSetSource(name).
const (
	FromFlag    = "flag"
	FromFile    = "config.toml"
	FromDefault = "default"
	// FromModelCommand is model.set's source after /model chose another
	// model settings file mid-session (design §30.6).
	FromModelCommand = "/model"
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
	// MaxAlarms is how many alarms may be set at once (design §20.7).
	// At least 1: the alarm tool is always offered in the TUI.
	MaxAlarms int `toml:"max_alarms"`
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
	// WindowTitle writes the session's title to the terminal window's
	// title, and gives the window its title back at the end (design
	// §26.8). Off by default: Terminal.app does not give back a title
	// set before nagent, and a killed session leaves its own. The TUI only.
	WindowTitle bool `toml:"window_title"`
	// Diagram picks the font mermaid diagrams are drawn in where Images
	// draws (gem-agent ADR-0092 §6). User config only: the project config has no
	// [tui] table. Deliberately not validated here — a display font is
	// not worth a session, so a bad setting is a banner line at start,
	// never a refusal to start.
	Diagram DiagramConfig `toml:"diagram"`
}

// SessionConfig is [session]: what an interactive session does for
// itself, in the TUI and the plain REPL alike (design §26.9). User config
// only: the project config has no [session] table.
type SessionConfig struct {
	// AutoTitle gives an untitled session a title from its first
	// exchange, one call on the summary use (design §26.5).
	AutoTitle bool `toml:"auto_title"`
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
	// Project is the project written to, and nothing else decides it
	// (design §23.6): required when Enabled. It does not follow from the
	// model settings, so another model settings file, or a worker's child
	// on another one, writes to the same place.
	Project string `toml:"project"`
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
	// APIKeyFile names a file holding the key, so that the key itself
	// is not in the model settings file (design §10.6, decision P5). It must be the user's, mode 0600 or stricter, and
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
// absent, because nobody named it. A named file that is not there is a
// mistyped path. Read as an empty file, it stopped the session far from
// the cause, and `nagent trust` answered from the policy file beside
// that path alone.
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
		Session:    SessionConfig{AutoTitle: true},
		Background: BackgroundConfig{NoticeTurns: 200, MaxAlarms: 32, MaxJobs: 4, JobTimeoutSec: 3600},
		Telemetry: TelemetryConfig{
			Local: LocalTelemetry{Enabled: true, MaxFileBytes: 16 << 20, RetainDays: 30},
			OTLP:  OTLPTelemetry{Protocol: "grpc", Endpoint: "localhost:4317"},
		},
	}
}

// Overrides carries CLI-flag values, which win over the files.
type Overrides struct {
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

// LoadWithOverrides reads the config file at path and the model settings
// file it names, applies the flags, and validates (design §23.3). A
// missing file at the default location is the defaults, which name no
// model settings file, so the start stops there and says what to write; a
// path the operator named goes through NamedPath first. Unknown keys in
// either file are an error (strict decode): a typo like [modle] silently
// ignored would surface as a confusing runtime failure far from its
// cause.
//
// Loading is in two parts. The system part reads config.toml and checks
// it, [model].set included. The other reads one model settings file and
// resolves its uses. This function does both, the second for the file
// [model].set names; LoadSystemWithOverrides does the first alone.
func LoadWithOverrides(path string, ov Overrides) (*Config, error) {
	cfg, err := LoadSystemWithOverrides(path, ov)
	if err != nil {
		return nil, err
	}
	name := cfg.Model.Set
	mf, err := readModelFile(path, name)
	if err != nil {
		return nil, err
	}
	// The flags go in before the uses are resolved, so --thinking's word
	// is checked against main's kind and a use that follows main takes
	// the same level (design §23.3, step 7).
	var asWritten error
	if ov.Thinking != "" {
		// Whether the file resolves as written says whose word a failure
		// below is about: the file's, or the flag's.
		asWritten = mf.settle().err
		if ov.Thinking == "default" {
			mf.Model.Main.Thinking = ""
		} else {
			mf.Model.Main.Thinking = ov.Thinking
		}
		mf.note("model.main.thinking", FromFlag)
	}
	set := mf.settle()
	switch {
	case set.err == nil:
	case ov.Thinking == "":
		return nil, set.err
	case asWritten != nil:
		// The file does not resolve as written, and not with the flag's
		// word either: what the file says is what there is to mend.
		return nil, asWritten
	default:
		// The error names the key and the file, for the kind of main's
		// profile; the word came from the flag.
		return nil, fmt.Errorf("--thinking %s: %w", ov.Thinking, set.err)
	}
	if ov.Thinking == "" {
		// As written: what the name resolves to for anyone who asks.
		cfg.sets.put(name, set)
	}
	cfg.use(set)
	return cfg, nil
}

// LoadSystemWithOverrides reads the system part of the configuration
// (design §23.3, steps 1 to 4): config.toml, checked, with the flags that
// are not about a model. No model settings file is read, not even the one
// [model].set names; UseModelSet reads the one a run uses. A worker's
// child loads this way, so that a fault in a file its run does not use
// does not stop it (design §23.4).
func LoadSystemWithOverrides(path string, ov Overrides) (*Config, error) {
	cfg, err := decodeFile(path)
	if err != nil {
		return nil, err
	}
	if err := checkRemovedEnv(); err != nil {
		return nil, err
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
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := cfg.checkSet(); err != nil {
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
	cfg.path, cfg.sets = path, &setCache{m: map[string]*modelSet{}}
	if _, err := os.Stat(path); err == nil {
		md, err := toml.DecodeFile(path, &cfg)
		if err := cfg.decoded(md, err, path); err != nil {
			return Config{}, err
		}
	} else if !os.IsNotExist(err) {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	} else {
		cfg.missing = true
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
// file alone (design §23.3): whether it and the model settings file it
// names make a whole configuration, and whether its values are valid, is
// the start's to say. A file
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

// oldShapeHint says what to do about unknown keys that are an older
// shape's: gem-agent's [telemetry], and the model settings nagent itself
// kept in config.toml before they went to a file of their own (design
// §23.10).
func oldShapeHint(keys []string) string {
	for _, k := range keys {
		if OldModelKey(k) {
			return " — the model settings ([backend.<name>], [model.<use>], [models.<set>.<use>]) are no longer written in config.toml: they go in a model settings file, models/<name>.toml beside it, which [model] set names. `nagent migrate` moves them (`nagent migrate --dry-run` shows what it would write first)"
		}
	}
	for _, k := range keys {
		switch k {
		case "telemetry.enabled", "telemetry.backend", "telemetry.endpoint", "telemetry.insecure", "telemetry.headers_file":
			return " — that is gem-agent's [telemetry]; nagent's has the tables [telemetry.local], [telemetry.otlp] and [telemetry.cloud_logging] (`nagent import gem-agent` converts it)"
		}
	}
	return ""
}

// OldModelKey reports whether key, a key of config.toml, is one the model
// settings had there before RFP addendum F.
func OldModelKey(key string) bool {
	if key == "backend" || key == "models" {
		return true
	}
	for _, p := range []string{"backend.", "models.", "model.main", "model.risk", "model.summary", "model.librarian"} {
		if strings.HasPrefix(key, p) && (strings.HasSuffix(p, ".") || len(key) == len(p) || key[len(p)] == '.') {
			return true
		}
	}
	return false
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

// trackedKeys are the settings /settings displays with provenance.
var trackedKeys = []string{
	"model.set",
	"sandbox.enabled", "sandbox.read_lane_deny_exec", "sandbox.read_lane_prompts",
	"sandbox.scratch_caches",
	"approval.pin_trusted_files",
	"agent.max_turns", "agent.shell_timeout_sec", "agent.auto_approve",
	"agent.auto_compact", "agent.compact_at_pct",
	"agent.read_only", "agent.read_only_auto",
	"mcp.enabled", "mcp.call_timeout_sec", "mcp.startup_timeout_sec", "mcp.advertise", "mcp.preload",
	"tui.theme", "tui.language", "tui.show_thoughts", "tui.notify", "tui.window_title",
	"session.auto_title",
	"background.notice_turns", "background.max_alarms", "background.max_jobs", "background.job_timeout_sec",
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
	if c.Agent.MaxTurns <= 0 {
		return fmt.Errorf("[agent].max_turns must be positive")
	}
	if c.Agent.ShellTimeoutSec <= 0 {
		return fmt.Errorf("[agent].shell_timeout_sec must be positive")
	}
	if c.Background.NoticeTurns < 0 {
		return fmt.Errorf("[background].notice_turns must be 0 or more")
	}
	if c.Background.MaxAlarms <= 0 {
		return fmt.Errorf("[background].max_alarms must be 1 or more")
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
	if cl := c.Telemetry.CloudLogging; cl.Enabled && cl.Project == "" {
		return errors.New("[telemetry.cloud_logging] is enabled and names no project — write [telemetry.cloud_logging].project (the project no longer follows from the model settings)")
	}
	return nil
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
