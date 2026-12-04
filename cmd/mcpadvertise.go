package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
)

// mcpAdvertiser decides which MCP tools the model is shown (gem-agent ADR-0083).
// Every server's tools are registered; under [mcp].advertise =
// "on-request" only a loaded tool is advertised — loaded by the model
// through mcp_load (a whole server) or find_tools (single tools), or by
// the operator through [mcp].preload, a --allow grant naming the server
// or the tool, or /mcp load. A withheld tool (flagged by the librarian)
// is advertised to nobody whatever else says, and the same predicate
// refuses it at dispatch (gem-agent ADR-0083 §1, §6).
//
// Loads staged by a tool are applied by the agent loop, not by the
// tool: a tool's Run is on its own goroutine and may be abandoned
// (gem-agent ADR-0065), so a tool stages under its call id and the loop's
// AfterTool hook commits or discards the stage with the call's fate.
type mcpAdvertiser struct {
	mu        sync.Mutex
	onRequest bool
	// preload names servers advertised from the start, as configured or
	// sanitised; preloadTools names single tools a --allow grant named.
	preload      map[string]bool
	preloadTools map[string]bool
	// loadedServers and loadedTools are what the session has loaded;
	// owner maps a registered tool name to its server and present is
	// every server that registered tools — both rebuilt from the
	// inventory after every connect or reconnect.
	loadedServers map[string]bool
	loadedTools   map[string]bool
	withheld      map[string]string // registered name -> the librarian's reason
	owner         map[string]string
	present       map[string]bool
	// about is each server's first sentence about itself, from the
	// inventory (design B-cmd-06).
	about map[string]string
	// formsOmitted are the servers whose forms the system prompt could
	// not show from the start (design §18.5), as last composed.
	formsOmitted map[string]bool
	pending      map[string]*pendingLoad // call id -> staged effect
	// dead remembers the ids of abandoned calls (a bounded ring): a
	// Run that stages after its call was abandoned finds its id here
	// and is dropped, instead of leaving an entry nobody reaps.
	dead     map[string]bool
	deadRing []string
	// log receives the mcp_advertise records a resumed session replays
	// (gem-agent ADR-0083 §8); nil logs nothing.
	log agent.SessionLog
}

// pendingLoad is one tool call's staged effect.
type pendingLoad struct {
	servers  []string
	tools    []string
	withheld map[string]string
}

// mcpAdvertiseRecord is the transcript record of a committed load: what
// a resumed session re-advertises. Only what the load newly advertised
// is recorded, and only when it advertised something; withheld tools
// are deliberately absent — flags are not persisted (gem-agent ADR-0083 §6).
type mcpAdvertiseRecord struct {
	Servers []string `json:"servers,omitempty"`
	Tools   []string `json:"tools,omitempty"`
}

const (
	// MCPLoadName is the built-in that advertises one server's tools.
	MCPLoadName = "mcp_load"
	// mcpAdvertiseKind is the transcript record kind of a committed load.
	mcpAdvertiseKind = "mcp_advertise"
	// catalogSentenceCap bounds the one-line description mcp_load
	// returns per tool, in runes.
	catalogSentenceCap = 160
	// deadRingSize bounds the abandoned-id memory.
	deadRingSize = 64
)

func newMCPAdvertiser(onRequest bool, preload []string, allow []string, log agent.SessionLog) *mcpAdvertiser {
	a := &mcpAdvertiser{onRequest: onRequest, preload: map[string]bool{}, preloadTools: map[string]bool{}, log: log, dead: map[string]bool{}}
	for _, name := range preload {
		if name = strings.TrimSpace(name); name != "" {
			a.preload[name] = true
		}
	}
	servers, toolNames := grantsFromAllow(allow)
	for _, name := range servers {
		a.preload[name] = true
	}
	for _, name := range toolNames {
		a.preloadTools[name] = true
	}
	a.reset()
	return a
}

// grantsFromAllow reads what a --allow grant names: mcp__<server>__* is
// the operator's declaration that this run needs the server, and
// mcp__<server>__<tool> that it needs that tool — either is advertised
// from the start, since a pipeline must not depend on the model
// remembering to load (gem-agent ADR-0083 §7). Names are the sanitised ones the
// prefix carries; setInventory matches servers under either spelling
// and tools by their registered name.
func grantsFromAllow(patterns []string) (servers, toolNames []string) {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		rest, ok := strings.CutPrefix(p, "mcp__")
		if !ok {
			continue
		}
		if server, ok := strings.CutSuffix(rest, "__*"); ok {
			if server != "" && !strings.Contains(server, "__") {
				servers = append(servers, server)
			}
			continue
		}
		if server, tool, ok := strings.Cut(rest, "__"); ok && server != "" && tool != "" && tool != "*" {
			toolNames = append(toolNames, p)
		}
	}
	return servers, toolNames
}

// reset returns to the starting state: preloaded servers and tools only,
// nothing withheld, nothing staged.
func (a *mcpAdvertiser) reset() {
	a.loadedServers = map[string]bool{}
	a.loadedTools = map[string]bool{}
	a.withheld = map[string]string{}
	a.pending = map[string]*pendingLoad{}
	for name := range a.preload {
		a.loadedServers[name] = true
	}
	a.resolvePreload()
}

// resolvePreload marks present servers named by a preload under either
// spelling (the configured name, or the sanitised name a --allow pattern
// carries), and registered tools a --allow grant named.
func (a *mcpAdvertiser) resolvePreload() {
	for want := range a.preload {
		for server := range a.present {
			if want == server || want == sanitizeToolName(server) {
				a.loadedServers[server] = true
			}
		}
	}
	for name := range a.preloadTools {
		if _, ok := a.owner[name]; ok {
			a.loadedTools[name] = true
		}
	}
}

// Reset is /clear's: a cleared session starts unloaded, preloads aside,
// and its flags start over — they belong to the session that made them.
func (a *mcpAdvertiser) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reset()
}

// setInventory rebuilds the tool→server map from what the servers
// registered, keeping only names the registry actually holds — the
// inventory also lists the names an exclusion removed, and those are
// not tools (gem-agent ADR-0077). Loads survive by name across a reconnect
// (gem-agent ADR-0083 §8): a server or tool that is still there stays loaded;
// the flags are cleared, because the descriptions may have changed
// and the next librarian call judges them again.
func (a *mcpAdvertiser) setInventory(inv mcpInventory, registered func(server, name string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.owner = map[string]string{}
	a.present = map[string]bool{}
	a.about = map[string]string{}
	for server, text := range inv.instructions {
		// {{DATA_TAG}} is defused as in the forms (design §18.5): the
		// agent expands it to the tool-result tag each time it sends
		// the system prompt, and this sentence is not inside any wrap
		// (pre-release verification). On the final text: folding drops
		// format runes, so a token split by one would come back whole.
		if first := firstSentence(tools.OneLine(text)); first != "" {
			a.about[server] = strings.ReplaceAll(clipRunes(first, catalogSentenceCap), "{{DATA_TAG}}", "{{DATA-TAG}}")
		}
	}
	for server, names := range inv.registered {
		has := false
		for _, n := range names {
			if strings.HasPrefix(n, mcpToolPrefix(server)) && (registered == nil || registered(server, n)) {
				a.owner[n] = server
				has = true
			}
		}
		if has {
			a.present[server] = true
		}
	}
	a.withheld = map[string]string{}
	a.resolvePreload()
}

// Declare is the agent's declaration predicate under on-request
// (nagent design §18.2): the built-ins only — find_tools, mcp_load and
// mcp_call among them — and no MCP tool, whatever is loaded, so the
// declarations do not change by a byte during a session.
func (a *mcpAdvertiser) Declare(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, isMCP := a.owner[name]; isMCP {
		return false
	}
	return !strings.HasPrefix(name, "mcp__")
}

// mcpCallState is what dispatch makes of a call to a registered tool.
type mcpCallState int

const (
	mcpCallOK        mcpCallState = iota
	mcpCallWithheld               // the librarian withheld it
	mcpCallNotLoaded              // neither loaded nor shown from the start
)

// CallState is today's Advertise, as the dispatch side of it: a
// built-in is callable; a withheld MCP tool never; otherwise an MCP
// tool when everything is advertised, or its server or itself is
// loaded (preload and --allow included).
func (a *mcpAdvertiser) CallState(name string) mcpCallState {
	a.mu.Lock()
	defer a.mu.Unlock()
	server, isMCP := a.owner[name]
	if !isMCP {
		if strings.HasPrefix(name, "mcp__") && a.onRequest {
			return mcpCallNotLoaded
		}
		return mcpCallOK
	}
	if _, held := a.withheld[name]; held {
		return mcpCallWithheld
	}
	if !a.onRequest || a.loadedServers[server] || a.loadedTools[name] {
		return mcpCallOK
	}
	return mcpCallNotLoaded
}

// Present reports whether a server registered tools this session, by
// its exact configured name.
func (a *mcpAdvertiser) Present(server string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.present[server]
}

// IsWithheld reports whether the librarian withheld a tool.
func (a *mcpAdvertiser) IsWithheld(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, held := a.withheld[name]
	return held
}

// ShownFromStart lists, sorted, the registered names whose forms the
// system prompt shows from the start under on-request (design §18.5):
// every tool of a server [mcp].preload or a --allow grant names, under
// either spelling, and every tool a --allow grant names — withheld
// tools left out. A load by the model or the operator is not among
// them. Nil under "all".
func (a *mcpAdvertiser) ShownFromStart() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.onRequest {
		return nil
	}
	var out []string
	for name, server := range a.owner {
		if _, held := a.withheld[name]; held {
			continue
		}
		if a.preloaded(server) || a.preloadTools[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// SetFormsOmitted records the servers whose forms the system prompt
// could not show from the start, for /mcp's status.
func (a *mcpAdvertiser) SetFormsOmitted(servers []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.formsOmitted = map[string]bool{}
	for _, s := range servers {
		a.formsOmitted[s] = true
	}
}

// preloaded reports whether a preload or a --allow grant names server.
// Caller holds mu.
func (a *mcpAdvertiser) preloaded(server string) bool {
	return a.preload[server] || a.preload[sanitizeToolName(server)]
}

// Stage records a tool call's effect under its id, to be applied by
// AfterTool when the loop accepts the call's result — the empty id
// included, which a caller outside the loop commits the same way. A
// stage arriving after its call was abandoned is dropped.
func (a *mcpAdvertiser) Stage(callID string, servers, toolNames []string, withheld map[string]string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dead[callID] {
		return
	}
	a.pending[callID] = &pendingLoad{servers: servers, tools: toolNames, withheld: withheld}
}

// apply commits one staged effect and records what it newly advertised.
// Caller holds mu.
func (a *mcpAdvertiser) apply(p *pendingLoad, record bool) bool {
	changed := false
	rec := mcpAdvertiseRecord{}
	for _, s := range p.servers {
		if a.present[s] && !a.loadedServers[s] {
			a.loadedServers[s] = true
			rec.Servers = append(rec.Servers, s)
			changed = true
		}
	}
	for _, n := range p.tools {
		if _, ok := a.owner[n]; ok && !a.loadedTools[n] && !a.loadedServers[a.owner[n]] {
			a.loadedTools[n] = true
			rec.Tools = append(rec.Tools, n)
			changed = true
		}
	}
	for n, why := range p.withheld {
		if _, ok := a.owner[n]; ok {
			if _, held := a.withheld[n]; !held {
				changed = true
			}
			a.withheld[n] = why
		}
	}
	if record && a.log != nil && (len(rec.Servers) > 0 || len(rec.Tools) > 0) {
		_ = a.log.Log(mcpAdvertiseKind, rec)
	}
	return changed
}

// AfterTool is the agent's hook (gem-agent ADR-0083 §3): the call's staged effect
// is committed when the loop accepted the result and discarded when the
// call was abandoned. Returns whether the declarations changed — never
// under on-request, where a load makes tools callable through mcp_call
// and declares nothing (nagent design §18.2).
func (a *mcpAdvertiser) AfterTool(tc llm.ToolCall, abandoned bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.pending[tc.ID]
	delete(a.pending, tc.ID)
	if abandoned {
		a.remember(tc.ID)
		return false
	}
	if !ok {
		return false
	}
	return a.apply(p, true) && !a.onRequest
}

// remember adds an abandoned call id to the bounded ring. Caller holds mu.
func (a *mcpAdvertiser) remember(id string) {
	if a.dead[id] {
		return
	}
	a.dead[id] = true
	a.deadRing = append(a.deadRing, id)
	if len(a.deadRing) > deadRingSize {
		delete(a.dead, a.deadRing[0])
		a.deadRing = a.deadRing[1:]
	}
}

// LoadServerNow advertises one server at the operator's request (/mcp
// load) — between turns, so applied at once. Unknown names are refused
// with the names that exist. The operator's load also lifts the
// librarian's flags on that server: it is the override gem-agent ADR-0083 §6
// names.
func (a *mcpAdvertiser) LoadServerNow(server string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.present[server] {
		return a.unknownServer(server)
	}
	a.apply(&pendingLoad{servers: []string{server}}, true)
	for n, s := range a.owner {
		if s == server {
			delete(a.withheld, n)
		}
	}
	return nil
}

// replayLoads re-advertises what a transcript recorded (gem-agent ADR-0083 §8),
// writing no new record — the transcript already holds the one being
// replayed. Names that are gone are returned, not skipped silently.
func (a *mcpAdvertiser) replayLoads(servers, toolNames []string) (loaded int, missing []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := &pendingLoad{}
	for _, s := range servers {
		if a.present[s] {
			p.servers = append(p.servers, s)
			loaded++
		} else {
			missing = append(missing, s)
		}
	}
	for _, n := range toolNames {
		if _, ok := a.owner[n]; ok {
			p.tools = append(p.tools, n)
			loaded++
		} else {
			missing = append(missing, n)
		}
	}
	a.apply(p, false)
	return loaded, missing
}

func (a *mcpAdvertiser) unknownServer(server string) error {
	known := a.servers()
	if len(known) == 0 {
		return errors.New("no MCP server registered tools this session")
	}
	return fmt.Errorf("no MCP server named %q this session; the servers are: %s", server, strings.Join(known, ", "))
}

// servers lists the present servers, sorted. Caller holds mu.
func (a *mcpAdvertiser) servers() []string {
	var out []string
	for s := range a.present {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Servers lists the present servers, sorted.
func (a *mcpAdvertiser) Servers() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.servers()
}

// ServerTools lists a server's registered tool names, sorted.
func (a *mcpAdvertiser) ServerTools(server string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.serverTools(server)
}

func (a *mcpAdvertiser) serverTools(server string) []string {
	var names []string
	for n, s := range a.owner {
		if s == server {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// Loaded reports whether the model has the server's tools.
func (a *mcpAdvertiser) Loaded(server string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.onRequest || a.loadedServers[server]
}

// Status describes one server's advertisement for /mcp: "" under
// "all" (nothing to say), otherwise what of it the model can see.
func (a *mcpAdvertiser) Status(server string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.onRequest {
		if n := a.withheldCount(server); n > 0 {
			return fmt.Sprintf("%d withheld", n)
		}
		return ""
	}
	names := a.serverTools(server)
	loaded, held := 0, 0
	for _, n := range names {
		if _, h := a.withheld[n]; h {
			held++
			continue
		}
		if a.loadedServers[server] || a.loadedTools[n] {
			loaded++
		}
	}
	var parts []string
	switch {
	case (a.preloaded(server) || a.preloadedToolCount(server) > 0) && a.formsOmitted[server]:
		parts = append(parts, "its forms not shown from the start")
	case a.preloaded(server):
		parts = append(parts, "shown from the start")
	case a.preloadedToolCount(server) > 0:
		parts = append(parts, fmt.Sprintf("%d shown from the start", a.preloadedToolCount(server)))
	}
	switch {
	case loaded == 0:
		parts = append(parts, "not loaded")
	case loaded == len(names)-held:
		parts = append(parts, "loaded")
	default:
		parts = append(parts, fmt.Sprintf("%d of %d loaded", loaded, len(names)-held))
	}
	if held > 0 {
		parts = append(parts, fmt.Sprintf("%d withheld", held))
	}
	return strings.Join(parts, ", ")
}

// preloadedToolCount counts the tools of server a --allow grant names
// singly. Caller holds mu.
func (a *mcpAdvertiser) preloadedToolCount(server string) int {
	n := 0
	for name := range a.preloadTools {
		if a.owner[name] == server {
			n++
		}
	}
	return n
}

func (a *mcpAdvertiser) withheldCount(server string) int {
	n := 0
	for name := range a.withheld {
		if a.owner[name] == server {
			n++
		}
	}
	return n
}

// WithheldTool is one librarian flag, for /mcp.
type WithheldTool struct{ Name, Why string }

// Withheld lists the flagged tools, sorted by name.
func (a *mcpAdvertiser) Withheld() []WithheldTool {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []WithheldTool
	for n, why := range a.withheld {
		out = append(out, WithheldTool{n, why})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Counts reports registered, advertised and withheld MCP tool counts
// (agent_info, gem-agent ADR-0083 §8).
func (a *mcpAdvertiser) Counts() (registered, advertised, withheld int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for n, s := range a.owner {
		registered++
		if _, h := a.withheld[n]; h {
			withheld++
			continue
		}
		if !a.onRequest || a.loadedServers[s] || a.loadedTools[n] {
			advertised++
		}
	}
	return
}

// PromptLines renders the server list the system prompt carries under
// on-request (gem-agent ADR-0083 §5): one line per present server with its tool
// count. Nothing under "all" — the declarations say it all.
func (a *mcpAdvertiser) PromptLines() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.onRequest {
		return nil
	}
	var out []string
	for _, s := range a.servers() {
		out = append(out, a.promptLine(s))
	}
	return out
}

// PromptLineOf is server's line of PromptLines, "" when it has none
// (/mcp's sizes, design §19.7).
func (a *mcpAdvertiser) PromptLineOf(server string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.onRequest || !a.present[server] {
		return ""
	}
	return a.promptLine(server)
}

// promptLine is one server's line of the system prompt's list. a.mu is held.
func (a *mcpAdvertiser) promptLine(s string) string {
	line := fmt.Sprintf("- %s (%d tools)", s, len(a.serverTools(s)))
	// What the server said about itself, its first sentence (design
	// B-cmd-06, from lagent 8c9ad65 cmd/mcp.go:232): the name alone
	// often does not say what a server is for.
	if about := a.about[s]; about != "" {
		// Quoted and attributed: it is the server's own words, and
		// a line of the system prompt (security review of ebc9b79).
		line += fmt.Sprintf(" — the server says: %q", about)
	}
	return line
}

// toolLine renders one tool for a load list (design §18.6): its shown
// name and the first sentence of its description as the server wrote
// it, folded to one line first, so a description with a newline cannot
// add lines of its own to the list, such as a tool the server does not
// have (gem-agent 09d0ee3; lagent#3).
func toolLine(t *tools.Tool) string {
	desc := ""
	if t.MCP != nil {
		desc = firstSentence(tools.OneLine(t.MCP.RawDescription))
	}
	return fmt.Sprintf("  - %s: %s", t.MCPShownName(), clipRunes(desc, catalogSentenceCap))
}

// mcpLoadNames reads mcp_load's tools: trimmed, empty ones dropped,
// each name once.
func mcpLoadNames(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	raw, ok := v.([]any)
	if !ok {
		return nil, errors.New("tools must be an array of tool names")
	}
	seen := map[string]bool{}
	var out []string
	for _, x := range raw {
		s, _ := x.(string)
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// registerMCPLoadTool registers mcp_load (gem-agent ADR-0083 §4; nagent
// design §18.6), in two steps. With a server only, it loads the server
// and lists its tools one line each; with tools, it returns those tools'
// forms and loads only them when the server is not loaded. Either load
// is staged under the call id and applied by the loop. Withheld tools
// are neither listed nor formed, only counted: the flag exists to keep
// their text out of the model's context, and they cannot be called.
func registerMCPLoadTool(registry *tools.Registry, adv *mcpAdvertiser) error {
	return registry.Register(&tools.Tool{
		Name:        MCPLoadName,
		Description: mcpLoadDescription,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"server": map[string]any{"type": "string", "description": "the server name exactly as the system prompt lists it"},
				"tools": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
					"description": fmt.Sprintf("tool names from the server's list, at most %d, to get their full forms", mcpLoadMaxTools)},
			},
			"required": []string{"server"},
		},
		Mutating: false,
		Run: func(ctx context.Context, args map[string]any) (string, error) {
			server, _ := args["server"].(string)
			server = strings.TrimSpace(server)
			if server == "" {
				return "", errors.New("server is required")
			}
			names, err := mcpLoadNames(args["tools"])
			if err != nil {
				return "", err
			}
			if len(names) > mcpLoadMaxTools {
				return "", fmt.Errorf("at most %d tools at a time; nothing was loaded", mcpLoadMaxTools)
			}
			adv.mu.Lock()
			present := adv.present[server]
			already := !adv.onRequest || adv.loadedServers[server]
			var listed []string
			held := 0
			for _, n := range adv.serverTools(server) {
				if _, h := adv.withheld[n]; h {
					held++
					continue
				}
				listed = append(listed, n)
			}
			if !present {
				err = adv.unknownServer(server)
			}
			adv.mu.Unlock()
			if err != nil {
				return "", err
			}
			if len(names) > 0 {
				return mcpLoadForms(ctx, registry, adv, server, names, already), nil
			}
			adv.Stage(tools.CallID(ctx), []string{server}, nil, nil)
			var lines []*tools.Tool
			for _, n := range listed {
				if t, ok := registry.Get(n); ok && t.MCP != nil {
					lines = append(lines, t)
				}
			}
			mcpToolsByShownName(lines)
			var b strings.Builder
			if already {
				fmt.Fprintf(&b, "%s is already loaded; call its tools with mcp_call. Before calling a tool the first time, get its form with mcp_load and tools. Its tools:\n", server)
			} else {
				fmt.Fprintf(&b, "%s loaded; call its tools with mcp_call. Before calling a tool the first time, get its form with mcp_load and tools. Its tools:\n", server)
			}
			for _, t := range lines {
				b.WriteString(toolLine(t) + "\n")
			}
			if held > 0 {
				fmt.Fprintf(&b, "%d tool(s) of this server are withheld this session; the operator can see them with /mcp.\n", held)
			}
			return b.String(), nil
		},
	})
}

// mcpLoadForms is mcp_load with tools: the named tools' forms, those
// the server does not have, and how many it named are withheld. When
// the server is not loaded, only the tools formed are loaded.
func mcpLoadForms(ctx context.Context, registry *tools.Registry, adv *mcpAdvertiser, server string, names []string, already bool) string {
	var found []*tools.Tool
	var missing, load []string
	held := 0
	for _, n := range names {
		t, ok := registry.FindMCP(server, n)
		switch {
		case !ok:
			missing = append(missing, mcpCallValue(n))
		case adv.IsWithheld(t.Name):
			held++
		default:
			found = append(found, t)
			load = append(load, t.Name)
		}
	}
	if !already && len(load) > 0 {
		adv.Stage(tools.CallID(ctx), nil, load, nil)
	}
	var b strings.Builder
	if len(found) > 0 {
		fmt.Fprintf(&b, "Forms of %s's tools; call them with mcp_call:\n", server)
		for _, t := range found {
			b.WriteString(mcpForm(t) + "\n")
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(&b, "Not tools of %s: %s\n", server, strings.Join(missing, ", "))
	}
	if held > 0 {
		fmt.Fprintf(&b, "%d tool(s) you named are withheld this session; the operator can see them with /mcp.\n", held)
	}
	return b.String()
}

// replayAdvertised re-advertises what a restored transcript loaded
// (gem-agent ADR-0083 §8): every mcp_advertise record. Names that are gone are
// returned so the resume notes can say so.
func replayAdvertised(path string, adv *mcpAdvertiser) (loaded int, missing []string, err error) {
	err = session.Scan(path, func(kind string, _ time.Time, data json.RawMessage) error {
		if kind != mcpAdvertiseKind {
			return nil
		}
		var rec mcpAdvertiseRecord
		if json.Unmarshal(data, &rec) != nil {
			return nil
		}
		n, gone := adv.replayLoads(rec.Servers, rec.Tools)
		loaded += n
		missing = append(missing, gone...)
		return nil
	})
	return loaded, missing, err
}
