package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nlink-jp/nagent/internal/tools"
)

// mcpServerSize is one server's share of the prefix (design §19.7):
// under on-request its line in the system prompt's list and its forms
// shown from the start, under "all" its declarations.
type mcpServerSize struct {
	Server     string
	LineBytes  int
	FormsBytes int
	Declared   int
	DeclBytes  int
}

// mcpSizeLines renders /mcp's per-server sizes. They are shown on this
// screen only and never recorded: they need the servers' names (RFP
// addendum D.3).
func mcpSizeLines(onRequest bool, sizes []mcpServerSize) []string {
	var out []string
	for _, s := range sizes {
		if onRequest {
			out = append(out, fmt.Sprintf("  %s in the system prompt: server-list line %d bytes · forms shown from the start %d bytes", s.Server, s.LineBytes, s.FormsBytes))
		} else {
			out = append(out, fmt.Sprintf("  %s declared to the model: %s · %d bytes", s.Server, toolCount(s.Declared), s.DeclBytes))
		}
	}
	return out
}

// toolCount is a count of tools for the operator's screen: "1 tool",
// "2 tools". The system prompt's server line keeps its own wording: it is
// prefix text, and changing it changes what is sent.
func toolCount(n int) string {
	if n == 1 {
		return "1 tool"
	}
	return fmt.Sprintf("%d tools", n)
}

// mcpFormsBytes is each server's forms as composePreload puts them in
// the prompt: each form defused and followed by a newline. A server
// whose forms could not be wrapped (omitted) shows none.
func mcpFormsBytes(registry *tools.Registry, shown []string, omitted []string) map[string]int {
	out := map[string]int{}
	for _, n := range shown {
		t, ok := registry.Get(n)
		if !ok || t.MCP == nil || slices.Contains(omitted, t.MCP.Server) {
			continue
		}
		out[t.MCP.Server] += len(strings.ReplaceAll(mcpForm(t), "{{DATA_TAG}}", "{{DATA-TAG}}")) + 1
	}
	return out
}

// mcpDeclSizes groups the declared tools' sizes by their MCP server.
func mcpDeclSizes(registry *tools.Registry, declared map[string]int) map[string][2]int {
	out := map[string][2]int{}
	for name, b := range declared {
		t, ok := registry.Get(name)
		if !ok || t.MCP == nil {
			continue
		}
		v := out[t.MCP.Server]
		out[t.MCP.Server] = [2]int{v[0] + 1, v[1] + b}
	}
	return out
}
