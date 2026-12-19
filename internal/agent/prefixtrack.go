package agent

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nlk/guard"
)

// PromptPart is one named part of the system prompt (design §19.3). The
// system prompt is its parts joined in order; a part owns the separator
// after it, so joining adds nothing.
type PromptPart struct {
	Name string
	Text string
}

// The part names (design §19.3's table), a fixed set: a record carries
// every one of them, 0 included.
const (
	PartSecurity            = "security"
	PartBase                = "base"
	PartProjectInstructions = "project_instructions"
	PartSkills              = "skills"
	PartMemory              = "memory"
	PartMCPServers          = "mcp_servers"
	PartMCPForms            = "mcp_forms"
	PartMCPTrigger          = "mcp_trigger"
	// PartOther is the total less the named parts: 0 while every
	// section of the prompt has a name, so the parts always sum to it.
	PartOther = "other"
)

// PartNames is every part word, in the order the prompt holds them.
var PartNames = []string{PartSecurity, PartBase, PartProjectInstructions, PartSkills,
	PartMemory, PartMCPServers, PartMCPForms, PartMCPTrigger, PartOther}

// The recomposition causes (design §19.3): the place that recomposes
// names its word.
const (
	CauseStart        = "start"
	CauseResume       = "resume"
	CauseClear        = "clear"
	CauseMCPReload    = "mcp_reload"
	CauseMCPSettings  = "mcp_settings"
	CauseSkillsReload = "skills_reload"
	CauseGrant        = "grant"
	CauseMCPLoad      = "mcp_load"
	// CauseModelSwitch is in modelswitch.go.
)

// CauseWords is the cause set, for the tests that hold records to it.
var CauseWords = []string{CauseStart, CauseResume, CauseClear, CauseMCPReload,
	CauseMCPSettings, CauseSkillsReload, CauseGrant, CauseMCPLoad, CauseModelSwitch}

// How the sent prefix differs from the previous main call's (design §19.4).
const (
	PrefixFirst  = "first"
	PrefixSame   = "same"
	PrefixSystem = "system"
	PrefixTools  = "tools"
	PrefixBoth   = "both"
)

// Whether the previous main call's conversation is still the head of
// this one's, and why not (design §19.4).
const (
	HistoryFirst     = "first"
	HistoryKept      = "kept"
	HistoryRewritten = "rewritten"

	HistoryCauseStart      = "start"
	HistoryCauseResume     = "resume"
	HistoryCauseClear      = "clear"
	HistoryCauseCompaction = "compaction"
	// HistoryCauseUnknown is a rewrite with no cause kept: a path the
	// code should never take, written so a record shows it if it does.
	HistoryCauseUnknown = "unknown"
)

// DeclaredSizes is each declared tool's size as composition counts it
// (design §19.3), for /mcp's per-server sizes (§19.7).
func (a *Agent) DeclaredSizes() map[string]int {
	out := make(map[string]int, len(a.toolDefs))
	for _, d := range a.toolDefs {
		j, _ := json.Marshal(d)
		out[d.Name] = len(j)
	}
	return out
}

// JoinParts is the system prompt the parts make.
func JoinParts(parts []PromptPart) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// prefixTrack follows what the main calls sent (design §19.3, §19.4).
// Only an agent given its system prompt as parts tracks; the hashes
// stay here and are written nowhere.
type prefixTrack struct {
	on     bool
	parts  []PromptPart
	causes []string
	// histCause is why the conversation was rewritten since the
	// previous main call; "" for no rewrite kept.
	histCause string

	have    bool // a previous main call to compare with
	sysSum  [32]byte
	declSum [32]byte
	msgSums [][32]byte
	prevEnd time.Time

	clock func() time.Time // nil: time.Now
}

func (t *prefixTrack) now() time.Time {
	if t.clock != nil {
		return t.clock()
	}
	return time.Now()
}

// addCause keeps a recomposition's word, each word once, in order.
func (t *prefixTrack) addCause(c string) {
	if c != "" && !slices.Contains(t.causes, c) {
		t.causes = append(t.causes, c)
	}
}

// rewrote keeps why the conversation was rewritten; the first cause
// since the previous call stands.
func (t *prefixTrack) rewrote(cause string) {
	if t.histCause == "" {
		t.histCause = cause
	}
}

// forget drops the previous call: after a clear or a resume there is
// nothing to compare with (a new tag changes everything anyway). Its
// cause replaces any held before it: a compaction followed by a clear
// starts the next conversation from the clear.
func (t *prefixTrack) forget(cause string) {
	t.have = false
	t.msgSums = nil
	t.addCause(cause)
	t.histCause = cause
}

// mainCallFacts is what a main call's usage record adds (design §19.4).
type mainCallFacts struct {
	prefix, history, historyCause string
	sincePrev                     time.Duration
}

// before compares what is about to be sent with the previous main call.
// sys is the expanded system prompt, msgs the conversation as sent less
// any transient nudge. It returns the composition record to write (nil
// when nothing was recomposed since the previous call) and the facts
// for the usage record.
func (t *prefixTrack) before(sys string, defs []llm.ToolDef, msgs []llm.Message, tag guard.Tag, reg *tools.Registry) (*session.PromptComposition, mainCallFacts) {
	sysSum := sha256.Sum256([]byte(sys))
	declJSON := make([][]byte, len(defs))
	for i, d := range defs {
		declJSON[i], _ = json.Marshal(d)
	}
	declSum := sha256.Sum256(joinBytes(declJSON))
	msgSums := make([][32]byte, len(msgs))
	for i, m := range msgs {
		j, _ := json.Marshal(m)
		msgSums[i] = sha256.Sum256(j)
	}

	var f mainCallFacts
	if !t.have {
		f.prefix, f.history = PrefixFirst, HistoryFirst
		f.historyCause = t.histCause
		if f.historyCause == "" {
			f.historyCause = HistoryCauseStart
		}
	} else {
		f.prefix = prefixWord(sysSum != t.sysSum, declSum != t.declSum)
		if headOf(t.msgSums, msgSums) {
			f.history = HistoryKept
		} else {
			f.history = HistoryRewritten
			f.historyCause = t.histCause
			if f.historyCause == "" {
				f.historyCause = HistoryCauseUnknown
			}
		}
		f.sincePrev = t.now().Sub(t.prevEnd)
	}

	var comp *session.PromptComposition
	if !t.have || len(t.causes) > 0 {
		causes := t.causes
		if len(causes) == 0 {
			causes = []string{CauseStart}
		}
		c := composition(t.parts, sys, tag, declJSON, defs, reg)
		c.Causes = append([]string(nil), causes...)
		c.Prefix = f.prefix
		comp = &c
	}

	t.have = true
	t.sysSum, t.declSum, t.msgSums = sysSum, declSum, msgSums
	t.causes = nil
	t.histCause = ""
	return comp, f
}

// after marks the end of a main call, failed or not.
func (t *prefixTrack) after() { t.prevEnd = t.now() }

func prefixWord(sys, decl bool) string {
	switch {
	case sys && decl:
		return PrefixBoth
	case sys:
		return PrefixSystem
	case decl:
		return PrefixTools
	}
	return PrefixSame
}

// headOf reports whether prev is the head of cur.
func headOf(prev, cur [][32]byte) bool {
	return len(prev) <= len(cur) && slices.Equal(prev, cur[:len(prev)])
}

func joinBytes(parts [][]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
		out = append(out, '\n')
	}
	return out
}

// composition counts the parts after tag expansion, as sent, and the
// declarations built-in and MCP apart (design §19.3). other is the
// total less the named parts, so the parts always sum to the total.
func composition(parts []PromptPart, sys string, tag guard.Tag, declJSON [][]byte, defs []llm.ToolDef, reg *tools.Registry) session.PromptComposition {
	c := session.PromptComposition{SystemBytes: len(sys), Parts: make(map[string]int, len(PartNames))}
	for _, n := range PartNames {
		c.Parts[n] = 0
	}
	named := 0
	for _, p := range parts {
		if p.Name == PartOther || !slices.Contains(PartNames, p.Name) {
			continue
		}
		n := len(tag.Expand(p.Text))
		c.Parts[p.Name] += n
		named += n
	}
	c.Parts[PartOther] = len(sys) - named
	for i, d := range defs {
		mcp := false
		if reg != nil {
			if t, ok := reg.Get(d.Name); ok && t.MCP != nil {
				mcp = true
			}
		}
		if mcp {
			c.Decl.MCP++
			c.Decl.MCPBytes += len(declJSON[i])
		} else {
			c.Decl.Builtin++
			c.Decl.BuiltinBytes += len(declJSON[i])
		}
	}
	return c
}
