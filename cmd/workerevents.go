package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/workerview"
)

// maxEventDays bounds the range one call may ask for.
const maxEventDays = 366

func init() {
	c := &cobra.Command{Use: "events --since <time>", Short: "What the worker did, from the audit log", Args: cobra.NoArgs, SilenceUsage: true,
		Long: `Lists what the worker did from --since on and before --until: its state,
schedules fired and missed, calls, runs, ledger moves, limits and the
breaker. A time is RFC 3339, a date (its start, local time), or how long
ago: 36h, 7d.

It also says of each day whether the audit log has a record of it: a day
with none is not a day on which nothing happened.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			asJSON := jsonFlag(cmd)
			var given [2]string
			for i, name := range []string{"since", "until"} {
				f := cmd.Flags().Lookup(name)
				given[i] = f.Value.String()
				_ = f.Value.Set("")
				f.Changed = false
			}
			return workerEvents(cmd.OutOrStdout(), given[0], given[1], asJSON, time.Now())
		}}
	c.Flags().String("since", "", "from this `time` on (required)")
	c.Flags().String("until", "", "before this `time`; now when left out")
	addJSONFlag(c)
	workerCmd.AddCommand(c)
}

var agoRE = regexp.MustCompile(`^([0-9]{1,5})([hd])$`)

// eventTime reads a time of --since and --until.
func eventTime(flag, s string, now time.Time) (time.Time, error) {
	if m := agoRE.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		if m[2] == "h" {
			return now.Add(-time.Duration(n) * time.Hour), nil
		}
		return now.AddDate(0, 0, -n), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--%s %q is no time: write 2026-12-23T09:00:00+09:00, a date (2026-12-23), or how long ago (36h, 7d)", flag, s)
}

// workerEvents is `nagent worker events` (design §31.9).
func workerEvents(out io.Writer, since, until string, asJSON bool, now time.Time) error {
	if since == "" {
		return errors.New("--since is required: a time, a date, or how long ago (7d)")
	}
	from, err := eventTime("since", since, now)
	if err != nil {
		return err
	}
	to := now
	if until != "" {
		if to, err = eventTime("until", until, now); err != nil {
			return err
		}
	}
	if to.After(now) {
		to = now
	}
	if !from.Before(to) {
		return errors.New("--since is not before --until, or not in the past")
	}
	if to.Sub(from) > maxEventDays*24*time.Hour {
		return fmt.Errorf("the range is longer than %d days: ask for less at a time", maxEventDays)
	}
	root, err := statedir.Root()
	if err != nil {
		return err
	}
	c := workerview.NewCollector(from, to, now.Location())
	// A file is named by the day where it was written, which another zone's
	// day can differ from by one. The days are counted on the calendar, at
	// noon: a day is not always 24 hours.
	y, m, first := from.In(now.Location()).Date()
	last := to.In(now.Location()).AddDate(0, 0, 1).Format("2006-01-02")
	for i := -1; ; i++ {
		date := time.Date(y, m, first+i, 12, 0, 0, 0, now.Location()).Format("2006-01-02")
		if date > last {
			break
		}
		readEventDay(c, telemetryDir(root), date)
	}
	ans, lines := c.Answer(workerview.NewHead(appVersion, now))
	if asJSON {
		return writeAnswer(out, ans)
	}
	writeEvents(out, ans, lines, now.Location())
	return nil
}

func readEventDay(c *workerview.Collector, dir, date string) {
	f, err := os.OpenFile(filepath.Join(dir, date+".jsonl"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		c.Unreadable(date)
		return
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		c.Unreadable(date)
		return
	}
	c.ReadDay(date, f)
}

// writeEvents is the answer as text: a line an event, and a line for each
// day whose record is not whole, where the day begins.
func writeEvents(out io.Writer, ans workerview.Events, lines []string, loc *time.Location) {
	i := 0
	for _, d := range ans.Days {
		note := map[string]string{
			workerview.DayPartial: "the audit log lost some of this day",
			workerview.DayNone:    "the audit log has no record by the worker for this day: the worker did not run, the log was off, or the day is past its retention",
		}[d.Record]
		if !d.Returned {
			note = "more events than one answer gives: the older ones of this day are left out (--until takes an earlier time)"
		}
		if note != "" {
			fmt.Fprintf(out, "%s: %s\n", d.Date, note)
		}
		for ; i < len(ans.Events); i++ {
			if at, ok := ans.Events[i]["at"].(time.Time); ok && at.In(loc).Format("2006-01-02") > d.Date {
				break
			}
			fmt.Fprintln(out, summarizeWorkerEvent(lines[i]))
		}
	}
	if len(ans.Events) == 0 {
		fmt.Fprintln(out, "no events")
	}
}
