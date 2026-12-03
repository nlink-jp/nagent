package agent

import "github.com/nlink-jp/nagent/internal/llm"

// Unresolved is why Options.Route could not resolve a call through
// mcp_call (nagent design §18.8). The loop answers the call with Text
// and records the rest as mcp_call_unresolved; nothing runs.
type Unresolved struct {
	// Server and Tool are the values the model wrote, folded to one line
	// and cut by Route, since they go into a record.
	Server, Tool string
	// Reason is the record's word for the case: no_server, no_tool or
	// arguments_not_object.
	Reason string
	// Text is the answer to the model.
	Text string
}

// routeCall resolves one call through Options.Route (nagent design
// §18.7). A resolved call keeps the model's call id, carries the name
// it was made under in Via, and gets mcp_call's purpose when the tool
// it reaches is one the purpose argument applies to: the purpose is
// nagent's field, written on mcp_call, so a value of the same name
// inside arguments — which the server did not declare — is replaced,
// and dropped when mcp_call carried none. A tool whose server declares
// nagent_purpose itself gets arguments as written.
func (a *Agent) routeCall(tc llm.ToolCall) (llm.ToolCall, *Unresolved) {
	routed, un := a.route(tc)
	if un != nil {
		return tc, un
	}
	if routed.Name == tc.Name {
		return tc, nil
	}
	args := make(map[string]any, len(routed.Args)+1)
	for k, v := range routed.Args {
		args[k] = v
	}
	if t, ok := a.registry.Get(routed.Name); ok && gatedForPurpose(t) {
		if p, ok := tc.Args[PurposeArg]; ok {
			args[PurposeArg] = p
		} else {
			delete(args, PurposeArg)
		}
	}
	routed.Args = args
	routed.ID = tc.ID
	routed.Via = tc.Name
	return routed, nil
}
