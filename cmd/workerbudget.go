package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/worker"
)

// recentRunsRead bounds the runs status reads for each runbook's spend.
const recentRunsRead = 200

// maxTranscriptForUsage bounds a transcript read for a run from before
// the meter (design §16.2, J22).
const maxTranscriptForUsage = 64 << 20

// writeBreakerFirst puts a trip at the head of status (design §16.6):
// on which runbook, its failures in a row, and the way back.
func writeBreakerFirst(out io.Writer, dir string) {
	b := worker.ReadBreaker(dir)
	switch {
	case b.Unreadable:
		fmt.Fprintln(out, "BREAKER: its record could not be read, so the worker holds as if it tripped; `nagent worker resume` clears it")
	case b.Tripped():
		fmt.Fprintf(out, "BREAKER: tripped on %s at %s; nothing starts until `nagent worker resume`. Its failures in a row:\n",
			b.TrippedBy, b.TrippedAt.Local().Format(time.DateTime))
		if c := b.Runbooks[b.TrippedBy]; c != nil {
			for _, s := range c.Strikes {
				line := fmt.Sprintf("  %s  %s  run %s", s.At.Local().Format(time.DateTime), s.Reason, s.RunID)
				if s.Denials > 0 {
					line += fmt.Sprintf(" (%d denied)", s.Denials)
				}
				fmt.Fprintln(out, line)
			}
		}
	}
}

// writeBudgetLines says the day's three limits on one line, the running
// child's spend, and per runbook its largest recent run against its
// tokens_per_run and calls that returned no usage (design §16.6, J22).
func writeBudgetLines(out io.Writer, dir string, set *runbook.Set, now time.Time) {
	tok, runs, in := worker.ReadDayCounts(dir, now)
	part := func(name string, v worker.DayView, limit int64) string {
		if v.Unreadable {
			return name + " unreadable (taken as used up)"
		}
		return fmt.Sprintf("%s %d/%d", name, v.N, limit)
	}
	line := "today: " + part("tokens", tok, set.Decl.Budget.DailyTokens)
	if u, ok := worker.RunningUsage(dir); ok {
		line += fmt.Sprintf(" (+%d running)", u.Tokens)
	}
	line += ", " + part("runs", runs, int64(set.Decl.Budget.DailyRuns)) + ", " + part("evaluations", in, int64(set.Decl.Budget.DailyIntake))
	fmt.Fprintln(out, line)
	writeRunbookSpend(out, dir, set)
}

// writeRunbookSpend gives each runbook's largest recent run against its
// tokens_per_run, and calls that returned no usage (design §16.2, J22):
// for status and `nagent worker runbooks`.
func writeRunbookSpend(out io.Writer, dir string, set *runbook.Set) {
	type spend struct {
		max, unmetered int64
		unknown        int
	}
	by := map[string]*spend{}
	for _, r := range worker.RecentRuns(dir, recentRunsRead) {
		s := by[r.Runbook]
		if s == nil {
			s = &spend{}
			by[r.Runbook] = s
		}
		tokens, ok := r.Usage.Tokens, r.HasUsage
		if !ok {
			tokens, ok = transcriptTokens(r.Project, r.SessionID)
		}
		if !ok {
			s.unknown++
			continue
		}
		s.max = max(s.max, tokens)
		s.unmetered += r.Usage.Unmetered
	}
	var names []string
	for n := range by {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		rb, ok := set.Find(n)
		if !ok {
			continue
		}
		s, per := by[n], rb.Head.Budget.TokensPerRun
		var notes []string
		if s.max > 0 || s.unknown == 0 {
			l := fmt.Sprintf("largest recent run %d tokens of %d (tokens_per_run)", s.max, per)
			if s.max > per {
				l += " — over: it would stop at token_cap"
			}
			notes = append(notes, l)
		}
		if s.unknown > 0 {
			notes = append(notes, fmt.Sprintf("%d recent run(s) of unknown spend", s.unknown))
		}
		if s.unmetered > 0 {
			notes = append(notes, fmt.Sprintf("%d call(s) returned no usage", s.unmetered))
		}
		fmt.Fprintf(out, "  %s: %s\n", n, strings.Join(notes, "; "))
	}
}

// transcriptTokens sums a run's usage records from its transcript, for
// a run from before the meter (J22): the transcript is found by the
// session id child.json names, in its project's worker directory.
func transcriptTokens(project, id string) (int64, bool) {
	if project == "" || !session.ValidID(id) {
		return 0, false
	}
	dir, err := session.DefaultDir()
	if err != nil {
		return 0, false
	}
	meta, err := session.Find(dir, project, id)
	if err != nil || meta.Size > maxTranscriptForUsage {
		return 0, false
	}
	var total int64
	err = session.Scan(meta.Path, func(kind string, _ time.Time, data json.RawMessage) error {
		if kind != session.KindUsage {
			return nil
		}
		var u session.UsageRecord
		if json.Unmarshal(data, &u) == nil {
			total += int64(max(u.Total, u.Prompt+u.Output+u.Thoughts+u.ToolPrompt))
		}
		return nil
	})
	return total, err == nil
}
