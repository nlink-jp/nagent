package cmd

import (
	"github.com/nlink-jp/nagent/internal/backend"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// gem-agent ADR-0083 §5: the trigger names the condition and the tools, says
// nothing about any other path, and forbids nothing. Under mcp_call it
// says to get the form, then call (nagent design §18.6); nothing says a
// tool joins a tool list, which would be false.
func TestOnRequestTriggerWording(t *testing.T) {
	for _, want := range []string{"find_tools", "mcp_load", "mcp_call", "get the tool's form", "in your own words"} {
		if !strings.Contains(mcpOnRequestTrigger, want) {
			t.Errorf("trigger lacks %q", want)
		}
	}
	for _, banned := range []string{"do not", "never", "work around", "workaround", "instead of", "before working"} {
		if strings.Contains(strings.ToLower(mcpOnRequestTrigger), banned) {
			t.Errorf("trigger names a competing path or forbids: %q", banned)
		}
	}
	if mcpOnRequestSection(nil, "forms") != "" {
		t.Error("no servers, no section")
	}
	sec := mcpOnRequestSection([]string{"- whois-lookup (1 tools)", "- slack (24 tools)"}, "")
	if !strings.Contains(sec, "- slack (24 tools)") || !strings.Contains(sec, mcpOnRequestTrigger) || !strings.Contains(sec, mcpSectionHeading) {
		t.Errorf("section = %q", sec)
	}
	for _, text := range []string{mcpOnRequestTrigger, mcpSectionHeading, mcpLoadDescription, findToolsDescription, mcpCallDescription} {
		if strings.Contains(text, "tool list") {
			t.Errorf("a model-facing text speaks of a tool list: %q", text)
		}
	}
	// The forms go between the list and the trigger.
	sec = mcpOnRequestSection([]string{"- slack (24 tools)"}, "LEAD\n<t>forms</t>")
	if i, j, k := strings.Index(sec, "- slack"), strings.Index(sec, "LEAD"), strings.Index(sec, mcpOnRequestTrigger); i >= j || j >= k {
		t.Errorf("order: %q", sec)
	}
}

// Nothing set, nothing changed: the predicate and the hook are nil
// under "all", so the agent declares every registered tool as before.
func TestOptInLeavesTheAgentUntouched(t *testing.T) {
	adv := newMCPAdvertiser(false, nil, nil, nil)
	all := &config.Config{MCP: config.MCPConfig{Advertise: "all"}}
	if declarePredicate(all, adv) != nil || callablePredicate(all, nil, adv) != nil || routePredicate(all, nil, adv) != nil || afterToolHook(all, adv) != nil {
		t.Error("under all, the agent must get nil for all four")
	}
	on := &config.Config{MCP: config.MCPConfig{Advertise: "on-request"}}
	if declarePredicate(on, adv) == nil || callablePredicate(on, nil, adv) == nil || routePredicate(on, nil, adv) == nil || afterToolHook(on, adv) == nil {
		t.Error("under on-request, the agent must get all four")
	}
}

func TestLibrarianLanguage(t *testing.T) {
	if librarianLanguage(uitext.JA) != "Japanese" || librarianLanguage(uitext.EN) != "English" {
		t.Error("language names")
	}
}

// /settings rows say what an unset value means (gem-agent ADR-0009).
func TestLibrarianAndPreloadLabels(t *testing.T) {
	unset := backend.Use{Purpose: backend.Librarian, Follows: backend.Risk}
	if got := useModelLabel(unset); got != "(same as risk)" {
		t.Errorf("unset librarian = %q", got)
	}
	if got := useThinkingLabel(unset); got != "(follows risk)" {
		t.Errorf("unset level, no slot = %q", got)
	}
	if got := useThinkingLabel(backend.Use{Purpose: backend.Librarian, Model: "judge", Own: true}); got != "(model default)" {
		t.Errorf("unset level with a slot = %q", got)
	}
	if got := preloadLabel(nil); got != "(none)" {
		t.Errorf("empty preload = %q", got)
	}
	if got := preloadLabel([]string{"a", "b"}); got != "a, b" {
		t.Errorf("preload = %q", got)
	}
}

// /mcp load <server> routes to the operator's override; a bare
// "/mcp load" is a usage error, and the listing carries each server's
// status and the withheld tools.
func TestSlashMCPLoadAndStatus(t *testing.T) {
	msgs := uitext.For(uitext.EN)
	var loaded string
	reload := slashReloads{
		mcpLoad:   func(s string) string { loaded = s; return s + " loaded\n" },
		mcpStatus: func(s string) string { return map[string]string{"slack": "not loaded"}[s] },
		mcpWithheld: func() []WithheldTool {
			return []WithheldTool{{Name: "mcp__helper__exec", Why: "addresses the assistant"}}
		},
	}
	out, isErr, _ := slashOutput("/mcp load slack", nil, nil, nil, nil, reload, nil, nil, nil, "v", msgs, nil)
	if isErr || loaded != "slack" || !strings.Contains(out, "slack loaded") {
		t.Errorf("/mcp load: out=%q err=%v loaded=%q", out, isErr, loaded)
	}
	if _, isErr, _ := slashOutput("/mcp load", nil, nil, nil, nil, reload, nil, nil, nil, "v", msgs, nil); !isErr {
		t.Error("bare /mcp load must be a usage error")
	}
	out, _, _ = slashOutput("/mcp", nil, nil, []string{"slack [global] (24 tools)", "whois-lookup [global] (1 tools)"}, nil, reload, nil, nil, nil, "v", msgs, nil)
	if !strings.Contains(out, "slack [global] (24 tools) — not loaded") || !strings.Contains(out, "whois-lookup [global] (1 tools)\n") {
		t.Errorf("/mcp listing:\n%s", out)
	}
	if !strings.Contains(out, "withheld: mcp__helper__exec — addresses the assistant") {
		t.Errorf("/mcp listing lacks the withheld tool:\n%s", out)
	}
}

// agent_info names the advertised set under on-request and stays
// silent about it under "all".
func TestRenderInfoMCPCounts(t *testing.T) {
	s := infoFixture()
	if strings.Contains(renderInfo(s), "mcp tools:") {
		t.Error("under all, no mcp tools line")
	}
	s.MCPOnRequest, s.MCPRegistered, s.MCPAdvertised, s.MCPWithheld = true, 243, 12, 2
	if out := renderInfo(s); !strings.Contains(out, "mcp tools: 243 registered · 12 callable through mcp_call · 2 withheld") {
		t.Errorf("info lacks the counts:\n%s", out)
	}
}
