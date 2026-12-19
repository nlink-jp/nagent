package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
)

// Moving a conversation to another model (design §30.3, nagent ADR-0009):
// the transcript records where each use sent the conversation, so a resume
// or a mid-session switch can tell a destination it has already been sent
// to from one it has not.

// KindModelSwitch records a change of the assignment: a mid-session
// /model, or a resume on another model or destination. Diagnostic for
// Load, which skips it; read by Trail.
const KindModelSwitch = "model_switch"

// The causes a switch record names.
const (
	SwitchCause = "switch"
	ResumeCause = "resume"
)

// Dest is where a use sends what it is given, as a transcript records it:
// backend.Dest's fields, by value (this package does not import backend).
// Origin carries no user name, path or query (backend.Origin).
type Dest struct {
	Kind     string `json:"kind"`
	Project  string `json:"project,omitempty"`
	Location string `json:"location,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Origin   string `json:"origin,omitempty"`
}

// ModelSwitch is a KindModelSwitch record's data.
type ModelSwitch struct {
	Cause   string   `json:"cause"`
	Set     string   `json:"set,omitempty"`
	Uses    []UseRef `json:"uses"`
	Version string   `json:"version,omitempty"`
}

// Units are the destination units d stands for (design §30.3): a Vertex
// endpoint (project and location), the bucket attachments go to (project
// and bucket, main's only), an OpenAI-compatible endpoint (its origin).
// Comparing whole destinations would tell main from summary on the same
// Vertex project, since only main's carries the bucket.
func (d Dest) Units() []string {
	switch d.Kind {
	case "vertex":
		out := []string{"vertex project=" + d.Project + " location=" + d.Location}
		if d.Bucket != "" {
			out = append(out, "bucket project="+d.Project+" bucket="+d.Bucket)
		}
		return out
	case "openai":
		return []string{"openai origin=" + d.Origin}
	}
	return []string{"kind=" + d.Kind}
}

// DestUnits is every unit the uses send to, sorted and without repeats.
// A use without a destination adds nothing.
func DestUnits(uses []UseRef) []string {
	seen := map[string]bool{}
	for _, u := range uses {
		if u.Dest == nil {
			continue
		}
		for _, k := range u.Dest.Units() {
			seen[k] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// hasDests reports whether uses record destinations: false for a header
// written by v0.18.1 or earlier.
func hasDests(uses []UseRef) bool {
	for _, u := range uses {
		if u.Dest != nil {
			return true
		}
	}
	return false
}

// AssignmentDiffers reports whether now is a change from before for the
// switch record (design §30.3): a use's profile, kind or model differs, or
// — only when before records destinations — its destination does. The
// model settings file's name alone is not a change.
func AssignmentDiffers(before, now []UseRef) bool {
	if len(before) != len(now) {
		return true
	}
	withDests := hasDests(before)
	b := map[string]UseRef{}
	for _, u := range before {
		b[u.Purpose] = u
	}
	for _, u := range now {
		p, ok := b[u.Purpose]
		if !ok || p.Backend != u.Backend || p.BackendKind != u.BackendKind || p.Model != u.Model {
			return true
		}
		if withDests && !sameDest(p.Dest, u.Dest) {
			return true
		}
	}
	return false
}

func sameDest(a, b *Dest) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Trail is what one read of a transcript tells about its title and its
// assignments (design §30.3, §26.6).
type Trail struct {
	// Header is the transcript's header; HasHeader is false when none
	// was read.
	Header    Header
	HasHeader bool
	// Title is the last title, tidied as LastTitle tidies it.
	Title string
	// Switches are the switch records, in order.
	Switches []ModelSwitch
	// Unreadable counts the lines that did not parse.
	Unreadable int
}

// Latest is the assignment in effect at the end of the transcript: the
// last switch's uses, or the header's.
func (t Trail) Latest() []UseRef {
	if n := len(t.Switches); n > 0 {
		return t.Switches[n-1].Uses
	}
	return t.Header.Uses
}

// LatestModel is main's model in the latest assignment; the header's
// model when that names none.
func (t Trail) LatestModel() string {
	for _, u := range t.Latest() {
		if u.Purpose == "main" && u.Model != "" {
			return u.Model
		}
	}
	return t.Header.Model
}

// SentTo is the set of destination units the conversation has been sent
// to (design §30.3), judged for a run whose assignment is current:
//   - the header's destinations;
//   - a header without destinations (v0.18.1 or earlier) counts the
//     current destinations as sent to when its uses are the current ones
//     and, with main on Vertex, its location is too — what that version
//     resumed without asking; otherwise it adds nothing;
//   - the switch records' destinations — but none when a line could not
//     be read, since the unreadable line may have been one of them.
func (t Trail) SentTo(current []UseRef) map[string]bool {
	out := map[string]bool{}
	add := func(uses []UseRef) {
		for _, k := range DestUnits(uses) {
			out[k] = true
		}
	}
	if hasDests(t.Header.Uses) {
		add(t.Header.Uses)
	} else if t.HasHeader && t.legacySame(current) && t.legacyLocationMatches(current) {
		add(current)
	}
	if t.Unreadable == 0 {
		for _, s := range t.Switches {
			add(s.Uses)
		}
	}
	return out
}

// legacySame reports whether a header without destinations names the
// current uses: by its uses, or — a header from before design §6.3, which
// records none — by main's model.
func (t Trail) legacySame(current []UseRef) bool {
	if len(t.Header.Uses) == 0 {
		for _, u := range current {
			if u.Purpose == "main" {
				return t.Header.Model != "" && t.Header.Model == u.Model
			}
		}
		return false
	}
	return !AssignmentDiffers(t.Header.Uses, stripDests(current))
}

// Changed reports whether current is a change from the transcript's
// latest assignment, for the switch record a resume writes (design
// §30.3). A header from before design §6.3 is compared by main's model.
func (t Trail) Changed(current []UseRef) bool {
	if len(t.Switches) == 0 && len(t.Header.Uses) == 0 {
		return !t.legacySame(current)
	}
	return AssignmentDiffers(t.Latest(), current)
}

// legacyLocationMatches: with main on Vertex, the header's location (the
// one location an old header records) is main's current one.
func (t Trail) legacyLocationMatches(current []UseRef) bool {
	for _, u := range current {
		if u.Purpose == "main" && u.Dest != nil && u.Dest.Kind == "vertex" {
			return t.Header.Location == u.Dest.Location
		}
	}
	return true
}

func stripDests(uses []UseRef) []UseRef {
	out := make([]UseRef, len(uses))
	for i, u := range uses {
		u.Dest = nil
		out[i] = u
	}
	return out
}

// NotSentTo is the current destination units the conversation has not
// been sent to, sorted.
func (t Trail) NotSentTo(current []UseRef) []string {
	sent := t.SentTo(current)
	var out []string
	for _, k := range DestUnits(current) {
		if !sent[k] {
			out = append(out, k)
		}
	}
	return out
}

var (
	headerMarker = []byte(`"kind":"` + KindHeader + `"`)
	switchMarker = []byte(`"kind":"` + KindModelSwitch + `"`)
)

// ReadTrail reads the transcript at path once. Only the lines that carry
// the header's, a switch record's or a title's marker are decoded.
func ReadTrail(path string) (Trail, error) {
	f, err := os.Open(path)
	if err != nil {
		return Trail{}, err
	}
	defer func() { _ = f.Close() }()
	return readTrail(f)
}

func readTrail(rd io.Reader) (Trail, error) {
	var t Trail
	r := bufio.NewReader(rd)
	for {
		line, readErr := r.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			t.take(trimmed)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return t, nil
			}
			return t, readErr
		}
	}
}

// take decodes one line when it may matter to the trail. A line that is
// not JSON at all is counted unreadable; a line of another kind is not
// decoded.
func (t *Trail) take(line []byte) {
	isHeader := !t.HasHeader && bytes.Contains(line, headerMarker)
	isSwitch := bytes.Contains(line, switchMarker)
	isTitle := bytes.Contains(line, titleMarker)
	if !isHeader && !isSwitch && !isTitle {
		if !json.Valid(line) {
			t.Unreadable++
		}
		return
	}
	var rec rawRecord
	if json.Unmarshal(line, &rec) != nil {
		t.Unreadable++
		return
	}
	switch rec.Kind {
	case KindHeader:
		if !t.HasHeader && json.Unmarshal(rec.Data, &t.Header) == nil {
			t.HasHeader = true
		}
	case KindModelSwitch:
		var s ModelSwitch
		if json.Unmarshal(rec.Data, &s) != nil {
			t.Unreadable++
			return
		}
		t.Switches = append(t.Switches, s)
	case KindTitle:
		var tr TitleRecord
		if json.Unmarshal(rec.Data, &tr) == nil {
			t.Title = cutTitle(NormalizeTitle(tr.Title))
		}
	}
}

func cutTitle(title string) string {
	if r := []rune(title); len(r) > MaxTitleRunes {
		return string(r[:MaxTitleRunes])
	}
	return title
}
