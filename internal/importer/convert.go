package importer

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/toml"
)

// sectionOrder is the order the converted file's tables are written in:
// the profile and the uses first, as the configuration reference lists
// them, then the sections carried over as written.
var sectionOrder = []string{"backend", "model", "sandbox", "agent", "mcp", "tui", "telemetry", "approval", "hooks", "directories"}

// conversion is a converted config.toml: the document, and what the
// list says about it — each value moved to a new place, each default
// made explicit, each key not carried.
type conversion struct {
	doc     map[string]any
	profile map[string]any // the [backend.<name>] table alone
	lines   []string
	// telemetryDone is set when [telemetry] was converted rather than
	// carried as written.
	telemetryDone bool
	// gcpProject is gem-agent's [gcp].project, which its Cloud Logging
	// followed and nagent's names for itself (design §23.6).
	gcpProject any
}

func (c *conversion) say(format string, a ...any) {
	c.lines = append(c.lines, fmt.Sprintf(format, a...))
}

// shown is a value as the list prints it. An api_key is named, never
// printed: the list is read on a terminal and pasted into notes.
func shown(key string, v any) string {
	if key == "api_key" {
		return "(set; not shown)"
	}
	if s, ok := v.(string); ok {
		return quote(s)
	}
	return fmt.Sprint(v)
}

func table(doc map[string]any, key string) (map[string]any, bool) {
	t, ok := doc[key].(map[string]any)
	return t, ok
}

func ensure(doc map[string]any, path ...string) map[string]any {
	t := doc
	for _, k := range path {
		sub, ok := t[k].(map[string]any)
		if !ok {
			sub = map[string]any{}
			t[k] = sub
		}
		t = sub
	}
	return t
}

// convertConfig turns an older runtime's config.toml into nagent's
// (design §4.2). The sections both runtimes share with nagent — sandbox,
// agent, mcp, tui, telemetry, approval, hooks, directories — carry over
// as written; only the model and server sections change shape.
func convertConfig(rt Runtime, data []byte) (*conversion, error) {
	var doc map[string]any
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	c := &conversion{doc: doc}
	switch rt {
	case GemAgent:
		c.gemAgent()
	case Lagent:
		c.lagent()
	}
	return c, nil
}

// gemAgent maps [gcp] and [model] to [backend.gemini] and the four uses.
// What gem-agent left unwritten stays unwritten, so the uses resolve as
// they did there (design §2.2).
func (c *conversion) gemAgent() {
	name := GemAgent.Profile()
	be := map[string]any{"kind": "vertex"}
	main := map[string]any{"backend": name}
	uses := map[string]map[string]any{}
	use := func(u string) map[string]any {
		if uses[u] == nil {
			uses[u] = map[string]any{}
		}
		return uses[u]
	}
	if gcp, ok := table(c.doc, "gcp"); ok {
		for _, k := range sortedKeys(gcp) {
			switch k {
			case "project", "location", "bucket":
				be[k] = gcp[k]
				if k == "project" {
					c.gcpProject = gcp[k]
				}
				c.say("[gcp].%s → [backend.%s].%s = %s", k, name, k, shown(k, gcp[k]))
			default:
				c.say("[gcp].%s not carried: nagent has no such key", k)
			}
		}
		delete(c.doc, "gcp")
	}
	if m, ok := table(c.doc, "model"); ok {
		for _, k := range sortedKeys(m) {
			v := m[k]
			switch k {
			case "name", "context_window", "thinking":
				main[k] = v
				c.say("[model].%s → [model.main].%s = %s", k, k, shown(k, v))
			case "safety":
				be[k] = v
				c.say("[model].safety → [backend.%s].safety = %s", name, shown(k, v))
			case "risk", "summary", "librarian":
				use(k)["name"] = v
				c.say("[model].%s → [model.%s].name = %s", k, k, shown(k, v))
			case "risk_thinking", "librarian_thinking":
				u := strings.TrimSuffix(k, "_thinking")
				use(u)["thinking"] = v
				c.say("[model].%s → [model.%s].thinking = %s", k, u, shown(k, v))
			default:
				c.say("[model].%s not carried: nagent has no such key", k)
			}
		}
		delete(c.doc, "model")
	}
	c.telemetry()
	c.place(name, be, main, uses)
}

// telemetry maps gem-agent's one-destination [telemetry] to the table of
// the destination it chose (design §4.2, §6.1): backend = "gcp" (or none)
// is [telemetry.cloud_logging] with [gcp]'s project written in it, since
// nagent's Cloud Logging follows no profile (design §23.6); an otlp
// backend is [telemetry.otlp] with its protocol.
func (c *conversion) telemetry() {
	t, ok := table(c.doc, "telemetry")
	if !ok {
		return
	}
	out := map[string]any{}
	enabled, _ := t["enabled"].(bool)
	be, _ := t["backend"].(string)
	switch be {
	case "", "gcp":
		cl := map[string]any{"enabled": enabled}
		out["cloud_logging"] = cl
		c.say("[telemetry] backend = \"gcp\" → [telemetry.cloud_logging].enabled = %v", enabled)
		if c.gcpProject != nil {
			cl["project"] = c.gcpProject
			c.say("[gcp].project → [telemetry.cloud_logging].project = %s (gem-agent's Cloud Logging followed [gcp]; nagent's names its own project)", shown("project", c.gcpProject))
		}
		for _, k := range []string{"endpoint", "insecure", "headers_file"} {
			if _, ok := t[k]; ok {
				c.say("[telemetry].%s not carried: it is for an otlp backend", k)
			}
		}
	case "otlp-grpc", "otlp-http":
		o := map[string]any{"enabled": enabled, "protocol": strings.TrimPrefix(be, "otlp-")}
		for _, k := range []string{"endpoint", "insecure", "headers_file"} {
			if v, ok := t[k]; ok {
				o[k] = v
			}
		}
		out["otlp"] = o
		c.say("[telemetry] backend = %s → [telemetry.otlp] (enabled = %v, protocol = %s)", quote(be), enabled, quote(o["protocol"].(string)))
	default:
		c.say("[telemetry].backend = %s not carried: gem-agent took gcp, otlp-grpc or otlp-http", quote(be))
	}
	for k := range t {
		switch k {
		case "enabled", "backend", "endpoint", "insecure", "headers_file":
		default:
			c.say("[telemetry].%s not carried: nagent has no such key", k)
		}
	}
	c.doc["telemetry"] = out
	c.telemetryDone = true
}

// lagent maps [llm] and [model] to [backend.local] and main and risk,
// writing the lagent defaults nagent does not share so a lagent
// operator's judge keeps its speed (design §4.2).
func (c *conversion) lagent() {
	name := Lagent.Profile()
	be := map[string]any{"kind": "openai"}
	main := map[string]any{"backend": name}
	uses := map[string]map[string]any{}
	risk := func() map[string]any {
		if uses["risk"] == nil {
			uses["risk"] = map[string]any{}
		}
		return uses["risk"]
	}
	llm, _ := table(c.doc, "llm")
	effortWritten := false
	for _, k := range sortedKeys(llm) {
		v := llm[k]
		switch k {
		case "provider", "base_url", "api_key":
			be[k] = v
			c.say("[llm].%s → [backend.%s].%s = %s", k, name, k, shown(k, v))
		case "model":
			main["name"] = v
			c.say("[llm].model → [model.main].name = %s", shown(k, v))
		case "reasoning_effort":
			c.effort(v, "[llm].reasoning_effort", "main", main)
		case "risk_model":
			risk()["name"] = v
			c.say("[llm].risk_model → [model.risk].name = %s", shown(k, v))
		case "risk_reasoning_effort":
			effortWritten = true
			if s, _ := v.(string); s == "" {
				// lagent sent nothing for the judge. nagent's risk with
				// nothing written follows main, thinking included; a
				// risk table with only the backend is a slot of its own
				// at the model's default (design §2.2).
				if _, named := risk()["name"]; !named {
					risk()["backend"] = name
				}
				c.say("[llm].risk_reasoning_effort = \"\" → [model.risk] is a slot of its own with the model's default thinking, as in lagent")
				continue
			}
			c.effort(v, "[llm].risk_reasoning_effort", "risk", risk())
		default:
			c.say("[llm].%s not carried: nagent has no such key", k)
		}
	}
	if !effortWritten {
		risk()["thinking"] = "none"
		c.say("lagent's default risk_reasoning_effort = \"none\" → [model.risk].thinking = \"none\" (nagent's default sends nothing)")
	}
	delete(c.doc, "llm")
	if m, ok := table(c.doc, "model"); ok {
		for _, k := range sortedKeys(m) {
			if k == "context_window" {
				main[k] = m[k]
				c.say("[model].context_window → [model.main].context_window = %s", shown(k, m[k]))
				continue
			}
			c.say("[model].%s not carried: nagent has no such key", k)
		}
		delete(c.doc, "model")
	}
	// gem-agent's settlement (design §4.2): the key goes, and the list
	// says what that changes for a lagent operator who used --auto.
	tierWritten := false
	if a, ok := table(c.doc, "approval"); ok {
		if v, ok := a["model_tier"]; ok {
			tierWritten = true
			delete(a, "model_tier")
			c.say("[approval].model_tier = %s not carried: nagent has no such key — with --auto the model judges every Review call", shown("", v))
		}
		if len(a) == 0 {
			delete(c.doc, "approval")
		}
	}
	if !tierWritten {
		c.say("lagent's [approval].model_tier (default \"off\": every Review call asked you) has no nagent key — with --auto the model judges every Review call")
	}
	if m, ok := table(c.doc, "mcp"); ok && m["advertise"] == "deferred" {
		m["advertise"] = "on-request"
		c.say("[mcp].advertise = \"deferred\" → \"on-request\" (tools load on request as in lagent, and nagent has the model call them through mcp_call — not measured with a local model as main; write advertise = \"all\" there)")
	} else if !ok || m["advertise"] == nil {
		c.say("[mcp].advertise not written: lagent's default was \"deferred\", nagent's is \"all\" — every MCP tool is declared from the start, the setting for a local model as main; \"on-request\" loads tools on request and has the model call them through mcp_call")
	}
	c.place(name, be, main, uses)
}

// effort writes a reasoning_effort as a use's thinking when nagent's
// vocabulary for the kind has it, and says why not when it does not.
func (c *conversion) effort(v any, from, use string, into map[string]any) {
	s, _ := v.(string)
	if !config.ValidThinking(backend.OpenAI, s) {
		c.say("%s = %s not carried: nagent's thinking levels are %s", from, shown("", v), strings.Join(backend.ThinkingWords(backend.OpenAI), ", "))
		return
	}
	into["thinking"] = s
	c.say("%s → [model.%s].thinking = %s", from, use, shown("", v))
}

// place puts the profile and the uses into the document.
func (c *conversion) place(name string, be, main map[string]any, uses map[string]map[string]any) {
	ensure(c.doc, "backend")[name] = be
	c.profile = be
	model := ensure(c.doc, "model")
	model["main"] = main
	for u, t := range uses {
		if len(t) > 0 {
			model[u] = t
		}
	}
	for _, k := range sortedKeys(c.doc) {
		switch {
		case k == "backend", k == "model", k == "telemetry" && c.telemetryDone:
		default:
			c.say("[%s] carried as written", k)
		}
	}
	// The local log is new in nagent and on by default (design §6.2).
	if l, _ := table(c.doc, "telemetry"); l == nil || l["local"] == nil {
		c.say("nagent also keeps an audit log on this machine (~/.local/state/nagent/telemetry/, on by default); [telemetry.local] enabled = false turns it off")
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
