// Package session appends session records to a JSONL log file and reads
// them back to resume a conversation (gem-agent ADR-0005).
//
// The file is both the diagnostic log and the resume source of truth:
// records that carry conversation state ("message", "compaction") are
// written in full fidelity — including Gemini thought signatures, which
// the API requires on replay — while diagnostic records stay summarised
// and are ignored on load.
package session

import (
	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/pathid"
	"golang.org/x/sys/unix"

	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/statedir"
)

// SchemaVersion is the transcript format version. It is written into
// every session header so a file this build cannot replay is reported as
// such rather than half-loaded. Version 2 added the "clear" record
// (gem-agent ADR-0021): an older build reading a cleared session would silently
// resurrect the discarded conversation, so it must refuse instead.
const SchemaVersion = 2

// Record kinds that carry conversation state. Everything else in the
// file is diagnostic and skipped by Load.
const (
	KindHeader     = "session"
	KindMessage    = "message"
	KindCompaction = "compaction"
	KindClear      = "clear"
	KindResumed    = "resumed"
)

// KindUsage is the accounting record: one per model call, whatever
// made it (gem-agent ADR-0057). Diagnostic — Load skips it like the rest.
const KindUsage = "usage"

// KindPromptComposition is the breakdown of the prefix a main call sent
// (design §19.3): written just before the session's first main call and
// before the first main call after a recomposition. Numbers and fixed
// words only. Diagnostic — Load skips it like the rest.
const KindPromptComposition = "prompt_composition"

// PromptComposition is a KindPromptComposition record's data.
type PromptComposition struct {
	// Causes are the recompositions since the previous main call, in
	// the order they came, each word once (design §19.3's table).
	Causes []string `json:"causes"`
	// Prefix is how the prefix differs from the one sent before, in
	// UsageRecord.Prefix's words.
	Prefix string `json:"prefix"`
	// SystemBytes is the expanded system prompt's size; Parts sum to it.
	SystemBytes int            `json:"system_bytes"`
	Parts       map[string]int `json:"parts"`
	Decl        DeclSize       `json:"decl"`
}

// DeclSize counts the declarations sent, built-in and MCP apart.
type DeclSize struct {
	Builtin      int `json:"builtin"`
	BuiltinBytes int `json:"builtin_bytes"`
	MCP          int `json:"mcp"`
	MCPBytes     int `json:"mcp_bytes"`
}

// KindIntake names an evaluator call at intake (design §15.7, I9): which
// entry and perspective the usage record after it was spent on. Never the
// task's text or the answer.
const KindIntake = "intake"

// IntakeRecord is a KindIntake record's data.
type IntakeRecord struct {
	EntryID     string `json:"entry_id"`
	RunID       string `json:"run_id"`
	Perspective string `json:"perspective"`
}

// Usage sources (gem-agent ADR-0057 §1). Every model call in the process names
// itself with one of these, so a transcript can be summed by category
// and priced per model without knowing which code path spent it.
const (
	UsageMain          = "main"
	UsageRisk          = "risk"
	UsageProgress      = "progress_review"
	UsageCompact       = "compact"
	UsageSummarizeFile = "summarize_file"
	UsageWebSearch     = "web_search"
	UsageWebFetch      = "web_fetch"
	UsageFileSearch    = "agentic_file_search"
	UsageRiskbookLearn = "riskbook_learn"
	// UsageLibrarian is the find_tools side call (gem-agent ADR-0083 §2).
	UsageLibrarian = "librarian"
	// UsageIntake is an evaluator call at intake (design §15.7).
	UsageIntake = "intake"
)

// UsageRecord is one model call's spend. The buckets are the ones
// billing uses: Thoughts is separate from Output (and billed as
// output), Cached is a discounted share of Prompt, ToolPrompt is the
// built-in tool results fed back as input (billed as input, gem-agent ADR-0066),
// and Total is the API's own count — the checksum
// prompt + output + thoughts + tool_prompt (gem-agent ADR-0057 §2 as amended).
// tool_prompt is written always, zero included: a missing key marks a
// pre-0066 record, which an aggregator must derive rather than trust.
//
// cache_write is what the call wrote to the destination's prompt cache
// (design §21.4), and is written always too, zero included, for the same
// reason: a missing key marks a record from before the field, whose writes
// are unknown — versions up to v0.10.0 wrote to Amazon Bedrock's cache and
// kept no count. Zero means the destination returned 0 or did not return
// the count. It is not an addend of the checksum.
//
// The token counts are copied to and from llm.Usage by SetTokens and
// Tokens only. A record built by naming the counts one by one writes a zero
// nobody measured for the count it forgot.
type UsageRecord struct {
	Source string `json:"source"`
	// Purpose is the use the call ran on — main, risk, summary or
	// librarian — and Backend and BackendKind that use's profile
	// (design §6.3). The writer names the purpose; the Logger fills the
	// profile from the assignment it was given, so the two cannot
	// disagree. Absent in records written before nagent.
	Purpose     string `json:"purpose,omitempty"`
	Backend     string `json:"backend,omitempty"`
	BackendKind string `json:"backend_kind,omitempty"`
	// Location is the Vertex location the call billed against (design
	// §30.9): prices are set per location (gem-agent ADR-0057 §4), and a
	// switch can change it within one transcript. Filled by the Logger
	// like Backend; absent for other kinds and in older records.
	Location   string `json:"location,omitempty"`
	Model      string `json:"model"`
	Prompt     int    `json:"prompt"`
	Output     int    `json:"output"`
	Thoughts   int    `json:"thoughts"`
	Cached     int    `json:"cached"`
	CacheWrite int    `json:"cache_write"`
	ToolPrompt int    `json:"tool_prompt"`
	Total      int    `json:"total"`
	// The call's times in milliseconds, rounded up, so a measured value
	// is at least 1 and 0 means not measured (design §19.5): the whole
	// call with its retries, the last attempt, and the last attempt's
	// first chunk.
	CallMS       int `json:"call_ms,omitempty"`
	AttemptMS    int `json:"attempt_ms,omitempty"`
	FirstChunkMS int `json:"first_chunk_ms,omitempty"`
	// On main calls only (design §19.4): what part of the sent prefix
	// changed since the previous main call, whether that call's
	// conversation is still the head of this one, why not, and the gap
	// since it ended.
	Prefix       string `json:"prefix,omitempty"`
	History      string `json:"history,omitempty"`
	HistoryCause string `json:"history_cause,omitempty"`
	SincePrevMS  int    `json:"since_prev_ms,omitempty"`
}

// SetTiming puts a call's times on the record (design §19.5). A call
// that does not stream leaves FirstChunk 0, which is written as absent.
func (u *UsageRecord) SetTiming(t llm.Timing) {
	u.CallMS, u.AttemptMS, u.FirstChunkMS = CeilMS(t.Call), CeilMS(t.Attempt), CeilMS(t.FirstChunk)
}

// SetTokens writes a call's token counts into the record: the one place
// they go from llm.Usage to a usage record (design §21.4).
func (u *UsageRecord) SetTokens(t llm.Usage) {
	u.Prompt, u.Output, u.Thoughts = t.Prompt, t.Output, t.Thoughts
	u.Cached, u.CacheWrite = t.Cached, t.CacheWrite
	u.ToolPrompt, u.Total = t.ToolPrompt, t.Total
}

// Tokens returns the record's token counts: the one place they go back
// from a usage record to llm.Usage.
func (u UsageRecord) Tokens() llm.Usage {
	return llm.Usage{
		Prompt: u.Prompt, Output: u.Output, Thoughts: u.Thoughts,
		Cached: u.Cached, CacheWrite: u.CacheWrite,
		ToolPrompt: u.ToolPrompt, Total: u.Total,
	}
}

// CeilMS is d in milliseconds, rounded up: a positive duration is at
// least 1, so 0 keeps meaning "not measured" (design §19.5).
func CeilMS(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Millisecond - 1) / time.Millisecond)
}

// ShellContextPrefix opens the user-role message the agent injects when
// the operator runs a `!` command. It lives here, rather than being
// sniffed for, because the session listing has to tell an injected
// message from something the operator actually typed: showing the
// wrapper text as a session's preview reads like a bug.
const ShellContextPrefix = "I ran this shell command myself:"

// RuntimeNotePrefix opens a message the runtime wrote into the
// conversation: an alarm's notice, an abandoned call's late return
// (design §20.3, §20.11). It is not the operator's words, so the session
// list never shows it as the session's opening question — a conversation
// /clear began with a held notice starts with one.
const RuntimeNotePrefix = "note from nagent: "

// KindBackground records what happened to an alarm or a job (design
// §20.15): metadata only — never a memo or a command's text, which the
// tool call's own record holds. Diagnostic — Load skips it like the rest.
const KindBackground = "background"

// BackgroundRecord is a KindBackground record's data.
type BackgroundRecord struct {
	Op            string `json:"op"`
	ID            string `json:"id"`
	By            string `json:"by,omitempty"` // empty for a job that ended by itself
	Lane          string `json:"lane,omitempty"`
	ExitStatus    *int   `json:"exit_status,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	LateMS        int64  `json:"late_ms,omitempty"`
	OriginSession string `json:"origin_session,omitempty"`
}

// KindNoticeTurn records a turn notices started, or notices held at the
// chain's bound (design §20.15). Diagnostic — Load skips it like the rest.
const KindNoticeTurn = "notice_turn"

// NoticeTurnRecord is a KindNoticeTurn record's data.
type NoticeTurnRecord struct {
	Outcome string `json:"outcome"`
	Notices int    `json:"notices"`
	Chain   int    `json:"chain"`
}

// ResumeNotePrefix opens the runtime's message at a resume point
// (gem-agent ADR-0097 §4). It is not the operator's words, so the session list
// never shows it as the session's opening question.
const ResumeNotePrefix = "nagent: this session was resumed on"

// Record is one JSONL line.
type Record struct {
	Time time.Time `json:"ts"`
	Kind string    `json:"kind"`
	Data any       `json:"data"`
}

// Header is the first record of a session file: what produced it, and
// what it may be replayed into.
type Header struct {
	Schema  int    `json:"schema"`
	Version string `json:"version"`
	Model   string `json:"model"`
	Project string `json:"project"`
	// Location is the Vertex region the session billed against —
	// prices are resolved per SKU per region (gem-agent ADR-0057 §4).
	Location string `json:"location,omitempty"`
	// Uses is the assignment the session started with: each use's
	// profile, its kind and its model (design §6.3).
	Uses []UseRef `json:"uses,omitempty"`
	// Origin is where the session came from (design §13.2): absent for
	// an interactive session — and for every transcript written before
	// v0.3.3 — OriginOneShot for a -p start, OriginWorker for a child the
	// worker started. It belongs to the run that began the transcript;
	// a resume does not change it.
	Origin string `json:"origin,omitempty"`
	// Set is the model settings file the session started on (design
	// §30.3); absent in headers written by v0.18.1 or earlier.
	Set string `json:"set,omitempty"`
}

// The origins a header may name (design §13.2).
const (
	OriginOneShot = "one-shot"
	OriginWorker  = "worker"
)

// WorkerSubdir is the directory, inside a project's session directory,
// that holds the transcripts of the worker's children (design §13.4):
// out of --continue and out of the project's listing and its cap.
const WorkerSubdir = "worker"

// UseRef is one use's assignment as a transcript records it.
type UseRef struct {
	Purpose     string `json:"purpose"`
	Backend     string `json:"backend"`
	BackendKind string `json:"backend_kind"`
	Model       string `json:"model,omitempty"`
	// Dest is where the use sends the conversation (design §30.3);
	// absent in records written by v0.18.1 or earlier.
	Dest *Dest `json:"dest,omitempty"`
}

// Compaction is the record written when history is compacted (gem-agent ADR-0006).
// Replaced counts the leading messages the summary stands in for, so a
// loader can reproduce the compaction instead of re-inflating history.
type Compaction struct {
	Replaced int `json:"replaced"`
	// Before is the history length the compaction saw (lagent 8c9ad65,
	// design B-session-04). A loader checks the history it rebuilt has
	// exactly this many messages, on top of gem-agent's refusal when any
	// line before the record was unreadable: both checks hold. Zero in
	// gem-agent's records, which then get gem-agent's check alone.
	Before  int         `json:"before,omitempty"`
	Message llm.Message `json:"message"`
}

// Meta describes one session file without loading its conversation.
type Meta struct {
	ID         string
	Path       string
	Header     Header
	Started    time.Time
	LastActive time.Time
	Size       int64
	// Preview is the first user message, clipped — the only reliable way
	// to recognise a session in a list of timestamps.
	Preview string
	// HasConversation is false for a transcript that only ever recorded a
	// header: a run that exited at the prompt, or one that used nothing
	// but slash commands. There is nothing in it to resume.
	HasConversation bool
}

// EnvVar is the environment variable naming the running session's id.
// Like the work directory (gem-agent ADR-0058), it is exported at startup so that
// everything the session spawns — MCP servers above all — can be told
// which session it serves without nagent knowing anything about the
// server: `${NAGENT_SESSION_ID}` in an mcp.json args entry expands to
// it (gem-agent ADR-0069 addendum 2, for agent-board's MCP face).
const EnvVar = "NAGENT_SESSION_ID"

// Export publishes id under EnvVar for child processes.
func Export(id string) error {
	if id == "" {
		return nil
	}
	return os.Setenv(EnvVar, id)
}

// Logger appends records to one session file.
type Logger struct {
	mu sync.Mutex
	f  *os.File
	// w is what Log writes to — f, except in tests that inject a
	// failing writer.
	w  io.Writer
	id string
	// torn is set when a write failed part-way (ENOSPC, EIO): the file
	// ends in a fragment without its newline, and the next record would
	// glue onto it — one invalid line that swallows a whole message on
	// resume (review round 4; Reopen makes the same repair across
	// processes). The next write starts with the newline.
	torn bool
	// uses maps a purpose to its profile, so a usage record names the
	// profile its purpose ran on (SetUses).
	uses map[string]UseRef
	// onUsage sees every usage record as written, profile included
	// (SetUsageHook).
	onUsage func(UsageRecord)
}

// SetUsageHook hands every usage record the logger writes to fn, after
// the profile is added and outside the logger's lock: the audit stream's
// model.usage for the calls only the transcript records (design §6.3).
func (l *Logger) SetUsageHook(fn func(UsageRecord)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.onUsage = fn
}

// SetUses gives the logger the session's assignment: from then on a
// usage record that names its purpose gets that use's profile and kind.
func (l *Logger) SetUses(uses []UseRef) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.uses = map[string]UseRef{}
	for _, u := range uses {
		l.uses[u.Purpose] = u
	}
}

// DefaultDir returns the state location for session logs — under the
// shared state root, so NAGENT_STATE_DIR isolates it (gem-agent ADR-0022).
func DefaultDir() (string, error) {
	root, err := statedir.Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "sessions"), nil
}

// projectSubdir is where projectDir's sessions live (gem-agent ADR-0022): the
// same escaped-path + .project-marker convention as memory. Legacy
// flat files directly under dir stay readable in place.
func projectSubdir(dir, projectDir string) string {
	return filepath.Join(dir, "projects", statedir.EscapeProject(projectDir))
}

// idPattern matches the ids Open generates — a UUID v4 since gem-agent ADR-0071,
// the timestamp form before it — and nothing else. Resume accepts an
// id, never a path: an id that cannot contain a separator cannot
// escape the sessions directory, and cannot name a transcript somebody
// else placed (gem-agent ADR-0005).
var idPattern = regexp.MustCompile(`^(\d{8}-\d{6}(-\d+)?|[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$`)

// ValidID reports whether s is a well-formed session id.
func ValidID(s string) bool { return idPattern.MatchString(s) }

// prefixPattern is what an operator may type to name a session by its
// leading characters: hex and hyphens, four characters or more.
var prefixPattern = regexp.MustCompile(`^[0-9a-f-]{4,}$`)

// ValidPrefix reports whether s may name a session by its leading
// characters, as --resume accepts it.
func ValidPrefix(s string) bool { return prefixPattern.MatchString(s) }

// NewID returns a random UUID v4 (gem-agent ADR-0071 §1): unique on the machine
// and, for practical purposes, everywhere — the timestamp ids it
// replaces were unique only within one project directory.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("session: crypto/rand unavailable: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Short returns the first eight characters of a UUID id — what the
// listing shows and what an operator types — or a legacy id unchanged.
func Short(id string) string {
	if len(id) == 36 && strings.Count(id, "-") == 4 {
		return id[:8]
	}
	return id
}

// Open starts a new session file named by timestamp, inside the
// project's own subdirectory (gem-agent ADR-0022). A .project marker collision —
// two projects escaping to the same name — refuses loudly rather than
// mixing their transcripts.
func Open(dir, projectDir string) (*Logger, error) {
	return openIn(dir, projectDir, false)
}

// OpenWorker is Open for a child the worker started: its transcript goes
// in the project's WorkerSubdir (design §13.4).
func OpenWorker(dir, projectDir string) (*Logger, error) {
	return openIn(dir, projectDir, true)
}

func openIn(dir, projectDir string, worker bool) (*Logger, error) {
	sub := projectSubdir(dir, projectDir)
	if err := statedir.EnsureProjectDir(sub, projectDir); err != nil {
		return nil, err
	}
	dir = sub
	if worker {
		dir = filepath.Join(sub, WorkerSubdir)
		if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
			return nil, err
		}
		if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
	}
	// O_EXCL prevents two sessions from silently sharing one file; a
	// UUID collision is not expected, but the loop stays honest.
	for i := 0; i < 3; i++ {
		id := NewID()
		path := filepath.Join(dir, id+".jsonl")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_EXCL, 0o600)
		if err == nil {
			if err := lockSession(f, id); err != nil {
				// We JUST created this exact file (O_EXCL) and wrote
				// nothing; removing it by its full literal path is the
				// error-path cleanup, not data deletion — leaving it
				// littered zero-byte orphans (review round 2).
				_ = os.Remove(path)
				return nil, err
			}
			return &Logger{f: f, id: id}, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("could not allocate a session file in %s", dir)
}

// Reopen appends to an existing session (resume). One file is one
// conversation however many processes it took, so a resumed session
// continues its own transcript rather than starting a second one — in
// whichever location it lives: the project subdirectory, or the legacy
// flat layout (gem-agent ADR-0022 §3: legacy files are read in place, never
// moved).
func Reopen(dir, projectDir, id string) (*Logger, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("invalid session id %q", id)
	}
	path, err := findSessionFile(dir, projectDir, id)
	if err != nil {
		return nil, err
	}
	// O_RDWR, not O_WRONLY: the tail repair below needs to read the last
	// byte. Appends still go to the end (O_APPEND).
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockSession(f, id); err != nil {
		return nil, err
	}
	if reopenLocked != nil {
		reopenLocked(path)
	}
	// The file locked must still be the one at path: a worker transcript
	// swept between the open and the lock would take the resumed
	// conversation with it (pre-release review of v0.3.3, A-F4).
	if fst, err := f.Stat(); err != nil {
		_ = f.Close()
		return nil, err
	} else if pst, err := os.Lstat(path); err != nil || !os.SameFile(fst, pst) {
		_ = f.Close()
		if err == nil && pst.Mode()&os.ModeSymlink != 0 {
			// A transcript is nagent's own file; one replaced by a link
			// is not resumed through it (pass 2, #3).
			return nil, fmt.Errorf("session %s is a symbolic link (%s); nagent does not resume a transcript through a link", id, path)
		}
		return nil, fmt.Errorf("session %s was removed while it was being opened", id)
	}
	// Tail repair (gem-agent ADR-0021): a crash's torn last line must cost one
	// line, never the records appended after it. Without the newline,
	// the first append glues onto the tear and the merged line — torn
	// prefix plus valid record — is one invalid line, and everything
	// after it was silently dropped on the next load (measured: 1 of 6
	// turns survived).
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		buf := make([]byte, 1)
		if _, err := f.ReadAt(buf, st.Size()-1); err == nil && buf[0] != '\n' {
			if _, err := f.Write([]byte("\n")); err != nil {
				_ = f.Close()
				return nil, fmt.Errorf("repairing session tail: %w", err)
			}
		}
	}
	return &Logger{f: f, id: id}, nil
}

// lockSession takes a non-blocking exclusive advisory lock for the
// logger's lifetime (released when the file closes). Two processes
// appending to one transcript interleave into a conversation neither of
// them had — refusing the second is the only honest answer (gem-agent ADR-0021).
func lockSession(f *os.File, id string) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		// Only EWOULDBLOCK means another process holds the lock; a
		// filesystem without flock (a network-mounted state root)
		// failed with the same false "already in use" diagnosis
		// (review round 2).
		if err == syscall.EWOULDBLOCK {
			return fmt.Errorf("session %s is already in use by another nagent process", id)
		}
		return fmt.Errorf("cannot lock session %s: %v (a state dir on a filesystem without flock support cannot hold transcripts safely)", id, err)
	}
	return nil
}

// Path returns the session file path.
func (l *Logger) Path() string { return l.f.Name() }

// ID returns the session id (the file's base name).
func (l *Logger) ID() string { return l.id }

// Log appends one record. Logging failures are returned but callers may
// treat them as non-fatal — a broken log must not kill a working session.
func (l *Logger) Log(kind string, data any) error {
	l.mu.Lock()
	var notify func()
	defer func() {
		l.mu.Unlock()
		if notify != nil {
			notify()
		}
	}()
	if u, ok := data.(UsageRecord); ok {
		if u.Purpose != "" && u.Backend == "" {
			if ref, ok := l.uses[u.Purpose]; ok {
				u.Backend, u.BackendKind = ref.Backend, ref.BackendKind
				if ref.Dest != nil && ref.Dest.Kind == "vertex" && u.Location == "" {
					u.Location = ref.Dest.Location
				}
				data = u
			}
		}
		if fn := l.onUsage; fn != nil && kind == KindUsage {
			notify = func() { fn(u) }
		}
	}
	line, err := json.Marshal(Record{Time: time.Now(), Kind: kind, Data: data})
	if err != nil {
		return fmt.Errorf("marshal session record: %w", err)
	}
	w := l.w
	if w == nil {
		w = l.f
	}
	if l.torn {
		if _, err := w.Write([]byte("\n")); err != nil {
			return fmt.Errorf("repairing session tail: %w", err)
		}
		l.torn = false
	}
	n, err := w.Write(append(line, '\n'))
	if err != nil {
		// A short write left a fragment; a write that landed nothing
		// left the file as it was. Only the fragment needs the repair.
		l.torn = n > 0
		return fmt.Errorf("append session record: %w", err)
	}
	return nil
}

// Close closes the underlying file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

// rawRecord is one parsed JSONL line.
type rawRecord struct {
	Time time.Time       `json:"ts"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// forEachLine reads JSONL records line by line — bufio.Reader, not
// bufio.Scanner (a single read_file result can exceed Scanner's 64KB
// token limit) and not json.Decoder (which cannot resynchronise after a
// corrupt line). fn receives nil for a line that does not parse — a
// torn write must cost at most itself, never the records after it
// (gem-agent ADR-0021; measured: the old decoder dropped everything after a glued
// tear). fn returning false stops the scan early.
func forEachLine(f io.Reader, fn func(rec *rawRecord) (bool, error)) error {
	r := bufio.NewReader(f)
	for {
		line, readErr := r.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var rec rawRecord
			p := &rec
			if json.Unmarshal(trimmed, &rec) != nil || rec.Kind == "" {
				p = nil
			}
			cont, err := fn(p)
			if err != nil {
				return err
			}
			if !cont {
				return nil
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// Load reads a session file back into a conversation history, applying
// recorded compactions and clears on the way (gem-agent ADR-0006/0021): a session
// that was compacted resumes compacted, and one that was cleared
// resumes cleared.
//
// A record this build does not understand is skipped, not fatal — a
// diagnostic line must never make a conversation unresumable — but a
// newer schema version is refused outright, because then the message
// records themselves may not mean what this build thinks they do.
// skipped counts unreadable lines so the caller can say "N lines lost"
// instead of presenting a shorter conversation as complete.
func Load(path string) ([]llm.Message, Header, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, Header{}, 0, err
	}
	defer func() { _ = f.Close() }()

	var (
		header  Header
		history []llm.Message
		skipped int
		// skippedSinceAnchor guards compaction indices: an unreadable
		// message line shifts every later index, so a compaction record
		// after one cannot be trusted. A clear record resets the frame
		// (indices after it are relative to the fresh history).
		skippedSinceAnchor int
	)
	err = forEachLine(f, func(rec *rawRecord) (bool, error) {
		if rec == nil {
			skipped++
			skippedSinceAnchor++
			return true, nil
		}
		switch rec.Kind {
		case KindHeader:
			if err := json.Unmarshal(rec.Data, &header); err != nil {
				return false, fmt.Errorf("%s: unreadable session header: %w", path, err)
			}
			if header.Schema > SchemaVersion {
				return false, fmt.Errorf("%s was written by a newer nagent (transcript schema %d, this build reads %d) — update nagent to open it",
					filepath.Base(path), header.Schema, SchemaVersion)
			}
		case KindMessage:
			var m llm.Message
			if err := json.Unmarshal(rec.Data, &m); err != nil {
				skipped++
				skippedSinceAnchor++
				return true, nil
			}
			history = append(history, m)
		case KindClear:
			history = nil
			skippedSinceAnchor = 0
		case KindCompaction:
			if skippedSinceAnchor > 0 {
				return false, fmt.Errorf("%s: %d unreadable lines precede a compaction record, so its index cannot be trusted — resume refused rather than replaying the wrong messages",
					filepath.Base(path), skippedSinceAnchor)
			}
			var c Compaction
			if err := json.Unmarshal(rec.Data, &c); err != nil {
				return false, fmt.Errorf("%s: unreadable compaction record: %w", path, err)
			}
			if c.Before > 0 && len(history) != c.Before {
				return false, fmt.Errorf("%s: a compaction record expects %d messages before it and %d were read — resume refused rather than replaying the wrong messages",
					filepath.Base(path), c.Before, len(history))
			}
			if c.Replaced < 0 || c.Replaced > len(history) {
				return false, fmt.Errorf("%s: compaction record replaces %d of %d messages", path, c.Replaced, len(history))
			}
			history = append([]llm.Message{c.Message}, history[c.Replaced:]...)
		}
		return true, nil
	})
	if err != nil {
		return nil, header, skipped, err
	}
	return history, header, skipped, nil
}

// List returns the resumable sessions in dir, newest first. When
// projectDir is non-empty only sessions recorded in that project are
// returned — resuming into a different tree is refused (gem-agent ADR-0005), so
// offering those in a list would only mislead.
//
// Transcripts with no conversation are left out for the same reason.
// They are easy to make — start nagent, run /help, quit — and being
// the newest file they would shadow the real session that --continue is
// meant to find, turning a resume into an error message.
func List(dir, projectDir string) (metas []Meta, more bool, err error) {
	note := func(m bool) { more = more || m }

	// Project subdirectories (gem-agent ADR-0022): one project's own subdir, or —
	// for the all-projects listing — every subdir under projects/. A
	// marker mismatch (escape collision) skips the directory: those
	// files belong to another project, which lists them itself.
	if projectDir != "" {
		sub := projectSubdir(dir, projectDir)
		if ok, _ := statedir.MarkerMatches(sub, projectDir); ok {
			m, cut := listDir(sub, projectDir)
			metas = append(metas, m...)
			note(cut)
		}
	} else if entries, cut, err := readDirCapped(filepath.Join(dir, "projects")); err == nil {
		note(cut)
		for _, e := range entries {
			if e.IsDir() {
				m, cut := listDir(filepath.Join(dir, "projects", e.Name()), "")
				metas = append(metas, m...)
				note(cut)
			}
		}
	}

	// Legacy flat files, read in place (gem-agent ADR-0022 §3), header-filtered
	// exactly as before the layout change.
	m, cut := listDir(dir, projectDir)
	metas = append(metas, m...)
	note(cut)

	sort.Slice(metas, func(i, j int) bool { return metas[i].LastActive.After(metas[j].LastActive) })
	return metas, more, nil
}

// ListCap bounds one directory listing of sessions (gem-agent ADR-0073 §4: a
// cap without a "more" is a new bug — the cut is reported to the
// caller, who says so).
const ListCap = 10000

// readDirCapped lists at most ListCap entries of dir, reporting
// whether the directory held more.
func readDirCapped(dir string) ([]os.DirEntry, bool, error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = d.Close() }()
	return bounded.ReadDir(d, ListCap)
}

// Scan walks one transcript's records, decoding only the envelope and
// handing each payload to fn undecoded. It is the read path for
// consumers that want the diagnostic records Load discards — /learn
// reads the operator's own gate decisions this way (gem-agent ADR-0045 §2).
//
// Unreadable lines are skipped rather than fatal, matching Load's
// tolerance: a torn tail must not cost the whole file. fn stops the walk
// by returning an error, which Scan returns as-is.
func Scan(path string, fn func(kind string, ts time.Time, data json.RawMessage) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return forEachLine(f, func(rec *rawRecord) (bool, error) {
		if rec == nil {
			return true, nil
		}
		if err := fn(rec.Kind, rec.Time, rec.Data); err != nil {
			return false, err
		}
		return true, nil
	})
}

// listDir describes the resumable sessions in one directory. Unreadable
// files and (when projectDir is non-empty) foreign-project headers are
// skipped — never fatal to a listing.
func listDir(dir, projectDir string) ([]Meta, bool) {
	entries, more, err := readDirCapped(dir)
	if err != nil {
		return nil, false
	}
	var metas []Meta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		if !ValidID(id) {
			continue
		}
		meta, err := describe(filepath.Join(dir, e.Name()), id)
		if err != nil {
			continue
		}
		if projectDir != "" && !pathid.Same(meta.Header.Project, projectDir) {
			continue
		}
		if !meta.HasConversation {
			continue
		}
		metas = append(metas, meta)
	}
	return metas, more
}

// Find describes one session by id, whether or not it holds a
// conversation. Resume by explicit id goes through here rather than
// List: an id the operator typed deserves the accurate answer ("that
// session has nothing in it") over List's "no such session".
func Find(dir, projectDir, id string) (Meta, error) {
	if !ValidID(id) {
		return Meta{}, fmt.Errorf("invalid session id %q", id)
	}
	path, err := findSessionFile(dir, projectDir, id)
	if err != nil {
		return Meta{}, err
	}
	return describe(path, id)
}

// FindByPrefix resolves what an operator typed: a full id, or a prefix
// of a UUID id that names exactly one session (gem-agent ADR-0071 §1). The
// project's own sessions are searched first, then the legacy flat
// layout, then every other project — the last so a prefix typed in the
// wrong project still gets the informative refusal.
func FindByPrefix(dir, projectDir, typed string) (Meta, error) {
	if ValidID(typed) {
		return Find(dir, projectDir, typed)
	}
	if !prefixPattern.MatchString(typed) {
		return Meta{}, fmt.Errorf("%q is not a session id or a prefix of one", typed)
	}
	var matches []string
	seen := map[string]bool{}
	cut := false
	add := func(d string) {
		entries, more, err := readDirCapped(d)
		if err != nil {
			return
		}
		cut = cut || more
		for _, e := range entries {
			id := strings.TrimSuffix(e.Name(), ".jsonl")
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") || !ValidID(id) || !strings.HasPrefix(id, typed) || seen[id] {
				continue
			}
			seen[id] = true
			matches = append(matches, id)
		}
	}
	add(projectSubdir(dir, projectDir))
	add(filepath.Join(projectSubdir(dir, projectDir), WorkerSubdir))
	if len(matches) == 0 {
		add(dir)
	}
	if len(matches) == 0 {
		if entries, more, err := readDirCapped(filepath.Join(dir, "projects")); err == nil {
			cut = cut || more
			for _, e := range entries {
				if e.IsDir() {
					add(filepath.Join(dir, "projects", e.Name()))
					add(filepath.Join(dir, "projects", e.Name(), WorkerSubdir))
				}
			}
		}
	}
	switch len(matches) {
	case 0:
		if cut {
			return Meta{}, fmt.Errorf("no session starts with %q among the first %d listed — type the full id", typed, ListCap)
		}
		return Meta{}, fmt.Errorf("no session starts with %q", typed)
	case 1:
		if cut {
			return Meta{}, fmt.Errorf("%q matches %s among the first %d listed, but the listing was cut — type the full id", typed, matches[0], ListCap)
		}
		return Find(dir, projectDir, matches[0])
	}
	sort.Strings(matches)
	return Meta{}, fmt.Errorf("%q matches %d sessions (%s…); type more characters", typed, len(matches), strings.Join(matches, ", "))
}

// findSessionFile locates one session by id: the project subdirectory
// first, then the legacy flat layout, then every other project's
// subdirectory — the last so that an id typed in the wrong project
// still resolves and gets the informative refusal ("recorded in X, run
// nagent there") instead of "no such session".
func findSessionFile(dir, projectDir, id string) (string, error) {
	candidates := []string{
		filepath.Join(projectSubdir(dir, projectDir), id+".jsonl"),
		// The project's own worker transcripts, before the scan of
		// every project, which a listing past ListCap may cut
		// (pre-release review of v0.3.3, A-F6).
		filepath.Join(projectSubdir(dir, projectDir), WorkerSubdir, id+".jsonl"),
		filepath.Join(dir, id+".jsonl"), // legacy flat (gem-agent ADR-0022 §3)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if entries, cut, err := readDirCapped(filepath.Join(dir, "projects")); err == nil {
		defer func() {
			if cut && err != nil {
				err = fmt.Errorf("%w (the project listing was cut at %d entries)", err, ListCap)
			}
		}()
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			// A worker child's transcript, in its project's
			// WorkerSubdir (design §13.4), is found here too.
			for _, p := range []string{
				filepath.Join(dir, "projects", e.Name(), id+".jsonl"),
				filepath.Join(dir, "projects", e.Name(), WorkerSubdir, id+".jsonl"),
			} {
				if _, err := os.Stat(p); err == nil {
					return p, nil
				}
			}
		}
	}
	return "", fmt.Errorf("no session %s", id)
}

// Latest returns the most recent interactive session for a project, if
// any (design §13.3): a one-shot run or a worker's child is not what
// --continue resumes. others reports that the project has such sessions,
// so a caller that found none can say where they are.
func Latest(dir, projectDir string) (meta Meta, found bool, more bool, others bool, err error) {
	// more reports a cut listing: the newest of the first ListCap
	// entries is not necessarily the latest session (review A-04).
	metas, more, err := List(dir, projectDir)
	if err != nil {
		return Meta{}, false, more, false, err
	}
	for _, m := range metas {
		if m.Header.Origin == "" {
			return m, true, more, false, nil
		}
		others = true
	}
	if !others && projectDir != "" {
		w, _ := listDir(filepath.Join(projectSubdir(dir, projectDir), WorkerSubdir), projectDir)
		others = len(w) > 0
	}
	return Meta{}, false, more, others, nil
}

// ListWorker describes the transcripts of the worker's children for
// projectDir, or for every project when it is empty, newest first, with
// more reporting a cut listing (design §13.4).
func ListWorker(dir, projectDir string) (metas []Meta, more bool, err error) {
	var dirs []string
	if projectDir != "" {
		dirs = append(dirs, filepath.Join(projectSubdir(dir, projectDir), WorkerSubdir))
	} else if entries, cut, err := readDirCapped(filepath.Join(dir, "projects")); err == nil {
		more = cut
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(dir, "projects", e.Name(), WorkerSubdir))
			}
		}
	}
	for _, d := range dirs {
		m, cut := listDir(d, projectDir)
		metas = append(metas, m...)
		more = more || cut
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].LastActive.After(metas[j].LastActive) })
	return metas, more, nil
}

// WorkerKeep is how long a worker child's transcript is kept after it
// was last written (design §13.4): the ledger's retention for finished
// tasks.
const WorkerKeep = 90 * 24 * time.Hour

// PruneWorker removes projectDir's worker transcripts last written
// before now-keep, and returns how many it removed. Every entry is read
// (a cap left the files past it for good once a project ran more than
// ListCap children within keep — pre-release review of v0.3.3, A-F1).
// It removes only regular files named as a session, never a link, and
// works inside the directory it opened, so a WorkerSubdir swapped for a
// link is not followed (A-F3). Each file is opened, locked exclusively
// and checked to be the file it judged before it is removed, so a
// transcript a resume is opening at that moment is never removed under
// it (A-F4).
func PruneWorker(dir, projectDir string, keep time.Duration, now time.Time) (int, error) {
	wd := filepath.Join(projectSubdir(dir, projectDir), WorkerSubdir)
	dfd, err := unix.Open(wd, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if err == unix.ENOENT || err == unix.ENOTDIR || err == unix.ELOOP {
			return 0, nil // no worker directory, or not a directory: nothing of ours
		}
		return 0, err
	}
	d := os.NewFile(uintptr(dfd), wd)
	defer func() { _ = d.Close() }()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, name := range names {
		id := strings.TrimSuffix(name, ".jsonl")
		if !strings.HasSuffix(name, ".jsonl") || !ValidID(id) {
			continue
		}
		if removeIfOld(dfd, name, keep, now) {
			removed++
		}
	}
	return removed, nil
}

// Test seams for the two races the checks above close: nil outside
// tests. reopenLocked runs in Reopen once the transcript is locked;
// pruneJudged runs in removeIfOld once a file was judged old.
var (
	reopenLocked func(path string)
	pruneJudged  func(name string)
)

// removeIfOld removes the regular file name in the directory dfd when it
// was last written more than keep before now and no process holds it.
func removeIfOld(dfd int, name string, keep time.Duration, now time.Time) bool {
	var st unix.Stat_t
	if unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return false
	}
	if now.Sub(time.Unix(st.Mtim.Sec, st.Mtim.Nsec)) < keep {
		return false
	}
	if pruneJudged != nil {
		pruneJudged(name)
	}
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(fd) }()
	// Held by a running nagent, or being opened by one: leave it.
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return false
	}
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || opened.Dev != st.Dev || opened.Ino != st.Ino {
		return false
	}
	// Judged again under the lock: a resume that opened, wrote and closed
	// it between the first look and the lock made it new again (pass 2,
	// #2).
	if now.Sub(time.Unix(opened.Mtim.Sec, opened.Mtim.Nsec)) < keep {
		return false
	}
	return unix.Unlinkat(dfd, name, 0) == nil
}

// describe reads a session's header and first user message without
// loading the whole conversation — a listing must stay cheap even when
// the transcripts are large.
func describe(path, id string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer func() { _ = f.Close() }()

	meta := Meta{ID: id, Path: path}
	if st, err := f.Stat(); err == nil {
		meta.Size = st.Size()
		meta.LastActive = st.ModTime()
	}
	scanned := 0
	_ = forEachLine(f, func(rec *rawRecord) (bool, error) {
		scanned++
		if scanned > previewScanLimit {
			return false, nil
		}
		if rec == nil {
			return true, nil // corrupt line: a listing tolerates it
		}
		switch rec.Kind {
		case KindHeader:
			_ = json.Unmarshal(rec.Data, &meta.Header)
			meta.Started = rec.Time
		case KindMessage, KindCompaction:
			meta.HasConversation = true
			if rec.Kind != KindMessage {
				break
			}
			var m llm.Message
			if err := json.Unmarshal(rec.Data, &m); err != nil {
				break
			}
			if m.Role != llm.RoleUser || strings.TrimSpace(m.Content) == "" {
				break
			}
			if p := previewOf(m.Content); p != "" && betterPreview(meta.Preview, p) {
				meta.Preview = p
			}
		}
		done := meta.Preview != "" && !strings.HasPrefix(meta.Preview, "!") && !meta.Started.IsZero()
		return !done, nil
	})
	if meta.Started.IsZero() {
		meta.Started = meta.LastActive
	}
	return meta, nil
}

const (
	// previewScanLimit bounds how far into a file a listing reads looking
	// for the first user message.
	previewScanLimit = 64
	previewChars     = 72
)

// previewOf renders one user message for the listing. A `!` shell
// context message is shown as the command the operator ran, not as the
// wrapper sentence the agent injected around it.
func previewOf(content string) string {
	if strings.HasPrefix(content, ResumeNotePrefix) || strings.HasPrefix(content, RuntimeNotePrefix) {
		return ""
	}
	if !strings.HasPrefix(content, ShellContextPrefix) {
		return firstLine(content, previewChars)
	}
	for _, line := range strings.Split(content, "\n") {
		if cmd, ok := strings.CutPrefix(line, "$ "); ok {
			return firstLine("!"+cmd, previewChars)
		}
	}
	return ""
}

// betterPreview reports whether candidate should replace current. A
// typed message always beats a `!` command, whatever the order: the
// question the session was about is what makes it recognisable in a list
// of timestamps.
func betterPreview(current, candidate string) bool {
	if current == "" {
		return true
	}
	return strings.HasPrefix(current, "!") && !strings.HasPrefix(candidate, "!")
}

func firstLine(s string, limit int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

// InUse reports whether a session is currently held open by a running
// nagent process. Every live logger holds a non-blocking exclusive
// flock on its transcript for its lifetime (see lockSession), so a
// shared-flock probe answering EWOULDBLOCK means running. Advisory like
// the lock it probes: a missing transcript, or a state root on a
// filesystem without flock, reports not-in-use — callers must fail
// toward a human reading a list, never toward silent action (gem-agent ADR-0059).
func InUse(dir, projectDir, id string) bool {
	if !ValidID(id) {
		return false
	}
	// The same lookup Reopen uses: a legacy flat transcript is resumed
	// in place and holds its lock there (review round 4 — the probe
	// looked only in the project subdirectory and reported a live
	// legacy session as free).
	path, err := findSessionFile(dir, projectDir, id)
	if err != nil {
		return false
	}
	return held(path)
}

// held reports whether a running process holds the transcript at path
// (the flock every live logger keeps).
func held(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return err == syscall.EWOULDBLOCK
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}
