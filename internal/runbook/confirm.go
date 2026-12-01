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

// MaxConfirmedBytes bounds .confirmed; past it the file counts as
// nothing confirmed and the next write rewrites it (V8).
const MaxConfirmedBytes = 64 << 10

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
	File               string            `json:"file"`
	Body               string            `json:"body"`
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
	e := Elements{FingerprintVersion: FingerprintVersion, ModelSet: rb.ModelSet, Tools: rb.Tools,
		ShellLane: rb.ShellLane, File: RawHash(rb.Raw)}
	sum := sha256.Sum256([]byte(rb.Body))
	e.Body = hex.EncodeToString(sum[:])
	if len(rb.Dests) > 0 {
		e.Dests = map[string]string{}
		for _, d := range rb.Dests {
			e.Dests[d.Use] = d.Dest
		}
	}
	if len(rb.MCPDefs) > 0 {
		e.MCP = rb.MCPDefs
	}
	return e
}

// Change is one element that differs between a confirmation and now.
type Change struct {
	What     string // fingerprint_version, model_set, dest, tools, shell_lane, mcp, file, body
	Key      string // the use or the server, for dest and mcp
	Was, Now string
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
	add("model_set", "", was.ModelSet, now.ModelSet)
	for _, k := range unionKeys(was.Dests, now.Dests) {
		add("dest", k, was.Dests[k], now.Dests[k])
	}
	add("tools", "", fmt.Sprint(was.Tools), fmt.Sprint(now.Tools))
	add("shell_lane", "", was.ShellLane, now.ShellLane)
	for _, k := range unionKeys(was.MCP, now.MCP) {
		add("mcp", k, was.MCP[k], now.MCP[k])
	}
	add("body", "", was.Body, now.Body)
	// The file's bytes beyond the body: said only when nothing above
	// says why they differ.
	if len(out) == 0 {
		add("file", "", was.File, now.File)
	}
	return out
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
