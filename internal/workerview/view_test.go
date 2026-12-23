package workerview

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/worker"
)

var at = time.Date(2026, 12, 23, 10, 45, 2, 0, time.UTC)

const runID, entID = "20261223T104400Z-0a1b2c3d", "20261223T104100Z-4d5e6f70"

func n(i int64) *int64 { return &i }

// sampleStatus has every field and every code.
func sampleStatus() Status {
	books := 4
	var conds []worker.Condition
	for _, code := range worker.ConditionCodes() {
		conds = append(conds, worker.Condition{Code: code, Level: worker.LevelInfo, Since: at, Detail: "why",
			Subject: &worker.Subject{Kind: worker.SubjectRunbook, Name: "label"},
			Values: &worker.Values{Count: n(1), Limit: n(3), Used: n(1), Max: n(2), TokensLeft: n(1), TokensPerRun: n(1), DailyTokens: n(1), Queued: n(1), Seconds: n(1),
				First: entID, Runbook: "label", Blocks: "runs", Why: "changed", For: "version", Changed: []string{"tools"}, Failures: []worker.Strike{{At: at, RunID: runID, Reason: "exit_1", Denials: 1}}}})
	}
	hb := worker.Heartbeat{At: at, Version: "v0.20.0", Next: map[string]time.Time{"b": at, "a": at}, Conditions: conds, Runbooks: &books,
		Limits: &worker.Limits{Tokens: 500, Runs: 50, Evaluations: 200}, EventsChangedAt: at,
		HeldCalls: []worker.HeldCall{{Runbook: "label", Reason: "paused", Starts: 1, Calls: 2}}}
	return MakeStatus(StatusInput{Head: NewHead("v0.20.0", at),
		View:   worker.View{Process: worker.ProcRunning, Responding: true, Current: true, Desired: worker.Desired{State: worker.Running, Readable: true}, Heartbeat: hb},
		Tokens: worker.DayView{N: 120}, Runs: worker.DayView{N: 3}, Evals: worker.DayView{},
		Running: &worker.RunningRun{RunID: runID, Runbook: "label", Kind: "task", EntryID: entID, StartedAt: at, Calls: sampleCalls(), Usage: &worker.Usage{Tokens: 8, Cap: 100, Calls: 4}},
		Mark:    "3-1", Counted: &worker.LedgerCounts{Counts: worker.CountStates(nil), WaitingFor: map[string]int{"operator": 1, "evaluator": 0, "retry": 0}, Counted: "2-1"}})
}

func sampleCalls() *worker.ToolCalls {
	tool, ok := "read_file", "ok"
	return &worker.ToolCalls{Count: 1, Items: []worker.ToolCall{{Tool: &tool, StartedAt: &at, MS: n(79), Outcome: &ok}}}
}

func sampleSet() *runbook.Set {
	rb := runbook.Runbook{Name: "label", Hash: strings.Repeat("a", 64), Raw: []byte("+++\n+++\nDo.\n"), ModelSet: "default", Head: runbook.Head{Kind: runbook.KindTask},
		Dests: []runbook.UseDest{{Use: "main", Kind: "openai", Model: "m", Origin: "http://[::1]:1234", Project: "p", Location: "l", Bucket: "b"}}}
	return &runbook.Set{Runbooks: []runbook.Runbook{rb}, Confirmed: map[string]runbook.Confirmation{"label": {Fingerprint: rb.Hash}}}
}

func sampleEntries() []ledger.Entry {
	base := ledger.Entry{Runbook: "label", Source: "gh", Title: "t", Key: "k", Ingested: at, MaxAttempts: 2, Attempts: 1}
	review, failed, called := base, base, base
	review.ID, review.State = entID, ledger.Review
	review.History = []ledger.Transition{{At: at, To: ledger.Review}, {At: at, From: ledger.Running, To: ledger.Review, Reason: "model_set_changed"}}
	failed.ID, failed.State, failed.Finished, failed.LastReason = "20261223T104101Z-4d5e6f70", ledger.Failed, at, "exit_1"
	called.ID, called.State, called.Timed, called.Source = "20261223T104102Z-4d5e6f70", ledger.Queued, true, "external"
	return []ledger.Entry{review, failed, called}
}

func ledgerInput() LedgerInput {
	return LedgerInput{Head: NewHead("v0.20.0", at), Mark: "3-1", All: sampleEntries(), Set: sampleSet(), Tag: func(ledger.Entry) string { return "watcher" }}
}

func sampleList() LedgerList { return MakeLedgerList(ledgerInput(), "") }

func sampleShow() LedgerShow {
	in := ShowInput{LedgerInput: ledgerInput(), Entry: sampleEntries()[0], Body: "b\x1b[31m", Inputs: map[string]string{"issue": "12"},
		Evaluations: []ledger.Decision{{At: at, Name: "intake/injection", Verdict: "none", Code: "x", Reason: "r", Problem: "timeout", ModelSet: "default", Model: "m", Try: 1}},
		Runs:        []Run{{RunID: runID, Tokens: n(1), ModelCalls: n(2)}}, Result: &worker.Result{Status: "done", Summary: "s"}, Unreadable: []string{"x"}}
	in.SetError = "e"
	return MakeLedgerShow(in)
}

// shape lists every path of a JSON value with its type. An array's
// elements are one path, but conditions are told apart by code.
func shape(prefix string, v any, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		out[prefix] = "object"
		for k, c := range x {
			shape(prefix+"."+k, c, out)
		}
	case []any:
		out[prefix] = "array"
		for _, c := range x {
			p := prefix + "[]"
			if m, ok := c.(map[string]any); ok {
				if code, ok := m["code"].(string); ok && strings.HasSuffix(prefix, ".items") {
					p = prefix + "[" + code + "]"
				}
			}
			shape(p, c, out)
		}
	case nil:
		if out[prefix] == "" {
			out[prefix] = "null"
		}
	default:
		out[prefix] = fmt.Sprintf("%T", x)
	}
}

func shapeOf(t *testing.T, v any) map[string]string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal(b, &x); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	shape("", x, out)
	return out
}

// The shape is a promise (nagent ADR-0010): what the sample has stays, with
// its type. Adding is free; run with UPDATE_SHAPE=1 to put additions in.
func TestTheShapeKeepsItsPromise(t *testing.T) {
	for name, v := range map[string]any{"status": sampleStatus(), "ledger": sampleList(), "show": sampleShow()} {
		path, got := "testdata/"+name+".shape", shapeOf(t, v)
		if os.Getenv("UPDATE_SHAPE") != "" {
			var lines []string
			for k, typ := range got {
				lines = append(lines, k+" "+typ)
			}
			slices.Sort(lines)
			_ = os.MkdirAll("testdata", 0o755)
			if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for l := range strings.Lines(string(b)) {
			i := strings.LastIndex(l, " ")
			if k, typ := l[:i], strings.TrimSpace(l[i:]); got[k] != typ {
				t.Errorf("%s: %q was a %s and is now %q: a field taken away or of another type raises Schema (it is %d)", name, k, typ, got[k], Schema)
			}
		}
	}
}

// Text from outside is told by its shape: every plain string is a word of
// nagent's own or an identifier (design §31.7). A string field added has to
// be put in one of the two.
func TestStringsAreNagentsOwn(t *testing.T) {
	own := map[string]bool{"Head.Nagent": true, "Worker.Process": true, "Worker.Desired": true, "Worker.Version": true, "Next.Schedule": true,
		"Held.Runbook": true, "Held.Reason": true, "Condition.Code": true, "Condition.Level": true, "Subject.Kind": true, "Subject.Name": true,
		"Running.RunID": true, "Running.Runbook": true, "Running.Kind": true, "Running.EntryID": true, "ToolCall.Tool": true, "ToolCall.Outcome": true, "Ledger.Changed": true, "Ledger.Counted": true,
		"Values.First": true, "Values.Runbook": true, "Values.Blocks": true, "Values.Why": true, "Values.For": true, "Values.Changed": true, "Strike.RunID": true, "Strike.Reason": true,
		"LedgerList.Changed": true, "Entry.ID": true, "Entry.State": true, "Entry.Runbook": true, "Entry.Trigger": true, "Entry.Tag": true, "Entry.LastReason": true,
		"Entry.FailureID": true, "Entry.WaitingFor": true, "Entry.Why": true, "LedgerEntry.Unreadable": true, "Move.From": true, "Move.To": true, "Move.Reason": true,
		"Evaluation.By": true, "Evaluation.Verdict": true, "Evaluation.Code": true, "Evaluation.ModelSet": true, "Evaluation.Model": true, "Run.RunID": true, "Result.Status": true,
		"RunbookNow.Fingerprint": true, "RunbookNow.ModelSet": true, "Model.Use": true, "Model.Kind": true, "Model.Model": true, "Model.Project": true, "Model.Location": true,
		"Model.Bucket": true, "Model.Origin": true}
	seen := map[reflect.Type]bool{reflect.TypeFor[time.Time](): true, reflect.TypeFor[Foreign](): true}
	var walk func(t reflect.Type)
	walk = func(ty reflect.Type) {
		for ty.Kind() == reflect.Pointer || ty.Kind() == reflect.Slice || ty.Kind() == reflect.Map {
			ty = ty.Elem()
		}
		if ty.Kind() != reflect.Struct || seen[ty] {
			return
		}
		seen[ty] = true
		for i := range ty.NumField() {
			f := ty.Field(i)
			e := f.Type
			for e.Kind() == reflect.Pointer || e.Kind() == reflect.Slice {
				e = e.Elem()
			}
			if e.Kind() == reflect.String && !own[ty.Name()+"."+f.Name] {
				t.Errorf("%s.%s is a plain string", ty.Name(), f.Name)
			}
			walk(f.Type)
		}
	}
	for _, v := range []any{Status{}, LedgerList{}, LedgerShow{}} {
		walk(reflect.TypeOf(v))
	}
}

// What a worker that does not answer, an earlier process or an older
// version left is not given as what holds now (design §31.5).
func TestStatusKnowsWhenItDoesNotKnow(t *testing.T) {
	hb := worker.Heartbeat{At: at, Version: "v0.19.0", Notices: []string{"old"}, Conditions: []worker.Condition{{Code: "binary_missing"}}, Limits: &worker.Limits{}, Next: map[string]time.Time{"a": at}}
	old := hb
	old.Conditions = nil
	tripped := worker.BreakerState{TrippedBy: "label", TrippedAt: at}
	for name, v := range map[string]worker.View{
		"not answering":  {Process: worker.ProcNotResponding, Current: true, Heartbeat: hb, Breaker: tripped, Desired: worker.Desired{Problem: "x"}},
		"an earlier one": {Process: worker.ProcStarting, Heartbeat: hb, Breaker: tripped, Desired: worker.Desired{Problem: "x"}},
		"an older one":   {Process: worker.ProcRunning, Current: true, Responding: true, Heartbeat: old, Breaker: tripped, Desired: worker.Desired{Problem: "x"}},
	} {
		s := MakeStatus(StatusInput{Head: NewHead("v", at), View: v, Runs: worker.DayView{N: 9, Unreadable: true}, LedgerError: "gone"})
		var codes []string
		for _, c := range s.Conditions.Items {
			codes = append(codes, c.Code)
		}
		if s.Conditions.Known || !slices.Equal(codes, []string{"breaker_tripped", "desired_unreadable", "ledger_unreadable"}) || s.Held != nil || s.Worker.Desired != nil || s.Ledger != nil {
			t.Errorf("%s: %+v %q", name, s, codes)
		}
		if s.Today.Runs.Used != nil || (s.Today.Runs.Max != nil) != v.Responding {
			t.Errorf("%s: a count that did not read: %+v", name, s.Today)
		}
		if (s.Next != nil) != v.Responding || (s.Worker.Version != nil) != v.Current {
			t.Errorf("%s: %+v", name, s)
		}
	}
	// Never installed: nothing is wrong.
	s := MakeStatus(StatusInput{View: worker.View{Process: worker.ProcNotRegistered}, Counted: &worker.LedgerCounts{}})
	if len(s.Conditions.Items) != 0 || s.Worker.Process != "not_registered" {
		t.Fatalf("%+v", s)
	}
}

// Whom an entry at review waits for (design §31.6).
func TestWaitingFor(t *testing.T) {
	set := sampleSet()
	find := runbook.Runbook{Name: "find", Head: runbook.Head{Kind: runbook.KindDiscovery, Feeds: []string{"label"}}}
	idle := runbook.Runbook{Name: "other", Head: runbook.Head{Kind: runbook.KindDiscovery}}
	off := runbook.Runbook{Name: "off", Hash: "h", Disabled: true}
	new1 := runbook.Runbook{Name: "new", Hash: "h"}
	set.Runbooks = append(set.Runbooks, find, idle, off, new1)
	in := LedgerInput{Head: NewHead("v", at), Set: set}
	e := func(f func(*ledger.Entry)) ledger.Entry {
		x := ledger.Entry{ID: entID, State: ledger.Review, Runbook: "label", Discovery: "find", History: []ledger.Transition{{To: ledger.Review}}}
		f(&x)
		return x
	}
	check := func(name string, x ledger.Entry, who, why string) {
		t.Helper()
		got := makeEntry(in, x)
		w := ""
		if got.Why != nil {
			w = *got.Why
		}
		if got.WaitingFor == nil || *got.WaitingFor != who || w != why {
			t.Errorf("%s: %v %q", name, got.WaitingFor, w)
		}
	}
	check("evaluated next", e(func(*ledger.Entry) {}), "evaluator", "")
	check("tried", e(func(x *ledger.Entry) { x.Intake.Tries, x.Intake.Next = 1, at.Add(time.Minute) }), "retry", "")
	check("tried, due", e(func(x *ledger.Entry) { x.Intake.Tries, x.Intake.Next = 1, at }), "evaluator", "")
	check("passed, no review", e(func(x *ledger.Entry) { x.Intake.Passed = true }), "evaluator", "")
	check("gone", e(func(x *ledger.Entry) { x.Runbook = "x" }), "operator", "runbook_gone")
	check("disabled", e(func(x *ledger.Entry) { x.Runbook = "off" }), "operator", "runbook_disabled")
	check("unconfirmed", e(func(x *ledger.Entry) { x.Runbook = "new" }), "operator", "runbook_unconfirmed")
	check("by hand", e(func(x *ledger.Entry) { x.Discovery = "" }), "operator", "before_evaluation")
	check("discovery gone", e(func(x *ledger.Entry) { x.Discovery = "x" }), "operator", "discovery_gone")
	check("not fed", e(func(x *ledger.Entry) { x.Discovery = "other" }), "operator", "not_fed")
	check("returned", e(func(x *ledger.Entry) { x.Timed = true }), "operator", "returned")
	set.Decl.Intake.OperatorReview = true
	check("passed", e(func(x *ledger.Entry) { x.Intake.Passed = true }), "operator", "passed")
	in.Held = map[string]bool{"label": true}
	check("held", e(func(*ledger.Entry) {}), "operator", "model_set_held")
	in.Set = nil
	if got := makeEntry(in, e(func(*ledger.Entry) {})); got.WaitingFor != nil {
		t.Fatal("told without a set")
	}
}

func TestTheListKeepsFailuresApartFromTheRest(t *testing.T) {
	var all []ledger.Entry
	add := func(state, reason string, count int, old time.Duration) {
		for i := range count {
			all = append(all, ledger.Entry{ID: fmt.Sprintf("%s-%s-%d", state, reason, i), State: state, LastReason: reason, Finished: at.Add(-old - time.Duration(i)*time.Second)})
		}
	}
	add(ledger.Done, "", 300, 0)
	add(ledger.Failed, "exit_1", 150, 24*time.Hour)
	add(ledger.Rejected, ledger.ReasonIntakeRejected, 100, 48*time.Hour)
	add(ledger.Rejected, "rejected", 5, 0)
	add(ledger.Review, "", 3, 0)
	l := MakeLedgerList(LedgerInput{Head: NewHead("v", at), All: all}, "")
	if len(l.Entries) != 403 || l.Omitted[ledger.Rejected] != 50 || l.Omitted[ledger.Done] != 105 || l.Counts[ledger.Done] != 300 {
		t.Fatalf("%d %v", len(l.Entries), l.Omitted)
	}
	if l := MakeLedgerList(LedgerInput{All: all}, ledger.Done); len(l.Entries) != 300 || len(l.Omitted) != 0 {
		t.Fatalf("%d %v", len(l.Entries), l.Omitted)
	}
}

// A record that did not read is not an empty one.
func TestShowTellsUnreadableFromEmpty(t *testing.T) {
	in := ShowInput{Entry: sampleEntries()[0]}
	s := MakeLedgerShow(in)
	if s.Entry.Body == nil || s.Entry.Inputs == nil || s.Entry.Evaluations == nil || s.Entry.RunbookNow != nil {
		t.Fatalf("%+v", s.Entry)
	}
	in.Unreadable = []string{"body", "inputs", "evaluations"}
	if s = MakeLedgerShow(in); s.Entry.Body != nil || s.Entry.Inputs != nil || s.Entry.Evaluations != nil || len(s.Entry.Unreadable) != 3 {
		t.Fatalf("%+v", s.Entry)
	}
}

// A cap no run has comes from a rewritten file, and is not passed on.
func TestANegativeCapIsNotGiven(t *testing.T) {
	s := MakeStatus(StatusInput{Running: &worker.RunningRun{RunID: "r", Runbook: "tidy", Kind: "task", Usage: &worker.Usage{Tokens: 3, Cap: -5}}})
	if s.Running == nil || s.Running.Cap != nil || *s.Running.Tokens != 3 {
		t.Fatalf("%+v", s.Running)
	}
}
