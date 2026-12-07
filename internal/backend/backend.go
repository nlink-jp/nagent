// Package backend resolves nagent's backend profiles and assigns them to
// the four uses a session has: the main model, risk evaluation, the
// summary model and the tool librarian (design §2.1–§2.3).
//
// The assignment rule is gem-agent 97eb24f's (cmd/startup.go:716-755,
// gem-agent ADR-0082 and gem-agent ADR-0083), carried over as it is: a use with
// nothing written rides the main model — its backend, model and thinking
// dial — and the librarian rides whatever risk evaluation resolves to. A
// use with anything written becomes a slot of its own, whose unwritten
// model is main's and whose unwritten thinking level is the model's own
// default. The backend axis is new in nagent; its two rules (a use on a
// profile of another kind must name its model, and writing a backend alone
// makes a slot) are design §2.2's.
//
// The package is pure: it reads no file, environment or network, so every
// rule is a table test.
package backend

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Kind is the kind of server a profile reaches.
type Kind string

const (
	// Vertex is Vertex AI (Gemini), through google.golang.org/genai.
	Vertex Kind = "vertex"
	// OpenAI is an OpenAI-compatible chat/completions server.
	OpenAI Kind = "openai"
)

// Kinds lists the kinds a profile may name.
func Kinds() []Kind { return []Kind{Vertex, OpenAI} }

// Profile is one [backend.<name>] table, after defaults.
type Profile struct {
	Name string
	Kind Kind
	// Vertex.
	Project  string
	Location string
	Safety   string
	Bucket   string
	// OpenAI-compatible.
	Provider string
	BaseURL  string
	APIKey   string
	Trace    string
}

// Purpose names a use of a model within a session.
type Purpose string

const (
	Main      Purpose = "main"
	Risk      Purpose = "risk"
	Summary   Purpose = "summary"
	Librarian Purpose = "librarian"
)

// Purposes lists the uses in display order.
func Purposes() []Purpose { return []Purpose{Main, Risk, Summary, Librarian} }

// UseConfig is one [model.<use>] table as written: empty means unwritten.
type UseConfig struct {
	Backend       string
	Name          string
	Thinking      string
	ContextWindow int
}

// written reports whether anything that makes a slot was written. The
// context window is a display override, not a slot.
func (u UseConfig) written() bool {
	return u.Backend != "" || u.Name != "" || u.Thinking != ""
}

// Use is one use's resolved assignment.
type Use struct {
	Purpose Purpose
	Profile Profile
	Model   string
	// Thinking is the level this use sends; "" is the model's own default.
	// For a use that rides another (Own false), it is the level of the use
	// it rides — the session's live dial, in main's case.
	Thinking      string
	ContextWindow int
	// Own reports a slot of its own. When false the use rides Follows,
	// sharing its client: the session passes no backend of its own, as
	// gem-agent does with a nil risk backend.
	Own     bool
	Follows Purpose
}

// Assignment is the resolved set of uses.
type Assignment struct {
	Main, Risk, Summary, Librarian Use
}

// Uses returns the four uses in display order.
func (a Assignment) Uses() []Use { return []Use{a.Main, a.Risk, a.Summary, a.Librarian} }

// Get returns the use for p.
func (a Assignment) Get(p Purpose) Use {
	switch p {
	case Risk:
		return a.Risk
	case Summary:
		return a.Summary
	case Librarian:
		return a.Librarian
	}
	return a.Main
}

// thinkingLevels are the configuration words for every kind, lowest first
// (gem-agent's vocabulary).
var thinkingLevels = []string{"minimal", "low", "medium", "high", "xhigh"}

// ThinkingLevels returns the words a thinking key takes on every kind.
func ThinkingLevels() []string { return slices.Clone(thinkingLevels) }

// ThinkingWords returns the words a thinking key takes on a profile of kind
// k, lowest first (design §2.3, §21.3). A kind=openai profile takes two
// more than the common ones, below and above them: "none" and "max", which
// go to the server as reasoning_effort like every other word. Which words a
// given model takes is the server's call; there is no table of models.
//
// This is the one place the kind's vocabulary is written. The check, the
// error that names the words, the choices of /thinking and the /settings
// row, NAGENT_REASONING_EFFORT and the importer all read it, so a word
// added here reaches each of them; when "none" was added by hand in four
// places, the next word would have had to find all four.
func ThinkingWords(k Kind) []string {
	words := slices.Clone(thinkingLevels)
	if k == OpenAI {
		words = append(append([]string{"none"}, words...), "max")
	}
	return words
}

// OpenAIOnlyThinking reports whether level is a word only a kind=openai
// profile takes: written there, it fails the start once the use is pointed
// at a Vertex AI profile.
func OpenAIOnlyThinking(level string) bool {
	return slices.Contains(ThinkingWords(OpenAI), level) && !slices.Contains(thinkingLevels, level)
}

// ValidThinking reports whether level is accepted on a profile of kind k.
// Empty is the model's own default.
func ValidThinking(k Kind, level string) bool {
	return level == "" || slices.Contains(ThinkingWords(k), level)
}

// thinkingError names the key, the value and what the kind takes.
func thinkingError(key string, k Kind, got string) error {
	msg := fmt.Sprintf("%s must be one of %s on a kind=%s profile (got %q; leave it unset for the model default)", key, strings.Join(ThinkingWords(k), ", "), k, got)
	if k == Vertex && OpenAIOnlyThinking(got) {
		msg += fmt.Sprintf(" — %q is an OpenAI-compatible level; Gemini has no such level", got)
	}
	return fmt.Errorf("%s", msg)
}

// Resolve assigns profiles to the four uses. profiles maps a profile name
// to its profile (Name already set); uses holds what [model.<use>] wrote.
func Resolve(profiles map[string]Profile, uses map[Purpose]UseConfig) (Assignment, error) {
	return ResolveTable("model", profiles, uses)
}

// ResolveTable is Resolve for the uses written under [<table>.<use>]: "model"
// for the configuration's own, "models.<set>" for a named model set (nagent
// design §14.2), so an error names the table it is about.
func ResolveTable(table string, profiles map[string]Profile, uses map[Purpose]UseConfig) (Assignment, error) {
	main, err := resolveMain(table, profiles, uses[Main])
	if err != nil {
		return Assignment{}, err
	}
	risk, err := resolveSlot(table, Risk, main, main, profiles, uses[Risk])
	if err != nil {
		return Assignment{}, err
	}
	summary, err := resolveSlot(table, Summary, main, main, profiles, uses[Summary])
	if err != nil {
		return Assignment{}, err
	}
	// The librarian rides risk when nothing is written, but a slot of its
	// own takes its defaults from main, as gem-agent's does
	// (sess.backend.WithModel(cfg.Model.LibrarianModel())).
	librarian, err := resolveSlot(table, Librarian, risk, main, profiles, uses[Librarian])
	if err != nil {
		return Assignment{}, err
	}
	return Assignment{Main: main, Risk: risk, Summary: summary, Librarian: librarian}, nil
}

func resolveMain(table string, profiles map[string]Profile, u UseConfig) (Use, error) {
	key := "[" + table + ".main]"
	var p Profile
	switch {
	case u.Backend != "":
		var ok bool
		if p, ok = profiles[u.Backend]; !ok {
			return Use{}, fmt.Errorf("%s.backend = %q names no [backend.%s] profile (have: %s)", key, u.Backend, u.Backend, names(profiles))
		}
	case len(profiles) == 1:
		for _, only := range profiles {
			p = only
		}
	case len(profiles) == 0 && table != "model":
		// A set takes no profile the environment makes (design §14.2).
		return Use{}, fmt.Errorf("%s: a model set needs a [backend.<name>] table in the file; the profile NAGENT_PROJECT makes is for [model.*] only", key)
	case len(profiles) == 0:
		return Use{}, fmt.Errorf("no backend profile: define a [backend.<name>] table (kind = \"vertex\" or \"openai\"), or set NAGENT_PROJECT for a Vertex AI profile")
	default:
		return Use{}, fmt.Errorf("%s.backend is required when more than one profile is defined (have: %s)", key, names(profiles))
	}
	if u.Name == "" {
		if table == "model" {
			return Use{}, fmt.Errorf("missing required config: [model.main].name (or NAGENT_MODEL)")
		}
		return Use{}, fmt.Errorf("missing required config: %s.name (a model set is complete in itself: it takes nothing from [model.*])", key)
	}
	if !ValidThinking(p.Kind, u.Thinking) {
		return Use{}, thinkingError(key+".thinking", p.Kind, u.Thinking)
	}
	return Use{Purpose: Main, Profile: p, Model: u.Name, Thinking: u.Thinking, ContextWindow: u.ContextWindow, Own: true}, nil
}

// resolveSlot resolves one use other than main. follows is the use it
// rides when nothing is written; base gives the defaults of a slot of its
// own (always main).
func resolveSlot(table string, purpose Purpose, follows, base Use, profiles map[string]Profile, u UseConfig) (Use, error) {
	if !u.written() {
		out := follows
		// Follows names the use ridden, as written in the design: the
		// librarian says "same as risk" even when risk rides main.
		out.Purpose, out.Own, out.Follows = purpose, false, follows.Purpose
		out.ContextWindow = u.ContextWindow
		return out, nil
	}
	key := "[" + table + "." + string(purpose) + "]"
	p := base.Profile
	if u.Backend != "" {
		var ok bool
		if p, ok = profiles[u.Backend]; !ok {
			return Use{}, fmt.Errorf("%s.backend = %q names no [backend.%s] profile (have: %s)", key, u.Backend, u.Backend, names(profiles))
		}
	}
	model := u.Name
	if model == "" {
		if p.Kind != base.Profile.Kind {
			return Use{}, fmt.Errorf("%s.backend = %q is a kind=%s profile and %s is kind=%s: %s.name is required, so that %s's model name is not sent to a kind=%s server", key, p.Name, p.Kind, base.Purpose, base.Profile.Kind, key, base.Purpose, p.Kind)
		}
		model = base.Model
	}
	if !ValidThinking(p.Kind, u.Thinking) {
		return Use{}, thinkingError(key+".thinking", p.Kind, u.Thinking)
	}
	return Use{Purpose: purpose, Profile: p, Model: model, Thinking: u.Thinking, ContextWindow: u.ContextWindow, Own: true}, nil
}

func names(profiles map[string]Profile) string {
	if len(profiles) == 0 {
		return "none"
	}
	out := make([]string, 0, len(profiles))
	for n := range profiles {
		out = append(out, n)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// Line renders one use for the startup display: "main: gemini (vertex)
// gemini-3.8-flash high". A use that rides another says which (design
// §2.5); the level reads "default" when none is set.
func (u Use) Line() string {
	if !u.Own && u.Purpose != Main {
		return fmt.Sprintf("%s: same as %s", u.Purpose, u.Follows)
	}
	level := u.Thinking
	if level == "" {
		level = "default"
	}
	return fmt.Sprintf("%s: %s (%s) %s %s", u.Purpose, u.Profile.Name, u.Profile.Kind, u.Model, level)
}

// GroupLines renders the assignment for the startup display (design
// §2.5): one line per distinct assignment, naming every use that resolves
// to it — "main, risk, summary, librarian: gemini (vertex)
// gemini-3.8-flash high". Uses that ride another resolve to its values,
// so they share its line.
func GroupLines(a Assignment) []string {
	type key struct {
		profile, model, thinking string
		kind                     Kind
	}
	var order []key
	members := map[key][]string{}
	for _, u := range a.Uses() {
		k := key{u.Profile.Name, u.Model, u.Thinking, u.Profile.Kind}
		if _, seen := members[k]; !seen {
			order = append(order, k)
		}
		members[k] = append(members[k], string(u.Purpose))
	}
	out := make([]string, 0, len(order))
	for _, k := range order {
		level := k.thinking
		if level == "" {
			level = "default"
		}
		out = append(out, fmt.Sprintf("%s: %s (%s) %s %s", strings.Join(members[k], ", "), k.profile, k.kind, k.model, level))
	}
	return out
}

// RiskOnOpenAINote is the startup note for risk evaluation assigned to a
// kind=openai profile (design §2.2 as §21.2 revised it, architecture §4
// item 1): the fact, what was measured and what was not, and what to do
// next. It informs; it stops nothing.
//
// One sentence for every destination: a kind=openai profile may be a server
// on this machine, one on another machine of the LAN or a hosted endpoint,
// and the address tells them apart only unreliably (a LAN server is not
// loopback; a tunnel to a hosted endpoint is). The sentence says only what
// is true of all three.
func RiskOnOpenAINote(a Assignment) string {
	if a.Risk.Profile.Kind != OpenAI {
		return ""
	}
	note := fmt.Sprintf("risk evaluation runs on %q (kind=openai): the local models measured as the judge approved MCP writes they should not have, and no other model on this kind has been measured — [model.risk].backend and name can point it at a Vertex AI model", a.Risk.Profile.Name)
	if a.Risk.Own && OpenAIOnlyThinking(a.Risk.Thinking) {
		// Only then: moving the slot to Vertex with a kind=openai-only
		// word written in [model.risk] would fail the start, and the
		// operator should hear it here first. A risk slot that rides main
		// has main's level, from [model.main], --thinking or
		// NAGENT_REASONING_EFFORT; a [model.risk] written to point at
		// Vertex does not take that level over, so there is nothing to
		// change and the remark would send the operator to main's.
		note += fmt.Sprintf(" (change thinking = %q too; Gemini has no such level)", a.Risk.Thinking)
	}
	return note
}
