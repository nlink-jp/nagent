package main

import (
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

func TestFormsDeclareWhatDesign18Says(t *testing.T) {
	ts := []remoteTool{{Name: "slack_read_thread", Description: "Read a thread.", InputSchema: map[string]any{
		"type": "object", "properties": map[string]any{"ts": map[string]any{"type": "string"}}, "required": []any{"ts"}}}}
	a := formA(ts)
	if len(a) != len(servers) || a[0].Name != "mcp__slack-acme-dev__slack_read_thread" || a[0].Description != "[MCP:slack-acme-dev] Read a thread." {
		t.Fatalf("form A: %+v", a)
	}
	b := formB(ts)
	if len(b) != 1 || b[0].Name != "mcp__slack__slack_read_thread" || b[0].Description != "[MCP:slack] Read a thread." {
		t.Fatalf("form B: %+v", b)
	}
	props := b[0].Parameters["properties"].(map[string]any)
	enum := props[serverArg].(map[string]any)["enum"].([]any)
	if len(enum) != len(servers) || enum[0] != servers[0] {
		t.Fatalf("enum: %v", enum)
	}
	req := b[0].Parameters["required"].([]string)
	if len(req) != 3 || req[0] != "ts" || req[1] != serverArg || req[2] != purposeArg {
		t.Fatalf("required: %v", req)
	}
	// The server's schema is never modified.
	if _, ok := ts[0].InputSchema["properties"].(map[string]any)[serverArg]; ok {
		t.Fatal("the input schema was modified")
	}
}

func TestReadPicksTheServer(t *testing.T) {
	cases := []struct {
		form   string
		tc     llm.ToolCall
		server string
	}{
		{"A", llm.ToolCall{Name: "mcp__slack-acme-recruit__slack_read_channel"}, "slack-acme-recruit"},
		{"B", llm.ToolCall{Name: "mcp__slack__slack_read_channel", Args: map[string]any{serverArg: "slack-partner-ops"}}, "slack-partner-ops"},
		{"B", llm.ToolCall{Name: "mcp__slack__slack_read_channel", Args: map[string]any{serverArg: "elsewhere"}}, ""},
		{"B", llm.ToolCall{Name: "mcp__slack__slack_read_channel"}, ""},
	}
	for _, c := range cases {
		if got, tool, _ := read(c.form, c.tc); got != c.server || tool != "slack_read_channel" {
			t.Errorf("%s %s: %q %q", c.form, c.tc.Name, got, tool)
		}
	}
	if !sameTool("slack_search_public_and_private", "slack_search_public") || sameTool("slack_read_thread", "slack_read_channel") {
		t.Error("sameTool")
	}
}
