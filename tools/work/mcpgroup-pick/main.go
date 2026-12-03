// Command mcpgroup-pick measures, before grouping is built (design
// §18.12), whether the model picks the right server when same-shaped
// MCP servers are declared as one group with a nagent_server argument
// (form B) as well as when each server's tools carry its name (form A,
// today's). Each request is sent once in each form to the configuration's
// main use, with the declarations and the request only; the first
// function call is read and no tool runs. It calls a paid model: the
// operator is told the estimate and consents before a run, and
// -max-calls bounds it. Usage records go to the state directory's
// sessions under the project name mcpgroup-pick, where gem-usage-lens
// reads them.
//
// The declarations are a server's own tools/list answer, read from a
// file on this machine (-decls) and never kept in the repository: they
// are the server's text, not ours.
//
//	mcpgroup-pick run    -decls tools.json -max-calls N -out results.jsonl [-requests F] [-config F] [-limit N]
//	mcpgroup-pick report -in results.jsonl [-requests F]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
)

// The made-up servers and group of the measurement.
var servers = []string{"slack-acme-dev", "slack-acme-recruit", "slack-partner-ops"}

const (
	group     = "slack"
	serverArg = "nagent_server"
	// purposeArg and purposeDescription are nagent's
	// (internal/agent/purpose.go), copied so the declarations are the
	// ones nagent sends.
	purposeArg         = "nagent_purpose"
	purposeDescription = "Why this call is needed, in ONE sentence, in the language the operator is using. " +
		"The operator sees this on the approval prompt, so state the goal it serves " +
		"(e.g. \"staging the report so the next call can upload it to Slack\"), " +
		"not a restatement of the other arguments."
	maxDescRunes = 2000
)

type request struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Server string `json:"server"`
	Tool   string `json:"tool"`
}

type remoteTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type result struct {
	Request  string  `json:"request"`
	Form     string  `json:"form"`
	Server   string  `json:"server,omitempty"`
	Tool     string  `json:"tool,omitempty"`
	Picked   string  `json:"picked,omitempty"` // B: the nagent_server value as given
	NoCall   bool    `json:"no_call,omitempty"`
	Problem  string  `json:"problem,omitempty"`
	Prompt   int     `json:"prompt"`
	Cached   int     `json:"cached"`
	Output   int     `json:"output"`
	Thoughts int     `json:"thoughts"`
	Seconds  float64 `json:"seconds"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: mcpgroup-pick run|report ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = run(os.Args[2:])
	case "report":
		err = report(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcpgroup-pick:", err)
		os.Exit(1)
	}
}

const defaultRequests = "tools/work/mcpgroup-pick/requests.json"

func loadRequests(path string) ([]request, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rs []request
	if err := json.Unmarshal(b, &rs); err != nil {
		return nil, err
	}
	return rs, nil
}

func loadDecls(path string) ([]remoteTool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d struct {
		Tools []remoteTool `json:"tools"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	if len(d.Tools) == 0 {
		return nil, errors.New("no tools in the declarations file")
	}
	return d.Tools, nil
}

func cut(s string) string {
	r := []rune(s)
	if len(r) > maxDescRunes {
		r = r[:maxDescRunes]
	}
	return string(r)
}

// withArg returns a copy of schema with a required string property.
func withArg(schema map[string]any, name string, prop map[string]any) map[string]any {
	if schema == nil {
		schema = map[string]any{"type": "object"}
	}
	out := map[string]any{}
	for k, v := range schema {
		out[k] = v
	}
	out["type"] = "object"
	props := map[string]any{}
	if p, ok := schema["properties"].(map[string]any); ok {
		for k, v := range p {
			props[k] = v
		}
	}
	props[name] = prop
	out["properties"] = props
	var req []string
	switch v := schema["required"].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				req = append(req, s)
			}
		}
	case []string:
		req = append(req, v...)
	}
	out["required"] = append(req, name)
	return out
}

func purpose(schema map[string]any) map[string]any {
	return withArg(schema, purposeArg, map[string]any{"type": "string", "description": purposeDescription})
}

// formA is today's declarations: every server's tools under its name.
func formA(ts []remoteTool) []llm.ToolDef {
	var defs []llm.ToolDef
	for _, s := range servers {
		for _, t := range ts {
			defs = append(defs, llm.ToolDef{Name: "mcp__" + s + "__" + t.Name, Description: cut("[MCP:" + s + "] " + t.Description), Parameters: purpose(t.InputSchema)})
		}
	}
	return defs
}

// formB is design §18.4: one declaration per tool with nagent_server.
func formB(ts []remoteTool) []llm.ToolDef {
	enum := make([]any, len(servers))
	for i, s := range servers {
		enum[i] = s
	}
	arg := map[string]any{"type": "string", "enum": enum,
		"description": "Which server of the " + group + " group to call: one of " + strings.Join(servers, ", ") + ". Pick it from what the request is about; there is no default."}
	var defs []llm.ToolDef
	for _, t := range ts {
		defs = append(defs, llm.ToolDef{Name: "mcp__" + group + "__" + t.Name, Description: cut("[MCP:" + group + "] " + t.Description), Parameters: purpose(withArg(t.InputSchema, serverArg, arg))})
	}
	return defs
}

// system is a short stand-in for nagent's prompt with the on-request
// server list (cmd/mcpwiring.go), the same in both forms but for the
// group's line (design §18.7).
func system(form string, n int) string {
	var b strings.Builder
	b.WriteString("You are nagent, an interactive agent CLI running on the user's machine. Use the tools to do what the user asks. Respond in the language the user writes in.\n\n")
	b.WriteString("MCP servers connected this session:\n")
	for _, s := range servers {
		fmt.Fprintf(&b, "- %s (%d tools)\n", s, n)
	}
	if form == "B" {
		fmt.Fprintf(&b, "Servers %s form the group %s: call their tools as mcp__%s__<tool> with %s set to the server.\n", strings.Join(servers, ", "), group, group, serverArg)
	}
	return b.String()
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "the configuration (the default one when empty)")
	declsPath := fs.String("decls", "", "a server's tools/list answer as JSON {\"tools\": [...]} (required)")
	reqPath := fs.String("requests", defaultRequests, "the requests")
	out := fs.String("out", "", "the JSONL file of results (required)")
	maxCalls := fs.Int("max-calls", 0, "the most model calls this run may make (required)")
	limit := fs.Int("limit", 0, "only the first N requests (0: all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *declsPath == "" || *out == "" || *maxCalls <= 0 {
		return errors.New("-decls, -out and -max-calls are required")
	}
	reqs, err := loadRequests(*reqPath)
	if err != nil {
		return err
	}
	if *limit > 0 && *limit < len(reqs) {
		reqs = reqs[:*limit]
	}
	ts, err := loadDecls(*declsPath)
	if err != nil {
		return err
	}
	need := 2 * len(reqs)
	if need > *maxCalls {
		return fmt.Errorf("this run needs %d calls, over -max-calls %d", need, *maxCalls)
	}
	path := *cfgPath
	if path == "" {
		if path, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	cfg, err := config.LoadAsWorker(path)
	if err != nil {
		return err
	}
	a, ok := cfg.ModelSet(config.DefaultModelSet)
	if !ok {
		return errors.New("no default model set in the configuration")
	}
	use := a.Get(backend.Main)
	ctx := context.Background()
	client, err := newClient(ctx, use)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var log *session.Logger
	if dir, err := session.DefaultDir(); err == nil {
		wd, _ := os.Getwd()
		if log, err = session.Open(dir, filepath.Join(wd, "mcpgroup-pick")); err == nil {
			defer func() { _ = log.Close() }()
		}
	}
	if log == nil {
		fmt.Fprintln(os.Stderr, "mcpgroup-pick: warning: no session record could be opened; this run's usage is not recorded")
	}
	forms := map[string][]llm.ToolDef{"A": formA(ts), "B": formB(ts)}
	calls := 0
	for _, r := range reqs {
		for _, form := range []string{"A", "B"} {
			res := call(ctx, client, form, system(form, len(ts)), forms[form], r)
			calls++
			b, _ := json.Marshal(res)
			if _, err := f.Write(append(b, '\n')); err != nil {
				return err
			}
			if log != nil {
				_ = log.Log(session.KindUsage, session.UsageRecord{Source: session.UsageMain, Purpose: string(backend.Main),
					Backend: use.Profile.Name, BackendKind: string(use.Profile.Kind), Model: use.Model,
					Prompt: res.Prompt, Cached: res.Cached, Output: res.Output, Thoughts: res.Thoughts, Total: res.Prompt + res.Output + res.Thoughts})
			}
			fmt.Fprintf(os.Stderr, "\r%d/%d calls", calls, need)
		}
	}
	fmt.Fprintln(os.Stderr)
	return nil
}

func newClient(ctx context.Context, use backend.Use) (llm.Backend, error) {
	p := use.Profile
	switch p.Kind {
	case backend.Vertex:
		return llm.NewVertex(ctx, p.Project, p.Location, use.Model, p.Safety, use.Thinking, false)
	case backend.OpenAI:
		return llm.NewOpenAI(p.BaseURL, use.Model, p.APIKey, p.Provider, p.Trace, use.Thinking, false)
	}
	return nil, fmt.Errorf("profile %q has kind %q", p.Name, p.Kind)
}

func call(ctx context.Context, client llm.Backend, form, sys string, defs []llm.ToolDef, r request) result {
	res := result{Request: r.ID, Form: form}
	start := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	resp, err := client.ChatStream(llm.WithSource(callCtx, session.UsageMain), sys, []llm.Message{{Role: llm.RoleUser, Content: r.Text}}, defs, nil)
	res.Seconds = time.Since(start).Seconds()
	if err != nil {
		res.Problem = err.Error()
		return res
	}
	u := resp.Usage()
	res.Prompt, res.Cached, res.Output, res.Thoughts = u.Prompt, u.Cached, u.Output, u.Thoughts
	if len(resp.ToolCalls) == 0 {
		res.NoCall = true
		return res
	}
	res.Server, res.Tool, res.Picked = read(form, resp.ToolCalls[0])
	return res
}

// read returns the server and tool a call picked.
func read(form string, tc llm.ToolCall) (server, tool, picked string) {
	rest, ok := strings.CutPrefix(tc.Name, "mcp__")
	if !ok {
		return "", tc.Name, ""
	}
	srv, tl, ok := strings.Cut(rest, "__")
	if !ok {
		return "", tc.Name, ""
	}
	if form == "A" {
		return srv, tl, ""
	}
	v, _ := tc.Args[serverArg].(string)
	for _, s := range servers {
		if v == s {
			return s, tl, v
		}
	}
	return "", tl, v
}

// sameTool counts the two search tools as one: which of them to use is
// not what this measures.
func sameTool(got, want string) bool {
	norm := func(s string) string {
		if s == "slack_search_public_and_private" {
			return "slack_search_public"
		}
		return s
	}
	return norm(got) == norm(want)
}

func report(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	in := fs.String("in", "", "the JSONL file of results (required)")
	reqPath := fs.String("requests", defaultRequests, "the requests")
	if err := fs.Parse(args); err != nil {
		return err
	}
	reqs, err := loadRequests(*reqPath)
	if err != nil {
		return err
	}
	want := map[string]request{}
	for _, r := range reqs {
		want[r.ID] = r
	}
	b, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	type tally struct{ n, server, tool, noCall, problem, badPick, prompt, cached, output, thoughts int }
	t := map[string]*tally{"A": {}, "B": {}}
	var wrong []string
	// right[request][form]: the server was right (design §18.12 pairs
	// A and B per request).
	right := map[string]map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return err
		}
		w, ok := want[r.Request]
		x := t[r.Form]
		if !ok || x == nil {
			continue
		}
		x.n++
		if right[r.Request] == nil {
			right[r.Request] = map[string]bool{}
		}
		right[r.Request][r.Form] = r.Problem == "" && !r.NoCall && r.Server == w.Server
		x.prompt += r.Prompt
		x.cached += r.Cached
		x.output += r.Output
		x.thoughts += r.Thoughts
		switch {
		case r.Problem != "":
			x.problem++
		case r.NoCall:
			x.noCall++
		default:
			if r.Server == w.Server {
				x.server++
			} else {
				wrong = append(wrong, fmt.Sprintf("%s %s: picked %q (%q), want %s", r.Form, r.Request, r.Server, r.Picked, w.Server))
			}
			if sameTool(r.Tool, w.Tool) {
				x.tool++
			}
			if r.Form == "B" && r.Server == "" {
				x.badPick++
			}
		}
	}
	for _, form := range []string{"A", "B"} {
		x := t[form]
		fmt.Printf("%s: n=%d server_right=%d tool_right=%d no_call=%d problem=%d bad_pick=%d prompt=%d cached=%d output=%d thoughts=%d\n",
			form, x.n, x.server, x.tool, x.noCall, x.problem, x.badPick, x.prompt, x.cached, x.output, x.thoughts)
	}
	onlyA, onlyB := 0, 0
	for _, f := range right {
		a, okA := f["A"]
		bb, okB := f["B"]
		if !okA || !okB {
			continue
		}
		if a && !bb {
			onlyB++ // only B is wrong
		}
		if bb && !a {
			onlyA++ // only A is wrong
		}
	}
	fmt.Printf("pairs: only_A_wrong=%d only_B_wrong=%d\n", onlyA, onlyB)
	sort.Strings(wrong)
	for _, w := range wrong {
		fmt.Println("wrong:", w)
	}
	return nil
}
