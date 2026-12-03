package tools

import "regexp"

// MCPOrigin is where an MCP tool came from (nagent design §18.3): the
// server's configured name, the tool's name as the server gave it, and
// its description exactly as the server returned it — before the
// "[MCP:<server>] " prefix and before any cut. Writing a tool's form and
// routing mcp_call read only this; neither infers anything by splitting
// a registered name, which may have been cut past 64 characters or come
// from a server name holding "__".
type MCPOrigin struct {
	Server         string
	Remote         string
	RawDescription string
	// Shown, when set, is the name settled among the server's tools at
	// registration (cmd's settleShownNames): two tools of one server
	// must never be shown under one name, so a clash falls back to the
	// registered name, which is unique. Empty means MCPShownName's rule.
	Shown string
}

// safeShownName is a tool name shown to the model as the server wrote
// it (design §18.4). Anything else — a newline, a long run of text, a
// character a server should not put in a name — is shown under the
// registered name, which is sanitised and at most 64 characters.
var safeShownName = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,128}$`)

// MCPShownName is the name the model sees for an MCP tool and writes in
// mcp_call's tool: the server's name for it when that is a safe name,
// the registered name otherwise. "" for a tool with no MCP origin.
func (t *Tool) MCPShownName() string {
	if t.MCP == nil {
		return ""
	}
	if t.MCP.Shown != "" {
		return t.MCP.Shown
	}
	if safeShownName.MatchString(t.MCP.Remote) {
		return t.MCP.Remote
	}
	return t.Name
}

// FindMCP finds an MCP tool from the server's configured name and a
// tool name as mcp_call carries it (design §18.3). The server matches
// only exactly: two servers whose names sanitise alike must not reach
// each other's tools. The tool matches by its shown name first, then by
// its registered name, so a shown name never loses to a registered one.
func (r *Registry) FindMCP(server, name string) (*Tool, bool) {
	r.toolsMu.RLock()
	defer r.toolsMu.RUnlock()
	var byRegistered *Tool
	for _, n := range r.order {
		t := r.tools[n]
		if t == nil || t.MCP == nil || t.MCP.Server != server {
			continue
		}
		if t.MCPShownName() == name {
			return t, true
		}
		if byRegistered == nil && t.Name == name {
			byRegistered = t
		}
	}
	return byRegistered, byRegistered != nil
}
