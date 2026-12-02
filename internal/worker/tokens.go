package worker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// tokensTodayFile counts the day's tokens (design §16.2).
const tokensTodayFile = "tokens-today.json"

// tokensToday reads the day's tokens, failing closed (§16.2, J15).
func (d *RunbookDispatcher) tokensToday(now time.Time) dayCount {
	return readDayCount(filepath.Join(d.Dir, tokensTodayFile), "tokens", now)
}

// tokensLeft is what is left of the day's tokens as Step read them.
func (d *RunbookDispatcher) tokensLeft() int64 {
	return d.set.Decl.Budget.DailyTokens - d.tokens.N
}

// tokenCap is the cap of a child of rb's kind (design §16.2): a task's
// runbook's tokens_per_run, which it starts only when that much is left
// (Q16-5); idle and discovery the smaller of tokens_per_run and what is
// left (Q16-1), saying which set it.
func (d *RunbookDispatcher) tokenCap(rb runbook.Runbook) (int64, string) {
	// A task starts only when its whole run is left (fits), so its cap
	// is always its own.
	per, left := rb.Head.Budget.TokensPerRun, d.tokensLeft()
	if per <= left {
		return per, ReasonTokenCap
	}
	return left, ReasonDailyTokens
}

// fits says whether a queued entry's task may start on what is left of
// the day: a task is never cut by the day's remainder (Q16-5, J8). An
// entry whose runbook is gone fits, so that its settling runs.
func (d *RunbookDispatcher) fits(e ledger.Entry) bool {
	rb, ok := d.set.Find(e.Runbook)
	return !ok || rb.Head.Budget.TokensPerRun <= d.tokensLeft()
}

// waitingForTokens says which queued tasks wait for the next day
// because less than their tokens_per_run is left (design §16.2).
func (d *RunbookDispatcher) waitingForTokens() []string {
	var ids []string
	for id, e := range d.index {
		if e.State == ledger.Queued && !d.held(e) && !d.fits(e) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	return []string{fmt.Sprintf("%d queued task(s) wait for the next day: %d tokens are left today, less than their runbook's tokens_per_run (the first is %s)", len(ids), d.tokensLeft(), ids[0])}
}

// countTokens adds a run's usage to the day it was started on, once
// (design §16.2, J6): the mark is put after the add, so a worker that
// falls between the two counts the run twice — the budget errs toward
// running out sooner. day "" is today's record (the startup cleanup,
// which does not know when a run left behind was started). It returns
// the run's usage and whether it was known.
func (d *RunbookDispatcher) countTokens(runDir, day string) (Usage, bool) {
	mark := filepath.Join(runDir, CountedFile)
	if _, err := os.Lstat(mark); err == nil {
		return Usage{}, false
	}
	u, err := ReadUsage(runDir)
	known := err == nil
	if known && u.Tokens > 0 {
		tok := d.tokensToday(d.now())
		if !tok.Unreadable && (day == "" || tok.Day == day) {
			tok.N += u.Tokens
			_ = writeDayCount(filepath.Join(d.Dir, tokensTodayFile), "tokens", tok)
		}
	}
	if !known {
		d.unknownUsage++
	}
	_ = writeAtomic(mark, nil, 0o600)
	return u, known
}

// countLeft counts the runs a worker that fell left uncounted (J6), on
// today's record.
func (d *RunbookDispatcher) countLeft() {
	f, err := os.Open(d.runsDir())
	if err != nil {
		return
	}
	names, _ := f.Readdirnames(MaxRuns * 2)
	_ = f.Close()
	sort.Strings(names)
	for _, id := range names {
		if !ledger.ValidID(id) || (d.cur != nil && d.cur.info.RunID == id) {
			continue
		}
		runDir := filepath.Join(d.runsDir(), id)
		if _, err := os.Lstat(filepath.Join(runDir, UsageFile)); err != nil {
			// A run from before the meter, or one that never started: not
			// counted, and not marked.
			continue
		}
		d.countTokens(runDir, "")
	}
}
