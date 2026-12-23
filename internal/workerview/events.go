package workerview

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// MaxEvents bounds the events of one answer; the newest are kept.
const MaxEvents = 5000

// Events answers `nagent worker events` (design §31.9).
type Events struct {
	Head
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	// Truncated: there were more, older ones. Asking again with the first
	// event's at as --until gives the rest, none twice.
	Truncated bool    `json:"truncated"`
	Events    []Event `json:"events"`
	Days      []Day   `json:"days"`
}

// Event is one line of the audit log: id, at, event, and the fields
// eventFields gives it.
type Event map[string]any

// Day says how far one day's record can be trusted.
type Day struct {
	Date string `json:"date"`
	// Record is recorded, partial, or none: none is a day the worker left
	// no trace of having written on.
	Record string `json:"record"`
	// Returned is false for a day some of whose events were left out.
	Returned bool `json:"returned"`
}

// The words of Day.Record.
const (
	DayRecorded = "recorded"
	DayPartial  = "partial"
	DayNone     = "none"
)

// dayEvent is the worker's word that it wrote on a day: it is what Record
// rests on, and no event itself. The day's other lines are no ground: a
// command writes some without a worker.
const dayEvent = "worker.day"

// The forms of a field. A value of another form is null: what is passed on
// is chosen here, not by whatever the audit log comes to hold.
type form int

const (
	formCode form = iota
	formRunbook
	formEntry
	formTag
	formNumber
	formBool
	formTime
)

type field struct {
	name string
	form form
}

var eventFields = map[string][]field{
	"worker.state":  {{"from", formCode}, {"to", formCode}, {"reason", formCode}, {"version", formCode}},
	"trigger.fired": {{"kind", formCode}, {"schedule", formCode}, {"runbook", formRunbook}, {"cause", formCode}, {"scheduled_at", formTime}, {"fired_at", formTime}, {"late_sec", formNumber}, {"outcome", formCode}, {"source", formTag}, {"calls", formNumber}},
	"trigger.missed": {{"kind", formCode}, {"schedule", formCode}, {"count", formNumber}, {"from", formTime}, {"to", formTime},
		{"reason", formCode}},
	"trigger.call": {{"call_id", formCode}, {"runbook", formRunbook}, {"source", formTag}, {"outcome", formCode}, {"reason", formCode}, {"inputs", formNumber}},
	"run.start":    {{"runbook", formRunbook}, {"kind", formCode}, {"run_id", formEntry}, {"entry_id", formEntry}, {"attempt", formNumber}, {"model_set", formCode}},
	"run.end": {{"runbook", formRunbook}, {"kind", formCode}, {"run_id", formEntry}, {"entry_id", formEntry}, {"attempt", formNumber}, {"outcome", formCode},
		{"reason", formCode}, {"awake_sec", formNumber}, {"tokens", formNumber}, {"denials", formNumber}, {"missing_tools", formNumber}},
	"discovery.result": {{"runbook", formRunbook}, {"run_id", formEntry}, {"reported", formNumber}, {"accepted", formNumber}, {"duplicate", formNumber}, {"dropped", formNumber}, {"runbook_disabled", formNumber}},
	"ledger.state":     {{"entry_id", formEntry}, {"runbook", formRunbook}, {"from", formCode}, {"to", formCode}, {"reason", formCode}, {"attempts", formNumber}},
	"budget.exhausted": {{"budget", formCode}, {"used", formNumber}, {"limit", formNumber}, {"unreadable", formBool}},
	"breaker.state":    {{"runbook", formRunbook}, {"count", formNumber}, {"limit", formNumber}, {"reason", formCode}, {"tripped", formBool}},
}

func (f form) take(v any) any {
	s, isString := v.(string)
	switch f {
	case formNumber:
		if n, ok := v.(float64); ok && n == math.Trunc(n) && math.Abs(n) < 1<<53 {
			return int64(n)
		}
	case formBool:
		if b, ok := v.(bool); ok {
			return b
		}
	case formTime:
		if t, err := time.Parse(time.RFC3339, s); isString && err == nil {
			return t
		}
	case formCode:
		if isString && identRE.MatchString(s) {
			return s
		}
	case formRunbook:
		if isString && runbook.ValidName(s) {
			return s
		}
	case formEntry:
		if isString && ledger.ValidID(s) {
			return s
		}
	case formTag:
		if isString && worker.SourceRE.MatchString(s) {
			return s
		}
	}
	return nil
}

type foundEvent struct {
	at   time.Time
	line []byte
	ev   Event
}

// Collector gathers the events between two times from the audit log's
// files, read in the order of their days.
type Collector struct {
	since, until time.Time
	loc          *time.Location
	found        []foundEvent
	truncated    bool
	dropped      map[string]bool
	days         map[string]*dayState
}

type dayState struct {
	wrote bool
	bad   bool
	size  int64
	max   int64
}

// NewCollector takes events from since on, and before until; loc is where
// a day begins.
func NewCollector(since, until time.Time, loc *time.Location) *Collector {
	return &Collector{since: since, until: until, loc: loc, dropped: map[string]bool{}, days: map[string]*dayState{}}
}

const dateLayout = "2006-01-02"

func (c *Collector) day(date string) *dayState {
	if c.days[date] == nil {
		c.days[date] = &dayState{}
	}
	return c.days[date]
}

// Unreadable says a day's file is there and cannot be read.
func (c *Collector) Unreadable(date string) {
	d := c.day(date)
	d.bad, d.wrote = true, true
}

// maxLine is the longest line taken; a longer one is no line nagent
// writes, and makes its day partial.
const maxLine = 1 << 20

// ReadDay takes one day's file.
func (c *Collector) ReadDay(date string, r io.Reader) {
	d := c.day(date)
	br := bufio.NewReaderSize(r, maxLine)
	for {
		line, err := br.ReadSlice('\n')
		d.size += int64(len(line))
		if errors.Is(err, bufio.ErrBufferFull) {
			d.bad = true
			for errors.Is(err, bufio.ErrBufferFull) {
				line, err = br.ReadSlice('\n')
				d.size += int64(len(line))
			}
			if err == nil {
				continue
			}
			line = nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			d.bad = true
			return
		}
		if len(line) > 0 {
			c.line(d, bytes.TrimSuffix(line, []byte("\n")))
		}
		if err != nil {
			return
		}
	}
}

var lineHead = []byte(`{"time":"`)

// line takes one line. Most are other events', and decoding each would make
// a month a wait, so a line is first told by its head and its end: one torn
// by a write that failed lacks one of them, or holds two heads.
func (c *Collector) line(d *dayState, line []byte) {
	if !bytes.HasPrefix(line, lineHead) || !bytes.HasSuffix(line, []byte("}")) || bytes.Count(line, lineHead) != 1 {
		d.bad = true
		return
	}
	_, rest, ok := bytes.Cut(line, []byte(`"event":"`))
	if !ok {
		d.bad = true
		return
	}
	name, _, _ := bytes.Cut(rest, []byte(`"`))
	fields, ours := eventFields[string(name)]
	if !ours && string(name) != dayEvent {
		return
	}
	var rec struct {
		Time       time.Time      `json:"time"`
		Event      string         `json:"event"`
		Attributes map[string]any `json:"attributes"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Event != string(name) {
		d.bad = true
		return
	}
	if !ours {
		d.wrote = true
		// Under the limit until now the file was full already, so lines
		// were lost, whatever the limit is from here on.
		if d.max > 0 && d.size > d.max-nearFull {
			d.bad = true
		}
		if n, ok := rec.Attributes["max_file_bytes"].(float64); ok && n > 0 {
			d.max = int64(n)
		}
		return
	}
	if rec.Time.Before(c.since) || !rec.Time.Before(c.until) {
		return
	}
	sum := sha256.Sum256(line)
	ev := Event{"id": hex.EncodeToString(sum[:16]), "at": rec.Time, "event": rec.Event}
	for _, f := range fields {
		key := f.name
		if rec.Event == "ledger.state" && key == "entry_id" {
			key = "id" // the log's name for it, which here is the event's
		}
		ev[f.name] = f.form.take(rec.Attributes[key])
	}
	c.found = append(c.found, foundEvent{at: rec.Time, line: bytes.Clone(line), ev: ev})
	if len(c.found) >= 4*MaxEvents {
		c.cut()
	}
}

// cut keeps the newest MaxEvents, and with the oldest of them every other
// at the same instant, so that asking for what is before it loses none.
func (c *Collector) cut() {
	slices.SortStableFunc(c.found, func(a, b foundEvent) int { return a.at.Compare(b.at) })
	from := len(c.found) - MaxEvents
	if from <= 0 {
		return
	}
	for from > 0 && c.found[from-1].at.Equal(c.found[from].at) {
		from--
	}
	for _, f := range c.found[:from] {
		c.truncated = true
		c.dropped[f.at.In(c.loc).Format(dateLayout)] = true
	}
	c.found = slices.Clone(c.found[from:])
}

// Dates are the days the range touches.
func (c *Collector) Dates() []string {
	var out []string
	y, m, d := c.since.In(c.loc).Date()
	for i := 0; ; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, c.loc)
		if !day.Before(c.until) {
			return out
		}
		out = append(out, day.Format(dateLayout))
	}
}

// nearFull is how close to its limit a day's file may have lost lines: one
// that did not fit is dropped, and a shorter one after it can still fit.
const nearFull = 4 << 10

func (c *Collector) record(date string) string {
	d := c.days[date]
	switch {
	case d == nil || !d.wrote:
		return DayNone
	case d.bad || (d.max > 0 && d.size > d.max-nearFull):
		return DayPartial
	}
	return DayRecorded
}

// Answer makes the answer. lines are the events' lines in the log, for
// showing them as text.
func (c *Collector) Answer(head Head) (ans Events, lines []string) {
	c.cut()
	ans = Events{Head: head, Since: c.since, Until: c.until, Truncated: c.truncated, Events: []Event{}, Days: []Day{}}
	for _, f := range c.found {
		ans.Events = append(ans.Events, f.ev)
		lines = append(lines, string(f.line))
	}
	for _, date := range c.Dates() {
		ans.Days = append(ans.Days, Day{Date: date, Record: c.record(date), Returned: !c.dropped[date]})
	}
	return ans, lines
}
