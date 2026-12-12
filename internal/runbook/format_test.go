package runbook

import (
	"strings"
	"testing"
	"time"
)

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute:                   "1m",
		10 * time.Minute:              "10m",
		90 * time.Second:              "1m30s",
		4 * time.Hour:                 "4h",
		24 * time.Hour:                "24h",
		time.Hour + 30*time.Minute:    "1h30m",
		time.Hour + 30*time.Second:    "1h0m30s",
		30 * time.Second:              "30s",
		0:                             "0s",
		1500 * time.Millisecond:       "1.5s",
		time.Hour + time.Minute + 1e9: "1h1m1s",
	} {
		if got := ShortDuration(d); got != want {
			t.Errorf("ShortDuration(%s) = %q, want %q", d, got, want)
		}
		if back, err := time.ParseDuration(ShortDuration(d)); err != nil || back != d {
			t.Errorf("ShortDuration(%s) does not parse back: %v, %v", d, back, err)
		}
	}
}

// The idle_after bound is MinIdleAfter, and its message writes it short
// (design §28.3: the guide and the check use one constant).
func TestIdleAfterBound(t *testing.T) {
	for _, c := range []struct {
		after string
		ok    bool
	}{
		{ShortDuration(MinIdleAfter), true},
		{(MinIdleAfter - time.Second).String(), false},
	} {
		f := newFixture(t)
		f.write("tidy.md", strings.Replace(idle(), `"15m"`, `"`+c.after+`"`, 1))
		_, err := f.load()
		if c.ok && err != nil {
			t.Errorf("idle_after %s: %v", c.after, err)
		}
		if !c.ok && (err == nil || !strings.Contains(err.Error(), "idle_after must be at least "+ShortDuration(MinIdleAfter))) {
			t.Errorf("idle_after %s: got %v", c.after, err)
		}
	}
}
