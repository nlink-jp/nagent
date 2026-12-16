package worker

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Exit codes of `nagent worker fire` (design §27.7): a contract scripts
// branch on, kept across versions. 1 is a mistake in the command, as
// elsewhere in nagent; 2 is not used, so as not to be read as the
// shell's usage error.
const (
	FireOK       = 0
	FireRefused  = 3
	FireFailed   = 4
	FireStopped  = 5
	FireNoAnswer = 6
)

// The caller's waits (design §27.4, §27.7).
const (
	fireAnswerWait   = 5 * time.Second
	fireAnswerPoll   = 250 * time.Millisecond
	fireWaitPoll     = time.Second
	fireReachEvery   = 5 * time.Second
	fireUnresponsive = 30 * time.Second
	// MaxFireTimeout bounds --timeout.
	MaxFireTimeout = 24 * time.Hour
)

// FireRequest is one `nagent worker fire`.
type FireRequest struct {
	Runbook string
	Source  string
	// Inputs are the values handed over, checked against the declaration.
	Inputs map[string]string
	// Wait follows the call to an end state; Timeout, with Wait, gives
	// up after that long (0 waits for as long as the worker responds).
	Wait    bool
	Timeout time.Duration
}

// FireResult is what the caller says and exits with.
type FireResult struct {
	Code  int
	ID    string
	State CallState
	Line  string
}

// reachable reports whether a worker is there to take a call (design
// §27.4, step 3): one launchd runs that responds or is just starting, or
// one run by hand that responds. Otherwise it says why.
func (c *Controller) reachable() (bool, string) {
	s := c.look()
	switch {
	case s.byHand:
		if c.responding(s) {
			return true, ""
		}
		return false, fmt.Sprintf("the worker run by hand (pid %d) does not respond — `nagent worker status`", s.holder.PID)
	case s.svcErr != nil:
		return false, fmt.Sprintf("launchd could not be asked about the worker: %v", s.svcErr)
	case !s.svc.Registered:
		return false, "the worker is not installed — `nagent worker install`"
	case s.svc.PID == 0:
		return false, "the worker is not running — `nagent worker resume`"
	case c.responding(s) || c.starting(s):
		return true, ""
	}
	return false, "the worker does not respond — `nagent worker status`"
}

// Fire hands a call to the worker and reports its answer, or with Wait
// where the call ended (design §27.4, §27.7). Only an error that is not
// the worker's answer is returned as an error.
func (c *Controller) Fire(req FireRequest) (FireResult, error) {
	if ok, why := c.reachable(); !ok {
		return FireResult{Code: FireRefused, Line: "not called: " + why}, nil
	}
	id, err := NewCallID()
	if err != nil {
		return FireResult{}, err
	}
	err = WriteCall(c.Dir, id, Call{Runbook: req.Runbook, Source: req.Source, At: c.now().UTC(), Inputs: req.Inputs})
	if errors.Is(err, ErrTooManyCalls) {
		return FireResult{Code: FireRefused, Line: fmt.Sprintf("not called: %d calls already wait for the worker (%s)", MaxPendingCalls, CallTooMany)}, nil
	}
	if err != nil {
		return FireResult{}, err
	}
	// The worker reads calls on its tick too: a signal that does not get
	// through only makes the answer a second later.
	c.Notify()
	st, ok := c.awaitAnswer(id, fireAnswerWait)
	if !ok {
		if WithdrawCall(c.Dir, id) {
			return FireResult{Code: FireRefused, ID: id,
				Line: fmt.Sprintf("call %s %s: the worker did not answer, and the call was taken back", id, req.Runbook)}, nil
		}
		// Taken while it was being taken back: the answer is on its way.
		if st, ok = c.awaitAnswer(id, fireAnswerWait); !ok {
			return FireResult{Code: FireNoAnswer, ID: id,
				Line: fmt.Sprintf("call %s %s: the worker took the call but did not answer", id, req.Runbook)}, nil
		}
	}
	if !req.Wait || st.Terminal() {
		return fireResult(st), nil
	}
	var deadline time.Time
	if req.Timeout > 0 {
		deadline = c.now().Add(req.Timeout)
	}
	seen, checked := c.now(), c.now()
	for {
		c.sleep(fireWaitPoll)
		if s, ok, _ := ReadCallState(c.Dir, id); ok {
			st = s
			if st.Terminal() {
				return fireResult(st), nil
			}
		}
		now := c.now()
		if !deadline.IsZero() && !now.Before(deadline) {
			r := fireResult(st)
			r.Code, r.Line = FireNoAnswer, r.Line+fmt.Sprintf("; still not ended after %s, and it goes on", req.Timeout)
			return r, nil
		}
		if now.Sub(checked) >= fireReachEvery {
			checked = now
			if ok, _ := c.reachable(); ok {
				seen = now
			} else if now.Sub(seen) >= fireUnresponsive {
				r := fireResult(st)
				r.Code, r.Line = FireNoAnswer, r.Line+"; the worker stopped responding"
				return r, nil
			}
		}
	}
}

// awaitAnswer waits up to wait for the worker's answer to a call.
func (c *Controller) awaitAnswer(id string, wait time.Duration) (CallState, bool) {
	deadline := c.now().Add(wait)
	for {
		if s, ok, _ := ReadCallState(c.Dir, id); ok {
			return s, true
		}
		if !c.now().Before(deadline) {
			return CallState{}, false
		}
		c.sleep(fireAnswerPoll)
	}
}

// fireResult is the exit code and the one line for a call's state:
// ids, the state and the reason's code only — never what the child
// answered (RFP I-Q6).
func fireResult(s CallState) FireResult {
	code := FireOK
	switch s.Status {
	case CallRefused:
		code = FireRefused
	case CallFailed:
		code = FireFailed
	case CallStopped, CallDropped:
		code = FireStopped
	}
	var b strings.Builder
	fmt.Fprintf(&b, "call %s %s: %s", s.ID, s.Runbook, s.Status)
	if s.Reason != "" {
		fmt.Fprintf(&b, " (%s)", s.Reason)
	}
	if s.RunID != "" {
		fmt.Fprintf(&b, ", run %s", s.RunID)
	}
	if s.EntryID != "" {
		fmt.Fprintf(&b, ", entry %s", s.EntryID)
	}
	return FireResult{Code: code, ID: s.ID, State: s, Line: b.String()}
}
