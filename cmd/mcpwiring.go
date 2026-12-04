package cmd

import (
	"strings"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// The small pieces that connect gem-agent ADR-0083 to the rest of cmd: the
// agent's predicate and hook (nil unless the operator opted in), the
// system prompt's server list and trigger, and the librarian's answer
// language.

// declarePredicate is Options.Declare: nil under "all", so an operator
// who did not opt in has today's declarations exactly.
func declarePredicate(cfg *config.Config, adv *mcpAdvertiser) func(name string) bool {
	if !cfg.MCP.OnRequest() {
		return nil
	}
	return adv.Declare
}

// callablePredicate is Options.Callable, on the same condition.
func callablePredicate(cfg *config.Config, registry *tools.Registry, adv *mcpAdvertiser) func(name string) (bool, string) {
	if !cfg.MCP.OnRequest() {
		return nil
	}
	return mcpCallable(registry, adv)
}

// routePredicate is Options.Route, on the same condition: mcp_call is
// registered only under on-request.
func routePredicate(cfg *config.Config, registry *tools.Registry, adv *mcpAdvertiser) func(tc llm.ToolCall) (llm.ToolCall, *agent.Unresolved) {
	if !cfg.MCP.OnRequest() {
		return nil
	}
	return routeMCPCall(registry, adv)
}

// registeredIn is setInventory's registry predicate: the inventory also
// lists the names an exclusion removed, and those are not tools.
//
// The tool must also be the server's own: two servers whose names
// sanitise alike share a prefix, and the inventory lists the names an
// exclusion removed, so one server's excluded name can be the other's
// registered tool (pre-release verification).
func registeredIn(registry *tools.Registry) func(server, name string) bool {
	return func(server, name string) bool {
		t, ok := registry.Get(name)
		return ok && (t.MCP == nil || t.MCP.Server == server)
	}
}

// afterToolHook is Options.AfterTool, on the same condition.
func afterToolHook(cfg *config.Config, adv *mcpAdvertiser) func(tc llm.ToolCall, abandoned bool) bool {
	if !cfg.MCP.OnRequest() {
		return nil
	}
	return adv.AfterTool
}

// mcpOnRequestTrigger is the sentence that makes the loading tools
// fire (gem-agent ADR-0083 §5): the condition, the tools, and nothing about
// any other path — get the form, then call through mcp_call (nagent
// design §18.6). Pinned by test.
const mcpOnRequestTrigger = "When a task needs something one of these servers does, call find_tools with the task in your own words, or mcp_load with the server's name when you know which server; get the tool's form, then call it with mcp_call. Loading runs nothing on a server."

// mcpOnRequestSection is the system prompt's MCP section under
// on-request: the heading, one line per connected server, the forms
// shown from the start (mcpPreloadForms; "" for none), then the
// trigger. Empty under "all" and when no server registered tools.
func mcpOnRequestSection(lines []string, preload string) string {
	return agent.JoinParts(mcpOnRequestParts(lines, preload))
}

// mcpOnRequestParts is mcpOnRequestSection as its named parts (design
// §19.3): the list, the forms and the trigger, in that order — the
// forms sit between the other two. nil when there is no section.
func mcpOnRequestParts(lines []string, preload string) []agent.PromptPart {
	if len(lines) == 0 {
		return nil
	}
	forms := ""
	if preload != "" {
		forms = preload + "\n"
	}
	return []agent.PromptPart{
		{Name: agent.PartMCPServers, Text: "\n\n" + mcpSectionHeading + "\n" + strings.Join(lines, "\n") + "\n"},
		{Name: agent.PartMCPForms, Text: forms},
		{Name: agent.PartMCPTrigger, Text: mcpOnRequestTrigger + "\n"},
	}
}

// librarianLanguage names the language the librarian writes its
// reasons in: the session's (gem-agent ADR-0083 §2).
func librarianLanguage(l uitext.Lang) string {
	if l == uitext.JA {
		return "Japanese"
	}
	return "English"
}
