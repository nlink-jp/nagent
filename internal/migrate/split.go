// Package migrate moves an old-shape config.toml — one that holds the
// model settings itself — to the shape of RFP addendum F: the system
// settings stay in config.toml, and the backends and the uses go to model
// settings files beside it (design §23.10).
//
// It moves text, not values: a table is carried as the lines the operator
// wrote, with its comments, so nothing is re-rendered and what stays in
// config.toml does not change by a byte.
package migrate

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/nlink-jp/toml"
)

// Kind is what a segment of the file is.
type Kind int

const (
	// Preamble is what precedes the first table header: the top-level
	// keys and the file's opening comment.
	Preamble Kind = iota
	// Table is a [header] and the lines under it.
	Table
	// ArrayTable is a [[header]] and the lines under it.
	ArrayTable
	// Tail is the comments and blank lines at the end of the file that
	// belong to no table: after a blank line, with no header to follow.
	Tail
)

// Segment is a run of the file's lines: one table with the comments that
// belong to it, or the preamble, or the tail. The segments of a file, in
// order, are the file.
type Segment struct {
	Kind Kind
	// Path is the header's key, split at the dots, for a header written
	// in bare keys with nothing between them ([backend.gemini]); nil for
	// any other spelling.
	Path []string
	// Line is the header's line number, from 1; 0 for the preamble and
	// the tail.
	Line int
	// Lines are the segment's lines with their line endings.
	Lines []string
	// Move says the segment is one of the model settings' tables.
	Move bool
}

// Text is the segment's lines as written.
func (s Segment) Text() string { return strings.Join(s.Lines, "") }

// Header is the header as written in a message: "[backend.gemini]".
func (s Segment) Header() string {
	if s.Path == nil {
		return ""
	}
	if s.Kind == ArrayTable {
		return "[[" + strings.Join(s.Path, ".") + "]]"
	}
	return "[" + strings.Join(s.Path, ".") + "]"
}

// Doc is a config.toml split into its segments.
type Doc struct {
	Segments []Segment
}

// UnmovableError is a header that names model settings in a spelling Split
// cannot carry as a block of text (design §23.10, step 3).
type UnmovableError struct {
	Line   int
	Header string // the line as written, trimmed
}

func (e *UnmovableError) Error() string {
	return fmt.Sprintf("line %d: %s holds model settings in a form that cannot be moved as it is written — only tables headed [backend.<name>], [model.<use>] and [models.<set>.<use>] are moved", e.Line, e.Header)
}

// lineClass is what a line is, for where a block ends.
type lineClass int

const (
	blankLine lineClass = iota
	commentLine
	keyLine // a key, or the continuation of a value over several lines
	headerLine
)

// plainHeader is a header in bare keys with nothing between them, and at
// most a comment after it.
var plainHeader = regexp.MustCompile(`^(\[\[?)([A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*)(\]\]?)[ \t]*(?:#.*)?$`)

// uses are the four [model.<use>] tables.
var uses = map[string]bool{"main": true, "risk": true, "summary": true, "librarian": true}

// modelRoots are the top-level tables the model settings were written in.
var modelRoots = map[string]bool{"backend": true, "model": true, "models": true}

// Split cuts text into its segments (design §23.10, step 3): a table is
// its header line and what follows up to the next table, and the comments
// between two tables go to one or the other by the blank line between
// them. A header that names model settings in any spelling but the three
// that are moved is an *UnmovableError.
func Split(text string) (*Doc, error) {
	lines := splitLines(text)
	classes := classify(lines)

	var headers []int
	for i, c := range classes {
		if c == headerLine {
			headers = append(headers, i)
		}
	}

	// starts[i] is the first line of the segment whose header is
	// headers[i]: the header itself, or the comments and blank lines above
	// it that are its own.
	starts := make([]int, len(headers))
	prev := 0 // the first line of the segment before
	for i, h := range headers {
		starts[i] = boundary(classes, prev, h)
		prev = h
	}

	// The preamble is always there, empty or not, so the segments of a
	// file are the file whatever it holds.
	doc := &Doc{}
	if len(headers) == 0 {
		last := tailStart(classes, 0, len(lines))
		doc.Segments = append(doc.Segments, Segment{Kind: Preamble, Lines: lines[:last]})
		if last < len(lines) {
			doc.Segments = append(doc.Segments, Segment{Kind: Tail, Lines: lines[last:]})
		}
		return doc, nil
	}
	doc.Segments = append(doc.Segments, Segment{Kind: Preamble, Lines: lines[:starts[0]]})

	for i, h := range headers {
		stop := tailStart(classes, h, len(lines))
		if i+1 < len(headers) {
			stop = starts[i+1]
		}
		seg := Segment{Line: h + 1, Lines: lines[starts[i]:stop]}
		trimmed := strings.TrimSpace(lines[h])
		m := plainHeader.FindStringSubmatch(trimmed)
		switch {
		case m != nil && m[1] == "[" && m[3] == "]":
			seg.Kind, seg.Path = Table, strings.Split(m[2], ".")
		case m != nil && m[1] == "[[" && m[3] == "]]":
			seg.Kind, seg.Path = ArrayTable, strings.Split(m[2], ".")
		default:
			// A spelling this reader does not take apart: quoted keys,
			// blanks around the dots. It is a table all the same.
			seg.Kind = Table
			if strings.HasPrefix(trimmed, "[[") {
				seg.Kind = ArrayTable
			}
		}
		if modelRoots[firstSegment(trimmed)] {
			if !movable(seg) {
				return nil, &UnmovableError{Line: h + 1, Header: trimmed}
			}
			seg.Move = true
		}
		doc.Segments = append(doc.Segments, seg)
		if i+1 == len(headers) && stop < len(lines) {
			doc.Segments = append(doc.Segments, Segment{Kind: Tail, Lines: lines[stop:]})
		}
	}
	return doc, nil
}

// movable reports whether seg's header is exactly one of the three shapes
// that are moved.
func movable(seg Segment) bool {
	if seg.Kind != Table || seg.Path == nil {
		return false
	}
	p := seg.Path
	switch p[0] {
	case "backend":
		return len(p) == 2
	case "model":
		return len(p) == 2 && uses[p[1]]
	case "models":
		return len(p) == 3 && uses[p[2]]
	}
	return false
}

// firstSegment is the first key of a header line in any spelling, without
// its quotes: what decides whether the header is about model settings.
func firstSegment(header string) string {
	s := strings.TrimLeft(header, "[ \t")
	if s == "" {
		return ""
	}
	if q := s[0]; q == '"' || q == '\'' {
		if end := strings.IndexByte(s[1:], q); end >= 0 {
			return s[1 : 1+end]
		}
		return ""
	}
	if end := strings.IndexAny(s, ". \t]#"); end >= 0 {
		return s[:end]
	}
	return s
}

// boundary is the first line of the segment headed at line h, given that
// the segment before it starts at line prev. Between the last key of the
// segment before and h there are only comments and blank lines, and they
// are divided by three rules, the first that applies deciding:
//
//  1. comment lines directly above the header, with no blank line between,
//     are the header's;
//  2. comment lines directly below the last key, with no blank line
//     between, are that table's;
//  3. from the first blank line on, everything is the header's.
func boundary(classes []lineClass, prev, h int) int {
	k := lastKey(classes, prev, h)
	// Rule 1: the run of comments that ends at the header.
	c := h
	for c-1 > k && classes[c-1] == commentLine {
		c--
	}
	if c == k+1 {
		return c
	}
	// Rules 2 and 3: up to the first blank line is the table before.
	for i := k + 1; i < h; i++ {
		if classes[i] == blankLine {
			return i
		}
	}
	return c
}

// tailStart is where the tail starts after the last segment, which starts
// at line from: the comments directly below its last key are its own
// (rule 2), and from the first blank line on nothing has a table to
// belong to.
func tailStart(classes []lineClass, from, end int) int {
	k := lastKey(classes, from, end)
	for i := k + 1; i < end; i++ {
		if classes[i] == blankLine {
			return i
		}
	}
	return end
}

// lastKey is the last line in [from, to) that is a key or a header, or
// from-1 when there is none: the line the comments below it hang from.
func lastKey(classes []lineClass, from, to int) int {
	for i := to - 1; i >= from; i-- {
		if classes[i] == keyLine || classes[i] == headerLine {
			return i
		}
	}
	return from - 1
}

// splitLines cuts text after each newline, keeping it, so the lines joined
// are the text.
func splitLines(text string) []string {
	var out []string
	for len(text) > 0 {
		i := strings.IndexByte(text, '\n')
		if i < 0 {
			out = append(out, text)
			break
		}
		out = append(out, text[:i+1])
		text = text[i+1:]
	}
	return out
}

// classify says what each line is. A line is a header only where a header
// can be: outside a string that runs over several lines, and outside an
// array or an inline table that does. So a line of such a value that
// happens to look like a header is not taken for one.
func classify(lines []string) []lineClass {
	out := make([]lineClass, len(lines))
	var st scanState
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case st.inside():
			out[i] = keyLine
			st.scan(line)
		case trimmed == "":
			out[i] = blankLine
		case strings.HasPrefix(trimmed, "#"):
			out[i] = commentLine
		case strings.HasPrefix(trimmed, "["):
			// A header is one line: it changes nothing for the next.
			out[i] = headerLine
		default:
			out[i] = keyLine
			st.scan(line)
		}
	}
	return out
}

// scanState is what carries from one line to the next: a multi-line
// string that is open, and how many arrays and inline tables are.
type scanState struct {
	multi byte // '"' or '\'' inside a multi-line string of that quote; 0 outside
	depth int
}

func (s *scanState) inside() bool { return s.multi != 0 || s.depth > 0 }

// scan reads one line of a key or a value and updates the state.
func (s *scanState) scan(line string) {
	i := 0
	for i < len(line) {
		if s.multi != 0 {
			i = s.scanMulti(line, i)
			continue
		}
		switch c := line[i]; c {
		case '#':
			return
		case '"', '\'':
			if strings.HasPrefix(line[i:], strings.Repeat(string(c), 3)) {
				s.multi = c
				i += 3
				continue
			}
			i = scanString(line, i+1, c)
		case '[', '{':
			s.depth++
			i++
		case ']', '}':
			if s.depth > 0 {
				s.depth--
			}
			i++
		default:
			i++
		}
	}
}

// scanMulti reads inside a multi-line string from i and returns where it
// stopped: after the string's end, or at the end of the line.
func (s *scanState) scanMulti(line string, i int) int {
	q := s.multi
	for i < len(line) {
		switch {
		case q == '"' && line[i] == '\\':
			i += 2
		case line[i] == q:
			n := 0
			for i+n < len(line) && line[i+n] == q {
				n++
			}
			i += n
			// Three quotes end the string; up to two more before them
			// are its last characters.
			if n >= 3 {
				s.multi = 0
				return i
			}
		default:
			i++
		}
	}
	return len(line)
}

// scanString reads a string on one line, from after its opening quote q,
// and returns where it ends: after the closing quote, or at the end of a
// line that does not close it.
func scanString(line string, i int, q byte) int {
	for i < len(line) {
		switch {
		case q == '"' && line[i] == '\\':
			i += 2
		case line[i] == q:
			return i + 1
		default:
			i++
		}
	}
	return len(line)
}

// Moved are the segments that move, in the file's order.
func (d *Doc) Moved() []Segment {
	var out []Segment
	for _, s := range d.Segments {
		if s.Move {
			out = append(out, s)
		}
	}
	return out
}

// Kept is the file without the segments that move, as written.
func (d *Doc) Kept() string {
	var b strings.Builder
	for _, s := range d.Segments {
		if !s.Move {
			b.WriteString(s.Text())
		}
	}
	return b.String()
}

// Check holds the split to the file it came from (design §23.13): the
// segments are the text, each segment that moves is, read alone, exactly
// the table the file gives its header, and what stays is the file's
// document without those tables. A reader of lines can be wrong about
// TOML; this is where it would show, before anything is written.
func (d *Doc) Check(text string) error {
	var all strings.Builder
	for _, s := range d.Segments {
		all.WriteString(s.Text())
	}
	if all.String() != text {
		return fmt.Errorf("the pieces of the file do not add up to the file")
	}
	whole, err := decode(text)
	if err != nil {
		return fmt.Errorf("the file does not parse: %w", err)
	}
	for _, s := range d.Moved() {
		got, err := decode(s.Text())
		if err != nil {
			return fmt.Errorf("%s (line %d) does not parse on its own: %w", s.Header(), s.Line, err)
		}
		want, ok := lookup(whole, s.Path)
		if !ok {
			return fmt.Errorf("%s (line %d) is not a table of the file", s.Header(), s.Line)
		}
		if !reflect.DeepEqual(got, nest(s.Path, want)) {
			return fmt.Errorf("%s (line %d), read on its own, is not the table the file gives it: something of it is written elsewhere in the file", s.Header(), s.Line)
		}
		remove(whole, s.Path)
	}
	kept, err := decode(d.Kept())
	if err != nil {
		return fmt.Errorf("what stays in the file does not parse on its own: %w", err)
	}
	if !reflect.DeepEqual(kept, whole) {
		return fmt.Errorf("what stays in the file is not the file without the tables that move")
	}
	return nil
}

func decode(text string) (map[string]any, error) {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, nil
}

// lookup is the value at path in doc.
func lookup(doc map[string]any, path []string) (any, bool) {
	var v any = doc
	for _, k := range path {
		t, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = t[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

// nest is v under path: {"backend": {"gemini": v}}.
func nest(path []string, v any) map[string]any {
	for i := len(path) - 1; i >= 0; i-- {
		v = map[string]any{path[i]: v}
	}
	return v.(map[string]any)
}

// remove takes the table at path out of doc, and each table above it that
// is left empty by that.
func remove(doc map[string]any, path []string) {
	if len(path) == 0 {
		return
	}
	if len(path) == 1 {
		delete(doc, path[0])
		return
	}
	sub, ok := doc[path[0]].(map[string]any)
	if !ok {
		return
	}
	remove(sub, path[1:])
	if len(sub) == 0 {
		delete(doc, path[0])
	}
}
