package session

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// A usage record names its purpose; the logger adds that use's profile
// and kind from the assignment it was given (design §6.3). A record
// without a purpose, or one already naming its backend, is left alone.
func TestTheLoggerAddsTheProfileToAUsageRecord(t *testing.T) {
	dir := t.TempDir()
	lg, err := Open(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lg.SetUses([]UseRef{{Purpose: "main", Backend: "gemini", BackendKind: "vertex"}, {Purpose: "risk", Backend: "local", BackendKind: "openai"}})
	for _, r := range []UsageRecord{
		{Source: UsageRisk, Purpose: "risk", Model: "j", Total: 1},
		{Source: UsageMain, Model: "m", Total: 1},
		{Source: UsageMain, Purpose: "main", Backend: "set", BackendKind: "x", Model: "m", Total: 1},
	} {
		if err := lg.Log(KindUsage, r); err != nil {
			t.Fatal(err)
		}
	}
	path := lg.Path()
	_ = lg.Close()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var got []UsageRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec struct {
			Kind string      `json:"kind"`
			Data UsageRecord `json:"data"`
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Kind == KindUsage {
			got = append(got, rec.Data)
		}
	}
	if len(got) != 3 {
		t.Fatalf("records = %+v", got)
	}
	if got[0].Backend != "local" || got[0].BackendKind != "openai" {
		t.Errorf("risk record = %+v", got[0])
	}
	if got[1].Backend != "" || got[1].Purpose != "" {
		t.Errorf("a record without a purpose gained a profile: %+v", got[1])
	}
	if got[2].Backend != "set" {
		t.Errorf("a record naming its backend was overwritten: %+v", got[2])
	}
}

// The usage hook sees each usage record with its profile added, and runs
// outside the logger's lock: a hook that writes to the logger does not
// deadlock.
func TestTheUsageHookSeesTheRecordAsWritten(t *testing.T) {
	lg, err := Open(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lg.Close() }()
	lg.SetUses([]UseRef{{Purpose: "risk", Backend: "local", BackendKind: "openai"}})
	var got []UsageRecord
	lg.SetUsageHook(func(u UsageRecord) {
		got = append(got, u)
		_ = lg.Log("notice", map[string]any{"from": "hook"})
	})
	_ = lg.Log(KindUsage, UsageRecord{Source: UsageRisk, Purpose: "risk", Total: 1})
	_ = lg.Log("message", map[string]any{"role": "user"})
	if len(got) != 1 || got[0].Backend != "local" || got[0].BackendKind != "openai" {
		t.Errorf("hook saw %+v", got)
	}
}
