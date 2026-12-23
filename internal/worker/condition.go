package worker

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// A condition is something that holds now about the worker, as a code and
// values; the sentence `nagent worker status` prints is made from it
// (design §31.3, nagent ADR-0010). The codes, the levels and the names of
// the values are promised to programs that read `status --json`: add to
// them freely, but removing one or changing its meaning raises
// workerview.Schema.

// The levels of a condition.
const (
	LevelProblem = "problem" // the operator has to fix it
	LevelWaiting = "waiting" // it waits for a person's judgment
	LevelInfo    = "info"    // told, nothing more
)

// The codes of the conditions.
const (
	CondBreakerTripped         = "breaker_tripped"
	CondBreakerUnreadable      = "breaker_unreadable"
	CondFailuresInARow         = "failures_in_a_row"
	CondRunbookUnconfirmed     = "runbook_unconfirmed"
	CondConfirmationsUnread    = "confirmations_unreadable"
	CondRunbookHeld            = "runbook_held"
	CondRunbookNeverStarts     = "runbook_never_starts"
	CondLimitReached           = "limit_reached"
	CondCountUnreadable        = "count_unreadable"
	CondTasksWaitForNextDay    = "tasks_wait_for_next_day"
	CondRunsWithoutUsage       = "runs_without_usage"
	CondNoRunbookSet           = "no_runbook_set"
	CondNoRunbooks             = "no_runbooks"
	CondSetNotInUse            = "set_not_in_use"
	CondReloadFailed           = "reload_failed"
	CondScheduleNotKept        = "schedule_not_kept"
	CondScheduleStateRestarted = "schedule_state_restarted"
	CondScheduleStateNotSaved  = "schedule_state_not_saved"
	CondClockBehind            = "clock_behind"
	CondDesiredUnreadable      = "desired_unreadable"
	CondBinaryMissing          = "binary_missing"
	CondRestartPending         = "restart_pending"
	CondRestartNeeded          = "restart_needed"
	CondConfigurationNotLoaded = "configuration_not_loaded"
	CondTelemetry              = "telemetry"
	CondNotifyRestarted        = "notifications_record_restarted"
	CondNotifyNotSent          = "notifications_not_sent"
	CondNotifyHeld             = "notifications_held"
	CondEvaluating             = "evaluating"
	CondEvaluationsWaiting     = "evaluations_waiting"
	CondEvaluationsRetrying    = "evaluations_retrying"
	CondEntriesNotEvaluated    = "entries_not_evaluated"
	CondEvaluationHeld         = "evaluation_held"
	CondEvaluationNotStarted   = "evaluation_not_started"
	CondOperatorReviewOff      = "operator_review_off"
	CondInputsUndone           = "inputs_undone"
	CondLedgerUnreadable       = "ledger_unreadable"
)

// conditionLevels is every code and its level: a condition is made only
// through newCondition, which knows no other.
var conditionLevels = map[string]string{
	CondBreakerTripped: LevelProblem, CondBreakerUnreadable: LevelProblem, CondFailuresInARow: LevelInfo,
	CondRunbookUnconfirmed: LevelWaiting, CondConfirmationsUnread: LevelProblem, CondRunbookHeld: LevelProblem,
	CondRunbookNeverStarts: LevelProblem, CondLimitReached: LevelProblem, CondCountUnreadable: LevelProblem,
	CondTasksWaitForNextDay: LevelInfo, CondRunsWithoutUsage: LevelInfo, CondNoRunbookSet: LevelInfo,
	CondNoRunbooks: LevelInfo, CondSetNotInUse: LevelProblem, CondReloadFailed: LevelProblem,
	CondScheduleNotKept: LevelProblem, CondScheduleStateRestarted: LevelInfo, CondScheduleStateNotSaved: LevelProblem,
	CondClockBehind: LevelProblem, CondDesiredUnreadable: LevelProblem, CondBinaryMissing: LevelProblem,
	CondRestartPending: LevelInfo, CondRestartNeeded: LevelWaiting, CondConfigurationNotLoaded: LevelProblem,
	// What happened and is over is not a problem: whether it still goes
	// on is not known (design §31.3).
	CondTelemetry: LevelInfo, CondNotifyRestarted: LevelInfo, CondNotifyNotSent: LevelInfo, CondNotifyHeld: LevelInfo,
	CondEvaluating: LevelInfo, CondEvaluationsWaiting: LevelInfo, CondEvaluationsRetrying: LevelInfo,
	CondEntriesNotEvaluated: LevelWaiting, CondEvaluationHeld: LevelProblem, CondEvaluationNotStarted: LevelProblem,
	CondOperatorReviewOff: LevelInfo, CondInputsUndone: LevelProblem, CondLedgerUnreadable: LevelProblem,
}

// ConditionCodes lists every code, sorted.
func ConditionCodes() []string { return sortedNames(conditionLevels) }

// The kinds of a condition's subject.
const (
	SubjectRunbook  = "runbook"
	SubjectEntry    = "entry"
	SubjectLimit    = "limit"
	SubjectSchedule = "schedule"
)

// The day's limits, as subjects of a condition.
const (
	LimitTokens      = "tokens"
	LimitRuns        = "runs"
	LimitEvaluations = "evaluations"
)

// The values of Why and Blocks and For.
const (
	BlocksRuns      = "runs"
	BlocksApprovals = "approvals"

	HeldModelSet = "model_set"
	HeldMCP      = "mcp"

	EvalHeldPerspectives = "perspectives"
	EvalHeldModelSet     = "model_set"
	EvalHeldOther        = "other"

	RestartForVersion       = "version"
	RestartForConfiguration = "configuration"
)

// Subject is what a condition is about; nil when it is the whole worker.
type Subject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Values are a condition's values. Which of them a code carries is fixed
// (design §31.3).
type Values struct {
	Count        *int64   `json:"count,omitempty"`
	Limit        *int64   `json:"limit,omitempty"`
	Used         *int64   `json:"used,omitempty"`
	Max          *int64   `json:"max,omitempty"`
	TokensLeft   *int64   `json:"tokens_left,omitempty"`
	TokensPerRun *int64   `json:"tokens_per_run,omitempty"`
	DailyTokens  *int64   `json:"daily_tokens,omitempty"`
	Queued       *int64   `json:"queued,omitempty"`
	Seconds      *int64   `json:"seconds,omitempty"`
	First        string   `json:"first,omitempty"`
	Runbook      string   `json:"runbook,omitempty"`
	Blocks       string   `json:"blocks,omitempty"`
	Why          string   `json:"why,omitempty"`
	For          string   `json:"for,omitempty"`
	Changed      []string `json:"changed,omitempty"`
	Failures     []Strike `json:"failures,omitempty"`
}

// Condition is one of them.
type Condition struct {
	Code    string   `json:"code"`
	Level   string   `json:"level"`
	Subject *Subject `json:"subject,omitempty"`
	Values  *Values  `json:"values,omitempty"`
	// Detail is what no code can say, an error's text mostly. It can hold
	// text from outside, so a reader is given it marked as such.
	Detail string `json:"detail,omitempty"`
	// Since is when the worker noticed it (design §31.4).
	Since time.Time `json:"since,omitzero"`
}

func num[T ~int | ~int64](n T) *int64 { v := int64(n); return &v }

func val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// newCondition makes a condition of a known code. One not in the table is
// a defect of nagent's own, found by the tests.
func newCondition(code string) Condition {
	level, ok := conditionLevels[code]
	if !ok {
		panic("worker: the condition " + code + " is not in the table")
	}
	return Condition{Code: code, Level: level}
}

func (c Condition) on(kind, name string) Condition {
	c.Subject = &Subject{Kind: kind, Name: name}
	return c
}

func (c Condition) with(v Values) Condition { c.Values = &v; return c }

func (c Condition) saying(detail string) Condition { c.Detail = detail; return c }

func (c Condition) name() string {
	if c.Subject == nil {
		return ""
	}
	return c.Subject.Name
}

// key names the condition for Since: its code and what it is about. What
// telemetry says is told apart by its words, since one failure is not the
// next (design §31.4).
func (c Condition) key() string {
	k := c.Code
	if c.Subject != nil {
		k += "\x00" + c.Subject.Kind + "\x00" + c.Subject.Name
	}
	if c.Code == CondTelemetry {
		k += "\x00" + c.Detail
	}
	return k
}

// Text is the sentence of a condition, "" for one said elsewhere in
// status.
func (c Condition) Text() string {
	v := Values{}
	if c.Values != nil {
		v = *c.Values
	}
	n := c.name()
	switch c.Code {
	case CondBreakerUnreadable:
		return "the breaker's record (" + breakerFile + ") could not be read; the worker holds as if it tripped: `nagent worker resume` clears it"
	case CondBreakerTripped:
		return fmt.Sprintf("the breaker tripped on %s after %d failures in a row; nothing starts: `nagent worker status` shows them, `nagent worker resume` clears it", n, val(v.Limit))
	case CondFailuresInARow:
		return fmt.Sprintf("%s: failures in a row %d/%d", n, val(v.Count), val(v.Limit))
	case CondRunbookUnconfirmed:
		what := "is held until confirmed as it is"
		if v.Blocks == BlocksApprovals {
			what = "is unconfirmed, so its tasks cannot be approved until it is confirmed as it is"
		}
		return "the runbook " + n + " " + what + ": `nagent worker runbooks confirm " + n + "`, or /runbook confirm in a session"
	case CondConfirmationsUnread, CondConfigurationNotLoaded, CondTelemetry, CondDesiredUnreadable:
		return c.Detail
	case CondRunbookHeld:
		return "the runbook " + n + " is held: its model set is gone or sends data elsewhere than when the set was loaded, and the set did not reload — fix the configuration or the runbook, then `nagent worker reload`"
	case CondRunbookNeverStarts:
		s := fmt.Sprintf("the runbook %s's tasks never start: its tokens_per_run (%d) is more than the set's daily_tokens (%d) — lower its tokens_per_run, or raise daily_tokens (/runbook budget, or [budget] in set.toml)",
			n, val(v.TokensPerRun), val(v.DailyTokens))
		if val(v.Queued) > 0 {
			s += fmt.Sprintf("; %d task(s) are queued for it (the first is %s)", val(v.Queued), v.First)
		}
		return s
	case CondLimitReached:
		switch n {
		case LimitTokens:
			return fmt.Sprintf("the day's %d tokens (set.toml [budget].daily_tokens) are used; nothing starts until midnight", val(v.Used))
		case LimitRuns:
			return fmt.Sprintf("the day's %d runs (set.toml [budget].daily_runs) are used; nothing starts until midnight", val(v.Used))
		case LimitEvaluations:
			return fmt.Sprintf("the day's %d evaluations (set.toml [budget].daily_intake) are used; entries wait at review until midnight", val(v.Used))
		}
	case CondCountUnreadable:
		switch n {
		case LimitTokens:
			return "the day's count of tokens (" + tokensTodayFile + ") could not be read; it is taken as used up, and nothing starts until midnight"
		case LimitRuns:
			return "the day's count of runs (" + runsTodayFile + ") could not be read; it is taken as used up, and nothing starts until midnight"
		case LimitEvaluations:
			return "the day's count of evaluations (" + intakeTodayFile + ") could not be read; it is taken as used up, and entries wait at review until midnight"
		}
	case CondTasksWaitForNextDay:
		return fmt.Sprintf("%d queued task(s) wait for the next day: %d tokens are left today, less than their runbook's tokens_per_run (the first is %s)", val(v.Count), val(v.TokensLeft), v.First)
	case CondRunsWithoutUsage:
		return fmt.Sprintf("%d run(s) since the worker started left no usage record and were counted as 0 tokens", val(v.Count))
	case CondNoRunbookSet, CondSetNotInUse:
		return "the runbook set is not in use, so nothing starts: " + c.Detail
	case CondNoRunbooks:
		return "" // status's own line of the set says it
	case CondReloadFailed:
		return "the runbook set did not reload, the previous one stays: " + c.Detail
	case CondScheduleNotKept:
		return "not kept: " + c.Detail
	case CondScheduleStateRestarted:
		return "the schedule state could not be read and was started afresh: " + c.Detail
	case CondScheduleStateNotSaved:
		return "the schedule state could not be saved: " + c.Detail
	case CondClockBehind:
		return fmt.Sprintf("the clock is %s behind the time the schedules last reached; they wait for it, so nothing fires twice", (time.Duration(val(v.Seconds)) * time.Second).Round(time.Minute))
	case CondBinaryMissing:
		return "the nagent binary at " + c.Detail + " is missing; the worker keeps running"
	case CondRestartPending:
		if v.For == RestartForConfiguration {
			return "the configuration loads now; the worker restarts on it once running work ends"
		}
		return "a new version of nagent is installed; the worker restarts on it once running work ends"
	case CondRestartNeeded:
		return loadsNowByHand
	case CondNotifyRestarted:
		return "the notifications' record (" + notifyFile + ") could not be read and was started afresh"
	case CondNotifyNotSent:
		return fmt.Sprintf("%d notification(s) could not be sent", val(v.Count))
	case CondNotifyHeld:
		return fmt.Sprintf("%d notification(s) are held to go out together", val(v.Count))
	case CondEvaluating:
		return "evaluating " + n + " at intake (" + v.Runbook + ")"
	case CondEvaluationsRetrying:
		return fmt.Sprintf("%d entr(ies) wait to be evaluated again after an evaluator did not answer", val(v.Count))
	case CondEvaluationsWaiting:
		return fmt.Sprintf("%d entr(ies) wait for the evaluation at intake; today %d of %d evaluations (set.toml [budget].daily_intake)", val(v.Count), val(v.Used), val(v.Max))
	case CondEntriesNotEvaluated:
		return fmt.Sprintf("%d entr(ies) at review are not evaluated now: `nagent worker ledger` says why", val(v.Count))
	case CondEvaluationHeld:
		switch v.Why {
		case EvalHeldPerspectives:
			return "the evaluation at intake is held: the runbook set has not the five default perspectives"
		case EvalHeldModelSet:
			return "the evaluation at intake is held: a perspective's model set is gone or sends data elsewhere than when the set was loaded, and the set did not reload — fix the configuration or set.toml, then `nagent worker reload`"
		}
		return "the evaluation at intake is held: " + c.Detail + " — fix it, then `nagent worker reload`"
	case CondEvaluationNotStarted:
		return "an evaluation child for " + n + " did not start; it is tried again in a few minutes"
	case CondOperatorReviewOff:
		return "the operator's review after the evaluators is off (set.toml [intake] operator_review): an entry they pass enters the queue"
	case CondInputsUndone:
		return "" // status's own line of the calls says it
	case CondLedgerUnreadable:
		return "the ledger could not be read, so its counts are not known: " + c.Detail
	}
	// Of a newer worker than this command.
	return strings.Join(strings.Fields(c.Code+" "+n+" "+c.Detail), " ")
}

// setConditions are the codes judged against the runbook set in use: on
// a tick that did not judge them (Step's judged is false) the last ones
// stay, with their Since (design §31.4).
var setConditions = map[string]bool{
	CondRunbookUnconfirmed: true, CondConfirmationsUnread: true, CondRunbookHeld: true, CondRunbookNeverStarts: true,
	CondLimitReached: true, CondCountUnreadable: true, CondTasksWaitForNextDay: true, CondRunsWithoutUsage: true,
	CondNoRunbooks: true, CondEvaluating: true, CondEvaluationsWaiting: true, CondEvaluationsRetrying: true,
	CondEntriesNotEvaluated: true, CondEvaluationHeld: true, CondEvaluationNotStarted: true, CondOperatorReviewOff: true,
}

// sinceTracker gives each condition the time it was first noticed, across
// a restart too.
type sinceTracker struct {
	seen map[string]time.Time
	// left are the previous worker's, by whether the set decides them:
	// each group is taken over on the first tick that judges it.
	leftSet, leftOther map[string]time.Time
	// last are the set's conditions as last judged.
	last []Condition
}

func newSinceTracker(prev []Condition) *sinceTracker {
	s := &sinceTracker{seen: map[string]time.Time{}, leftSet: map[string]time.Time{}, leftOther: map[string]time.Time{}}
	for _, c := range prev {
		if c.Since.IsZero() {
			continue
		}
		if setConditions[c.Code] {
			s.leftSet[c.key()] = c.Since
		} else {
			s.leftOther[c.key()] = c.Since
		}
	}
	return s
}

// tick takes the conditions of one tick and returns them with Since set.
// judged says whether the set's conditions were judged on it.
func (s *sinceTracker) tick(now time.Time, conds []Condition, judged bool) []Condition {
	if !judged {
		conds = append(slices.DeleteFunc(conds, func(c Condition) bool { return setConditions[c.Code] }), s.last...)
	}
	next := map[string]time.Time{}
	out := make([]Condition, 0, len(conds))
	for _, c := range conds {
		k := c.key()
		left := s.leftOther
		if setConditions[c.Code] {
			left = s.leftSet
		}
		switch {
		case !c.Since.IsZero():
		case !s.seen[k].IsZero():
			c.Since = s.seen[k]
		case !left[k].IsZero():
			c.Since = left[k]
		default:
			c.Since = now.UTC()
		}
		next[k] = c.Since
		out = append(out, c)
	}
	s.seen, s.leftOther = next, nil
	if judged {
		s.leftSet = nil
		s.last = nil
		for _, c := range out {
			if setConditions[c.Code] {
				s.last = append(s.last, c)
			}
		}
	}
	return out
}

// Bounds of the conditions in a heartbeat, which a reader takes up to
// stateCap of (design §31.4).
const (
	maxConditions      = 500
	maxConditionDetail = 32 << 10
	// ShortDetail is where a detail is cut for a program that reads
	// status --json, and in a heartbeat that would pass its bound.
	ShortDetail = 500
)

// CutText cuts s to at most n bytes at a character's edge.
func CutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

func boundConditions(in []Condition) (out []Condition, truncated bool) {
	if len(in) > maxConditions {
		in, truncated = in[:maxConditions], true
	}
	total := 0
	for _, c := range in {
		total += min(len(c.Detail), maxConditionDetail)
	}
	limit := maxConditionDetail
	if total > stateCap/4 {
		limit = ShortDetail
	}
	out = make([]Condition, 0, len(in))
	for _, c := range in {
		c.Detail = CutText(c.Detail, limit)
		out = append(out, c)
	}
	return out, truncated
}
