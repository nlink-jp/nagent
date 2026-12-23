package workerview

import (
	"fmt"
	"slices"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

// MaxFinishedListed bounds the finished entries a list gives of each of
// the two groups (design §31.6).
const MaxFinishedListed = 200

// LedgerList answers `nagent worker ledger --json`.
type LedgerList struct {
	Head
	Changed *string        `json:"changed"`
	Counts  map[string]int `json:"counts"`
	// Unreadable are the entries that do not read, in no list.
	Unreadable int `json:"unreadable"`
	// Omitted are, per state, the finished entries left out.
	Omitted map[string]int `json:"omitted"`
	Entries []Entry        `json:"entries"`
	// RunbookError says the runbook set could not be read, so whom an
	// entry waits for is not known.
	RunbookError *Foreign `json:"runbook_error"`
}

// Entry is one of the ledger's.
type Entry struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Runbook *string  `json:"runbook"`
	Title   *Foreign `json:"title"`
	// FoundBy is what a discovery gave as the task's origin.
	FoundBy *Foreign `json:"found_by"`
	// Trigger is what put in an entry no discovery found: time or
	// external. Tag is the tag its caller gave, while the call is kept.
	Trigger     *string    `json:"trigger"`
	Tag         *string    `json:"tag"`
	LastReason  *string    `json:"last_reason"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"max_attempts"`
	IngestedAt  time.Time  `json:"ingested_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	// FailureID names one failure with no try left: the same on every
	// read, another after a retry that fails again.
	FailureID       *string `json:"failure_id"`
	Overrulable     bool    `json:"overrulable"`
	CancelRequested bool    `json:"cancel_requested"`
	// Returned says it came back to review from the queue or a run.
	Returned bool `json:"returned"`
	// WaitingFor is whom an entry at review waits for, and Why the code of
	// why when that is the operator.
	WaitingFor *string `json:"waiting_for"`
	Why        *string `json:"why"`
}

// LedgerInput is what has been read for a list or an entry.
type LedgerInput struct {
	Head Head
	Mark string
	All  []ledger.Entry
	Bad  int
	// Set is the runbook set on disk, nil with SetError when it did not
	// load.
	Set      *runbook.Set
	SetError string
	// Held are the runbooks the worker holds for their model set.
	Held map[string]bool
	// Tag gives the tag of the call that put an entry in, "" for none.
	Tag func(ledger.Entry) string
}

// Overrulable says whether an entry was rejected by the evaluators at
// intake, which the operator may overturn (design §15.5, I6).
func Overrulable(e ledger.Entry) bool {
	return e.State == ledger.Rejected && (e.LastReason == ledger.ReasonIntakeRejected || e.LastReason == ledger.ReasonEvaluatorUnavailable)
}

// MakeLedgerList makes the list: every unfinished entry, and of the
// finished ones the latest failures and evaluators' rejections, and the
// latest others. With state, every entry of that state.
func MakeLedgerList(in LedgerInput, state string) LedgerList {
	out := LedgerList{Head: in.Head, Changed: &in.Mark, Counts: worker.CountStates(in.All), Unreadable: in.Bad,
		Omitted: map[string]int{}, Entries: []Entry{}, RunbookError: foreign(in.SetError, FromError)}
	var open, wrong, other []ledger.Entry
	for _, e := range in.All {
		switch {
		case state != "":
			if e.State == state {
				open = append(open, e)
			}
		case !e.Terminal():
			open = append(open, e)
		case e.State == ledger.Failed || Overrulable(e):
			wrong = append(wrong, e)
		default:
			other = append(other, e)
		}
	}
	latest := func(es []ledger.Entry) []ledger.Entry {
		slices.SortStableFunc(es, func(a, b ledger.Entry) int { return b.Finished.Compare(a.Finished) })
		if len(es) <= MaxFinishedListed {
			return es
		}
		for _, e := range es[MaxFinishedListed:] {
			out.Omitted[e.State]++
		}
		return es[:MaxFinishedListed]
	}
	for _, e := range slices.Concat(open, latest(wrong), latest(other)) {
		out.Entries = append(out.Entries, makeEntry(in, e))
	}
	return out
}

func makeEntry(in LedgerInput, e ledger.Entry) Entry {
	out := Entry{ID: e.ID, State: e.State, Runbook: runbookName(e.Runbook), Title: foreign(e.Title, FromTask), LastReason: ident(e.LastReason),
		Attempts: e.Attempts, MaxAttempts: e.MaxAttempts, IngestedAt: e.Ingested, FinishedAt: instant(e.Finished),
		Overrulable: Overrulable(e), CancelRequested: e.CancelRequested}
	if e.Timed {
		out.Trigger = ident(e.Source)
		if in.Tag != nil {
			if t := in.Tag(e); worker.SourceRE.MatchString(t) {
				out.Tag = &t
			}
		}
	} else {
		out.FoundBy = foreign(e.Source, FromTask)
	}
	if e.State == ledger.Failed && !e.Finished.IsZero() {
		id := fmt.Sprintf("%s.%d", e.ID, e.Finished.UnixNano())
		out.FailureID = &id
	}
	if e.State == ledger.Review {
		for i := len(e.History) - 1; i >= 0; i-- {
			if h := e.History[i]; h.To == ledger.Review {
				out.Returned = h.From != ""
				break
			}
		}
		if in.Set != nil {
			who, why := worker.WaitsFor(in.Set, e, func(n string) bool { return in.Held[n] }, in.Head.At)
			out.WaitingFor = &who
			out.Why = ident(why)
		}
	}
	return out
}

// LedgerShow answers `nagent worker ledger show <id> --json`.
type LedgerShow struct {
	Head
	Entry LedgerEntry `json:"entry"`
}

// LedgerEntry is one entry in full.
type LedgerEntry struct {
	Entry
	Key    *Foreign           `json:"key"`
	Body   *Foreign           `json:"body"`
	Inputs map[string]Foreign `json:"inputs"`
	// History are its moves, oldest first; the oldest ones of a long
	// history are dropped.
	History     []Move       `json:"history"`
	Evaluations []Evaluation `json:"evaluations"`
	Runs        []Run        `json:"runs"`
	LastResult  *Result      `json:"last_result"`
	// RunbookNow is the runbook as it is on disk now, all of it from one
	// read; null when the set has none, or does not load (RunbookError).
	RunbookNow   *RunbookNow `json:"runbook_now"`
	RunbookError *Foreign    `json:"runbook_error"`
	// Unreadable names the fields that are null because their record did
	// not read, not because there is nothing.
	Unreadable []string `json:"unreadable"`
}

// Move is one transition.
type Move struct {
	At     time.Time `json:"at"`
	From   *string   `json:"from"`
	To     string    `json:"to"`
	Reason *string   `json:"reason"`
}

// Evaluation is one decision about the entry: the operator's, or an
// evaluator's at intake.
type Evaluation struct {
	At      time.Time `json:"at"`
	By      *string   `json:"by"`
	Verdict string    `json:"verdict"`
	Code    *string   `json:"code"`
	Reason  *Foreign  `json:"reason"`
	// Problem says why an evaluator gave no answer.
	Problem  *Foreign `json:"problem"`
	ModelSet *string  `json:"model_set"`
	Model    *string  `json:"model"`
	Try      int      `json:"try"`
}

// Run is one of its runs; the numbers are null once its record is gone.
type Run struct {
	RunID      string `json:"run_id"`
	Tokens     *int64 `json:"tokens"`
	ModelCalls *int64 `json:"model_calls"`
}

// Result is what the last run reported of itself.
type Result struct {
	Status  string   `json:"status"`
	Summary *Foreign `json:"summary"`
}

// RunbookNow is a runbook as it is on disk.
type RunbookNow struct {
	// Fingerprint is what `approve --expect` takes.
	Fingerprint string  `json:"fingerprint"`
	Confirmed   bool    `json:"confirmed"`
	Enabled     bool    `json:"enabled"`
	ModelSet    *string `json:"model_set"`
	Models      []Model `json:"models"`
	// Text is the runbook's whole file.
	Text Foreign `json:"text"`
}

// Model is where one use of a model sends its data.
type Model struct {
	Use      string  `json:"use"`
	Kind     string  `json:"kind"`
	Model    *string `json:"model"`
	Project  *string `json:"project"`
	Location *string `json:"location"`
	Bucket   *string `json:"bucket"`
	Origin   *string `json:"origin"`
}

// ShowInput is what has been read for one entry in full.
type ShowInput struct {
	LedgerInput
	Entry       ledger.Entry
	Body        string
	Inputs      map[string]string
	Evaluations []ledger.Decision
	Runs        []Run
	Result      *worker.Result
	// Unreadable names the fields whose record did not read.
	Unreadable []string
}

// MakeLedgerShow makes the answer.
func MakeLedgerShow(in ShowInput) LedgerShow {
	e := LedgerEntry{Entry: makeEntry(in.LedgerInput, in.Entry), Key: foreign(in.Entry.Key, FromTask), History: []Move{}, Runs: []Run{},
		RunbookError: foreign(in.SetError, FromError), Unreadable: append([]string{}, in.Unreadable...)}
	lost := func(field string) bool { return slices.Contains(in.Unreadable, field) }
	if in.Entry.Timed {
		// nagent's own, made from the time or the call.
		e.Key = nil
	}
	if !lost("body") {
		e.Body = &Foreign{Text: in.Body, From: FromTask}
	}
	if !lost("inputs") {
		e.Inputs = map[string]Foreign{}
		for k, v := range in.Inputs {
			e.Inputs[k] = Foreign{Text: v, From: FromCaller}
		}
	}
	for _, h := range in.Entry.History {
		e.History = append(e.History, Move{At: h.At, From: ident(h.From), To: h.To, Reason: ident(h.Reason)})
	}
	if !lost("evaluations") {
		e.Evaluations = []Evaluation{}
		for _, d := range in.Evaluations {
			e.Evaluations = append(e.Evaluations, makeEvaluation(d))
		}
	}
	e.Runs = append(e.Runs, in.Runs...)
	if r := in.Result; r != nil {
		e.LastResult = &Result{Status: r.Status, Summary: foreign(r.Summary, FromChild)}
	}
	if in.Set != nil {
		if rb, ok := in.Set.Find(in.Entry.Runbook); ok {
			e.RunbookNow = makeRunbookNow(in.Set, rb)
		}
	}
	return LedgerShow{Head: in.Head, Entry: e}
}

func makeEvaluation(d ledger.Decision) Evaluation {
	out := Evaluation{At: d.At, By: ident(d.Name), Verdict: d.Verdict, Code: ident(d.Code), Problem: foreign(d.Problem, FromError),
		ModelSet: ident(d.ModelSet), Model: ident(d.Model), Try: d.Try}
	if d.Verdict == "" {
		out.Verdict = "rejected"
		if d.Approved {
			out.Verdict = "approved"
		}
	}
	from := FromEvaluator
	if d.Name == "operator" {
		from = FromOperator
	}
	out.Reason = foreign(d.Reason, from)
	return out
}

func makeRunbookNow(set *runbook.Set, rb runbook.Runbook) *RunbookNow {
	out := &RunbookNow{Fingerprint: rb.Hash, Confirmed: set.IsConfirmed(rb), Enabled: !rb.Disabled, ModelSet: ident(rb.ModelSet),
		Models: []Model{}, Text: Foreign{Text: string(rb.Raw), From: FromRunbook}}
	for _, d := range rb.Dests {
		out.Models = append(out.Models, Model{Use: d.Use, Kind: d.Kind, Model: ident(d.Model), Project: ident(d.Project),
			Location: ident(d.Location), Bucket: ident(d.Bucket), Origin: ident(d.Origin)})
	}
	return out
}
