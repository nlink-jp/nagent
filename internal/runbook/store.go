package runbook

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/toml"
)

// The set's own entries (design §12.6). Loading neither reads nor counts
// a name that starts with ".".
const (
	LockFile   = ".lock"
	HistoryDir = ".history"
	// KeepVersions is how many earlier versions of a runbook are kept
	// (decision A-Q5).
	KeepVersions = 10
)

// versionRE is the name the writer gives an earlier version: the UTC
// time it was replaced. Only names of this shape are ever pruned (G12).
var versionRE = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z\.md$`)

const versionLayout = "20060102T150405.000000000Z"

// ErrChanged is a save refused because what is on disk is not what was
// shown: another session or a hand edit got there first, or the power
// shown changed (G6).
var ErrChanged = errors.New("the runbook set changed since this was shown")

// RawHash is the sha256 of bytes, "" for none: what a save compares the
// version on disk with.
func RawHash(raw []byte) string {
	if raw == nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Write is one change to the set (design §12.6).
type Write struct {
	Overlay
	// Prev is, for each runbook the change touches, RawHash of its
	// bytes as shown ("" when it did not exist): compare-and-set (G6).
	Prev map[string]string
	// PrevSet is RawHash of set.toml as shown, when SetTOML replaces it.
	PrevSet string
	// Want is, for each runbook written, the fingerprint shown: power
	// that changed since (an MCP server redefined) refuses the save.
	Want map[string]string
	// Confirm names the runbooks whose shown fingerprint (Want) this
	// write records as confirmed: chosen by the operation, never by Want
	// alone (design §14.13.4, V12).
	Confirm []string
	// Now names the earlier versions; zero means time.Now.
	Now time.Time
}

// Apply makes the change under the set's lock, held exclusively for the
// comparison, the recheck and the writes — never while anyone is asked
// (G6). Nothing is written unless what is on disk is what was shown and
// the whole set after the change is valid. An earlier version is copied
// to .history/<name>/ before the new one replaces it or it is removed,
// so there is no moment without the runbook (G6), and the last
// KeepVersions are kept. It returns the set as written.
func Apply(dir string, env Env, w Write) (*Set, error) {
	dir = expandHome(dir, env.Home)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	// By path, not through root: on macOS (measured on 27.2.1) an
	// openat with O_CREAT from a directory descriptor fails with ENOENT
	// for some of several callers creating the same name at once, while
	// open by path does not — and two saves at once is what the lock is
	// for.
	lock, err := os.OpenFile(filepath.Join(dir, LockFile), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("the set's lock: %w", err)
	}
	defer func() { _ = lock.Close() }()
	if err := lockWithin(lock, syscall.LOCK_EX); err != nil {
		return nil, err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	names := make([]string, 0, len(w.Runbooks))
	for n := range w.Runbooks {
		if !ValidName(n) {
			return nil, fmt.Errorf("%q is not a runbook's name", n)
		}
		names = append(names, n)
	}
	sort.Strings(names)
	prev := map[string][]byte{}
	for _, n := range names {
		raw, err := readNoFollow(root, n+".md", MaxRunbookBytes)
		if err != nil {
			return nil, err
		}
		if RawHash(raw) != w.Prev[n] {
			return nil, fmt.Errorf("%w: %s is not the version shown", ErrChanged, n)
		}
		prev[n] = raw
	}
	if w.SetTOML != nil {
		raw, err := readNoFollow(root, SetFile, MaxSetBytes)
		if err != nil {
			return nil, err
		}
		if RawHash(raw) != w.PrevSet {
			return nil, fmt.Errorf("%w: %s is not the version shown", ErrChanged, SetFile)
		}
	}
	// The confirmations as they are, read under the lock (§14.13.4).
	cc := &checker{env: env}
	if cc.env.UID == 0 {
		cc.env.UID = os.Getuid()
	}
	confirmed, note := cc.readConfirmed(dir)
	if len(cc.problems) > 0 {
		return nil, &Invalid{Dir: dir, Problems: cc.problems}
	}
	next := map[string]Confirmation{}
	for n, c := range confirmed {
		next[n] = c
	}
	ov := w.Overlay
	ov.Confirmed = next
	set, err := load(dir, env, ov)
	if err != nil {
		return nil, err
	}
	for n, want := range w.Want {
		if rb, ok := set.Find(n); !ok || rb.Hash != want {
			return nil, fmt.Errorf("%w: what %s can do is not what was shown", ErrChanged, n)
		}
	}
	now := w.Now
	if now.IsZero() {
		now = time.Now()
	}
	for _, n := range w.Confirm {
		rb, ok := set.Find(n)
		if !ok || w.Want[n] == "" || rb.Hash != w.Want[n] {
			return nil, fmt.Errorf("%w: %s cannot be confirmed as shown", ErrChanged, n)
		}
		next[n] = Confirmation{Fingerprint: rb.Hash, ConfirmedAt: now.UTC(), Elements: rb.Elements}
	}
	// Names the set no longer has are dropped (§14.13.4).
	inSet := map[string]bool{}
	for _, rb := range set.Runbooks {
		inSet[rb.Name] = true
	}
	for n := range next {
		if !inSet[n] {
			delete(next, n)
		}
	}
	writeConfirmed := note != "" || len(w.Confirm) > 0 || len(next) != len(confirmed)
	set.Confirmed, set.ConfirmedNote = next, ""
	// Encoded before anything is written: a record past the cap would
	// read back as nothing confirmed, so it is refused here, with the set
	// as it was (pre-release pass 2, #1). Entries are bounded, so only a
	// set past MaxRunbooks could reach it.
	var confirmedRaw []byte
	if writeConfirmed {
		raw, err := encodeConfirmed(next)
		if err != nil {
			return nil, err
		}
		if len(raw) > MaxConfirmedBytes {
			return nil, fmt.Errorf("%s would be %d bytes, past its %d, so nothing was changed", ConfirmedFile, len(raw), MaxConfirmedBytes)
		}
		confirmedRaw = raw
	}
	set.Fingerprint = setFingerprint(set, set.setRaw)
	// set.toml first: a new set whose runbook landed and whose set.toml did
	// not would not load, and the operator would be told nothing was
	// written (pre-release pass 1, #8). A runbook without its set.toml is
	// not a set; a set.toml without the runbook is an empty one.
	if w.SetTOML != nil {
		if err := replace(root, SetFile, w.SetTOML); err != nil {
			return nil, err
		}
	}
	for _, n := range names {
		if prev[n] != nil {
			if err := keepVersion(root, n, prev[n], now); err != nil {
				return nil, fmt.Errorf("%s: the earlier version could not be kept, so nothing was changed: %w", n, err)
			}
		}
		if raw := w.Runbooks[n]; raw != nil {
			if err := replaceRunbook(root, n+".md", raw); err != nil {
				return nil, fmt.Errorf("%s: %w", n, err)
			}
		} else if prev[n] != nil {
			if err := root.Remove(n + ".md"); err != nil {
				return nil, fmt.Errorf("%s: %w", n, err)
			}
		}
		pruneVersions(root, n)
	}
	// Last: a runbook written whose confirmation then fails to write is
	// held, the safe side.
	if writeConfirmed {
		if err := replace(root, ConfirmedFile, confirmedRaw); err != nil {
			return nil, fmt.Errorf("%s: %w", ConfirmedFile, err)
		}
	}
	return set, nil
}

// LockWait bounds how long a reader or a writer waits for the set's
// lock. Anything that can read the lock file can hold a lock on it — a
// process a shell call left running, an MCP server — so waiting without
// end would stop the worker and the session with it (pre-release pass 1,
// #2). A reader that gives up fails the load, and the worker keeps the
// set it has.
var LockWait = 5 * time.Second

// ErrLocked is the set's lock held past LockWait.
var ErrLocked = errors.New("the runbook set is locked by another process; try again, and if it stays locked, find what holds .lock in the set's directory")

// flock is syscall.Flock; a test stands in a file system without locks.
var flock = syscall.Flock

func lockWithin(f *os.File, how int) error {
	deadline := time.Now().Add(LockWait)
	for {
		err := flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return fmt.Errorf("the set's lock: %w", err)
		}
		if !time.Now().Before(deadline) {
			return ErrLocked
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// readNoFollow reads a file of the set without following a link: nil
// when it does not exist.
func readNoFollow(root *os.Root, name string, limit int) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	raw, more, err := bounded.ReadAll(io.Reader(f), limit)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, nil
}

// replaceRunbook is replace for a runbook's file; a test fails it to see
// what a failure between two writes leaves.
var replaceRunbook = replace

// replace writes name through a new temporary file and a rename: the
// rename replaces a link at name instead of following it.
func replace(root *os.Root, name string, raw []byte) error {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	tmp := ".tmp-" + hex.EncodeToString(b[:])
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

// realDir makes a directory of the set if it is missing and checks it is
// one, not a link.
func realDir(root *os.Root, name string) error {
	if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	st, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", name)
	}
	return nil
}

func keepVersion(root *os.Root, name string, raw []byte, now time.Time) error {
	if err := realDir(root, HistoryDir); err != nil {
		return err
	}
	d := filepath.Join(HistoryDir, name)
	if err := realDir(root, d); err != nil {
		return err
	}
	// After the newest kept, whatever the clock said: a save whose time
	// was read before another's took the lock would otherwise list as
	// older than the version it replaced (pre-release pass 1, #6).
	at := now.UTC()
	if vs := versionNames(root, name); len(vs) > 0 {
		if newest, err := time.Parse(versionLayout, strings.TrimSuffix(vs[len(vs)-1], ".md")); err == nil && !at.After(newest) {
			at = newest.Add(time.Nanosecond)
		}
	}
	f, err := root.OpenFile(filepath.Join(d, at.Format(versionLayout)+".md"), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// pruneVersions removes the oldest earlier versions past KeepVersions:
// only regular files whose names the writer makes (G12).
func pruneVersions(root *os.Root, name string) {
	vs := versionNames(root, name)
	for len(vs) > KeepVersions {
		_ = root.Remove(filepath.Join(HistoryDir, name, vs[0]))
		vs = vs[1:]
	}
}

// versionNames lists a runbook's earlier versions, oldest first: regular
// files with the writer's name shape.
func versionNames(root *os.Root, name string) []string {
	d, err := root.Open(filepath.Join(HistoryDir, name))
	if err != nil {
		return nil
	}
	entries, _, _ := bounded.ReadDir(d, maxDirEntries)
	_ = d.Close()
	var out []string
	for _, e := range entries {
		if versionRE.MatchString(e.Name()) && e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// ReadCurrent reads a runbook's file as it is on disk, without following
// a link — nil when there is none; name "" reads set.toml. A writer
// shows these bytes, and Apply compares them with what is there when it
// writes (G6).
func ReadCurrent(dir, home, name string) ([]byte, error) {
	file, limit := SetFile, MaxSetBytes
	if name != "" {
		if !ValidName(name) {
			return nil, fmt.Errorf("%q is not a runbook's name", name)
		}
		file, limit = name+".md", MaxRunbookBytes
	}
	root, err := os.OpenRoot(expandHome(dir, home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return readNoFollow(root, file, limit)
}

// Version is one earlier version of a runbook.
type Version struct {
	// Number is its place in the listing, newest first, from 1.
	Number int
	At     time.Time
	file   string
}

// History lists a runbook's earlier versions, newest first.
func History(dir, home, name string) ([]Version, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("%q is not a runbook's name", name)
	}
	root, err := os.OpenRoot(expandHome(dir, home))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	names := versionNames(root, name)
	out := make([]Version, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		at, _ := time.Parse(versionLayout, strings.TrimSuffix(names[i], ".md"))
		out = append(out, Version{Number: len(out) + 1, At: at, file: names[i]})
	}
	return out, nil
}

// ReadVersion reads the earlier version with this number in History's
// listing — never a file name (G12). The file is opened without
// following a link and must be a regular file of uid's, mode 0600.
func ReadVersion(dir, home, name string, number, uid int) ([]byte, error) {
	vs, err := History(dir, home, name)
	if err != nil {
		return nil, err
	}
	if number < 1 || number > len(vs) {
		return nil, fmt.Errorf("%s has no earlier version %d (%d kept)", name, number, len(vs))
	}
	if uid == 0 {
		uid = os.Getuid()
	}
	root, err := os.OpenRoot(expandHome(dir, home))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	p := filepath.Join(HistoryDir, name, vs[number-1].file)
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	switch {
	case !st.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a regular file", p)
	case !ok || int(sys.Uid) != uid:
		return nil, fmt.Errorf("%s is not owned by you", p)
	case st.Mode().Perm() != 0o600:
		return nil, fmt.Errorf("%s is not mode 600 (it is %o)", p, st.Mode().Perm())
	}
	raw, more, err := bounded.ReadAll(io.Reader(f), MaxRunbookBytes)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%s is larger than %d bytes", p, MaxRunbookBytes)
	}
	return raw, nil
}

// enabledLine is the line disabling writes (design §12.6, G5, G11).
const enabledLine = "enabled = false"

var enabledKeyRE = regexp.MustCompile(`^\s*enabled\s*=`)

// SetEnabled returns raw with the runbook enabled or disabled. Disabling
// adds "enabled = false" as the head's first line — before every table,
// where the key is the head's own — or turns a root enabled line into
// it; enabling removes an "enabled = false" line. Line endings are kept
// as they are, so enable → disable → enable returns the bytes (G11). A
// line inside a multi-line string is text, not a key (pre-release pass
// 1, #1); the caller checks the loaded result all the same (planEnabled).
func SetEnabled(raw []byte, on bool) ([]byte, error) {
	s := string(raw)
	eol := "\n"
	switch {
	case strings.HasPrefix(s, "+++\r\n"):
		eol = "\r\n"
	case strings.HasPrefix(s, "+++\n"):
	default:
		return nil, errors.New(`the file must open with a "+++" line`)
	}
	open := "+++" + eol
	lines := strings.SplitAfter(s[len(open):], "\n")
	at := -1
	inBasic, inLiteral := false, false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		inside := inBasic || inLiteral
		if !inside && (t == "+++" || strings.HasPrefix(t, "[")) {
			break
		}
		if !inside && enabledKeyRE.MatchString(l) {
			at = i
			break
		}
		if !inLiteral && strings.Count(l, `"""`)%2 == 1 {
			inBasic = !inBasic
		}
		if !inBasic && strings.Count(l, "'''")%2 == 1 {
			inLiteral = !inLiteral
		}
	}
	isFalse := at >= 0 && strings.ReplaceAll(strings.TrimSpace(lines[at]), " ", "") == "enabled=false"
	var out []string
	switch {
	case on && !isFalse:
		return raw, nil
	case on:
		out = append(append(out, lines[:at]...), lines[at+1:]...)
	case at >= 0:
		out = append(append(append(out, lines[:at]...), enabledLine+eol), lines[at+1:]...)
	default:
		out = append([]string{enabledLine + eol}, lines...)
	}
	return []byte(open + strings.Join(out, "")), nil
}

// HeadDisabled reads whether a runbook's head disables it, from that file
// alone: whatever else is in the set, faults or a held lock, does not
// change the answer (pre-release pass 3, #2).
func HeadDisabled(raw []byte) (bool, error) {
	head, _, err := SplitHead(raw)
	if err != nil {
		return false, err
	}
	var h struct {
		Enabled *bool `toml:"enabled"`
	}
	if _, err := toml.Decode(head, &h, toml.AllowUnknownKeys()); err != nil {
		return false, err
	}
	return h.Enabled != nil && !*h.Enabled, nil
}

// SetTOML is set.toml with these daily limits.
func SetTOML(dailyTokens int64, dailyRuns int) []byte {
	var d SetDecl
	d.Budget.DailyTokens, d.Budget.DailyRuns = dailyTokens, dailyRuns
	return EncodeSetDecl(d)
}

// WithBudget is set.toml with only [budget]'s two limits changed: the
// lines holding them are rewritten in place, and everything else — the
// operator's comments, layout and [intake] — is kept as written (design
// §15.4, I2; pre-release pass 1 of step 3, #10). The result is read back
// and must declare the same set but for the two limits. raw nil is a new
// set.toml.
func WithBudget(raw []byte, dailyTokens int64, dailyRuns int) (out []byte, inPlace bool, err error) {
	if raw == nil {
		return SetTOML(dailyTokens, dailyRuns), false, nil
	}
	var before SetDecl
	if _, err := toml.Decode(string(raw), &before); err != nil {
		return nil, false, fmt.Errorf("%s: %w", SetFile, err)
	}
	want := before
	want.Budget.DailyTokens, want.Budget.DailyRuns = dailyTokens, dailyRuns
	if b, ok := budgetInPlace(raw, dailyTokens, dailyRuns, want); ok {
		return b, true, nil
	}
	// A form the line scan does not follow (dotted keys, an inline
	// table, quotes it misreads): written from the declaration, which
	// reads the same but keeps no comments (pre-release pass 2, #7).
	return EncodeSetDecl(want), false, nil
}

// budgetInPlace rewrites the two limits' lines and reports whether the
// result reads as want; false leaves the caller to rewrite the file.
func budgetInPlace(raw []byte, dailyTokens int64, dailyRuns int, want SetDecl) ([]byte, bool) {
	lines := strings.SplitAfter(string(raw), "\n")
	table, multi := "", ""
	done := map[string]bool{}
	headerAt := -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if multi != "" {
			if strings.Count(l, multi)%2 == 1 {
				multi = ""
			}
			continue
		}
		for _, q := range []string{`"""`, "'''"} {
			if strings.Count(l, q)%2 == 1 {
				multi = q
			}
		}
		switch {
		case strings.HasPrefix(t, "["):
			table = strings.TrimSpace(strings.Trim(strings.SplitN(t, "#", 2)[0], "[] \t"))
			if table == "budget" {
				headerAt = i
			}
		case table == "budget":
			key := strings.TrimSpace(strings.SplitN(t, "=", 2)[0])
			nl := ""
			if strings.HasSuffix(l, "\n") {
				nl = "\n"
			}
			// A comment after the value stays (the values are numbers, so
			// the first # starts it).
			if j := strings.Index(strings.TrimSuffix(l, "\n"), "#"); j >= 0 {
				nl = " " + strings.TrimSuffix(l, "\n")[j:] + nl
			}
			switch key {
			case "daily_tokens":
				lines[i], done[key] = fmt.Sprintf("daily_tokens = %d%s", dailyTokens, nl), true
			case "daily_runs":
				lines[i], done[key] = fmt.Sprintf("daily_runs = %d%s", dailyRuns, nl), true
			}
		}
	}
	if headerAt < 0 {
		return nil, false
	}
	var add string
	if !done["daily_tokens"] {
		add += fmt.Sprintf("daily_tokens = %d\n", dailyTokens)
	}
	if !done["daily_runs"] {
		add += fmt.Sprintf("daily_runs = %d\n", dailyRuns)
	}
	if add != "" {
		lines[headerAt] = strings.TrimSuffix(lines[headerAt], "\n") + "\n" + add
	}
	out := []byte(strings.Join(lines, ""))
	// Read back: anything else that reads differently (a line inside a
	// string taken for the table, say) is not written in place.
	var after SetDecl
	if _, err := toml.Decode(string(out), &after); err != nil || !reflect.DeepEqual(want, after) {
		return nil, false
	}
	return out, true
}
