package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

// The day's counts (design §16.2): the runs started, the evaluations
// started and the tokens used, each kept in a small file of its own as
// {"day":"YYYY-MM-DD","<key>":N}.
//
// Reading one fails closed (J15): a broken or unreadable file is not a
// fresh day but one whose limit is reached, so that a file broken by
// whatever can write the state directory never gives the budget back.
// And the day only moves forward (J16): a record dated later than today
// (the clock was set back, the time zone moved west) is the day still
// being counted, so the same day's limit is never used twice.

// dayCountMax bounds a count file: it holds one short line.
const dayCountMax = 4096

const dayLayout = "2006-01-02"

// dayCount is one count as read.
type dayCount struct {
	// Day is the day the count belongs to: today, or a later day when
	// the clock went back.
	Day string
	N   int64
	// Unreadable says the file was there but could not be read as a
	// count; the caller takes the day's limit as reached.
	Unreadable bool
	// Taken says N is not a count but the limit put in its place when the
	// file could not be read: for the rest of that day the count is not
	// known (design §31.4).
	Taken bool
}

// readDayCount reads the count in path under key ("runs", "tokens").
func readDayCount(path, key string, now time.Time) dayCount {
	today := now.Local().Format(dayLayout)
	b, err := readNoFollow(path, dayCountMax)
	if errors.Is(err, fs.ErrNotExist) {
		return dayCount{Day: today}
	}
	if err != nil {
		return dayCount{Day: today, Unreadable: true}
	}
	var rec map[string]json.RawMessage
	if json.Unmarshal(b, &rec) != nil {
		return dayCount{Day: today, Unreadable: true}
	}
	var day string
	var n int64
	if json.Unmarshal(rec["day"], &day) != nil || json.Unmarshal(rec[key], &n) != nil || n < 0 {
		return dayCount{Day: today, Unreadable: true}
	}
	taken := false
	if raw, ok := rec["taken"]; ok && json.Unmarshal(raw, &taken) != nil {
		return dayCount{Day: today, Unreadable: true}
	}
	at, err := time.ParseInLocation(dayLayout, day, time.Local)
	if err != nil {
		return dayCount{Day: today, Unreadable: true}
	}
	if at.After(now.Local().AddDate(0, 0, 1)) {
		// More than a day ahead is not a clock set back across a time
		// zone but one that ran far ahead: counting on in that record would
		// hold the limit closed until that date. It is taken as unreadable
		// — today closed, the next day afresh (pre-release pass 1, K6).
		return dayCount{Day: today, Unreadable: true}
	}
	switch {
	case day < today:
		return dayCount{Day: today}
	default:
		// Today's, or a later day's when the clock went back: counting
		// goes on in that record.
		return dayCount{Day: day, N: n, Taken: taken}
	}
}

// writeDayCount writes c under key to path.
func writeDayCount(path, key string, c dayCount) error {
	taken := ""
	if c.Taken {
		taken = `,"taken":true`
	}
	return writeAtomic(path, fmt.Appendf(nil, `{"day":%q,%q:%d%s}`, c.Day, key, c.N, taken), 0o600)
}
