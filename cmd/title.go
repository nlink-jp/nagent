package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// sessionTitle holds the session's title (design §26.3): what it is,
// where it came from, and the state automatic titling keeps. It writes
// the title records to the transcript in use and tells the front end
// when the title changes.
//
// The generation guards /clear: automatic titling runs holding the
// generation it started in, and an answer that comes back after /clear
// has advanced it titles nothing and records nothing — the previous
// conversation's title must not land on the new session, nor its
// records in the new transcript.
type sessionTitle struct {
	mu     sync.Mutex
	text   string
	source string
	// tried is set once automatic titling has started in this session.
	tried bool
	// failed is the reason the last automatic titling gave no title.
	failed string
	gen    uint64
	parent context.Context
	genCtx context.Context
	cancel context.CancelFunc
	log    agent.SessionLog
	// onChange is the front end's: the footer and the window title.
	onChange func(title string)
	// announcing makes the announcements one at a time, each with the
	// title as it is when it runs: two changes at once (/title while an
	// automatic title lands) announced in the other order would leave the
	// window on the title that lost (independent verification, F4).
	announcing sync.Mutex
}

// attach sets the transcript the records go to.
func (t *sessionTitle) attach(log agent.SessionLog) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.log = log
}

// load takes the title a resumed transcript holds. Nothing is written:
// the record is already there.
func (t *sessionTitle) load(title string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text, t.source = title, ""
}

// bind starts the generations under parent and names who hears of a
// change. The front end calls it once it runs: automatic titling runs
// only after a turn, and a turn only under a front end.
func (t *sessionTitle) bind(parent context.Context, onChange func(string)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.parent, t.onChange = parent, onChange
	t.genCtx, t.cancel = context.WithCancel(parent)
}

// Get is the current title, "" for none.
func (t *sessionTitle) Get() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.text
}

// Set is a title by hand (/title, --title): checked, recorded, shown.
func (t *sessionTitle) Set(text, source string) (string, error) {
	title, err := session.CheckTitle(text)
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	t.text, t.source = title, source
	t.write(session.KindTitle, session.TitleRecord{Title: title, Source: source})
	t.mu.Unlock()
	t.announce()
	return title, nil
}

// begin starts automatic titling: when there is no title, it has not
// been tried in this session and a front end runs, it marks the try and
// returns the generation and its context.
func (t *sessionTitle) begin() (uint64, context.Context, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.text != "" || t.tried || t.genCtx == nil {
		return 0, nil, false
	}
	t.tried = true
	return t.gen, t.genCtx, true
}

// wanted says whether automatic titling would start now, without
// starting it: the turn's goroutine asks before it reads the history.
func (t *sessionTitle) wanted() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.text == "" && !t.tried && t.genCtx != nil
}

// SetAuto sets an automatic title, when gen is still the session's and
// no title came first (a title by hand is never overwritten). It reports
// whether it did.
func (t *sessionTitle) SetAuto(gen uint64, text string) bool {
	title := session.CutTitle(text, autoTitleRunes)
	if title == "" {
		return false
	}
	t.mu.Lock()
	if gen != t.gen || t.text != "" {
		t.mu.Unlock()
		return false
	}
	t.text, t.source, t.failed = title, session.TitleAuto, ""
	t.write(session.KindTitle, session.TitleRecord{Title: title, Source: session.TitleAuto})
	t.mu.Unlock()
	t.announce()
	return true
}

// fail records why automatic titling gave no title, when gen is still
// the session's. Not shown: /title says it.
func (t *sessionTitle) fail(gen uint64, reason string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if gen != t.gen {
		return
	}
	t.failed = reason
	t.write(session.KindTitleFailed, session.TitleFailedRecord{Reason: reason})
}

// record runs fn with the transcript in use (nil for none), when gen is still the
// session's: an automatic call's usage is recorded where its title would
// be, and not at all once /clear has moved on.
func (t *sessionTitle) record(gen uint64, fn func(log agent.SessionLog)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if gen != t.gen {
		return
	}
	fn(t.log) // nil when there is no transcript: the tally still counts
}

// Reset is /clear's, called only once a new transcript is open: the new
// session has no title, and automatic titling may try again in it. The
// previous generation's call is cancelled; the records go to log from
// here on.
func (t *sessionTitle) Reset(log agent.SessionLog) {
	t.mu.Lock()
	had := t.text != ""
	t.text, t.source, t.tried, t.failed = "", "", false, ""
	t.gen++
	t.log = log
	if t.cancel != nil {
		t.cancel()
		t.genCtx, t.cancel = context.WithCancel(t.parent)
	}
	t.mu.Unlock()
	if had {
		t.announce()
	}
}

// announce tells the front end the title as it is now. The caller does
// not hold mu.
func (t *sessionTitle) announce() {
	t.announcing.Lock()
	defer t.announcing.Unlock()
	t.mu.Lock()
	title, notify := t.text, t.onChange
	t.mu.Unlock()
	if notify != nil {
		notify(title)
	}
}

// write records to the transcript in use. The caller holds mu.
func (t *sessionTitle) write(kind string, data any) {
	if t.log != nil {
		_ = t.log.Log(kind, data)
	}
}

// autoTitleRunes is the longest automatic title (design §26.5).
const autoTitleRunes = 40

// The reasons automatic titling records (design §26.5).
const (
	titleFailedError   = "error"
	titleFailedEmpty   = "empty"
	titleFailedTimeout = "timeout"
)

// command answers /title: bare, the title (and why automatic titling
// gave none, if it did); with text, sets it.
func (t *sessionTitle) command(input string, msgs *uitext.Messages) (string, bool) {
	arg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "/title"))
	if arg == "" {
		t.mu.Lock()
		title, failed := t.text, t.failed
		t.mu.Unlock()
		var b strings.Builder
		if title == "" {
			b.WriteString(msgs.TitleNone)
		} else {
			fmt.Fprintf(&b, msgs.TitleNowFmt, title)
		}
		b.WriteString("\n")
		if title == "" && failed != "" {
			fmt.Fprintf(&b, msgs.TitleAutoFailedFmt+"\n", failedWords(failed, msgs))
		}
		return b.String(), false
	}
	title, err := t.Set(arg, session.TitleManual)
	switch {
	case errors.Is(err, session.ErrTitleEmpty):
		return msgs.TitleEmpty + "\n", true
	case errors.Is(err, session.ErrTitleTooLong):
		return fmt.Sprintf(msgs.TitleTooLongFmt, session.MaxTitleRunes) + "\n", true
	case err != nil:
		return err.Error() + "\n", true
	}
	return fmt.Sprintf(msgs.TitleSetFmt, title) + "\n", false
}

func failedWords(reason string, msgs *uitext.Messages) string {
	switch reason {
	case titleFailedTimeout:
		return msgs.TitleFailedTimeout
	case titleFailedEmpty:
		return msgs.TitleFailedEmpty
	}
	return msgs.TitleFailedError
}

// isTitleCommand reports whether input is /title, bare or with text.
func isTitleCommand(input string) bool {
	f := strings.Fields(input)
	return len(f) > 0 && f[0] == "/title"
}

// titleFlag resolves --title (design §26.4): refused with -p, and
// refused before anything starts when it tidies to nothing or is too
// long. "" means it was not given (emptyFlag refuses it given empty).
func titleFlag(title string, oneShot bool) (string, error) {
	if title == "" {
		return "", nil
	}
	if oneShot {
		return "", errors.New("--title names an interactive session; -p runs are not titled")
	}
	t, err := session.CheckTitle(title)
	switch {
	case errors.Is(err, session.ErrTitleEmpty):
		return "", errors.New("--title holds no text once its spaces and control characters are removed: give the title, or leave the flag out")
	case errors.Is(err, session.ErrTitleTooLong):
		return "", fmt.Errorf("--title is too long: at most %d characters", session.MaxTitleRunes)
	}
	return t, err
}
