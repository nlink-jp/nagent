package runbook

import (
	"strings"
	"time"
)

// ShortDuration writes d as a runbook's declaration would: without the
// trailing zero units time.Duration.String gives ("1m", not "1m0s";
// "4h", not "4h0m0s"). The guide's ranges are written this way (design
// §28.3), so a model copying one writes what an operator would.
func ShortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// idleAfterShort is what is wrong with idle_after d against the bound
// least ("" when nothing is): the check passes MinIdleAfter, a test
// another bound (design §28.11).
func idleAfterShort(d, least time.Duration) string {
	if d < least {
		return "must be at least " + ShortDuration(least)
	}
	return ""
}
