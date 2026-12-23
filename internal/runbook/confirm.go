package runbook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/nlink-jp/nagent/internal/bounded"
)

// ConfirmedFile records what the operator confirmed of each runbook
// (design §14.13.4): nagent's own, like LockFile, written only by Apply.
const ConfirmedFile = ".confirmed"

// MaxConfirmationBytes bounds one runbook's entry as written. An entry
// whose elements would pass it is written compact (design §14.13.4,
// pre-release pass 2, #1).
const MaxConfirmationBytes = 8 << 10

// MaxConfirmedBytes bounds .confirmed: a set's runbooks with entries at
// their bound, and the document around them, so the operator's
// confirmations always fit. Apply never writes past it; past it a file
// counts as nothing confirmed and the next write rewrites it (V8).
const MaxConfirmedBytes = MaxRunbooks*MaxConfirmationBytes + 4<<10

const confirmedVersion = 1

// Elements are what a confirmation saw, to show what changed since
// (design §14.13.4, V5). None of it is secret.
type Elements struct {
	FingerprintVersion string            `json:"fingerprint_version"`
	ModelSet           string            `json:"model_set"`
	Dests              map[string]string `json:"dests,omitempty"` // use → destination
	Tools              []string          `json:"tools,omitempty"`
	ShellLane          string            `json:"shell_lane,omitempty"`
	MCP                map[string]string `json:"mcp,omitempty"` // server → definition hash
	// Intake is, per perspective given a set of its own, where it sends
	// this runbook's tasks (design §15.4).
	Intake map[string]string `json:"intake,omitempty"`
	// Rest digests the model set, the destinations, the tools, the lane
	// and the servers, which a compact entry does not keep.
	Rest    string `json:"rest"`
	Compact bool   `json:"compact,omitempty"`
	// Call is the minimum interval ("10m") of a runbook that can be
	// called from outside; empty when it cannot (design §27.3). A compact
	// entry keeps it too, so the diff names it.
	Call string `json:"call,omitempty"`
	// Inputs is, per input a call may hand over, its type, size and
	// whether it is optional (design §29.10); kept in a compact entry
	// too. Absent without inputs, so those entries do not change.
	Inputs map[string]string `json:"inputs,omitempty"`
	File   string            `json:"file"`
	Head   string            `json:"head"` // the declaration's sha256
	Body   string            `json:"body"`
}

// Confirmation is one runbook's entry in .confirmed.
type Confirmation struct {
	Fingerprint string    `json:"fingerprint"`
	ConfirmedAt time.Time `json:"confirmed_at"`
	Elements    Elements  `json:"elements"`
}

type confirmedDoc struct {
	Version  int                     `json:"version"`
	Runbooks map[string]Confirmation `json:"runbooks"`
}

func elementsOf(rb Runbook) Elements {
	head, _, _ := SplitHead(rb.Raw)
	e := Elements{FingerprintVersion: FingerprintVersion, ModelSet: rb.ModelSet, Tools: rb.Tools,
		ShellLane: rb.ShellLane, File: RawHash(rb.Raw), Head: sha256Hex(head), Body: sha256Hex(rb.Body)}
	if rb.External() {
		e.Call = rb.Head.Trigger.MinInterval
		e.Inputs = inputElements(rb.Head.Trigger.Input)
	}
	if len(rb.Dests) > 0 {
		e.Dests = map[string]string{}
		for _, d := range rb.Dests {
			e.Dests[d.Use] = d.Dest
		}
	}
	if len(rb.MCPDefs) > 0 {
		e.MCP = rb.MCPDefs
	}
	if len(rb.IntakeDests) > 0 {
		e.Intake = map[string]string{}
		for _, d := range rb.IntakeDests {
			e.Intake[d.Perspective] = d.ModelSet + " " + d.Dest
		}
	}
	e.Rest = restDigest(e)
	if entryBytes(rb.Name, rb.Hash, e) > MaxConfirmationBytes {
		e = Elements{FingerprintVersion: e.FingerprintVersion, Rest: e.Rest, Compact: true, File: e.File, Head: e.Head, Body: e.Body, Call: e.Call, Inputs: e.Inputs}
	}
	return e
}

// latest is the longest time an entry is written with.
var latest = time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)

// entryBytes is the size of name's entry as Apply writes it, alone in a
// document: what is measured is what is written (pre-release pass 2,
// #1), so a set's entries together never pass MaxConfirmedBytes.
func entryBytes(name, fingerprint string, e Elements) int {
	b, err := encodeConfirmed(map[string]Confirmation{name: {Fingerprint: fingerprint, ConfirmedAt: latest, Elements: e}})
	if err != nil {
		return MaxConfirmationBytes + 1
	}
	return len(b)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// restDigest is one hash of what a compact entry drops, each field
// length-prefixed so no two lists read the same.
func restDigest(e Elements) string {
	h := sha256.New()
	put := func(s string) { fmt.Fprintf(h, "%d:%s;", len(s), s) }
	put(e.ModelSet)
	for _, k := range unionKeys(e.Dests, nil) {
		put(k)
		put(e.Dests[k])
	}
	put("tools")
	for _, t := range e.Tools {
		put(t)
	}
	put(e.ShellLane)
	for _, k := range unionKeys(e.MCP, nil) {
		put(k)
		put(e.MCP[k])
	}
	if len(e.Intake) > 0 {
		// Only when a perspective has a set of its own: a digest v0.5.0
		// wrote stays the same (pre-release pass 1 of step 3, #11).
		put("intake")
		for _, k := range unionKeys(e.Intake, nil) {
			put(k)
			put(e.Intake[k])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Change is one element that differs between a confirmation and now.
type Change struct {
	What     string // one of ChangeKinds
	Key      string // the use, the server, the perspective or the input, for dest, mcp, intake and input
	Was, Now string
}

// ChangeKinds are the values of Change.What: whatever shows a change has
// words for each.
func ChangeKinds() []string {
	return []string{"fingerprint_version", "rest", "model_set", "dest", "tools", "shell_lane", "mcp", "intake", "call", "input", "head", "body", "file"}
}

// Changes lists what differs between was and now, in a fixed order.
func Changes(was, now Elements) []Change {
	var out []Change
	add := func(what, key, a, b string) {
		if a != b {
			out = append(out, Change{What: what, Key: key, Was: a, Now: b})
		}
	}
	add("fingerprint_version", "", was.FingerprintVersion, now.FingerprintVersion)
	if was.Compact || now.Compact {
		// A compact entry kept only the digest of these.
		add("rest", "", was.Rest, now.Rest)
	} else {
		add("model_set", "", was.ModelSet, now.ModelSet)
		for _, k := range unionKeys(was.Dests, now.Dests) {
			add("dest", k, was.Dests[k], now.Dests[k])
		}
		add("tools", "", fmt.Sprint(was.Tools), fmt.Sprint(now.Tools))
		add("shell_lane", "", was.ShellLane, now.ShellLane)
		for _, k := range unionKeys(was.MCP, now.MCP) {
			add("mcp", k, was.MCP[k], now.MCP[k])
		}
		for _, k := range unionKeys(was.Intake, now.Intake) {
			add("intake", k, was.Intake[k], now.Intake[k])
		}
	}
	// Being callable from outside is named, not only "the declaration"
	// (design §27.3).
	add("call", "", was.Call, now.Call)
	for _, k := range unionKeys(was.Inputs, now.Inputs) {
		add("input", k, was.Inputs[k], now.Inputs[k])
	}
	// The declaration is said whenever it differs: a project, a
	// directory or a trigger moved alongside the body is not only "the
	// body" (pre-release pass 2, #4).
	add("head", "", was.Head, now.Head)
	add("body", "", was.Body, now.Body)
	// The file's bytes beyond the declaration and the body: said only
	// when nothing above says why they differ.
	if len(out) == 0 {
		add("file", "", was.File, now.File)
	}
	return out
}

// Why a runbook is not confirmed as it is (design §31.3).
const (
	UnconfirmedNever   = "never"
	UnconfirmedChanged = "changed"
	// UnconfirmedUnknown: the confirmations could not be read.
	UnconfirmedUnknown = "unknown"
)

// WhyUnconfirmed says why rb is not confirmed as it is, and for one that
// changed the kinds of what did (ChangeKinds), each once; "" for one that
// is confirmed. Names only, never the content.
func (s *Set) WhyUnconfirmed(rb Runbook) (string, []string) {
	if s.IsConfirmed(rb) {
		return "", nil
	}
	if s.ConfirmedNote != "" {
		return UnconfirmedUnknown, nil
	}
	was, ok := s.Confirmed[rb.Name]
	if !ok {
		return UnconfirmedNever, nil
	}
	var kinds []string
	for _, c := range Changes(was.Elements, elementsOf(rb)) {
		if len(kinds) == 0 || kinds[len(kinds)-1] != c.What {
			kinds = append(kinds, c.What)
		}
	}
	return UnconfirmedChanged, kinds
}

func unionKeys(a, b map[string]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string]string{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// readConfirmed reads .confirmed (design §14.13.4): a link, another owner,
// a loose mode or a second link make the set invalid; a file that does
// not decode, of another version or past the cap counts as nothing
// confirmed, with a note (V8).
func (c *checker) readConfirmed(dir string) (map[string]Confirmation, string) {
	f, err := os.OpenFile(filepath.Join(dir, ConfirmedFile), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ""
	}
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			c.bad("%s is a symbolic link", ConfirmedFile)
		} else {
			c.bad("%s: %v", ConfirmedFile, err)
		}
		return nil, ""
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		c.bad("%s: %v", ConfirmedFile, err)
		return nil, ""
	}
	sys, _ := st.Sys().(*syscall.Stat_t)
	switch {
	case !st.Mode().IsRegular():
		c.bad("%s is not a regular file", ConfirmedFile)
		return nil, ""
	case sys != nil && int(sys.Uid) != c.env.UID:
		c.bad("%s is not owned by you", ConfirmedFile)
		return nil, ""
	case st.Mode().Perm()&0o022 != 0:
		c.bad("%s is writable by group or others (mode %o)", ConfirmedFile, st.Mode().Perm())
		return nil, ""
	case sys != nil && sys.Nlink != 1:
		c.bad("%s has more than one link", ConfirmedFile)
		return nil, ""
	}
	raw, more, err := bounded.ReadAll(io.Reader(f), MaxConfirmedBytes)
	if err != nil {
		c.bad("%s: %v", ConfirmedFile, err)
		return nil, ""
	}
	if more {
		return nil, fmt.Sprintf("%s is larger than %d bytes, so nothing counts as confirmed; the next confirmation rewrites it", ConfirmedFile, MaxConfirmedBytes)
	}
	m, err := decodeConfirmed(raw)
	if err != nil {
		return nil, fmt.Sprintf("%s does not read (%v), so nothing counts as confirmed; the next confirmation rewrites it", ConfirmedFile, err)
	}
	return m, ""
}

func decodeConfirmed(raw []byte) (map[string]Confirmation, error) {
	var doc confirmedDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Version != confirmedVersion {
		return nil, fmt.Errorf("version %d", doc.Version)
	}
	if doc.Runbooks == nil {
		doc.Runbooks = map[string]Confirmation{}
	}
	return doc.Runbooks, nil
}

func encodeConfirmed(m map[string]Confirmation) ([]byte, error) {
	return json.MarshalIndent(confirmedDoc{Version: confirmedVersion, Runbooks: m}, "", "  ")
}
