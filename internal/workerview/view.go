// Package workerview makes the answers `nagent worker` gives a program
// (design §31, nagent ADR-0010) from what has been read already: nothing
// here reads a file or a clock, so an answer can be compared with a sample.
//
// The shape is a promise. Fields and codes may be added; taking one away,
// or changing its type or its meaning, raises Schema.
package workerview

import (
	"regexp"
	"slices"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// Schema is the version of the answers' shape.
const Schema = 1

// Head begins every answer.
type Head struct {
	Schema int       `json:"schema"`
	Nagent string    `json:"nagent"`
	At     time.Time `json:"at"`
}

// NewHead makes the head of an answer given at now by this version.
func NewHead(version string, now time.Time) Head {
	return Head{Schema: Schema, Nagent: version, At: now}
}

// Where a text that nagent did not write comes from (design §31.7).
const (
	FromTask      = "task"
	FromCaller    = "caller"
	FromEvaluator = "evaluator"
	FromChild     = "child"
	FromOperator  = "operator"
	FromRunbook   = "runbook"
	FromError     = "error"
)

// Foreign is text nagent did not write, or that can hold such text. It is
// told by its shape: every plain string of an answer is a word nagent
// chose or an identifier of a fixed form.
type Foreign struct {
	Text string `json:"text"`
	From string `json:"from"`
}

func foreign(text, from string) *Foreign {
	if text == "" {
		return nil
	}
	return &Foreign{Text: text, From: from}
}

// identRE is the form of an identifier that is no runbook's name or id: a
// model, a model set, a schedule.
var identRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,199}$`)

func ident(s string) *string {
	if !identRE.MatchString(s) {
		return nil
	}
	return &s
}

func runbookName(s string) *string {
	if !runbook.ValidName(s) {
		return nil
	}
	return &s
}

func entryID(s string) *string {
	if !ledger.ValidID(s) {
		return nil
	}
	return &s
}

func instant(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Status answers `nagent worker status --json` (design §31.5).
type Status struct {
	Head
	Worker Worker `json:"worker"`
	// Next are the schedules' next times, null when the worker does not
	// answer.
	Next []Next `json:"next"`
	// Held are the calls from outside the worker holds, null when that is
	// not known.
	Held       []Held     `json:"held"`
	Conditions Conditions `json:"conditions"`
	Today      Today      `json:"today"`
	// Running is the run under way, null when there is none.
	Running *Running `json:"running"`
	// Ledger is null when it could not be read.
	Ledger *Ledger `json:"ledger"`
}

// Worker is the process.
type Worker struct {
	Process         string     `json:"process"`
	Responding      bool       `json:"responding"`
	Desired         *string    `json:"desired"`
	Version         *string    `json:"version"`
	HeartbeatAt     *time.Time `json:"heartbeat_at"`
	Runbooks        *int       `json:"runbooks"`
	EventsChangedAt *time.Time `json:"events_changed_at"`
}

// Next is one schedule's next time.
type Next struct {
	Schedule string    `json:"schedule"`
	At       time.Time `json:"at"`
}

// Held is what is held of one runbook's calls.
type Held struct {
	Runbook string `json:"runbook"`
	Reason  string `json:"reason"`
	Starts  int    `json:"starts"`
	Calls   int    `json:"calls"`
}

// Conditions are what holds now.
type Conditions struct {
	// Known is false when the worker's own cannot be told: it does not
	// answer, or is of a version before them. Items then has only what the
	// files tell without it.
	Known     bool        `json:"known"`
	Truncated bool        `json:"truncated"`
	Items     []Condition `json:"items"`
}

// Condition is one of them.
type Condition struct {
	Code    string         `json:"code"`
	Level   string         `json:"level"`
	Subject *Subject       `json:"subject"`
	Values  *worker.Values `json:"values"`
	Detail  *Foreign       `json:"detail"`
	Since   *time.Time     `json:"since"`
}

// Subject is what it is about.
type Subject struct {
	Kind string  `json:"kind"`
	Name *string `json:"name"`
}

// Today are the day's counts against its limits.
type Today struct {
	Tokens      Count `json:"tokens"`
	Runs        Count `json:"runs"`
	Evaluations Count `json:"evaluations"`
}

// Count is one of them: used is null when it could not be read, max when
// the worker did not tell the limit.
type Count struct {
	Used *int64 `json:"used"`
	Max  *int64 `json:"max"`
}

// Running is the run under way.
type Running struct {
	RunID      string     `json:"run_id"`
	Runbook    string     `json:"runbook"`
	Kind       string     `json:"kind"`
	EntryID    *string    `json:"entry_id"`
	StartedAt  *time.Time `json:"started_at"`
	Tokens     *int64     `json:"tokens"`
	Cap        *int64     `json:"cap"`
	ModelCalls *int64     `json:"model_calls"`
	// ToolCalls are its calls, null for an evaluation, which has no tools.
	ToolCalls *worker.ToolCalls `json:"tool_calls"`
}

// Ledger is what the ledger holds.
type Ledger struct {
	Counts     map[string]int `json:"counts"`
	WaitingFor map[string]int `json:"waiting_for"`
	Unreadable int            `json:"unreadable"`
	// Changed is the ledger's mark now, Counted the one the counts were
	// made at: only their being the same means anything.
	Changed *string `json:"changed"`
	Counted *string `json:"counted"`
}

// processWords are the words of worker.Process.
var processWords = map[worker.Process]string{
	worker.ProcUnknown: "unknown", worker.ProcByHand: "by_hand", worker.ProcNotRegistered: "not_registered",
	worker.ProcRunning: "running", worker.ProcStarting: "starting", worker.ProcNotResponding: "not_responding",
	worker.ProcStopped: "stopped", worker.ProcNotRunning: "not_running",
}

// StatusInput is what has been read for a Status.
type StatusInput struct {
	Head                Head
	View                worker.View
	Tokens, Runs, Evals worker.DayView
	Running             *worker.RunningRun
	// Mark is the ledger's mark now. Counted are the counts to give: the
	// worker's own, or read here when it told none; nil with LedgerError
	// when neither could be.
	Mark        string
	Counted     *worker.LedgerCounts
	LedgerError string
}

// MakeStatus makes the answer.
func MakeStatus(in StatusInput) Status {
	v, hb := in.View, in.View.Heartbeat
	s := Status{Head: in.Head, Worker: Worker{Process: processWords[v.Process], Responding: v.Responding},
		Conditions: Conditions{Known: v.ConditionsKnown(), Items: []Condition{}},
		Today:      Today{Tokens: count(in.Tokens), Runs: count(in.Runs), Evaluations: count(in.Evals)}}
	if v.Desired.Readable {
		s.Worker.Desired = &v.Desired.State
	}
	if v.Current {
		s.Worker.Version, s.Worker.HeartbeatAt = ident(hb.Version), instant(hb.At)
	}
	if v.Responding {
		s.Worker.Runbooks, s.Worker.EventsChangedAt = hb.Runbooks, instant(hb.EventsChangedAt)
		s.Next = []Next{}
		for name, at := range hb.Next {
			if ident(name) != nil {
				s.Next = append(s.Next, Next{Schedule: name, At: at})
			}
		}
		slices.SortFunc(s.Next, func(a, b Next) int {
			if c := a.At.Compare(b.At); c != 0 {
				return c
			}
			if a.Schedule < b.Schedule {
				return -1
			}
			return 1
		})
		if l := hb.Limits; l != nil {
			s.Today.Tokens.Max, s.Today.Runs.Max, s.Today.Evaluations.Max = &l.Tokens, &l.Runs, &l.Evaluations
		}
	}
	if s.Conditions.Known {
		s.Conditions.Truncated = hb.ConditionsTruncated
		s.Held = []Held{}
		for _, h := range hb.HeldCalls {
			if runbook.ValidName(h.Runbook) {
				s.Held = append(s.Held, Held(h))
			}
		}
	}
	conds := v.Conditions()
	if in.LedgerError != "" && !slices.ContainsFunc(conds, func(c worker.Condition) bool { return c.Code == worker.CondLedgerUnreadable }) {
		conds = append(conds, worker.LedgerUnreadable(in.LedgerError))
	}
	for _, c := range conds {
		s.Conditions.Items = append(s.Conditions.Items, makeCondition(c))
	}
	if r := in.Running; r != nil && runbook.ValidName(r.Runbook) {
		s.Running = &Running{RunID: r.RunID, Runbook: r.Runbook, Kind: r.Kind, EntryID: entryID(r.EntryID), StartedAt: instant(r.StartedAt), ToolCalls: r.Calls}
		if u := r.Usage; u != nil {
			s.Running.Tokens, s.Running.ModelCalls = &u.Tokens, &u.Calls
			// The run can write its usage file: a cap no run has is not given.
			if u.Cap >= 0 {
				s.Running.Cap = &u.Cap
			}
		}
	}
	if c := in.Counted; c != nil {
		s.Ledger = &Ledger{Counts: c.Counts, WaitingFor: c.WaitingFor, Unreadable: c.Unreadable, Changed: &in.Mark, Counted: &c.Counted}
	}
	return s
}

func count(v worker.DayView) Count {
	if v.Unreadable {
		return Count{}
	}
	return Count{Used: &v.N}
}

func makeCondition(c worker.Condition) Condition {
	out := Condition{Code: c.Code, Level: c.Level, Values: c.Values, Since: instant(c.Since),
		Detail: foreign(worker.CutText(c.Detail, worker.ShortDetail), FromError)}
	if c.Subject != nil {
		out.Subject = &Subject{Kind: c.Subject.Kind}
		switch c.Subject.Kind {
		case worker.SubjectRunbook:
			out.Subject.Name = runbookName(c.Subject.Name)
		case worker.SubjectEntry:
			out.Subject.Name = entryID(c.Subject.Name)
		default:
			out.Subject.Name = ident(c.Subject.Name)
		}
	}
	return out
}
