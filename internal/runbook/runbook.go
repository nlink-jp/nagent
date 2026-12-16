// Package runbook loads and checks the digital worker's runbook set
// (design §11.2, §11.3): one directory of Markdown runbooks, each opening
// with a TOML head between "+++" lines (decision Q1), and a set.toml
// that declares the daily budget (§11.6).
//
// A set with any problem is invalid as a whole: running with part of
// the declarations missing is what the checks exist to prevent. Load
// reports every problem it finds, not only the first.
//
// The package does not import internal/worker (the worker imports this
// one); the cron check is passed in.
package runbook

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/sandbox"
	"github.com/nlink-jp/toml"
)

// The kinds of runbook (design §11.3).
const (
	KindDiscovery = "discovery"
	KindIdle      = "idle"
	KindTask      = "task"
)

// SetFile is the set's own declaration.
const SetFile = "set.toml"

// Bounds (design §11.2, §11.3).
const (
	MaxRunbooks     = 64
	MaxRunbookBytes = 64 << 10
	MaxSetBytes     = 16 << 10
	maxDirEntries   = 4096
	DefaultMaxTasks = 20
	MaxMaxTasks     = 100
	MinAwake        = time.Minute
	MaxAwake        = 4 * time.Hour
	MaxAttempts     = 5
	MinEvery        = time.Minute
	MinCallInterval = time.Minute
	MaxCallInterval = 24 * time.Hour
	MinIdleAfter    = time.Minute
	MaxNameLen      = 64
)

// The tools a child gets without declaring them (design §11.7, §11.8).
const (
	ReportResult = "report_result"
	SubmitTask   = "submit_task"
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// mcpRE is an MCP tool name as the registry spells it: mcp__server__fn,
// or mcp__server__* for all of one server's functions.
var mcpRE = regexp.MustCompile(`^mcp__([A-Za-z0-9_.-]+?)__([A-Za-z0-9_.-]+|\*)$`)

// Trigger is [trigger].
type Trigger struct {
	Cron      string `toml:"cron"`
	Every     string `toml:"every"`
	CatchUp   *bool  `toml:"catch_up"`
	IdleAfter string `toml:"idle_after"`
	// External lets `nagent worker fire` start the runbook (RFP addendum
	// I, design §27.3); MinInterval is then required.
	External    bool   `toml:"external"`
	MinInterval string `toml:"min_interval"`
	// Input is what a call may hand the child, as data (RFP addendum K,
	// design §29.3); it needs External.
	Input []Input `toml:"input"`
}

// Limits is [limits]: the stop conditions the runtime enforces.
type Limits struct {
	MaxTurns    int    `toml:"max_turns"`
	MaxAwake    string `toml:"max_awake"`
	MaxAttempts int    `toml:"max_attempts"`
}

// Budget is a runbook's [budget].
type Budget struct {
	TokensPerRun int64 `toml:"tokens_per_run"`
}

// Done is [done]: the completion criteria, given to the child as
// instructions (design §11.7).
type Done struct {
	Criteria string `toml:"criteria"`
}

// Head is the declaration between the "+++" lines.
type Head struct {
	Kind        string   `toml:"kind"`
	Description string   `toml:"description"`
	Project     string   `toml:"project"`
	AddDirs     []string `toml:"add_dirs"`
	ReadDirs    []string `toml:"read_dirs"`
	Can         []string `toml:"can"`
	Tools       []string `toml:"tools"`
	Feeds       []string `toml:"feeds"`
	MaxTasks    int      `toml:"max_tasks"`
	Trigger     Trigger  `toml:"trigger"`
	Limits      Limits   `toml:"limits"`
	Budget      Budget   `toml:"budget"`
	Done        Done     `toml:"done"`
	// Enabled false keeps the runbook in the set but out of use
	// (design §12.6, G5); absent means enabled.
	Enabled *bool `toml:"enabled"`
	// ModelSet names the model settings file the child runs on (design
	// §14.4, §23.4); absent means DefaultModelSet.
	ModelSet string `toml:"model_set"`
}

// DefaultModelSet is the model settings file the worker's configuration
// names with [model] set (design §14.4, §23.4).
const DefaultModelSet = "default"

// UseDest is one use of a model set as the worker's configuration
// resolves it (design §14.4, §14.5). Dest is where the use sends data, as
// one line: it alone of these goes into the fingerprint. The rest is for
// showing; none of it holds a secret.
type UseDest struct {
	Use      string `json:"use"` // main, risk, summary, librarian
	Profile  string `json:"profile"`
	Kind     string `json:"kind"` // vertex or openai
	Model    string `json:"model"`
	Thinking string `json:"thinking,omitempty"`
	Dest     string `json:"dest"`
	// Project, Location and Bucket (main's) for vertex; Origin
	// (scheme://host:port) for openai.
	Project  string `json:"project,omitempty"`
	Location string `json:"location,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Origin   string `json:"origin,omitempty"`
}

// Runbook is one loaded, checked runbook. Paths are the real ones and
// durations are parsed; Body and Hash are what the worker hands its
// child, so a rewrite on disk does not reach a run (design §11.2).
//
// Hash is the runbook's fingerprint (design §12.2a, G9): its raw bytes,
// the tools it resolves to, its shell's lane and the definitions of the
// MCP servers it names. An approval binds to it, so a change of power
// that leaves the file's bytes alone still sends approved entries back
// to review.
type Runbook struct {
	Name string
	Path string
	Head Head
	Body string
	Hash string
	// Raw is the file's bytes as read.
	Raw []byte
	// Tools is what can and tools resolve to, sorted: what the child
	// is given (A.4).
	Tools []string
	// ShellLane is the lane the child's shell is held to: "read",
	// "write", or "" when it has no shell (G3).
	ShellLane string
	// Disabled is a runbook declared enabled = false (G5).
	Disabled bool
	// ModelSet is the set the child runs on, DefaultModelSet when not
	// written, and Dests its uses as loaded (design §14.4).
	ModelSet string
	Dests    []UseDest
	// MCPDefs is, per named MCP server, the hash of the definitions the
	// fingerprint took: the child compares them (design §14.13.3).
	MCPDefs map[string]string
	// IntakeDests are the perspectives given a set of their own, with
	// where each sends this task runbook's tasks; in the fingerprint
	// (design §15.4). Only on task runbooks some feeds names.
	IntakeDests []IntakeDest
	// Elements is what a confirmation of this version records (§14.13.4).
	Elements Elements
	Project  string
	AddDirs  []string
	ReadDirs []string
	Every    time.Duration
	Idle     time.Duration
	Awake    time.Duration
	MaxTurns int
	Attempts int
	MaxTasks int
	CatchUp  bool
	// MinInterval is the shortest time between two starts of a runbook
	// that can be called from outside (design §27.3, §27.5).
	MinInterval time.Duration
}

// Timed reports whether the runbook fires on the clock.
func (r Runbook) Timed() bool { return r.Head.Trigger.Cron != "" || r.Every > 0 }

// External reports whether `nagent worker fire` may start the runbook
// (design §27.3).
func (r Runbook) External() bool { return r.Head.Trigger.External }

// RunsUnapproved reports whether r's runs start with no ledger approval
// behind them — a discovery, an idle runbook, a timed task — so that,
// unconfirmed, the worker holds them. A task without a schedule runs
// each task as approved; unconfirmed, its tasks cannot be approved
// (design §14.13.2, §14.13.5).
//
// A task that can be called from outside makes entries that run with no
// approval too, as a timed one does (design §27.3).
func (r Runbook) RunsUnapproved() bool { return r.Timed() || r.External() || r.Head.Kind != KindTask }

// SetDecl is set.toml.
type SetDecl struct {
	Budget struct {
		DailyTokens int64 `toml:"daily_tokens"`
		DailyRuns   int   `toml:"daily_runs"`
		// DailyIntake is the entries evaluated a day (design §15.6);
		// DefaultDailyIntake when left out.
		DailyIntake int `toml:"daily_intake"`
	} `toml:"budget"`
	// Breaker is how many failures in a row of one runbook stop the
	// worker (design §16.3); 0 when left out, which is the worker's
	// default.
	Breaker struct {
		Consecutive int `toml:"consecutive"`
	} `toml:"breaker"`
	Intake IntakeDecl `toml:"intake"`
}

// MaxBreakerConsecutive bounds [breaker] consecutive.
const MaxBreakerConsecutive = 20

// Set is a loaded, valid runbook set.
type Set struct {
	Dir      string
	Decl     SetDecl
	Runbooks []Runbook
	// Intake is the perspectives the set evaluates discovered tasks
	// with, the five defaults first (design §15.3, §15.4).
	Intake []IntakePerspective
	// Fingerprint is the set's: set.toml's bytes and every runbook's
	// name and fingerprint. The worker reports the one it loaded, so a
	// writer can tell whether its change is in effect (design §12.6,
	// G10).
	Fingerprint string
	// Skipped counts the entries that are neither set.toml nor a *.md
	// runbook: not read, only counted (design §11.2).
	Skipped int
	// Confirmed is .confirmed: what the operator last confirmed of each
	// runbook (design §14.13.4). ConfirmedNote says why it was taken as
	// empty, when it did not decode.
	Confirmed     map[string]Confirmation
	ConfirmedNote string
	// setRaw is set.toml's bytes, for the fingerprint again after Apply
	// records confirmations.
	setRaw []byte
}

// IsConfirmed reports whether rb's fingerprint is the one last confirmed
// for it (design §14.13.2).
func (s *Set) IsConfirmed(rb Runbook) bool {
	c, ok := s.Confirmed[rb.Name]
	return ok && c.Fingerprint == rb.Hash
}

// Unconfirmed are the set's runbooks, not disabled, whose fingerprint is
// not the confirmed one.
func (s *Set) Unconfirmed() []Runbook {
	var out []Runbook
	for _, rb := range s.Runbooks {
		if !rb.Disabled && !s.IsConfirmed(rb) {
			out = append(out, rb)
		}
	}
	return out
}

// NeverStarts reports whether rb is a task runbook whose tokens_per_run
// is more than the set's daily_tokens: its tasks start only when that
// much is left of the day (design §16.2, Q16-5), so they never start.
// The set stays valid; every place that shows the set warns of it
// (design §17.9). Discoveries and idle runbooks run cut to the day's
// remainder (Q16-1) and are never reported.
func (s *Set) NeverStarts(rb Runbook) bool {
	return rb.Head.Kind == KindTask && rb.Head.Budget.TokensPerRun > s.Decl.Budget.DailyTokens
}

// NeverStarting are the set's runbooks NeverStarts reports, disabled
// ones too: turning one on would not make it start.
func (s *Set) NeverStarting() []Runbook {
	var out []Runbook
	for _, rb := range s.Runbooks {
		if s.NeverStarts(rb) {
			out = append(out, rb)
		}
	}
	return out
}

// Find returns the runbook with this name.
func (s *Set) Find(name string) (Runbook, bool) {
	for _, r := range s.Runbooks {
		if r.Name == name {
			return r, true
		}
	}
	return Runbook{}, false
}

// Env is what the checks judge against.
type Env struct {
	Home       string
	StateDir   string
	ConfigHome string
	ConfigFile string
	// Protected are nagent's own places (design §12.7): a runbook's
	// write root may neither lie inside one nor contain one.
	Protected []string
	// Builtins are the built-in tool names a runbook may declare.
	Builtins map[string]bool
	// Waiting are the tools a worker's child cannot use at all — they wait
	// for a person or a screen, add tools on request, or are memory
	// writes, which are always the operator's call (§11.4, B5).
	Waiting map[string]bool
	// ReadOnlyRefused are the tools the read-only ceiling refuses: a
	// discovery runbook cannot use them (B5).
	ReadOnlyRefused map[string]bool
	// Requires names, for a tool that uses other tools inside it, the
	// tools it uses: declaring it needs them declared too, or it would
	// bring tools the runbook did not name.
	Requires map[string][]string
	// DefaultMaxTurns is [agent].max_turns.
	DefaultMaxTurns int
	// ParseCron checks a five-field cron expression.
	ParseCron func(string) error
	// UID is the owner the files must have; 0 means os.Getuid().
	UID int
	// SharedRoots are the directories every sandboxed command may
	// write; nil means the sandbox's own list (F6).
	SharedRoots []string
	// RefuseRoot judges project, add_dirs and read_dirs; nil means
	// sandbox.RefuseRoot against the fields above (F6).
	RefuseRoot func(path string, write bool) (string, error)
	// MCPDefinition returns, for an MCP server a runbook names (as the
	// tool name spells it), the bytes of every definition the child in
	// project could use; they go into the fingerprint only (§12.2a, G4).
	// nil adds nothing.
	MCPDefinition func(project, server string) []byte
	// MCPDefined reports whether an MCP server a runbook names (as the
	// tool name spells it) is defined where the child in project looks:
	// the global list or the project's .mcp.json. An error means a file
	// could not be read, so it cannot tell. nil skips the check.
	MCPDefined func(project, server string) (bool, error)
	// ModelSets resolves the name of a model settings file,
	// DefaultModelSet included, against the worker's configuration
	// (design §14.4, §23.4). The error is why the name cannot be used:
	// no such file, with the place and the names that are there, or the
	// file's path and why it does not load. nil knows DefaultModelSet
	// only, with no uses.
	ModelSets func(name string) ([]UseDest, error)
}

// DefaultSharedRoots is the sandbox's list of directories every lane
// may write.
func DefaultSharedRoots() []string { return append(sandbox.ScratchDirs(), "/private/var/tmp") }

// Invalid lists every problem a set has.
type Invalid struct {
	Dir      string
	Problems []string
}

func (e *Invalid) Error() string {
	return fmt.Sprintf("runbook set %s is invalid: %s", e.Dir, strings.Join(e.Problems, "; "))
}

type checker struct {
	env      Env
	problems []string
}

func (c *checker) bad(format string, a ...any) {
	c.problems = append(c.problems, fmt.Sprintf(format, a...))
}

// Load reads and checks the runbook set in dir. It holds the set's lock
// shared while it reads, so it never reads half of a change a writer is
// making to several files (design §12.6, G6). A set no writer has
// written yet has no lock file, and is read without one.
func Load(dir string, env Env) (*Set, error) {
	if real, err := sandbox.CanonicalDir(expandHome(dir, env.Home)); err == nil {
		if f, err := os.OpenFile(filepath.Join(real, LockFile), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0); err == nil {
			defer func() { _ = f.Close() }()
			// Held past the wait fails the load; any other failure of the
			// lock (a volume without flock: ENOTSUP, ENOLCK, …) reads
			// unlocked, as before the wait was bounded (pre-release passes
			// 2 #5 and 3 #3). A writer never writes without the lock.
			switch err := lockWithin(f, syscall.LOCK_SH); {
			case err == nil:
				defer func() { _ = flock(int(f.Fd()), syscall.LOCK_UN) }()
			case errors.Is(err, ErrLocked):
				return nil, err
			}
		}
	}
	return load(dir, env, Overlay{})
}

// Overlay is a change the set is loaded with, as if it were on disk
// (design §12.6): runbooks written or added (name → bytes), removed (name
// → nil), and set.toml replaced.
type Overlay struct {
	Runbooks map[string][]byte
	SetTOML  []byte
	// Confirmed, when not nil, stands for .confirmed (design §14.13.4).
	Confirmed map[string]Confirmation
}

// LoadWith checks the set in dir as it would be after the change ov: the
// whole-set checks — feeds named across runbooks, the set's place —
// apply as they are. A directory that does not exist yet is an empty
// set. It takes no lock: a writer holds the set's lock exclusively while
// it calls this.
func LoadWith(dir string, env Env, ov Overlay) (*Set, error) {
	return load(dir, env, ov)
}

func load(dir string, env Env, ov Overlay) (*Set, error) {
	if env.UID == 0 {
		env.UID = os.Getuid()
	}
	if env.SharedRoots == nil {
		env.SharedRoots = DefaultSharedRoots()
	}
	if env.RefuseRoot == nil {
		ctx := sandbox.RootContext{Home: env.Home, StateDir: env.StateDir, ConfigHome: env.ConfigHome, ConfigFile: env.ConfigFile, Protected: env.Protected}
		env.RefuseRoot = func(p string, write bool) (string, error) { return sandbox.RefuseRoot(p, write, ctx) }
	}
	c := &checker{env: env}
	dir = expandHome(dir, env.Home)
	// The kernel's name for it, not the typed one: the containment
	// checks below compare strings, and the default volume folds case
	// (the same reason RefuseRoot judges on CanonicalDir).
	real, err := sandbox.CanonicalDir(dir)
	exists := err == nil
	if err != nil {
		// A set the first save creates: judged where it will be.
		parent, perr := sandbox.CanonicalDir(filepath.Dir(dir))
		if !errors.Is(err, os.ErrNotExist) || perr != nil || ov.SetTOML == nil {
			return nil, &Invalid{Dir: dir, Problems: []string{fmt.Sprintf("cannot open the directory: %v", err)}}
		}
		real = filepath.Join(parent, filepath.Base(dir))
	}
	set := &Set{Dir: real}
	if exists && !c.ownedDir(real) {
		return nil, &Invalid{Dir: real, Problems: c.problems}
	}
	c.sharedRoot(real)
	var entries []os.DirEntry
	if exists {
		d, err := os.Open(real)
		if err != nil {
			return nil, &Invalid{Dir: real, Problems: []string{err.Error()}}
		}
		var more bool
		entries, more, err = bounded.ReadDir(d, maxDirEntries)
		_ = d.Close()
		if err != nil {
			return nil, &Invalid{Dir: real, Problems: []string{err.Error()}}
		}
		if more {
			c.bad("the directory has more than %d entries", maxDirEntries)
		}
	}
	onDisk := map[string]bool{}
	var names []string
	var setRaw []byte
	haveSet := ov.SetTOML != nil
	for _, e := range entries {
		n := e.Name()
		switch {
		case strings.HasPrefix(n, "."):
			// The set's own lock and earlier versions (design §12.6):
			// neither read nor counted.
		case n == SetFile:
			haveSet = true
		case strings.HasSuffix(n, ".md") && !e.IsDir():
			if _, over := ov.Runbooks[strings.TrimSuffix(n, ".md")]; !over {
				names = append(names, n)
			}
			onDisk[n] = true
		default:
			set.Skipped++
		}
	}
	for name, raw := range ov.Runbooks {
		if raw != nil {
			names = append(names, name+".md")
		}
	}
	sort.Strings(names)
	if !haveSet {
		c.bad("%s is missing: the daily budget is required", SetFile)
	} else if ov.SetTOML != nil {
		if raw, ok := c.checkBytes(SetFile, ov.SetTOML, MaxSetBytes); ok {
			c.setDecl(raw, set)
			setRaw = raw
		}
	} else if raw, ok := c.readFile(filepath.Join(real, SetFile), MaxSetBytes); ok {
		c.setDecl(raw, set)
		setRaw = raw
	}
	if len(names) > MaxRunbooks {
		c.bad("%d runbooks; at most %d", len(names), MaxRunbooks)
		names = names[:MaxRunbooks]
	}
	for _, n := range names {
		raw, over := ov.Runbooks[strings.TrimSuffix(n, ".md")]
		var rb Runbook
		var ok bool
		if over {
			rb, ok = c.runbookBytes(real, n, raw)
		} else {
			rb, ok = c.runbook(real, n)
		}
		if ok {
			set.Runbooks = append(set.Runbooks, rb)
		}
	}
	// A set with no runbooks is valid: the worker starts nothing, and
	// the last runbook can be removed (design §12.6, G12).
	c.crossCheck(set)
	bindIntake(set)
	if ov.Confirmed != nil {
		set.Confirmed = ov.Confirmed
	} else if exists {
		set.Confirmed, set.ConfirmedNote = c.readConfirmed(real)
	}
	if set.Confirmed == nil {
		set.Confirmed = map[string]Confirmation{}
	}
	if len(c.problems) > 0 {
		return nil, &Invalid{Dir: real, Problems: c.problems}
	}
	set.setRaw = setRaw
	set.Fingerprint = setFingerprint(set, setRaw)
	return set, nil
}

// ownedDir checks the set's directory: the user's, not writable by
// group or others (design §11.2).
func (c *checker) ownedDir(real string) bool {
	st, err := os.Stat(real)
	if err != nil {
		c.bad("%v", err)
		return false
	}
	if !st.IsDir() {
		c.bad("%s is not a directory", real)
		return false
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != c.env.UID {
		c.bad("%s is not owned by you", real)
		return false
	}
	if st.Mode().Perm()&0o022 != 0 {
		c.bad("%s is writable by group or others (mode %o)", real, st.Mode().Perm())
		return false
	}
	return true
}

// sharedRoot refuses a set inside a directory the sandbox lets every
// lane write (F6).
func (c *checker) sharedRoot(real string) {
	for _, s := range c.env.SharedRoots {
		if pathid.Within(s, real) {
			c.bad("the runbook set lies inside %s, which every sandboxed command may write", s)
		}
	}
}

// readFile opens without following links and reads at most limit
// bytes from a regular file that is the user's and not writable by
// group or others.
func (c *checker) readFile(p string, limit int) ([]byte, bool) {
	name := filepath.Base(p)
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			c.bad("%s is a symbolic link", name)
		} else {
			c.bad("%s: %v", name, err)
		}
		return nil, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		c.bad("%s: %v", name, err)
		return nil, false
	}
	if !st.Mode().IsRegular() {
		c.bad("%s is not a regular file", name)
		return nil, false
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != c.env.UID {
		c.bad("%s is not owned by you", name)
		return nil, false
	}
	if st.Mode().Perm()&0o022 != 0 {
		c.bad("%s is writable by group or others (mode %o)", name, st.Mode().Perm())
		return nil, false
	}
	raw, more, err := bounded.ReadAll(io.Reader(f), limit)
	if err != nil {
		c.bad("%s: %v", name, err)
		return nil, false
	}
	if more {
		c.bad("%s is larger than %d bytes", name, limit)
		return nil, false
	}
	if !utf8.Valid(raw) {
		c.bad("%s is not UTF-8", name)
		return nil, false
	}
	return raw, true
}

func (c *checker) setDecl(raw []byte, set *Set) {
	decl := &set.Decl
	md, err := toml.Decode(string(raw), decl)
	if err != nil {
		c.bad("%s: %v", SetFile, err)
		return
	}
	c.intakeDecl(md, decl, set)
	if !md.IsDefined("budget", "daily_tokens") || decl.Budget.DailyTokens <= 0 {
		c.bad("%s: [budget].daily_tokens must be a positive number of tokens", SetFile)
	}
	if !md.IsDefined("budget", "daily_runs") || decl.Budget.DailyRuns <= 0 {
		c.bad("%s: [budget].daily_runs must be a positive number of runs", SetFile)
	}
	if md.IsDefined("breaker", "consecutive") && (decl.Breaker.Consecutive < 1 || decl.Breaker.Consecutive > MaxBreakerConsecutive) {
		c.bad("%s: [breaker].consecutive must be 1 to %d failures in a row", SetFile, MaxBreakerConsecutive)
	}
}

// SplitHead separates the TOML head from the body.
func SplitHead(raw []byte) (head, body string, err error) {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(s, "+++\n") {
		return "", "", errors.New(`the file must open with a "+++" line`)
	}
	rest := s[len("+++\n"):]
	i := strings.Index(rest, "\n+++\n")
	switch {
	case strings.HasPrefix(rest, "+++\n"):
		return "", strings.TrimSpace(rest[len("+++\n"):]), nil
	case i >= 0:
		return rest[:i+1], strings.TrimSpace(rest[i+len("\n+++\n"):]), nil
	case strings.HasSuffix(rest, "\n+++"):
		return rest[:len(rest)-len("+++")], "", nil
	}
	return "", "", errors.New(`the head has no closing "+++" line`)
}

func (c *checker) runbook(dir, file string) (Runbook, bool) {
	if !c.name(file) {
		return Runbook{}, false
	}
	raw, ok := c.readFile(filepath.Join(dir, file), MaxRunbookBytes)
	if !ok {
		return Runbook{}, false
	}
	return c.parse(dir, file, raw)
}

// runbookBytes checks a runbook given as bytes (an overlay's), with the
// bounds a file is read with.
func (c *checker) runbookBytes(dir, file string, raw []byte) (Runbook, bool) {
	if !c.name(file) {
		return Runbook{}, false
	}
	raw, ok := c.checkBytes(strings.TrimSuffix(file, ".md"), raw, MaxRunbookBytes)
	if !ok {
		return Runbook{}, false
	}
	return c.parse(dir, file, raw)
}

func (c *checker) name(file string) bool {
	name := strings.TrimSuffix(file, ".md")
	if len(name) > MaxNameLen || !nameRE.MatchString(name) {
		c.bad("%s: a runbook's name may hold only lowercase letters, digits and '-' (at most %d)", file, MaxNameLen)
		return false
	}
	return true
}

// ValidName reports whether name may name a runbook.
func ValidName(name string) bool { return len(name) <= MaxNameLen && nameRE.MatchString(name) }

func (c *checker) checkBytes(name string, raw []byte, limit int) ([]byte, bool) {
	if len(raw) > limit {
		c.bad("%s is larger than %d bytes", name, limit)
		return nil, false
	}
	if !utf8.Valid(raw) {
		c.bad("%s is not UTF-8", name)
		return nil, false
	}
	return raw, true
}

func (c *checker) parse(dir, file string, raw []byte) (Runbook, bool) {
	name := strings.TrimSuffix(file, ".md")
	before := len(c.problems)
	headText, body, err := SplitHead(raw)
	if err != nil {
		c.bad("%s: %v", name, err)
		return Runbook{}, false
	}
	rb := Runbook{Name: name, Path: filepath.Join(dir, file), Body: body, Raw: raw}
	md, err := toml.Decode(headText, &rb.Head)
	if err != nil {
		c.bad("%s: %v", name, err)
		return Runbook{}, false
	}
	if body == "" {
		c.bad("%s: the body (the instructions) is empty", name)
	}
	c.head(&rb, md)
	rb.Disabled = rb.Head.Enabled != nil && !*rb.Head.Enabled
	defs := c.mcpDefs(rb)
	rb.Hash = fingerprintWith(rb, defs)
	rb.MCPDefs = map[string]string{}
	for srv, def := range defs {
		rb.MCPDefs[srv] = DefHash(def)
	}
	rb.Elements = elementsOf(rb)
	return rb, len(c.problems) == before
}

func (c *checker) head(rb *Runbook, md toml.MetaData) {
	h := rb.Head
	n := rb.Name
	switch h.Kind {
	case KindDiscovery, KindIdle, KindTask:
	case "":
		c.bad("%s: kind is required (discovery, idle or task)", n)
		return
	default:
		c.bad("%s: kind %q is not discovery, idle or task", n, h.Kind)
		return
	}
	if strings.TrimSpace(h.Description) == "" {
		c.bad("%s: description is required", n)
	}
	c.dirs(rb)
	c.tools(rb)
	c.trigger(rb)
	c.limits(rb, md)
	c.modelSet(rb, md)
	if !md.IsDefined("budget", "tokens_per_run") || h.Budget.TokensPerRun <= 0 {
		c.bad("%s: [budget].tokens_per_run must be a positive number of tokens", n)
	}
	switch h.Kind {
	case KindDiscovery:
		if len(h.Feeds) == 0 {
			c.bad("%s: a discovery runbook must list feeds (the task runbooks its discoveries may go into)", n)
		}
		rb.MaxTasks = DefaultMaxTasks
		if md.IsDefined("max_tasks") {
			if h.MaxTasks < 1 || h.MaxTasks > MaxMaxTasks {
				c.bad("%s: max_tasks must be 1 to %d", n, MaxMaxTasks)
			}
			rb.MaxTasks = h.MaxTasks
		}
		if h.Done.Criteria != "" {
			c.bad("%s: [done] is for task and idle runbooks", n)
		}
	default:
		if len(h.Feeds) > 0 || md.IsDefined("max_tasks") {
			c.bad("%s: feeds and max_tasks are for discovery runbooks", n)
		}
	}
	if h.Kind == KindTask && strings.TrimSpace(h.Done.Criteria) == "" {
		c.bad("%s: a task runbook must declare [done].criteria", n)
	}
}

// root is a directory the head declares, checked. One that is not absolute
// would be another directory to each process that reads it: the session it
// was written in, and the worker, which launchd starts at /.
func (c *checker) root(dir string, write bool) (string, error) {
	p := expandHome(dir, c.env.Home)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q is not an absolute path; start it with / or ~/", dir)
	}
	return c.env.RefuseRoot(p, write)
}

func (c *checker) dirs(rb *Runbook) {
	n := rb.Name
	if strings.TrimSpace(rb.Head.Project) == "" {
		c.bad("%s: project is required", n)
	} else if real, err := c.root(rb.Head.Project, true); err != nil {
		c.bad("%s: project: %v", n, err)
	} else {
		rb.Project = real
	}
	for _, d := range rb.Head.AddDirs {
		if real, err := c.root(d, true); err != nil {
			c.bad("%s: add_dirs: %v", n, err)
		} else {
			rb.AddDirs = append(rb.AddDirs, real)
		}
	}
	for _, d := range rb.Head.ReadDirs {
		if real, err := c.root(d, false); err != nil {
			c.bad("%s: read_dirs: %v", n, err)
		} else {
			rb.ReadDirs = append(rb.ReadDirs, real)
		}
	}
}

func (c *checker) tools(rb *Runbook) {
	n := rb.Name
	if len(rb.Head.Tools) == 0 && len(rb.Head.Can) == 0 {
		c.bad("%s: can or tools is required (what this runbook may do)", n)
		return
	}
	discovery := rb.Head.Kind == KindDiscovery
	resolved := map[string]bool{}
	lane := ""
	words := map[string]bool{}
	for _, w := range rb.Head.Can {
		cw, ok := canWord(w)
		switch {
		case words[w]:
			c.bad("%s: can lists %q twice", n, w)
		case !ok:
			c.bad("%s: can: %q is not one of %s", n, w, strings.Join(CanWordNames(), ", "))
		case discovery && cw.DiscoveryRefused:
			c.bad("%s: a discovery runs read-only, where can %q is refused", n, w)
		default:
			for _, t := range cw.Tools {
				resolved[t] = true
			}
			lane = higherLane(lane, cw.ShellLane)
		}
		words[w] = true
	}
	seen := map[string]bool{}
	servers := map[string]bool{}
	for _, t := range rb.Head.Tools {
		switch {
		case seen[t]:
			c.bad("%s: tool %q is listed twice", n, t)
		case t == ReportResult || t == SubmitTask:
			c.bad("%s: %s is given to the child without being declared; remove it from tools", n, t)
		case strings.HasPrefix(t, "mcp__"):
			m := mcpRE.FindStringSubmatch(t)
			if m == nil {
				c.bad("%s: %q is not mcp__<server>__<function> or mcp__<server>__*", n, t)
			} else if m[2] == "*" && discovery {
				// Read-only is a ceiling the sandbox enforces; an MCP
				// call is outside it and only judged (F1).
				c.bad("%s: a discovery runbook must name MCP functions one by one, not %s", n, t)
			}
			if m != nil && !servers[m[1]] {
				servers[m[1]] = true
				c.mcpServer(rb, m[1])
			}
		case c.env.Waiting[t]:
			c.bad("%s: %s cannot run in the worker's child (it waits for a person or a screen, adds tools, or writes memory)", n, t)
		case discovery && c.env.ReadOnlyRefused[t]:
			c.bad("%s: a discovery runs read-only, where %s is refused", n, t)
		case !c.env.Builtins[t]:
			c.bad("%s: %q is not a built-in tool (check the spelling) or an mcp__ name", n, t)
		}
		if t == ShellTool {
			// shell_exec named in tools is run_commands, as in step 2.
			lane = higherLane(lane, LaneWrite)
		}
		seen[t] = true
		resolved[t] = true
	}
	if discovery && lane != "" {
		// A discovery runs read-only whatever it declares (step 2).
		lane = LaneRead
	}
	rb.ShellLane = lane
	rb.Tools = make([]string, 0, len(resolved))
	for t := range resolved {
		rb.Tools = append(rb.Tools, t)
	}
	sort.Strings(rb.Tools)
	for _, t := range rb.Tools {
		for _, need := range c.env.Requires[t] {
			if !resolved[need] {
				c.bad("%s: %s uses %s inside it, so tools must list %s too", n, t, need, need)
			}
		}
	}
}

// mcpServer refuses a server no definition names (design §11.3): the
// child would start without it, so the runbook would run short of the
// tools it declared. The server's functions are known only once it
// starts, so they are checked by form alone. Without a project (already
// an error) there is nowhere to look.
func (c *checker) mcpServer(rb *Runbook, server string) {
	if c.env.MCPDefined == nil || rb.Project == "" {
		return
	}
	switch ok, err := c.env.MCPDefined(rb.Project, server); {
	case err != nil:
		c.bad("%s: cannot tell whether the MCP server %q is defined: %v", rb.Name, server, err)
	case !ok:
		c.bad("%s: no MCP server %q is defined in the global MCP list or in the project's .mcp.json (check the spelling)", rb.Name, server)
	}
}

func (c *checker) trigger(rb *Runbook) {
	n := rb.Name
	tr := rb.Head.Trigger
	timed := tr.Cron != "" || tr.Every != ""
	if tr.Cron != "" && tr.Every != "" {
		c.bad("%s: [trigger] takes cron or every, not both", n)
	}
	if tr.Cron != "" && c.env.ParseCron != nil {
		if err := c.env.ParseCron(tr.Cron); err != nil {
			c.bad("%s: [trigger].cron: %v", n, err)
		}
	}
	if tr.Every != "" {
		d, err := time.ParseDuration(tr.Every)
		switch {
		case err != nil:
			c.bad("%s: [trigger].every: %v", n, err)
		case d < MinEvery:
			c.bad("%s: [trigger].every must be at least %s", n, MinEvery)
		default:
			rb.Every = d
		}
	}
	rb.CatchUp = true
	if tr.CatchUp != nil {
		if !timed {
			c.bad("%s: [trigger].catch_up needs cron or every", n)
		}
		rb.CatchUp = *tr.CatchUp
	}
	// A call from outside (design §27.3): min_interval goes with
	// external = true, and is required with it.
	switch {
	case tr.MinInterval != "" && !tr.External:
		c.bad("%s: [trigger].min_interval needs external = true", n)
	case tr.External && tr.MinInterval == "":
		c.bad("%s: a runbook with external = true needs [trigger].min_interval", n)
	case tr.MinInterval != "":
		d, err := time.ParseDuration(tr.MinInterval)
		switch {
		case err != nil:
			c.bad("%s: [trigger].min_interval: %v", n, err)
		case d < MinCallInterval || d > MaxCallInterval:
			c.bad("%s: [trigger].min_interval must be %s to %s", n, MinCallInterval, MaxCallInterval)
		default:
			rb.MinInterval = d
		}
	}
	c.inputs(rb)
	switch rb.Head.Kind {
	case KindDiscovery:
		if !timed && !tr.External {
			c.bad("%s: a discovery runbook needs [trigger].cron, every or external = true", n)
		}
		if tr.IdleAfter != "" {
			c.bad("%s: idle_after is for idle runbooks", n)
		}
	case KindIdle:
		if timed {
			c.bad("%s: an idle runbook is started by idleness, not cron or every", n)
		}
		if tr.External {
			c.bad("%s: an idle runbook is started by idleness, not from outside (external)", n)
		}
		d, err := time.ParseDuration(tr.IdleAfter)
		switch {
		case tr.IdleAfter == "":
			c.bad("%s: an idle runbook needs [trigger].idle_after", n)
		case err != nil:
			c.bad("%s: [trigger].idle_after: %v", n, err)
		case idleAfterShort(d, MinIdleAfter) != "":
			c.bad("%s: [trigger].idle_after %s", n, idleAfterShort(d, MinIdleAfter))
		default:
			rb.Idle = d
		}
	case KindTask:
		if tr.IdleAfter != "" {
			c.bad("%s: idle_after is for idle runbooks", n)
		}
	}
}

// modelSet resolves model_set (design §14.4, §23.4): a name with no
// model settings file, or one whose file does not load, makes the set
// invalid.
func (c *checker) modelSet(rb *Runbook, md toml.MetaData) {
	name := DefaultModelSet
	if md.IsDefined("model_set") {
		name = rb.Head.ModelSet
	}
	rb.ModelSet = name
	if c.env.ModelSets == nil {
		if name != DefaultModelSet {
			c.bad("%s: %s", rb.Name, badModelSet(name, errNoConfiguration))
		}
		return
	}
	dests, err := c.env.ModelSets(name)
	if err != nil {
		c.bad("%s: %s", rb.Name, badModelSet(name, err))
		return
	}
	rb.Dests = dests
}

// errNoConfiguration is why a name cannot be used when the worker's
// configuration is not there to ask.
var errNoConfiguration = errors.New("the worker's configuration is not loaded, so its model settings files cannot be read")

// badModelSet says why model_set's name cannot be used, and what the key
// takes: err is the configuration's own account — the place and the
// names there, or the file's path and why it does not load.
func badModelSet(name string, err error) string {
	return fmt.Sprintf("model_set %q cannot be used: %v — model_set takes the name of a model settings file of the worker's configuration, or %q for the one its [model] set names", name, err, DefaultModelSet)
}

func (c *checker) limits(rb *Runbook, md toml.MetaData) {
	n := rb.Name
	l := rb.Head.Limits
	if l.MaxAwake == "" {
		c.bad("%s: [limits].max_awake is required", n)
	} else if d, err := time.ParseDuration(l.MaxAwake); err != nil {
		c.bad("%s: [limits].max_awake: %v", n, err)
	} else if d < MinAwake || d > MaxAwake {
		c.bad("%s: [limits].max_awake must be %s to %s", n, MinAwake, MaxAwake)
	} else {
		rb.Awake = d
	}
	rb.MaxTurns = c.env.DefaultMaxTurns
	if md.IsDefined("limits", "max_turns") {
		if l.MaxTurns <= 0 {
			c.bad("%s: [limits].max_turns must be positive", n)
		}
		rb.MaxTurns = l.MaxTurns
	}
	rb.Attempts = 1
	if md.IsDefined("limits", "max_attempts") {
		if rb.Head.Kind != KindTask {
			c.bad("%s: [limits].max_attempts is for task runbooks", n)
		} else if l.MaxAttempts < 1 || l.MaxAttempts > MaxAttempts {
			c.bad("%s: [limits].max_attempts must be 1 to %d", n, MaxAttempts)
		}
		rb.Attempts = l.MaxAttempts
	}
}

// crossCheck judges what one runbook cannot: feeds name task runbooks,
// and the set's directory lies inside no runbook's writable roots.
func (c *checker) crossCheck(set *Set) {
	kinds, needs := map[string]string{}, map[string]bool{}
	for _, r := range set.Runbooks {
		kinds[r.Name], needs[r.Name] = r.Head.Kind, r.NeedsInput()
	}
	for _, r := range set.Runbooks {
		for _, f := range r.Head.Feeds {
			switch k, ok := kinds[f]; {
			case !ok:
				c.bad("%s: feeds names %q, which the set does not have", r.Name, f)
			case k != KindTask:
				c.bad("%s: feeds names %q, which is a %s runbook, not a task", r.Name, f, k)
			case needs[f]:
				// A task a discovery found has no input (K-Q4).
				c.bad("%s: feeds names %q, which has a required input and starts only on a call from outside: set required = false on its inputs, or feed another task", r.Name, f)
			}
		}
		for _, w := range append([]string{r.Project}, r.AddDirs...) {
			if w != "" && pathid.Within(w, set.Dir) {
				c.bad("%s: the runbook set lies inside %s, which this runbook may write: a task could rewrite its own instructions", r.Name, w)
			}
		}
	}
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") && home != "" {
		return filepath.Join(home, p[2:])
	}
	return p
}

// Fingerprint is a short form of a hash for display.
func Fingerprint(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}
