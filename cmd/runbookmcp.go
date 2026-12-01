package cmd

import (
	"encoding/json"
	"path/filepath"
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
		defs = append(defs, mcpDef{Scope: scope, Command: strings.TrimSpace(sc.Command + " " + strings.Join(sc.Args, " "))})
		raw = append(raw, sc)
	}
	return defs, raw
}

func (v sessionMCPView) childDefs(project, server string) []mcpDef {
	p, _ := defsIn(filepath.Join(project, ".mcp.json"), "project", server)
	g, _ := defsIn(v.globalPath, "global", server)
	return append(p, g...)
}

// chosen is the definition a session in project would run: the
// project's entry wins a name (cmd/mcp.go).
func (v sessionMCPView) chosen(project string, readsProject bool, server string) string {
	if readsProject {
		if _, raw := defsIn(filepath.Join(project, ".mcp.json"), "project", server); len(raw) > 0 {
			b, _ := json.Marshal(raw[0])
			return "project " + string(b)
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
