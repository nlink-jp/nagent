package runbook

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"slices"
	"sort"
	"strings"
)

// ShellTool is the shell's tool name.
const ShellTool = "shell_exec"

// The lanes a runbook's shell may be held to (design §12.2, G3).
const (
	LaneRead  = "read"
	LaneWrite = "write"
)

// The words of can (design §12.2, decision A-Q4).
const (
	CanReadProject     = "read_project"
	CanEditProject     = "edit_project"
	CanRunReadCommands = "run_read_commands"
	CanRunCommands     = "run_commands"
	CanSearchWeb       = "search_web"
	CanFetchWeb        = "fetch_web"
	CanUseSkills       = "use_skills"
)

// CanWord is one word of can and the tools it stands for.
type CanWord struct {
	Word  string
	Tools []string
	// ShellLane is the lane the word holds the shell to ("" when the
	// word brings no shell).
	ShellLane string
	// DiscoveryRefused: the word brings a tool the read-only ceiling
	// refuses, so a discovery cannot declare it (B5).
	DiscoveryRefused bool
}

var readProjectTools = []string{
	"list_files", "list_tree", "search_files", "read_file", "file_info",
	"read_document", "view_image", "summarize_file", "agentic_file_search", "datetime",
}

// canWords is the fixed list. A word's meaning never changes: widening
// one is a new word (G9). The fingerprint binds to the tools a runbook
// resolves to, so a list changed in a later version still sends
// approved entries back to review (§12.2a).
var canWords = []CanWord{
	{Word: CanReadProject, Tools: readProjectTools},
	{Word: CanEditProject, Tools: append(append([]string{}, readProjectTools...), "write_file", "edit_file"), DiscoveryRefused: true},
	{Word: CanRunReadCommands, Tools: []string{ShellTool}, ShellLane: LaneRead},
	{Word: CanRunCommands, Tools: []string{ShellTool}, ShellLane: LaneWrite, DiscoveryRefused: true},
	{Word: CanSearchWeb, Tools: []string{"web_search"}, DiscoveryRefused: true},
	{Word: CanFetchWeb, Tools: []string{"web_fetch"}, DiscoveryRefused: true},
	{Word: CanUseSkills, Tools: []string{"load_skill"}},
}

// CanWords returns the list, in its order, as copies.
func CanWords() []CanWord {
	out := make([]CanWord, len(canWords))
	for i, w := range canWords {
		w.Tools = append([]string(nil), w.Tools...)
		out[i] = w
	}
	return out
}

// UnusableTool is a built-in tool a runbook declares that its model set
// cannot offer: the web tools are built only on Vertex AI (design §12.5
// item 5, D9, §28.9).
type UnusableTool struct {
	// Tool is the tool's name (web_search, web_fetch).
	Tool string
	// Use is the use that has to be on Vertex AI for it.
	Use string
	// Word is the can word that brings it.
	Word string
}

// webNeeds says which use each web tool is built on.
var webNeeds = []UnusableTool{
	{Tool: "web_search", Use: "main", Word: CanSearchWeb},
	{Tool: "web_fetch", Use: "summary", Word: CanFetchWeb},
}

// UnusableTools is the one judgment of which of rb's resolved tools its
// model set cannot offer, for the save's confirmation screen and for a
// draft alike. A set whose destinations are not known (rb.Dests empty)
// gives none: that case is said apart.
func UnusableTools(rb Runbook) []UnusableTool {
	var out []UnusableTool
	for _, w := range webNeeds {
		if !slices.Contains(rb.Tools, w.Tool) {
			continue
		}
		for _, d := range rb.Dests {
			if d.Use == w.Use && d.Kind != "vertex" {
				out = append(out, w)
			}
		}
	}
	return out
}

// CanWordNames returns the words in the list's order.
func CanWordNames() []string {
	out := make([]string, len(canWords))
	for i, w := range canWords {
		out[i] = w.Word
	}
	return out
}

func canWord(w string) (CanWord, bool) {
	for _, cw := range canWords {
		if cw.Word == w {
			return cw, true
		}
	}
	return CanWord{}, false
}

// higherLane is the wider of two lanes: run_commands wins over
// run_read_commands when both are present (G3).
func higherLane(a, b string) string {
	if a == LaneWrite || b == LaneWrite {
		return LaneWrite
	}
	if a == LaneRead || b == LaneRead {
		return LaneRead
	}
	return ""
}

// MCPServers returns the servers the tools name, as the tool names
// spell them, sorted and once each.
func MCPServers(tools []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tools {
		m := mcpRE.FindStringSubmatch(t)
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		out = append(out, m[1])
	}
	sort.Strings(out)
	return out
}

// field writes one length-prefixed field, so no two different inputs
// concatenate to the same bytes.
func field(h hash.Hash, b []byte) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(b)))
	h.Write(n[:])
	h.Write(b)
}

// fingerprint is the runbook's (design §12.2a, G9): the raw bytes, the
// resolved tools and the shell's lane, the model set's name and where
// each of its uses sends data (design §14.5), and the definition of
// every MCP server it names in the project it runs in.
func (c *checker) fingerprint(rb Runbook) string {
	defs := c.mcpDefs(rb)
	return fingerprintWith(rb, defs)
}

// mcpDefs is, for each MCP server rb names, the bytes of its definitions
// the fingerprint takes (nil without Env.MCPDefinition).
func (c *checker) mcpDefs(rb Runbook) map[string][]byte {
	out := map[string][]byte{}
	for _, srv := range MCPServers(rb.Tools) {
		var def []byte
		if c.env.MCPDefinition != nil {
			def = c.env.MCPDefinition(rb.Project, srv)
		}
		out[srv] = def
	}
	return out
}

// FingerprintVersion names the fingerprint's form (design §12.2a,
// §14.5): a confirmation records it, so a change of form is told apart
// from a change of the runbook (§14.13.5).
const FingerprintVersion = "2"

// DefHash is the sha256 of an MCP server's definition bytes as the
// fingerprint takes them: what a child compares (design §14.13.3).
func DefHash(def []byte) string {
	sum := sha256.Sum256(def)
	return hex.EncodeToString(sum[:])
}

func fingerprintWith(rb Runbook, defs map[string][]byte) string {
	h := sha256.New()
	field(h, []byte("nagent runbook fingerprint "+FingerprintVersion))
	field(h, rb.Raw)
	field(h, []byte(strings.Join(rb.Tools, "\n")))
	field(h, []byte(rb.ShellLane))
	field(h, []byte(rb.ModelSet))
	for _, d := range rb.Dests {
		field(h, []byte(d.Use))
		field(h, []byte(d.Dest))
	}
	for _, srv := range MCPServers(rb.Tools) {
		field(h, []byte(srv))
		field(h, defs[srv])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// setFingerprint is the set's (G10): set.toml's bytes and each
// runbook's name and fingerprint, in name order.
func setFingerprint(set *Set, setRaw []byte) string {
	h := sha256.New()
	field(h, []byte("nagent runbook set fingerprint 2"))
	field(h, setRaw)
	for _, r := range set.Runbooks {
		field(h, []byte(r.Name))
		field(h, []byte(r.Hash))
		// The confirmations, normalized: the names in the set with the
		// fingerprint each was confirmed at (design §14.13.4, V9).
		field(h, []byte(set.Confirmed[r.Name].Fingerprint))
	}
	return hex.EncodeToString(h.Sum(nil))
}
