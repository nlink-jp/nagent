package session

import (
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// From lagent 8c9ad65 TestLoadRestoresFullFidelityHistory: several
// tool-call ids, and a call carrying ArgsError with no Args (design §3.2:
// recorded in the transcript), survive Log then Load.
func TestToolCallIDsAndArgsErrorRoundTrip(t *testing.T) {
	l, err := Open(t.TempDir(), "/p")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Log(KindHeader, Header{Schema: SchemaVersion, Version: "v0", Model: "m", Project: "/p"}); err != nil {
		t.Fatal(err)
	}
	msg := llm.Message{Role: llm.RoleAssistant, Content: "sure", ToolCalls: []llm.ToolCall{
		{ID: "c1", Name: "read_file", Args: map[string]any{"path": "a.txt"}},
		{ID: "c2", Name: "write_file", ArgsError: "arguments are not a JSON object: unexpected end of JSON input"},
	}}
	if err := l.Log(KindMessage, msg); err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	got, _, _, err := Load(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].ToolCalls) != 2 {
		t.Fatalf("loaded %+v", got)
	}
	c1, c2 := got[0].ToolCalls[0], got[0].ToolCalls[1]
	if c1.ID != "c1" || c2.ID != "c2" || c1.Args["path"] != "a.txt" {
		t.Errorf("ids or args lost: %+v", got[0].ToolCalls)
	}
	if c2.ArgsError == "" || c2.Args != nil {
		t.Errorf("the malformed-arguments marker was lost: %+v", c2)
	}
}
