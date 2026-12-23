package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/background"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/hooks"
	"github.com/nlink-jp/nagent/internal/mcp"
	"github.com/nlink-jp/nagent/internal/mcpfilter"
	"github.com/nlink-jp/nagent/internal/memory"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/skills"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/trustpin"
	"github.com/nlink-jp/nagent/internal/uitext"
	"github.com/nlink-jp/nagent/internal/workdir"
	"github.com/nlink-jp/nlk/guard"
)

// The state holders (gem-agent ADR-0124 §1, §2.3): what /clear or a reload
// replaces lives in a holder, shared by pointer, so whatever was built
// before the change and must follow it reads through the holder — as it
// read through a closure over runREPL's locals before.

// transcript is the session's log: the state directory it lives under,
// the logger in use and its identity. /clear replaces the logger.
type transcript struct {
	sessionDir    string
	sessionDirErr error
	// sessionLog is the logger as the agent sees it: nil, not a nil
	// *session.Logger, when there is none.
	sessionLog  agent.SessionLog
	curLog      *session.Logger
	sessionPath string
	sessionID   string
}

// log records to the transcript in use, and records nothing when there
// is none — the one nil-safe path for the session's own records (gem-agent ADR-0124
// §2.2). /clear's report to the old transcript went through a nil
// *session.Logger here once, and panicked.
func (t *transcript) log(kind string, data any) error {
	if t.sessionLog == nil {
		return nil
	}
	return t.sessionLog.Log(kind, data)
}

// workArea is the session work directory (gem-agent ADR-0058); "" when there is
// none. /clear rotates it.
type workArea struct {
	workDir string
}

// grantHolder is what the project's trust lets this session load
// (gem-agent ADR-0074); every pin check rewrites its excluded set.
type grantHolder struct {
	grant projectGrant
}

// persistentState is the persistent-file snapshot (gem-agent ADR-0074 §3/§4) and
// where it is kept between sessions.
type persistentState struct {
	persistentSnap    map[string]string
	persistentPath    string
	persistentPathErr error
}

// projectContent is what the session read from the project: the
// instruction files, the skills and the memory section of the prompt.
type projectContent struct {
	projectContext string
	contextLabels  []string
	contextNotes   []string
	skillsList     []skills.Skill
	memorySection  string
	// memBase is the memory root, "" when memory is off: /remember and
	// /forget write there, and /clear re-reads it (design B-cmd-20).
	memBase string
}

// mcpSet is the connected MCP servers and the filter they were connected
// under.
type mcpSet struct {
	mcpClients []*mcp.Client
	mcpSummary []string
	mcpInv     mcpInventory
	mcpFilter  mcpfilter.Filter
	// mcpOnly, when set, names the servers a worker's child may start
	// (design §11.4): a server none of whose tools the runbook declares
	// is not started at all.
	mcpOnly func(server string) bool
}

// liveSession owns the holders after startup and the parts its methods
// call into. Its methods are the session's post-startup mutators; they run
// between turns only — a slash command cannot run while a turn is in
// flight — so one writer at a time is the rule, and nothing locks.
type liveSession struct {
	// workerChild marks a worker's child (design §11.5).
	workerChild bool
	// onDenied counts a worker child's denied calls (design §16.3); nil
	// in every other session.
	onDenied func(source string)
	// calls keeps a worker child's tool calls (design §31.8); nil in every
	// other session.
	calls agent.CallLog
	// shellReadOnly holds the shell to the read lane: a worker child whose
	// runbook may only run read-only commands (design §12.2, G3).
	shellReadOnly bool
	// operatorMessages counts the operator's messages: save_runbook asks
	// at most once per message (design §12.3).
	operatorMessages atomic.Int64
	// runbooks is the runbook desk (design §12.3); nil where the drafting
	// tools are not registered.
	runbooks *runbookDesk
	// bg holds the alarms (design §20); nil where they are not offered
	// (backgroundAllowed). notices carries their notices to the TUI.
	bg      *background.Manager
	notices *noticeQueue
	// carryJobs is set while /clear answered "continue" runs: clear
	// moves the jobs' output files, and movedOutputs is what moved
	// where, for the held notices (design §20.11).
	carryJobs    bool
	movedOutputs map[string]string
	// atTerminal: standard input and output are both a terminal (G8).
	atTerminal bool
	// startPrompt is where the start stage asks (design §30.4);
	// resumeSwitch what the resume found about the model, told once the
	// telemetry sink exists (§30.11).
	startPrompt  startPrompt
	resumeSwitch *resumeSwitch
	// modelMu guards the assignment, backend and models against the
	// readers off the session's goroutine (design §30.6); windowMu orders
	// a window lookup's answer against a switch. mainModels are the main
	// models this process used, for /usage; librarianLang find_tools'
	// language; rbRunner the /riskbook runner, whose model /model
	// replaces.
	modelMu       sync.RWMutex
	windowMu      sync.Mutex
	mainModels    []string
	librarianLang string
	rbRunner      *riskbookRunner
	*transcript
	*workArea
	*grantHolder
	*persistentState
	*projectContent
	*mcpSet
	// title is the session's title (design §26.3).
	title *sessionTitle

	ctx            context.Context
	version        string
	cfg            *config.Config
	msgs           *uitext.Messages
	stderr         io.Writer
	projectDir     string
	projectTrusted bool
	policyFile     *config.PolicyFile
	policyPath     string
	projectCfg     *config.ProjectConfig
	registry       *tools.Registry
	shellExec      *liveExec
	sandboxOn      bool
	granter        *dirGranter
	watch          *addedWatch
	adv            *mcpAdvertiser
	// formsTag wraps the MCP forms the system prompt shows from the
	// start (nagent design §18.5), one per session; formsShown and
	// formsOmitted are what the last composition showed and the servers
	// whose forms could not be wrapped.
	formsTag     guard.Tag
	formsShown   int
	formsOmitted []string
	backend      modelClient
	// models is the bundle in use (design §30.6): replaced whole by
	// /model, between turns; read when needed, never kept.
	models      *models
	sink        *telemetry.Sink
	surf        *surface
	hookRunner  *hooks.Runner
	hookSession hooks.Session
	dates       sessionDates
	ag          *agent.Agent
	settings    *settingsStore
}

func newLiveSession() *liveSession {
	return &liveSession{
		transcript:      &transcript{},
		workArea:        &workArea{},
		grantHolder:     &grantHolder{},
		persistentState: &persistentState{},
		projectContent:  &projectContent{},
		mcpSet:          &mcpSet{},
		title:           &sessionTitle{},
	}
}

// reportPersistent says on out what this session added, changed or
// removed among the project's persistent files, and records it. The
// caller names out: at exit the terminal, at /clear the command's
// output — under the TUI a write to the startup stream is covered by
// the next redraw (gem-agent ADR-0124 addendum, Found 4).
func (sess *liveSession) reportPersistent(reason string, out io.Writer, log func(kind string, data any) error) {
	now, a, c, r, cut := persistentReport(sess.persistentSnap, func() (map[string]string, bool) { return trustpin.Snapshot(sess.projectDir) })
	if cut {
		fmt.Fprintf(out, "note: change detection covers the first %d files under the project only\n", trustpin.WalkEntries)
	}
	if len(a)+len(c)+len(r) > 0 || cut {
		if len(a)+len(c)+len(r) > 0 {
			fmt.Fprintf(out, sess.msgs.PersistentSessionFmt+"\n", describeSnapshotDiff(a, c, r))
		}
		if log != nil {
			_ = log("persistent_changes", map[string]any{"reason": reason, "added": a, "changed": c, "removed": r, "cut": cut})
		}
	}
	sess.persistentSnap = now
	if sess.persistentPathErr == nil {
		_ = savePersistentSnapshot(sess.persistentPath, now)
	}
}

func (sess *liveSession) composeSystem() string {
	return agent.JoinParts(sess.composeParts())
}

// composeParts is the system prompt as its named parts (design §19.3),
// in the order the prompt holds them.
func (sess *liveSession) composeParts() []agent.PromptPart {
	parts := systemPromptPartsOn(sess.cfg.Uses.Main.Profile.Kind, sess.projectDir, sess.workDir, sess.projectContext, sess.dates, sess.registry.AddedDirs()...)
	parts = append(parts,
		agent.PromptPart{Name: agent.PartSkills, Text: skills.PromptSection(sess.skillsList)},
		agent.PromptPart{Name: agent.PartMemory, Text: sess.memorySection})
	return append(parts, mcpOnRequestParts(sess.adv.PromptLines(), sess.composePreload())...)
}

// recompose rebuilds the system prompt; cause is why (design §19.3).
func (sess *liveSession) recompose(cause string) {
	sess.ag.SetSystemParts(sess.composeParts(), cause)
}

// formsOmittedNotes phrases each server whose forms could not be shown
// from the start, for the banner, a one-shot run's stderr and /mcp.
func (sess *liveSession) formsOmittedNotes() []string {
	var out []string
	for _, s := range sess.formsOmitted {
		out = append(out, fmt.Sprintf("MCP server %q: its tool text contains this session's prompt tag, so its forms are not shown from the start; the model can still load them with mcp_load", s))
	}
	return out
}

// mcpOnRequestCounts is what startup and /mcp say under on-request
// (nagent design §18.10): the forms shown from the start, the MCP tools
// callable through mcp_call (shown from the start and loaded), and the
// tools declared to the model, built-ins included.
func (sess *liveSession) mcpOnRequestCounts() (shown, callable, declared int) {
	_, callable, _ = sess.adv.Counts()
	for _, t := range sess.registry.List() {
		if sess.adv.Declare(t.Name) {
			declared++
		}
	}
	return sess.formsShown, callable, declared
}

// mcpSizes is /mcp's sizes for this session, servers sorted.
func (sess *liveSession) mcpSizes() []string {
	onRequest := sess.cfg.MCP.OnRequest()
	var sizes []mcpServerSize
	if onRequest {
		forms := mcpFormsBytes(sess.registry, sess.adv.ShownFromStart(), sess.formsOmitted)
		for _, s := range sess.adv.Servers() {
			line := sess.adv.PromptLineOf(s)
			if line == "" {
				continue
			}
			sizes = append(sizes, mcpServerSize{Server: s, LineBytes: len(line) + 1, FormsBytes: forms[s]})
		}
	} else {
		for s, v := range mcpDeclSizes(sess.registry, sess.ag.DeclaredSizes()) {
			sizes = append(sizes, mcpServerSize{Server: s, Declared: v[0], DeclBytes: v[1]})
		}
		sort.Slice(sizes, func(i, j int) bool { return sizes[i].Server < sizes[j].Server })
	}
	return mcpSizeLines(onRequest, sizes)
}

// mcpHeader is /mcp's leading lines under on-request; nil under "all".
func (sess *liveSession) mcpHeader() func() []string {
	if !sess.cfg.MCP.OnRequest() {
		return nil
	}
	return func() []string {
		shown, callable, declared := sess.mcpOnRequestCounts()
		lines := []string{fmt.Sprintf("  declared to the model: %d tools · callable through mcp_call: %d MCP tools (%d shown from the start)", declared, callable, shown)}
		for _, n := range sess.formsOmittedNotes() {
			lines = append(lines, "  "+n)
		}
		return lines
	}
}

// preloadedForms counts the forms the system prompt shows from the
// start, as composePreload would render them now (telemetry's
// mcp_preloaded_tools, design §18.11).
//
// -1 under "all", where the attribute is not written.
func (sess *liveSession) preloadedForms() int {
	if !sess.cfg.MCP.OnRequest() {
		return -1
	}
	_, n, _ := mcpPreloadForms(sess.registry, sess.adv.ShownFromStart(), sess.formsTag)
	return n
}

// composePreload renders the forms shown from the start and keeps what
// it showed and left out, for the banner, /mcp and telemetry.
func (sess *liveSession) composePreload() string {
	block, n, omitted := mcpPreloadForms(sess.registry, sess.adv.ShownFromStart(), sess.formsTag)
	sess.formsShown, sess.formsOmitted = n, omitted
	sess.adv.SetFormsOmitted(omitted)
	return block
}

// syncAdvertised follows an inventory change (a reconnect, from
// /mcp reload or the settings panel): the advertiser re-resolves
// its sets, the declarations are rebuilt, and the system prompt's
// server list is recomposed (gem-agent ADR-0083 §5, §8). ag is set below and
// every caller runs after that.
func (sess *liveSession) syncAdvertised(cause string) {
	sess.adv.setInventory(sess.mcpInv, registeredIn(sess.registry))
	sess.ag.RefreshTools(cause)
	sess.recompose(cause)
}

// --- in-session integration reload (gem-agent ADR-0039) ---
// Both closures reuse the startup code paths and the startup trust
// verdict — a reload can never widen what the trust gate allowed.
// They run only between turns (slash commands cannot be queued), so
// reassigning the captured variables is single-writer safe.
// reconnectMCP is /mcp reload; /clear calls it after its own pin
// check, so recheck is false there and the note is not printed twice.
func (sess *liveSession) reconnectMCP(recheck bool) string {
	if !sess.cfg.MCP.Enabled {
		return sess.msgs.MCPDisabled
	}
	sess.registry.RemoveByPrefix("mcp__")
	for _, c := range sess.mcpClients {
		c.Close()
	}
	// Warnings go into the command output: under the TUI a stderr
	// write would corrupt the display.
	var warn bytes.Buffer
	// A changed .mcp.json is re-checked against its pin first
	// (gem-agent ADR-0074); mid-session there is nobody at a prompt, so a
	// change is left out and named.
	if recheck {
		var pinNotes []string
		sess.grant.excluded, pinNotes = checkPins(sess.cfg, sess.policyFile, sess.policyPath, sess.projectDir, sess.projectTrusted, false, nil, &warn, sess.msgs)
		for _, n := range pinNotes {
			fmt.Fprintf(&warn, "%s\n", n)
		}
	}
	sess.mcpClients, sess.mcpSummary, sess.mcpInv = connectMCPServers(sess.ctx, sess.cfg, sess.projectDir, sess.version, sess.registry, &warn, sess.grant, sess.mcpFilter, sess.mcpOnly)
	// Loads survive a reconnect by name; the librarian's flags do
	// not (gem-agent ADR-0083 §8). The server list in the system prompt
	// follows the inventory, as the skills section follows a
	// skills reload.
	sess.syncAdvertised(agent.CauseMCPReload)
	mcpTools := 0
	for _, t := range sess.registry.List() {
		if strings.HasPrefix(t.Name, "mcp__") {
			mcpTools++
		}
	}
	// The panel reads this snapshot; only a panel-driven reload used
	// to refresh it, so a server added to .mcp.json and picked up by
	// `/mcp reload` had no row and could not be excluded until some
	// other toggle healed it (pre-release review).
	sess.settings.inv = sess.mcpInv
	sess.sink.Reload("mcp", len(sess.mcpClients), mcpTools)
	_ = sess.log("mcp_reload", map[string]any{
		"servers": len(sess.mcpClients), "tools": mcpTools})
	var b strings.Builder
	fmt.Fprintf(&b, sess.msgs.MCPReloadedFmt, len(sess.mcpClients), mcpTools)
	for _, s := range sess.mcpSummary {
		b.WriteString("  " + s + "\n")
	}
	if warn.Len() > 0 {
		b.WriteString(warn.String())
	}
	return b.String()
}

// loadMCP is /mcp load <server>: the operator advertises a server
// by hand, lifting the librarian's flags on it (gem-agent ADR-0083 §6).
// Between turns, so the declarations are rebuilt here.
func (sess *liveSession) loadMCP(server string) string {
	if !sess.cfg.MCP.OnRequest() {
		return sess.msgs.MCPAllAdvertised
	}
	if err := sess.adv.LoadServerNow(server); err != nil {
		return "error: " + err.Error() + "\n"
	}
	sess.ag.RefreshTools(agent.CauseMCPLoad)
	return fmt.Sprintf(sess.msgs.MCPLoadedFmt, server)
}

// The panel writes an exclusion for one server and then asks for
// this: the filter is re-derived from the files it just changed, and
// that one server is reconnected under it (gem-agent ADR-0039 + gem-agent ADR-0077 §3).
// Rebuilt rather than patched so the panel and the runtime read the
// same three files in the same order the next start will. One
// server, not the set: the edit names one, and reconnecting all of
// them killed and respawned every process on an arrow key, inside
// the TUI's event loop, so the keys typed meanwhile queued behind it
// (post-release field report).
func (sess *liveSession) reconnectServer(server string) (mcpfilter.Filter, mcpInventory, string) {
	f, err := mcpfilter.Build(sess.cfg.MCP.Exclude, policyScope(sess.policyFile), sess.projectCfg.MCP.Exclude)
	if err != nil {
		// Saved but unusable: keep the running set and say so
		// rather than dropping every exclusion on the floor.
		return sess.mcpFilter, sess.mcpInv, "not applied: " + err.Error()
	}
	sess.mcpFilter = f
	var running *mcp.Client
	others := make([]*mcp.Client, 0, len(sess.mcpClients))
	for _, c := range sess.mcpClients {
		if c.Name() == server {
			running = c
			continue
		}
		others = append(others, c)
	}
	// Only what went wrong goes back to the panel: an arrow key is
	// not a command that asked for an inventory, and the warnings
	// are still the operator's answer to "why did nothing appear"
	// (pre-release review).
	var warn bytes.Buffer
	timeout := time.Duration(sess.cfg.MCP.CallTimeoutSec) * time.Second
	startupTimeout := time.Duration(sess.cfg.MCP.StartupTimeoutSec) * time.Second
	start := func() mcpServer {
		return mcp.NewStdio(server, sess.mcpInv.configs[server], timeout, startupTimeout, sess.version, sess.registry.WorkDir())
	}
	// The interface hides the type; a nil *mcp.Client inside it
	// would not compare equal to nil, so the running client is
	// passed only when there is one.
	var runningServer mcpServer
	if running != nil {
		runningServer = running
	}
	kept := reconnectMCPServer(sess.ctx, server, runningServer, start, startupTimeout, sess.registry, &warn, sess.mcpFilter, &sess.mcpInv)
	if kept != nil {
		others = append(others, kept.(*mcp.Client))
	}
	sess.mcpClients = others
	sess.mcpSummary = sess.mcpInv.summaryLines()
	// The panel's per-server reconnect changes the inventory as
	// /mcp reload does; the advertiser must follow, or the tools it
	// re-registered are undeclarable for the rest of the session
	// (implementation review).
	sess.syncAdvertised(agent.CauseMCPSettings)
	sess.settings.inv = sess.mcpInv
	mcpTools := mcpToolCount(sess.registry)
	sess.sink.Reload("mcp", len(sess.mcpClients), mcpTools)
	_ = sess.log("mcp_reload", map[string]any{
		"servers": len(sess.mcpClients), "tools": mcpTools, "server": server})
	return sess.mcpFilter, sess.mcpInv, reloadWarnings(warn.String())
}

func (sess *liveSession) reloadSkills() string {
	var pinNotes []string
	sess.grant.excluded, pinNotes = checkPins(sess.cfg, sess.policyFile, sess.policyPath, sess.projectDir, sess.projectTrusted, false, nil, io.Discard, sess.msgs)
	notes := append([]string{}, pinNotes...)
	list, discoverNotes := discoverSkills(sess.projectDir, sess.grant)
	notes = append(notes, discoverNotes...)
	skills.CloseAll(sess.skillsList) // the roots of the list being replaced
	sess.skillsList = list
	// The skill descriptions ride the system prompt; rebuild it so
	// the model sees the new set (the implicit-cache prefix re-warms
	// — the deliberate cost of a reload).
	sess.recompose(agent.CauseSkillsReload)
	sess.sink.Reload("skills", 0, len(sess.skillsList))
	_ = sess.log("skills_reload", map[string]any{"count": len(sess.skillsList)})
	var b strings.Builder
	fmt.Fprintf(&b, sess.msgs.SkillsReloadedFmt, len(sess.skillsList))
	for _, n := range notes {
		b.WriteString("  ⚠ " + n + "\n")
	}
	b.WriteString(skillsListing(sess.skillsList))
	return b.String()
}

// resolveWindow settles the model's input token limit and hands it to
// everyone who needs it: the footer displays it, and auto-compaction
// (gem-agent ADR-0006) measures against it. It runs in the background — a
// metadata lookup must never delay the first prompt — and it runs in
// every mode, one-shot included: a long one-shot tool loop fills the
// window exactly like an interactive one, and with no window known
// compaction silently never fires (measured).
//
// What an unanswered lookup leaves is the profile's (design B-cmd-22):
// Vertex assumes Gemini's window, marked as assumed; an OpenAI-compatible
// server's model can be any size, so nothing is assumed — the window
// stays unknown, compaction stays off, and the operator is told the key
// that settles it (lagent's behaviour).
func (sess *liveSession) resolveWindow() {
	// What it asks about is copied as it starts: a /model during the
	// lookup's 15 seconds replaces all three (design §30.6).
	sess.modelMu.RLock()
	gen, main, client := sess.ag.ModelGeneration(), sess.cfg.Uses.Main, sess.backend
	sess.modelMu.RUnlock()
	tokens, assumed := main.ContextWindow, false
	if tokens <= 0 {
		mctx, cancel := context.WithTimeout(sess.ctx, 15*time.Second)
		defer cancel()
		w, err := client.ContextWindow(mctx)
		switch {
		case err == nil && w > 0:
			tokens = w
		case main.Profile.Kind == backend.OpenAI:
			if err == nil {
				err = errors.New("the server reported none")
			}
			sess.surf.notice(fmt.Sprintf(sess.msgs.ContextWindowUnknownFmt, err))
			tokens = 0
		default:
			// Vertex publisher metadata omits inputTokenLimit
			// (measured 2026-08: Models.Get succeeds with 0). The
			// Gemini 2.5/3 family is uniformly 1M input tokens, so
			// use that as an explicit estimate (~) rather than a
			// permanent unknown; [model.main].context_window overrides.
			tokens, assumed = 1_048_576, true
		}
	}
	// An answer for a model /model has since replaced is dropped, the
	// footer's too.
	sess.windowMu.Lock()
	defer sess.windowMu.Unlock()
	if sess.ag.SetContextWindowAt(gen, tokens) {
		sess.surf.contextWindow(tokens, assumed)
	}
}

// --- session-start hooks (gem-agent ADR-0069): startup / resume, and /clear ---
// The output rides the next turn's user message as a data
// attachment (gem-agent ADR-0055's lane): never the system prompt, so the
// cached request prefix (gem-agent ADR-0018) is untouched, and never the
// typed input, which the risk evaluator trusts (gem-agent ADR-0038/0054).
func (sess *liveSession) sessionStartHooks(source string) {
	if sess.hookRunner == nil || !sess.hookRunner.HasSessionStart() {
		return
	}
	out := sess.hookRunner.SessionStart(sess.ctx, sess.hookSession, source)
	if out == "" {
		return
	}
	sess.ag.AttachData("session_start", agent.HookAttachmentKind, out)
	sess.surf.hookNotice(fmt.Sprintf("session_start hook (%s) attached %d bytes of context as data for the next turn", source, len(out)))
}

// Session-end hooks (gem-agent ADR-0071 §4) run when the session ends —
// whatever ended it — and when /clear closes the old session.
func (sess *liveSession) sessionEndHooks(reason string) {
	if sess.hookRunner == nil || !sess.hookRunner.HasSessionEnd() {
		return
	}
	sess.hookRunner.SessionEnd(sess.ctx, sess.hookSession, reason)
}

// /clear starts a new session (gem-agent ADR-0071 §2): the old transcript is
// closed where the conversation ended and stays resumable by its
// id; a new id, transcript and work directory take over, exported
// to children like the first; the hooks see an end and a start —
// the same sequence Claude Code produces. If a new transcript
// cannot be opened the conversation is cleared in place, as before,
// and the operator is told.
// reloadMemory re-reads the memories into the system prompt's section,
// for a new conversation (/clear; design B-cmd-20). A read that fails
// leaves the section as it was: the warning was given at startup, and a
// /clear must not lose what the session recalled over a transient read
// error.
func (sess *liveSession) reloadMemory() {
	if sess.memBase == "" {
		return
	}
	mems, _ := memory.Load(sess.memBase, sess.projectDir, memory.DefaultLimits())
	sess.memorySection = memory.PromptSection(mems)
}

func (sess *liveSession) clear() string {
	// The memories are re-read for the new conversation (design
	// B-cmd-20, lagent ADR-0013 §5): what /remember saved, or another
	// session wrote, is recalled from here on. Every path below rebuilds
	// the system prompt from it.
	sess.reloadMemory()
	var notes []string
	defer sess.surf.collectHookNotices(&notes)()
	note := func(format string, a ...any) { notes = append(notes, fmt.Sprintf(format, a...)) }
	// The output is the slash command's: warnings first, then the
	// MCP reconnection report (the same text /mcp reload prints).
	var extra strings.Builder
	render := func() string {
		var b strings.Builder
		for _, n := range notes {
			fmt.Fprintf(&b, "[⚠ %s]\n", n)
		}
		b.WriteString(extra.String())
		return b.String()
	}
	// The new transcript is opened before anything ends, so a
	// failure leaves the session it found: cleared in place, the
	// operator told, no session_end for an id that continues
	// (review round 4). An unresolved state root must not be
	// handed to Open — it resolved the project subdirectory
	// against the working directory, the operator's project.
	if sess.sessionDirErr != nil {
		sess.ag.Reset()
		// The history is gone, so "the conversation above began on"
		// would name nothing: the dates start over (gem-agent ADR-0097).
		sess.dates = sessionDates{Start: time.Now()}
		sess.recompose(agent.CauseClear)
		note("history cleared; a new session could not be started (%v) — the conversation continues in this session", sess.sessionDirErr)
		sess.sessionStartHooks("clear")
		return render()
	}
	// /clear reaches only the TUI and the plain REPL: what it opens is
	// interactive, whatever session it left (design §13.2).
	newLog, err := openSessionLog(sess.sessionDir, "", sess.projectDir, sess.cfg.Uses.Main.Model, sess.cfg.Uses.Main.Profile.Location, sess.version, "", sess.cfg.SetName, sessionUses(sess.cfg.Uses), sess.usageEvent)
	if err != nil {
		sess.ag.Reset()
		sess.dates = sessionDates{Start: time.Now()}
		sess.recompose(agent.CauseClear)
		note("history cleared; a new session could not be started (%v) — the conversation continues in this session", err)
		sess.sessionStartHooks("clear")
		return render()
	}
	// A new transcript is open: the new session has no title, and an
	// automatic titling call still running for the old one is cancelled
	// and its answer dropped (design §26.3). Only here: the ways above
	// continue in the same transcript, and keep its title.
	sess.title.Reset(newLog)
	// From here to the runner's rebuild the session's identity, its
	// transcript and its work directory change: a grant — a late one
	// from an abandoned call included — waits, and one from the old
	// session is dropped by the epoch advanced now (gem-agent ADR-0099 §12;
	// review of step 2, #2).
	sess.granter.beginClear()
	// Hook first, then the audit event — the order gem-agent ADR-0071 §4a
	// states and external consumers observe; the trail closes under
	// the old id before the sink is re-resourced for the new one.
	sess.sessionEndHooks("clear")
	// The reports join the command's output: /clear runs inside the
	// TUI, where a line written to the terminal is covered by the next
	// redraw (gem-agent ADR-0124 addendum, Found 4).
	sess.reportPersistent("clear", &extra, sess.log)
	sess.watch.report("clear", &extra, sess.log)
	sess.sink.SessionEnd()
	sess.ag.Restart(newLog)
	// A new session: a new start day, and no longer a resumed one
	// (gem-agent ADR-0097); the prompt is rebuilt below with the work directory.
	sess.dates = sessionDates{Start: time.Now()}
	// The new session re-checks the pins (gem-agent ADR-0074): a file that
	// changed during the old one is left out, and the system prompt
	// is composed from what the grant allows.
	var pinNotes []string
	sess.grant.excluded, pinNotes = checkPins(sess.cfg, sess.policyFile, sess.policyPath, sess.projectDir, sess.projectTrusted, false, nil, io.Discard, sess.msgs)
	notes = append(notes, pinNotes...)
	sess.projectContext, sess.contextLabels, sess.contextNotes = loadInstructions(sess.projectDir, sess.grant)
	notes = append(notes, sess.contextNotes...)
	// The project skills follow the same grant (review F8): one
	// that changed during the old session is left out with the
	// instruction files, not carried over.
	if list, discoverNotes := discoverSkills(sess.projectDir, sess.grant); true {
		notes = append(notes, discoverNotes...)
		skills.CloseAll(sess.skillsList)
		sess.skillsList = list
	}
	if sess.curLog != nil {
		_ = sess.curLog.Close()
	}
	sess.curLog = newLog
	sess.sessionLog = newLog
	sess.sessionPath, sess.sessionID = newLog.Path(), newLog.ID()
	if len(sess.registry.AddedDirs()) > 0 {
		// The roots stay in force across /clear — startup, slash and
		// requested alike — so the new transcript records them too
		// (gem-agent ADR-0099 §12).
		_ = newLog.Log("added_directories", sess.granter.record())
	}
	if err := session.Export(sess.sessionID); err != nil {
		note("cannot set %s: %v", session.EnvVar, err)
	}
	sess.hookSession = hooks.Session{ID: sess.sessionID, TranscriptPath: sess.sessionPath, CWD: sess.projectDir}
	oldWork := sess.workDir
	sess.workDir = ""
	if dir, err := workdir.Ensure(sess.projectDir, sess.sessionID); err != nil {
		note("session work directory unavailable: %v", err)
	} else {
		sess.workDir = dir
	}
	// Background jobs carried into the new conversation take their
	// output files with them, before the old directory is removed if
	// empty (design §20.11).
	sess.carryJobOutputs(oldWork, sess.workDir)
	if oldWork != "" {
		workdir.RemoveIfEmpty(oldWork)
	}
	// Exported or UNSET: the MCP servers reconnected below inherit
	// the environment, and the old directory must not survive in
	// it (review after v0.68.0).
	if err := exportWorkDir(sess.workDir); err != nil {
		note("cannot set %s: %v", workdir.EnvVar, err)
	}
	// Every consumer of the work directory follows it (review round
	// 4): the file tools' second root, the sandbox profile, the MCP
	// intake (it reads the registry), and the system prompt — a
	// cleared conversation has no cached prefix to protect.
	// A cleared session starts unloaded, preloads aside (gem-agent ADR-0083
	// §8); the rebuilt system prompt below carries the same list.
	sess.adv.Reset()
	sess.ag.RefreshTools(agent.CauseClear)
	// Still under the grant lock taken above: a late grant cannot
	// swap in a runner built against the old work directory.
	notes = append(notes, rotateWorkDir(sess.registry, sess.shellExec, sess.sandboxOn, sess.projectDir, sess.workDir, sess.cfg.Sandbox.ReadLaneDenyExec, sess.cfg.Sandbox.Caches(), sess.cfg.Sandbox.ReadLanePrompts, trustpin.Parents(sess.projectDir, sess.persistentSnap), sess.registry.AddedDirs(), func() { sess.recompose(agent.CauseClear) }, sess.granter.forget)...)
	sess.granter.endClear()
	// A cleared session restarts what carries its identity (gem-agent ADR-0071
	// addendum): telemetry is re-resourced with the new id, and the
	// MCP servers — spawned at startup with the old id in their
	// environment and arguments — are reconnected the way /mcp
	// reload does, so a server keeping per-session state (the
	// board) sees the session the hooks report. Measured: without
	// this the board's child kept --session <old id> across /clear.
	if err := sess.sink.Restart(sess.ctx, sess.sessionID); err != nil {
		note("audit events for this session continue under the previous session id (%v)", err)
	}
	if sess.cfg.MCP.Enabled {
		extra.WriteString(sess.reconnectMCP(false))
	}
	sess.sink.SessionStart(sess.cfg.Uses.Main.Model, sess.sandboxOn, sess.ag.AutoApprove(), len(sess.mcpClients), sess.preloadedForms(), telemetryUses(sess.cfg.Uses))
	sess.sessionStartHooks("clear")
	return render()
}

// turn runs one turn of the conversation. A grant since the last turn
// (gem-agent ADR-0099 §12 step 7) rebuilds the prompt's roots first — between
// turns, never during one. Every front end starts its turns here
// (gem-agent ADR-0124 §1); under -p no grant can happen, so the check is idle.
func (sess *liveSession) turn(ctx context.Context, input string, out func(string)) error {
	return sess.turnWith(ctx, input, nil, out)
}

// noticeTurn runs a turn the notices started. Like turn, it rebuilds a
// prompt a grant left stale; unlike it, it does not count as an
// operator's message (design §20.5).
func (sess *liveSession) noticeTurn(ctx context.Context, notices []background.Notice, out func(string)) error {
	if sess.granter.promptStale.Swap(false) {
		sess.recompose(agent.CauseGrant)
	}
	_, err := sess.ag.RunNotices(ctx, notices, out)
	return err
}

// turnWith is turn with held notices put before the operator's message.
func (sess *liveSession) turnWith(ctx context.Context, input string, notices []background.Notice, out func(string)) error {
	sess.operatorMessages.Add(1)
	// A resume onto another model says, before its first round, when the
	// conversation may not go on there (design §30.7): it is not refused,
	// since nothing has been sent yet and /model can go back.
	if rsw := sess.resumeSwitch; rsw != nil && rsw.switched && !rsw.fitTold {
		rsw.fitTold = true
		if n := resumeFitNotice(sess.ag, rsw.now, sess.msgs); n != "" {
			sess.surf.notice(n)
		}
	}
	if sess.granter.promptStale.Swap(false) {
		sess.recompose(agent.CauseGrant)
	}
	_, err := sess.ag.RunWithNotices(ctx, input, notices, out)
	return err
}

// slash runs a slash command against the live session: the TUI and the
// plain REPL called slashOutput with the same twelve arguments, most of
// them session state. slashOutput keeps its parameters — its tests hand
// each command exactly the parts it needs.
func (sess *liveSession) slash(input string, ld loaded, as assembled) (output string, isErr bool, quit bool) {
	// /jobs is answered here, ahead of slashOutput: the TUI runs it in the
	// middle of a turn too (design §20.10).
	if f := strings.Fields(input); len(f) > 0 && f[0] == "/jobs" {
		out, isErr := sess.jobsCommand(input)
		return out, isErr, false
	}
	// /title is the session's, as /jobs is: its holder is here.
	if isTitleCommand(input) {
		out, isErr := sess.title.command(input, sess.msgs)
		return out, isErr, false
	}
	return slashOutput(input, sess.ag, sess.registry, sess.mcpSummary, sess.skillsList,
		as.reloads,
		func() string {
			return usageReport(sess.ag, sess.models.tally, strings.Join(sess.mainModels, " → "), sess.models.riskModel, sess.sink.LocalDropped())
		},
		func() string { return memoryListing(ld.memBase, sess.projectDir) },
		as.rbRunner.Command, appVersion, sess.msgs, sess.clear)
}

// mainUsage carries a main call's usage record, with its words and times
// (design §19.4, §19.5), to model.usage under the main profile's name and
// kind, and its tokens to the status line.
func (sess *liveSession) mainUsage(u session.UsageRecord) {
	u.Backend, u.BackendKind = sess.cfg.Uses.Main.Profile.Name, string(sess.cfg.Uses.Main.Profile.Kind)
	sess.sink.Usage(u)
	sess.surf.usage(u.Tokens())
}

// usageEvent is model.usage for a call the transcript records and the
// audit stream would otherwise not see (design §6.3): risk and progress
// reviews, compaction, the side calls. The main loop's rounds and the
// file-search child's are already events of their own, per round, so
// their records are not sent again.
func (sess *liveSession) usageEvent(u session.UsageRecord) {
	switch u.Source {
	case session.UsageMain, session.UsageFileSearch:
		return
	}
	sess.sink.Usage(u)
}
