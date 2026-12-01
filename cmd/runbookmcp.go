package cmd

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nlink-jp/nagent/internal/mcp"
	"github.com/nlink-jp/nagent/internal/tools"
)

// sessionMCPView reads MCP definitions as written — the project's
// .mcp.json, then the global list — for the rendering (design §12.5
// item 4, G4).
type sessionMCPView struct {
	globalPath string
	// sessionProject is this session's project; sessionReadsProject says
	// whether this session read its .mcp.json (a trusted project).
	sessionProject      string
	sessionReadsProject bool
	registry            *tools.Registry
}

// defsIn returns the definitions of server in one file, sorted by name.
func defsIn(path, scope, server string) ([]mcpDef, []mcp.ServerConfig) {
	servers, err := mcp.LoadRaw(path)
	if err != nil {
		return nil, nil
	}
	var defs []mcpDef
	var raw []mcp.ServerConfig
	for _, n := range sortedKeys(servers) {
		if sanitizeToolName(n) != server {
			continue
		}
		sc := servers[n]
		defs = append(defs, mcpDef{Scope: scope, Command: commandText(sc)})
		raw = append(raw, sc)
	}
	return defs, raw
}

// commandText shows what a definition runs, as written: the command and
// each argument, the names of the environment variables it sets — never
// their values (design §12.2a) — and a transport the child does not run.
// Every part that could look like more than itself once folded to one
// line is quoted (automated security review of 9c20b1c).
func commandText(sc mcp.ServerConfig) string {
	parts := []string{quoteArg(sc.Command)}
	for _, a := range sc.Args {
		parts = append(parts, quoteArg(a))
	}
	s := strings.Join(parts, " ")
	if len(sc.Env) > 0 {
		keys := sortedKeys(sc.Env)
		for i, k := range keys {
			keys[i] = quoteArg(k)
		}
		s += " (env: " + strings.Join(keys, ", ") + ")"
	}
	if sc.Type != "" && sc.Type != "stdio" {
		s += " (transport " + quoteArg(sc.Type) + ": not run by nagent)"
	}
	return s
}

// quoteArg quotes a part, escaping it to ASCII, when it is empty or holds
// a space, a control or format character, anything outside printable
// ASCII, a quote or backslash, or a delimiter of commandText's own.
func quoteArg(a string) string {
	if a == "" || strings.ContainsFunc(a, func(r rune) bool {
		return r <= ' ' || r >= 0x7f || strings.ContainsRune("\"'\\(),:", r)
	}) {
		return strconv.QuoteToASCII(a)
	}
	return a
}

func (v sessionMCPView) childDefs(project, server string) []mcpDef {
	p, _ := defsIn(filepath.Join(project, ".mcp.json"), "project", server)
	g, _ := defsIn(v.globalPath, "global", server)
	return append(p, g...)
}

// chosen is the definition a session in project would run: the
// project's entry wins a name (cmd/mcp.go). A project's entry is named
// with its project: the same text in two projects can be two programs
// (a relative command, an argument read against the project).
func (v sessionMCPView) chosen(project string, readsProject bool, server string) string {
	if readsProject {
		if _, raw := defsIn(filepath.Join(project, ".mcp.json"), "project", server); len(raw) > 0 {
			b, _ := json.Marshal(raw[0])
			if real, err := filepath.EvalSymlinks(project); err == nil {
				project = real
			}
			return "project " + project + " " + string(b)
		}
	}
	if _, raw := defsIn(v.globalPath, "global", server); len(raw) > 0 {
		b, _ := json.Marshal(raw[0])
		return "global " + string(b)
	}
	return ""
}

func (v sessionMCPView) describe(project, tool string) (string, bool) {
	srv, _ := splitMCPTool(tool)
	// The child reads the project's file only when it is trusted; taken
	// as read here, the safe side: a project entry that differs from
	// this session's hides the description.
	child := v.chosen(project, true, srv)
	mine := v.chosen(v.sessionProject, v.sessionReadsProject, srv)
	if child == "" || child != mine {
		return "", false
	}
	if v.registry == nil {
		return "", true
	}
	t, ok := v.registry.Get(tool)
	if !ok {
		return "", true
	}
	desc := t.Description
	if i := strings.Index(desc, "] "); strings.HasPrefix(desc, "[MCP:") && i > 0 {
		desc = desc[i+2:]
	}
	return desc, true
}
