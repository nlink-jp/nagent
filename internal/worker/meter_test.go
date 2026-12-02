package worker

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newTestMeter(t *testing.T, cap int64, reason string) (*Meter, string, *int) {
	t.Helper()
	dir := t.TempDir()
	stops := 0
	return NewMeter(dir, Spec{Runbook: "label", Kind: "task", TokenCap: cap, CapReason: reason}, NewChildRecord(dir), func() { stops++ }), dir, &stops
}

func TestMeterCountsAndStopsAtItsCap(t *testing.T) {
	m, dir, stops := newTestMeter(t, 100, ReasonDailyTokens)
	if u, err := ReadUsage(dir); err != nil || u != (Usage{Runbook: "label", Kind: "task", Cap: 100}) {
		t.Fatalf("not written at the start: %+v %v", u, err)
	}
	m.Add(60, false, false)
	m.Add(30, false, true)
	if *stops != 0 || m.Stopped() {
		t.Fatal("stopped under the cap")
	}
	if u, _ := ReadUsage(dir); u != (Usage{Runbook: "label", Kind: "task", Tokens: 90, Calls: 2, WebSearch: 1, Cap: 100}) {
		t.Fatalf("%+v", u)
	}
	m.Add(10, false, false)
	if *stops != 1 || !m.Stopped() {
		t.Fatalf("not stopped at the cap: %d", *stops)
	}
	if c, _ := ReadChildInfo(dir); c.Stopped != ReasonDailyTokens {
		t.Fatalf("%+v", c)
	}
	// Once: a call that was in flight adds, without a second stop.
	m.Add(10, false, false)
	if *stops != 1 {
		t.Fatalf("stopped %d times", *stops)
	}
	if u, _ := ReadUsage(dir); u.Tokens != 110 || u.Calls != 4 {
		t.Fatalf("%+v", u)
	}
}

func TestMeterCapReasonDefaultsToTheRunbooks(t *testing.T) {
	m, dir, _ := newTestMeter(t, 5, "")
	m.Add(5, false, false)
	if c, _ := ReadChildInfo(dir); c.Stopped != ReasonTokenCap {
		t.Fatalf("%+v", c)
	}
}

// An answer that says nothing of its spend: counted on this machine,
// stopped outside (Q16-6).
func TestMeterUnmetered(t *testing.T) {
	m, dir, stops := newTestMeter(t, 100, "")
	m.Add(0, true, false)
	if *stops != 0 {
		t.Fatal("a local unmetered call stopped the child")
	}
	if u, _ := ReadUsage(dir); u.Unmetered != 1 || u.Calls != 1 {
		t.Fatalf("%+v", u)
	}
	m.Add(0, false, false)
	if *stops != 1 {
		t.Fatal("an unmetered call outside did not stop the child")
	}
	if c, _ := ReadChildInfo(dir); c.Stopped != ReasonUnmetered {
		t.Fatalf("%+v", c)
	}
	if u, _ := ReadUsage(dir); u.Unmetered != 1 {
		t.Fatalf("an outside call counted as unmetered: %+v", u)
	}
}

// A cap of 0 or less stops before any call (J18).
func TestMeterRefusesWithoutACap(t *testing.T) {
	for _, cap := range []int64{0, -1} {
		m, dir, stops := newTestMeter(t, cap, ReasonDailyTokens)
		if !m.Refuse() || *stops != 1 {
			t.Fatalf("cap %d not refused", cap)
		}
		if c, _ := ReadChildInfo(dir); c.Stopped != ReasonTokenCap {
			t.Fatalf("%+v", c)
		}
	}
	m, _, stops := newTestMeter(t, 1, "")
	if m.Refuse() || *stops != 0 {
		t.Fatal("a positive cap was refused")
	}
}

// The child's record is rewritten under one lock: concurrent updates
// are all kept (J19).
func TestChildRecordKeepsConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	r := NewChildRecord(dir)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Update(func(c *ChildInfo) { c.Denials++ })
		}()
	}
	wg.Wait()
	if c, _ := ReadChildInfo(dir); c.Denials != 50 {
		t.Fatalf("%d of 50 kept", c.Denials)
	}
}

func TestReadUsageRefusesWhatItCannotTrust(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadUsage(dir); err == nil {
		t.Fatal("a missing file read")
	}
	for _, body := range []string{`{"tokens":-1}`, `{"calls":-1}`, `{"unmetered":-1}`, `{"web_search":-1}`, `{broken`, `{"tokens":1}` + strings.Repeat(" ", maxUsageBytes)} {
		if err := os.WriteFile(filepath.Join(dir, UsageFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if u, err := ReadUsage(dir); err == nil {
			t.Fatalf("%q read as %+v", body[:min(len(body), 20)], u)
		}
	}
}
