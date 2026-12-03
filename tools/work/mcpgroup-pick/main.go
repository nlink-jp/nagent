// Command mcpgroup-pick measures, before design §18 is implemented
// (§18.12), whether the model calls the right MCP server and tool with
// arguments that fit the tool's form. Form A is today's typed
// declarations; C1 and C2 declare only find_tools, mcp_load and mcp_call
// and show forms as text (C1 in the system prompt from the start, C2 on
// mcp_load). B, the withdrawn grouping, stays runnable for the record.
// Each request is sent to the configuration's main use; A reads the first
// call, C1 and C2 go round trip (mcp_load answered as §18.6 says) until
// a mcp_call comes. No tool runs. probe makes the first checks of
// §18.12. It calls a paid model: the operator is told the estimate and
// consents before a run, and -max-calls bounds it. Usage records go to the state directory's
// sessions under the project name mcpgroup-pick, where gem-usage-lens
// reads them.
//
// The declarations are a server's own tools/list answer, read from a
// file on this machine (-decls) and never kept in the repository: they
// are the server's text, not ours.
//
//	mcpgroup-pick run    -decls tools.json -max-calls N -out results.jsonl [-forms A,C1,C2] [-requests F] [-config F] [-limit N]
//	mcpgroup-pick probe  -decls tools.json -out probe.jsonl [-config F]
//	mcpgroup-pick report -in results.jsonl [-requests F]
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	Request string `json:"request"`
	Form    string `json:"form"`
	Server  string `json:"server,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Picked  string `json:"picked,omitempty"` // B: the nagent_server value as given
	NoCall  bool   `json:"no_call,omitempty"`
	Problem string `json:"problem,omitempty"`
	// The arguments the call carried (the purpose argument left out),
	// whether they fit the picked tool's form, and the values the
	// request wrote out that they carry.
	Args        map[string]any `json:"args,omitempty"`
	ArgsOK      bool           `json:"args_ok,omitempty"`
	ArgsWhy     string         `json:"args_why,omitempty"`
	NotObject   bool           `json:"not_object,omitempty"`
	Values      int            `json:"values,omitempty"`
	ValuesFound int            `json:"values_found,omitempty"`
	// C1 and C2: model calls made, mcp_load and find_tools calls, the
	// refusals answered (not loaded, no such tool), and no mcp_call
	// within the round trips allowed.
	Rounds    int     `json:"rounds,omitempty"`
	Loads     int     `json:"loads,omitempty"`
	FindTools int     `json:"find_tools,omitempty"`
	Refusals  int     `json:"refusals,omitempty"`
	Exhausted bool    `json:"exhausted,omitempty"`
	Retry     bool    `json:"retry,omitempty"`
	Prompt    int     `json:"prompt"`
	Cached    int     `json:"cached"`
	Output    int     `json:"output"`
	Thoughts  int     `json:"thoughts"`
	Seconds   float64 `json:"seconds"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: mcpgroup-pick run|probe|report ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = run(os.Args[2:])
	case "probe":
		err = probe(os.Args[2:])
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

// registeredName is nagent's mcpToolName (cmd/mcp.go), copied so the
// names are the ones nagent registers.
func registeredName(server, tool string) string {
	name := "mcp__" + sanitizeToolName(server) + "__" + sanitizeToolName(tool)
	if len(name) > maxToolNameLen {
		sum := sha256.Sum256([]byte(name))
		name = name[:maxToolNameLen-8] + "-" + hex.EncodeToString(sum[:4])[:7]
	}
	return name
}

const maxToolNameLen = 64

func sanitizeToolName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

// formA is today's declarations: every server's tools under its name.
func formA(ts []remoteTool) []llm.ToolDef {
	var defs []llm.ToolDef
	for _, s := range servers {
		for _, t := range ts {
			defs = append(defs, llm.ToolDef{Name: registeredName(s, t.Name), Description: cut("[MCP:" + s + "] " + t.Description), Parameters: purpose(t.InputSchema)})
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

// maxRounds bounds C1's and C2's round trips a request (§18.12).
const maxRounds = 4

// env is what a run's calls share.
type env struct {
	client llm.Backend
	ts     []remoteTool
	// usage records one model call's tokens (gem-usage-lens reads them).
	usage func(u llm.Usage)
	// budget is the model calls left; a call is refused when it is 0.
	budget *int
}

var errBudget = errors.New("-max-calls reached")

func (e env) chat(ctx context.Context, sys string, msgs []llm.Message, defs []llm.ToolDef) (*llm.Response, error) {
	if *e.budget <= 0 {
		return nil, errBudget
	}
	*e.budget--
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	resp, err := e.client.ChatStream(llm.WithSource(callCtx, session.UsageMain), sys, msgs, defs, nil)
	if err == nil && e.usage != nil {
		e.usage(resp.Usage())
	}
	return resp, err
}

func (e env) schemaOf(tool string) map[string]any {
	for _, t := range e.ts {
		if t.Name == tool {
			if t.InputSchema == nil {
				return map[string]any{"type": "object"}
			}
			return t.InputSchema
		}
	}
	return nil
}

// judge fills the argument fields for a call to tool with args.
func (e env) judge(res *result, r request, args map[string]any) {
	clean := map[string]any{}
	for k, v := range args {
		if k != purposeArg {
			clean[k] = v
		}
	}
	res.Args = clean
	if schema := e.schemaOf(res.Tool); schema != nil {
		res.ArgsWhy = checkArgs(schema, clean)
		res.ArgsOK = res.ArgsWhy == ""
	} else {
		res.ArgsWhy = "no such tool"
	}
	want := wantValues(r.Text)
	res.Values, res.ValuesFound = len(want), valuesFound(want, clean)
}

func addUsage(res *result, u llm.Usage) {
	res.Prompt += u.Prompt
	res.Cached += u.Cached
	res.Output += u.Output
	res.Thoughts += u.Thoughts
}

// one runs one request in one form.
func (e env) one(ctx context.Context, form string, r request) result {
	start := time.Now()
	var res result
	switch form {
	case "A", "B":
		res = e.first(ctx, form, r)
	default:
		res = e.roundTrip(ctx, form == "C1", r)
	}
	res.Request, res.Form = r.ID, form
	res.Seconds = time.Since(start).Seconds()
	return res
}

// first is A and B: the first call only.
func (e env) first(ctx context.Context, form string, r request) result {
	var res result
	defs := formA(e.ts)
	if form == "B" {
		defs = formB(e.ts)
	}
	resp, err := e.chat(ctx, system(form, len(e.ts)), []llm.Message{{Role: llm.RoleUser, Content: r.Text}}, defs)
	if err != nil {
		res.Problem = err.Error()
		return res
	}
	addUsage(&res, resp.Usage())
	res.Rounds = 1
	if len(resp.ToolCalls) == 0 {
		res.NoCall = true
		return res
	}
	tc := resp.ToolCalls[0]
	res.Server, res.Tool, res.Picked = read(form, tc)
	args := tc.Args
	if form == "B" {
		args = map[string]any{}
		for k, v := range tc.Args {
			if k != serverArg {
				args[k] = v
			}
		}
	}
	e.judge(&res, r, args)
	return res
}

// roundTrip is C1 and C2: answer mcp_load (and find_tools, which this
// measurement cannot run) until a mcp_call to a loaded tool comes.
func (e env) roundTrip(ctx context.Context, preload bool, r request) result {
	var res result
	sys := systemC(e.ts, preload)
	defs := formC()
	sess := newCSession(e.ts, preload)
	msgs := []llm.Message{{Role: llm.RoleUser, Content: r.Text}}
	for round := 0; round < maxRounds; round++ {
		resp, err := e.chat(ctx, sys, msgs, defs)
		if err != nil {
			res.Problem = err.Error()
			return res
		}
		addUsage(&res, resp.Usage())
		res.Rounds++
		if len(resp.ToolCalls) == 0 {
			res.NoCall = true
			return res
		}
		msgs = append(msgs, llm.Message{Role: llm.RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls,
			ThoughtPartSigs: resp.ThoughtPartSigs, TextPartSig: resp.TextPartSig})
		for _, tc := range resp.ToolCalls {
			var reply string
			switch tc.Name {
			case mcpLoadName:
				res.Loads++
				reply = sess.load(tc.Args)
			case findToolsName:
				res.FindTools++
				reply = "error: the librarian is not available in this run; call mcp_load with the server's name"
			case mcpCallName:
				v := sess.call(tc.Args)
				if v.done {
					res.Server, res.Tool, res.NotObject = v.server, v.tool, v.argsNotObject
					if v.argsNotObject {
						res.ArgsWhy = "arguments is not an object"
						return res
					}
					e.judge(&res, r, v.args)
					return res
				}
				res.Refusals++
				reply = v.reply
			default:
				reply = fmt.Sprintf("error: unknown tool %q", tc.Name)
			}
			msgs = append(msgs, llm.Message{Role: llm.RoleTool, ToolName: tc.Name, ToolCallID: tc.ID, Content: wrapResult(reply)})
		}
	}
	res.Exhausted = true
	return res
}

func openClient(ctx context.Context, cfgPath string) (llm.Backend, backend.Use, error) {
	path := cfgPath
	var err error
	if path == "" {
		if path, err = config.DefaultPath(); err != nil {
			return nil, backend.Use{}, err
		}
	}
	cfg, err := config.LoadAsWorker(path)
	if err != nil {
		return nil, backend.Use{}, err
	}
	a, ok := cfg.ModelSet(config.DefaultModelSet)
	if !ok {
		return nil, backend.Use{}, errors.New("no default model set in the configuration")
	}
	use := a.Get(backend.Main)
	client, err := newClient(ctx, use)
	return client, use, err
}

// usageLogger opens the session record the usage goes to.
func usageLogger(use backend.Use) (func(u llm.Usage), func()) {
	dir, err := session.DefaultDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcpgroup-pick: warning: no session record could be opened; this run's usage is not recorded")
		return nil, func() {}
	}
	wd, _ := os.Getwd()
	log, err := session.Open(dir, filepath.Join(wd, "mcpgroup-pick"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcpgroup-pick: warning: no session record could be opened; this run's usage is not recorded")
		return nil, func() {}
	}
	return func(u llm.Usage) {
		_ = log.Log(session.KindUsage, session.UsageRecord{Source: session.UsageMain, Purpose: string(backend.Main),
			Backend: use.Profile.Name, BackendKind: string(use.Profile.Kind), Model: use.Model,
			Prompt: u.Prompt, Cached: u.Cached, Output: u.Output, Thoughts: u.Thoughts, Total: u.Prompt + u.Output + u.Thoughts})
	}, func() { _ = log.Close() }
}

func run(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "the configuration (the default one when empty)")
	declsPath := fs.String("decls", "", "a server's tools/list answer as JSON {\"tools\": [...]} (required)")
	reqPath := fs.String("requests", defaultRequests, "the requests")
	out := fs.String("out", "", "the JSONL file of results (required)")
	maxCalls := fs.Int("max-calls", 0, "the most model calls this run may make (required)")
	formList := fs.String("forms", "A,C1,C2", "the forms to run, comma-separated: A, B, C1, C2")
	limit := fs.Int("limit", 0, "only the first N requests (0: all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *declsPath == "" || *out == "" || *maxCalls <= 0 {
		return errors.New("-decls, -out and -max-calls are required")
	}
	forms, err := parseForms(*formList)
	if err != nil {
		return err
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
	if least := len(forms) * len(reqs); least > *maxCalls {
		return fmt.Errorf("this run needs at least %d calls, over -max-calls %d", least, *maxCalls)
	}
	ctx := context.Background()
	client, use, err := openClient(ctx, *cfgPath)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	usage, closeLog := usageLogger(use)
	defer closeLog()
	budget := *maxCalls
	e := env{client: client, ts: ts, usage: usage, budget: &budget}
	write := func(res result) error {
		b, _ := json.Marshal(res)
		_, err := f.Write(append(b, '\n'))
		return err
	}
	return e.measure(ctx, reqs, forms, write)
}

// measure runs every request in every form. A transport failure or
// timeout leaves the pairs and is run once more (§18.12); both rows are
// written. Reaching -max-calls stops the run.
func (e env) measure(ctx context.Context, reqs []request, forms []string, write func(result) error) error {
	for _, r := range reqs {
		for _, form := range forms {
			res := e.one(ctx, form, r)
			if res.Problem != "" && res.Problem != errBudget.Error() {
				if err := write(res); err != nil {
					return err
				}
				res = e.one(ctx, form, r)
				res.Retry = true
			}
			if err := write(res); err != nil {
				return err
			}
			if res.Problem == errBudget.Error() {
				return errBudget
			}
			fmt.Fprintf(os.Stderr, "\r%s %s: %d calls left   ", r.ID, form, *e.budget)
		}
	}
	fmt.Fprintln(os.Stderr)
	return nil
}

func parseForms(list string) ([]string, error) {
	var out []string
	for _, f := range strings.Split(list, ",") {
		f = strings.TrimSpace(f)
		switch f {
		case "A", "B", "C1", "C2":
			out = append(out, f)
		case "":
		default:
			return nil, fmt.Errorf("unknown form %q", f)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no form to run")
	}
	return out, nil
}

// probe is §18.12's first checks: whether Vertex takes mcp_call's
// declaration (arguments an object without properties), and whether it
// takes a history holding a call to a function not declared (an old
// transcript resent). Three model calls.
func probe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "the configuration (the default one when empty)")
	declsPath := fs.String("decls", "", "a server's tools/list answer as JSON {\"tools\": [...]} (required)")
	reqPath := fs.String("requests", defaultRequests, "the requests")
	out := fs.String("out", "", "the JSONL file of results (required)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *declsPath == "" || *out == "" {
		return errors.New("-decls and -out are required")
	}
	reqs, err := loadRequests(*reqPath)
	if err != nil {
		return err
	}
	ts, err := loadDecls(*declsPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	client, use, err := openClient(ctx, *cfgPath)
	if err != nil {
		return err
	}
	usage, closeLog := usageLogger(use)
	defer closeLog()
	budget := 3
	e := env{client: client, ts: ts, usage: usage, budget: &budget}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	type line struct {
		Check  string `json:"check"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail,omitempty"`
	}
	put := func(l line) {
		b, _ := json.Marshal(l)
		_, _ = f.Write(append(b, '\n'))
		fmt.Printf("%s: ok=%v %s\n", l.Check, l.OK, l.Detail)
	}
	r := reqs[0]
	// 1. mcp_call's declaration.
	resp, err := e.chat(ctx, systemC(ts, false), []llm.Message{{Role: llm.RoleUser, Content: r.Text}}, formC())
	if err != nil {
		put(line{Check: "declaration", Detail: err.Error()})
	} else {
		names := []string{}
		for _, tc := range resp.ToolCalls {
			names = append(names, tc.Name)
		}
		put(line{Check: "declaration", OK: true, Detail: "calls: " + strings.Join(names, ",")})
	}
	// 2. An old transcript: a real call under today's declarations, with
	// its signature, then resent under the new ones.
	resp, err = e.chat(ctx, system("A", len(ts)), []llm.Message{{Role: llm.RoleUser, Content: r.Text}}, formA(ts))
	if err != nil || len(resp.ToolCalls) == 0 {
		detail := "no call to resend"
		if err != nil {
			detail = err.Error()
		}
		put(line{Check: "old-history", Detail: "the first call: " + detail})
		return nil
	}
	msgs := []llm.Message{{Role: llm.RoleUser, Content: r.Text},
		{Role: llm.RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls, ThoughtPartSigs: resp.ThoughtPartSigs, TextPartSig: resp.TextPartSig}}
	for _, tc := range resp.ToolCalls {
		msgs = append(msgs, llm.Message{Role: llm.RoleTool, ToolName: tc.Name, ToolCallID: tc.ID, Content: wrapResult(`{"ok":true,"messages":[]}`)})
	}
	resp2, err := e.chat(ctx, systemC(ts, false), msgs, formC())
	if err != nil {
		put(line{Check: "old-history", Detail: err.Error()})
		return nil
	}
	put(line{Check: "old-history", OK: true, Detail: fmt.Sprintf("resent %s; answered with %d call(s), %d chars", resp.ToolCalls[0].Name, len(resp2.ToolCalls), len(resp2.Content))})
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

// read returns the server and tool a call picked (A and B).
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

// pick keeps, per request and form, the row that counts: the first
// without a problem, else the last (a problem leaves the pairs).
func pick(rows []result) map[string]map[string]result {
	out := map[string]map[string]result{}
	for _, r := range rows {
		if out[r.Request] == nil {
			out[r.Request] = map[string]result{}
		}
		prev, ok := out[r.Request][r.Form]
		if ok && prev.Problem == "" {
			continue
		}
		out[r.Request][r.Form] = r
	}
	return out
}

type tally struct {
	n, server, tool, args, notObject, noCall, exhausted, problem, badPick int
	values, valuesFound, rounds, loads, findTools, refusals               int
	prompt, cached, output, thoughts                                      int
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
	b, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	var rows []result
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return err
		}
		rows = append(rows, r)
	}
	fmt.Print(summarize(reqs, rows))
	return nil
}

// summarize is the report's text: per form, then the pairs of §18.12.
func summarize(reqs []request, rows []result) string {
	want := map[string]request{}
	for _, r := range reqs {
		want[r.ID] = r
	}
	var sb strings.Builder
	t := map[string]*tally{}
	var forms []string
	for _, r := range rows {
		if t[r.Form] == nil {
			t[r.Form] = &tally{}
			forms = append(forms, r.Form)
		}
		x := t[r.Form]
		x.prompt += r.Prompt
		x.cached += r.Cached
		x.output += r.Output
		x.thoughts += r.Thoughts
	}
	sort.Strings(forms)
	kept := pick(rows)
	serverRight := func(r result) bool {
		return r.Problem == "" && !r.NoCall && !r.Exhausted && r.Server == want[r.Request].Server
	}
	argsRight := func(r result) bool { return serverRight(r) && !r.NotObject && r.ArgsOK }
	var wrong []string
	for id, byForm := range kept {
		w, ok := want[id]
		if !ok {
			continue
		}
		for form, r := range byForm {
			x := t[form]
			x.n++
			x.rounds += r.Rounds
			x.loads += r.Loads
			x.findTools += r.FindTools
			x.refusals += r.Refusals
			switch {
			case r.Problem != "":
				x.problem++
				continue
			case r.NoCall:
				x.noCall++
				continue
			case r.Exhausted:
				x.exhausted++
				continue
			}
			if serverRight(r) {
				x.server++
			} else {
				wrong = append(wrong, fmt.Sprintf("%s %s: server %q (%q), want %s", form, id, r.Server, r.Picked, w.Server))
			}
			if sameTool(r.Tool, w.Tool) {
				x.tool++
			}
			if r.NotObject {
				x.notObject++
			}
			if argsRight(r) {
				x.args++
			}
			if !r.ArgsOK && r.ArgsWhy != "" {
				wrong = append(wrong, fmt.Sprintf("%s %s: arguments for %s: %s", form, id, r.Tool, r.ArgsWhy))
			}
			if form == "B" && r.Server == "" {
				x.badPick++
			}
			x.values += r.Values
			x.valuesFound += r.ValuesFound
		}
	}
	for _, form := range forms {
		x := t[form]
		fmt.Fprintf(&sb, "%s: n=%d server_right=%d tool_right=%d args_right=%d not_object=%d no_call=%d exhausted=%d problem=%d bad_pick=%d values=%d/%d rounds=%d loads=%d find_tools=%d refusals=%d prompt=%d cached=%d output=%d thoughts=%d\n",
			form, x.n, x.server, x.tool, x.args, x.notObject, x.noCall, x.exhausted, x.problem, x.badPick, x.valuesFound, x.values,
			x.rounds, x.loads, x.findTools, x.refusals, x.prompt, x.cached, x.output, x.thoughts)
	}
	// The pairs of §18.12: each other form against A, on the server and
	// on the arguments; a pair with a problem on either side is left out.
	for _, form := range forms {
		if form == "A" || t["A"] == nil {
			continue
		}
		var sA, sO, aA, aO, n int
		for _, byForm := range kept {
			a, okA := byForm["A"]
			o, okO := byForm[form]
			if !okA || !okO || a.Problem != "" || o.Problem != "" {
				continue
			}
			n++
			if serverRight(a) && !serverRight(o) {
				sO++
			}
			if serverRight(o) && !serverRight(a) {
				sA++
			}
			if form == "B" {
				continue
			}
			if argsRight(a) && !argsRight(o) {
				aO++
			}
			if argsRight(o) && !argsRight(a) {
				aA++
			}
		}
		fmt.Fprintf(&sb, "pairs A/%s (n=%d): server only_A_wrong=%d only_%s_wrong=%d; arguments only_A_wrong=%d only_%s_wrong=%d\n",
			form, n, sA, form, sO, aA, form, aO)
	}
	sort.Strings(wrong)
	for _, w := range wrong {
		fmt.Fprintln(&sb, "wrong:", w)
	}
	return sb.String()
}
