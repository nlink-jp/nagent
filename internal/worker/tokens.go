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
		if e.State == ledger.Queued && !d.held(e) && !d.fits(e) && !d.neverStarts(e) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	return []string{fmt.Sprintf("%d queued task(s) wait for the next day: %d tokens are left today, less than their runbook's tokens_per_run (the first is %s)", len(ids), d.tokensLeft(), ids[0])}
}

// neverStarts says whether a queued entry's runbook can never start it:
// a task's tokens_per_run above the day's tokens (design §17.9). It is
// not waiting for the next day.
func (d *RunbookDispatcher) neverStarts(e ledger.Entry) bool {
	rb, ok := d.set.Find(e.Runbook)
	return ok && d.set.NeverStarts(rb)
}

// neverStarting says which runbooks can never start their tasks, and
// tells the operator once for each queued one; a runbook that starts
// again is forgotten, so it is told again if it stops again (design
// §17.9).
func (d *RunbookDispatcher) neverStarting() []string {
	var notes []string
	never := map[string]bool{}
	for _, rb := range d.set.NeverStarting() {
		never[rb.Name] = true
		var ids []string
		for id, e := range d.index {
			if e.State == ledger.Queued && e.Runbook == rb.Name {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		note := fmt.Sprintf("the runbook %s's tasks never start: its tokens_per_run (%d) is more than the set's daily_tokens (%d) — lower its tokens_per_run, or raise daily_tokens (/runbook budget, or [budget] in set.toml)",
			rb.Name, rb.Head.Budget.TokensPerRun, d.set.Decl.Budget.DailyTokens)
		if len(ids) > 0 {
			note += fmt.Sprintf("; %d task(s) are queued for it (the first is %s)", len(ids), ids[0])
			d.notify(Notice{Kind: NotifyNeverStarts, Runbook: rb.Name, ID: ids[0],
				Key: fmt.Sprintf("%s/%d", rb.Hash, d.set.Decl.Budget.DailyTokens)})
		}
		notes = append(notes, note)
	}
	if d.Notifier != nil {
		d.Notifier.KeepNeverSent(never)
	}
	return notes
}

// countTokens adds a run's usage to the day it was started on, once
// (design §16.2, J6): the mark is put after the add, so a worker that
// falls between the two counts the run twice — the budget errs toward
// running out sooner. day "" is today's record (the startup cleanup,
// which does not know when a run left behind was started). It returns
// the run's usage and whether it was known.
func (d *RunbookDispatcher) countTokens(runDir, day string, run RunInfo) (Usage, bool) {
	mark := filepath.Join(runDir, CountedFile)
	if _, err := os.Lstat(mark); err == nil {
		return Usage{}, false
	}
	u, err := ReadUsage(runDir)
	known := err == nil
	tok := d.tokensToday(d.now())
	if known && u.Tokens > 0 && !tok.Unreadable && (day == "" || tok.Day == day) {
		tok.N += u.Tokens
		_ = writeDayCount(filepath.Join(d.Dir, tokensTodayFile), "tokens", tok)
	}
	if !known {
		d.unknownUsage++
	}
	_ = writeAtomic(mark, nil, 0o600)
	if be, ok := d.Events.(BudgetEvents); ok {
		info, _ := ReadChildInfo(runDir)
		var daily int64
		if d.set != nil {
			daily = d.set.Decl.Budget.DailyTokens
		}
		stopped := ""
		switch info.Stopped {
		case ReasonTokenCap, ReasonDailyTokens, ReasonUnmetered:
			stopped = info.Stopped
		}
		be.BudgetUsage(run, u, tok.N, daily, stopped)
	}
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
		run := RunInfo{RunID: id}
		if u, err := ReadUsage(runDir); err == nil {
			// Named for budget.usage as finish names it (K9), but only by
			// names the worker knows: a child can rewrite usage.json
			// (pre-release pass 2, L1).
			run.Runbook, run.Kind = d.knownRunbook(u.Runbook), knownKind(u.Kind)
		}
		d.countTokens(runDir, "", run)
	}
}

// knownRunbook is name when it is a runbook of the set, else "".
func (d *RunbookDispatcher) knownRunbook(name string) string {
	if d.set == nil {
		return ""
	}
	if _, ok := d.set.Find(name); !ok {
		return ""
	}
	return name
}

// knownKind is kind when it is a kind a child runs as, else "".
func knownKind(kind string) string {
	switch kind {
	case runbook.KindTask, runbook.KindDiscovery, runbook.KindIdle, KindIntake:
		return kind
	}
	return ""
}

// BudgetEvents is implemented by RunEvents that record the budget
// (design §16.7).
type BudgetEvents interface {
	// BudgetUsage is what a child spent when it ended, the day's total
	// and its limit, and the cap it stopped at ("" when none).
	BudgetUsage(run RunInfo, u Usage, dayTotal, daily int64, stopped string)
	// BudgetExhausted is one of the day's limits reached for the first
	// time that day, or failed closed on a count it could not read.
	BudgetExhausted(budget string, used, limit int64, unreadable bool)
}

// exhausted records a day's limit reached, once a day for each (the
// event), and hands the notifier its notice (which keeps its own once a
// day across restarts).
func (d *RunbookDispatcher) exhausted(budget, day string, used, limit int64, unreadable bool) {
	if d.exhaustedOn == nil {
		d.exhaustedOn = map[string]string{}
	}
	if d.exhaustedOn[budget] != day {
		d.exhaustedOn[budget] = day
		if be, ok := d.Events.(BudgetEvents); ok {
			be.BudgetExhausted(budget, used, limit, unreadable)
		}
	}
	d.notify(Notice{Kind: NotifyBudget, Budget: budget, Day: day})
}
