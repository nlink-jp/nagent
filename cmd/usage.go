package cmd

import (
	"fmt"
	"github.com/nlink-jp/nagent/internal/backend"
	"strings"
	"sync"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"

	"github.com/nlink-jp/nagent/internal/uitext"
)

// usageTally accumulates the token spend of tools that run on their own
// backends (summarize_file, web_search, web_fetch) — per-category
// accounting for /usage (gem-agent ADR-0019). In memory on purpose: a display
// command must not reread a transcript that may hold megabytes of
// base64 images just to add integers.
type usageTally struct {
	mu      sync.Mutex
	order   []string
	entries map[string]*tallyEntry
}

type tallyEntry struct {
	tool, model           string
	calls, prompt, output int
	// toolPrompt is the built-in tool results fed back as input
	// (gem-agent ADR-0066) — on a web_fetch it is most of the call, so a line
	// that omitted it would undercount the tool's input by an order of
	// magnitude (measured: 953 of 1054).
	toolPrompt int
}

func newUsageTally() *usageTally {
	return &usageTally{entries: map[string]*tallyEntry{}}
}

func (u *usageTally) add(tool, model string, prompt, output, toolPrompt int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	// One entry per tool and model (design §30.9): a tool's calls on the
	// model /model switched to are counted apart. The first model's entry
	// keeps the tool's bare name.
	key := tool
	if e, ok := u.entries[tool]; ok && e.model != model {
		key = tool + "\x00" + model
	}
	e, ok := u.entries[key]
	if !ok {
		e = &tallyEntry{tool: tool, model: model}
		u.entries[key] = e
		u.order = append(u.order, key)
	}
	e.calls++
	e.prompt += prompt
	e.output += output
	e.toolPrompt += toolPrompt
}

// sessionLogger is the transcript sink the tool constructors already
// hold — narrow, so a test can capture the records.
type sessionLogger interface {
	Log(kind string, data any) error
}

// recordFunc adapts a bare record callback (the riskbook runner's
// shape) to sessionLogger, so a side call that only holds the callback
// still writes the one accounting shape through logUsage.
type recordFunc func(kind string, data any)

func (f recordFunc) Log(kind string, data any) error { f(kind, data); return nil }

// The purposes a usage record names, for the files where a parameter
// called backend hides the package.
const (
	purposeSummary   = backend.Summary
	purposeLibrarian = backend.Librarian
)

// logUsage writes one accounting record for a side call (gem-agent ADR-0057).
// Same shape and same kind as the agent's own: an aggregator reads one
// record type, sums by source, and prices by model.
//
// purpose is the use the call ran on (design §6.3): the transcript's
// logger adds that use's profile.
//
// t is the call's times (design §19.5); a zero Timing writes none, as
// for agentic_file_search, whose record is the sum of the child's calls.
func logUsage(log sessionLogger, source string, purpose backend.Purpose, model string, u llm.Usage, t llm.Timing) {
	if log == nil || u.Empty() {
		return
	}
	rec := session.UsageRecord{Source: source, Purpose: string(purpose), Model: model}
	rec.SetTokens(u)
	rec.SetTiming(t)
	_ = log.Log(session.KindUsage, rec)
}

// cacheWritten is the tail /usage and agent_info's report add to their cached figure
// when the destination said the session wrote to its prompt cache (design
// §21.4). Nothing when it is zero: Vertex AI never returns the count and
// another destination may not, and a line of zeros there says nothing.
func cacheWritten(tokens int) string {
	if tokens == 0 {
		return ""
	}
	return " · cache written " + humanTok(tokens)
}

// usageReport renders the /usage statement. dropped is what the local
// audit log dropped in this process (design §6.2), -1 when it is off.
func usageReport(ag *agent.Agent, tally *usageTally, mainModel, riskModel string, dropped int64) string {
	s := ag.Usage()
	var b strings.Builder

	fmt.Fprintf(&b, "main loop (%s):\n", mainModel)
	if s.Rounds == 0 {
		b.WriteString("  no requests yet\n")
	} else {
		fmt.Fprintf(&b, "  rounds %d · prompt %s · output %s · thoughts %s\n",
			s.Rounds, humanTok(s.Prompt), humanTok(s.Output), humanTok(s.Thoughts))
		cachePct := 0.0
		if s.Prompt > 0 {
			cachePct = 100 * float64(s.Cached) / float64(s.Prompt)
		}
		fmt.Fprintf(&b, "  cached %s of prompt (%.0f%%)%s\n",
			humanTok(s.Cached), cachePct, cacheWritten(s.CacheWrite))
		window := "unknown window"
		if s.Window > 0 {
			window = fmt.Sprintf("%s window (%.0f%%)", humanTok(s.Window), 100*float64(s.LastPrompt)/float64(s.Window))
		}
		fmt.Fprintf(&b, "  context now %s of %s\n", humanTok(s.LastPrompt), window)
	}
	if s.RiskCalls > 0 {
		// The model tier bills against its own slot (gem-agent ADR-0082 §4).
		fmt.Fprintf(&b, "risk & progress reviews (%s): %d calls · prompt %s · output %s\n",
			riskModel, s.RiskCalls, humanTok(s.RiskPrompt), humanTok(s.RiskOutput))
	}
	if s.CompactCalls > 0 {
		fmt.Fprintf(&b, "compaction (%s): %d calls · prompt %s · output %s\n",
			mainModel, s.CompactCalls, humanTok(s.CompactPrompt), humanTok(s.CompactOutput))
	}

	tally.mu.Lock()
	for _, key := range tally.order {
		e := tally.entries[key]
		fmt.Fprintf(&b, "%s (%s): %d calls · prompt %s · output %s",
			e.tool, e.model, e.calls, humanTok(e.prompt), humanTok(e.output))
		if e.toolPrompt > 0 {
			fmt.Fprintf(&b, " · tool results %s", humanTok(e.toolPrompt))
		}
		b.WriteString("\n")
	}
	tally.mu.Unlock()

	if dropped > 0 {
		fmt.Fprintf(&b, "audit log: %d event(s) not written to the local log (its queue or the day's file was full)\n", dropped)
	}
	return b.String()
}

// humanTok renders a token count compactly.
func humanTok(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// exitSummary is printed once on the way out of an interactive session
// (every route: /quit, Ctrl+C, Ctrl+D). The last thing in the
// scrollback answers the two questions an operator actually has at
// exit — how do I get back, and what did this cost — in two lines,
// not a statement (/usage held that, while it was reachable). Empty
// when nothing happened: a resume hint for a session with no
// conversation would point at a file resume refuses.
func exitSummary(s agent.UsageStats, sessionID string, msgs *uitext.Messages) []string {
	if s.Rounds == 0 {
		return nil
	}
	var lines []string
	if sessionID != "" {
		lines = append(lines, fmt.Sprintf(msgs.ExitSessionFmt, sessionID, sessionID))
	}
	lines = append(lines, fmt.Sprintf(msgs.ExitUsageFmt,
		s.Rounds, humanTok(s.Prompt), humanTok(s.Output)))
	if s.AbandonedRunning > 0 {
		// gem-agent ADR-0065 §2: a goroutine the floor left behind may still
		// write after the process is gone; the operator hears it.
		lines = append(lines, fmt.Sprintf(msgs.ExitAbandonedFmt, s.AbandonedRunning))
	}
	return lines
}
