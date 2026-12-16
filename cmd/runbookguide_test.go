package cmd

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/nlink-jp/nagent/internal/tools"
	"github.com/nlink-jp/nagent/internal/worker"
)

// headKeys are the keys a runbook's head may hold: the toml tags of
// Head, followed into its tables (design §28.11). A key of a list of tables
// is given as table.key: an input's name is explained apart from the
// runbook's.
func headKeys(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("toml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		out = append(out, tag)
		if f.Type.Kind() == reflect.Struct {
			out = append(out, headKeys(f.Type)...)
		}
		if f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.Struct {
			for _, k := range headKeys(f.Type.Elem()) {
				out = append(out, tag+"."+k)
			}
		}
	}
	return out
}

// The guide names every key, kind, can word and tool a child cannot use
// (design §28.3).
func TestRunbookGuideNamesEverything(t *testing.T) {
	g := runbookGuide(theGuideBounds())
	keys := append(headKeys(reflect.TypeOf(runbook.Head{})), "daily_tokens", "daily_runs")
	if len(keys) < 20 {
		t.Fatalf("only %d keys found: %v", len(keys), keys)
	}
	var want []string
	for _, k := range keys {
		want = append(want, k[strings.LastIndex(k, ".")+1:])
	}
	for _, typ := range runbook.InputTypes() {
		want = append(want, "\n  - "+typ+": ")
	}
	want = append(want, runbook.KindDiscovery, runbook.KindTask, runbook.KindIdle)
	want = append(want, runbook.CanWordNames()...)
	want = append(want, workerRefused...)
	want = append(want, workerReadOnlyRefused...)
	for _, w := range want {
		if !strings.Contains(g, w) {
			t.Errorf("the guide does not name %q", w)
		}
	}
	// Each key where the guide says what it is: a common word such as
	// name or project is found elsewhere in the prose, so its own
	// sentence is what is looked for (design §28.11). A key added to the
	// head fails here until the guide explains it.
	where := map[string]string{
		"name": "- name: lowercase letters", "kind": "1. Choose the kind", "description": "- description: one line",
		"project": "- project: an existing directory", "add_dirs": "add_dirs: other directories it may write",
		"read_dirs": "read_dirs: other directories it may only read", "model_set": "- model_set (required)",
		"can": "The can words are", "tools": "MCP functions go in tools as", "feeds": "naming it in feeds",
		"enabled": "enabled = false keeps", "trigger": "2. Triggers ([trigger])", "cron": "- cron: five fields",
		"every": "- every: a length", "catch_up": "- catch_up (only", "idle_after": "- idle_after: a length",
		"external": "- external = true", "min_interval": "It needs min_interval,", "limits": "[limits].max_awake (required)",
		"max_awake": "[limits].max_awake (required)", "max_turns": "[limits].max_turns", "max_attempts": "[limits].max_attempts",
		"budget": "[budget].tokens_per_run (required)", "tokens_per_run": "[budget].tokens_per_run (required)",
		"done": "never as a [done] table", "criteria": "Put them in the criteria field", "max_tasks": "max_tasks (1 to",
		"input": "inputs ([[trigger.input]])", "input.name": "Each input has a name (the body refers to it by this), a type, a description (the child gets it) and required (default true)",
		"input.type": "Choose the type by what the value is", "input.description": "a description (the child gets it)",
		"input.values": "one of a few known words (values)", "input.max_bytes": "(max_bytes, at least 2048)", "input.required": "set required = false on every input",
		"daily_tokens": "- daily_tokens and daily_runs:", "daily_runs": "- daily_tokens and daily_runs:",
	}
	for _, k := range keys {
		s, ok := where[k]
		switch {
		case !ok:
			t.Errorf("no sentence of the guide is known to explain %q", k)
		case !strings.Contains(g, s):
			t.Errorf("the guide no longer explains %q (%q)", k, s)
		}
	}
}

// The numbers come from the bounds, written short (design §28.3, J-Q3).
func TestRunbookGuideNumbersFollowTheBounds(t *testing.T) {
	b := theGuideBounds()
	g := runbookGuide(b)
	d := runbook.ShortDuration
	for _, w := range []string{
		"at least " + d(runbook.MinEvery), "idle_after: a length, at least " + d(runbook.MinIdleAfter),
		d(runbook.MinAwake) + " to " + d(runbook.MaxAwake), d(runbook.MinCallInterval) + " to " + d(runbook.MaxCallInterval),
		fmt.Sprintf("1 to %d tries", runbook.MaxAttempts), fmt.Sprintf("1 to %d, default %d", runbook.MaxMaxTasks, runbook.DefaultMaxTasks),
		fmt.Sprintf("exits %d when the call was taken, %d when it was refused", worker.FireOK, worker.FireRefused),
	} {
		if !strings.Contains(g, w) {
			t.Errorf("the guide lacks %q", w)
		}
	}
	if strings.Contains(g, "m0s") || strings.Contains(g, "h0m") {
		t.Error("the guide writes a duration with trailing zero units")
	}
	// Other bounds, other text: nothing is written by hand.
	b.MinEvery, b.MinIdleAfter, b.MinAwake, b.MaxAwake = 7*time.Minute, 11*time.Minute, 3*time.Minute, 9*time.Hour
	b.MinCallInterval, b.MaxCallInterval = 13*time.Minute, 47*time.Hour
	b.MaxAttempts, b.MaxMaxTasks, b.DefaultMaxTasks, b.MaxNameLen = 9, 77, 33, 99
	b.MaxInputs, b.MaxInputNameLen, b.MinInputTextBytes, b.MaxInputBytes = 71, 72, 73000, 74000
	b.FireOK, b.FireRefused, b.FireNoAnswer, b.FireFailed, b.FireStopped = 40, 41, 42, 43, 44
	b.ChildRefused = []string{"zz_refused_tool"}
	other := runbookGuide(b)
	for _, w := range []string{"at least 7m", "at least 11m", "3m to 9h", "13m to 47h", "1 to 9 tries", "1 to 77, default 33",
		"exits 40", "41 when it was refused", "42 when the worker", "43 failed", "44 stopped", "zz_refused_tool", "at most 71", "at least 73000"} {
		if !strings.Contains(other, w) {
			t.Errorf("with other bounds the guide lacks %q", w)
		}
	}
	desc := proposeFieldDescriptions(b)
	for k, w := range map[string]string{"name": "at most 99", "trigger.every": "at least 7m", "trigger.idle_after": "at least 11m",
		"limits.max_awake": "3m to 9h", "trigger.min_interval": "13m to 47h", "limits.max_attempts": "1 to 9", "max_tasks": "1 to 77 items from one run (default 33)",
		"trigger.input": "at most 71", "trigger.input.name": "at most 72", "trigger.input.max_bytes": "73000 to 74000"} {
		if !strings.Contains(desc[k], w) {
			t.Errorf("with other bounds %s lacks %q: %q", k, w, desc[k])
		}
	}
}

// innerFields are the fields inside a schema's field: an object's, or those
// of the objects a list holds.
func innerFields(f map[string]any) map[string]any {
	if items, ok := f["items"].(map[string]any); ok {
		f = items
	}
	inner, _ := f["properties"].(map[string]any)
	return inner
}

// fieldTexts collects a schema's field descriptions by path.
func fieldTexts(schema map[string]any) map[string]string {
	out := map[string]string{}
	var walk func(prefix string, props map[string]any)
	walk = func(prefix string, props map[string]any) {
		for name, v := range props {
			f := v.(map[string]any)
			s, _ := f["description"].(string)
			out[prefix+name] = s
			if inner := innerFields(f); inner != nil {
				walk(prefix+name+".", inner)
			}
		}
	}
	if props, ok := schema["properties"].(map[string]any); ok {
		walk("", props)
	}
	return out
}

func TestRunbookGuideSize(t *testing.T) {
	n := len(runbookGuide(theGuideBounds()))
	if n > maxGuideBytes {
		t.Fatalf("the guide is %d bytes; at most %d", n, maxGuideBytes)
	}
	t.Logf("the guide is %d bytes", n)
}

// registeredTools registers the drafting tools of d.
func registeredTools(t *testing.T, d *runbookDesk) map[string]*tools.Tool {
	t.Helper()
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerRunbookTools(reg, d); err != nil {
		t.Fatal(err)
	}
	out := map[string]*tools.Tool{}
	for _, x := range reg.List() {
		out[x.Name] = x
	}
	return out
}

// The guide is in runbook_options' description, the same text whatever
// the configuration (design §28.4), and not an instruction tool.
func TestRunbookGuidePlacement(t *testing.T) {
	d1, _, _ := deskFor(t)
	d2, _, _ := deskFor(t)
	d2.catalogue = func() []string { return []string{"mcp__other__x: something else"} }
	inner := d2.target
	d2.target = func() (runbookTarget, error) {
		tg, err := inner()
		tg.Sets = append(tg.Sets, "other")
		return tg, err
	}
	a, b := registeredTools(t, d1), registeredTools(t, d2)
	opt := a[RunbookOptionsName]
	if opt == nil || !strings.HasSuffix(opt.Description, "Reads only.\n\n"+runbookGuide(theGuideBounds())) {
		t.Fatalf("runbook_options' description does not end with the guide")
	}
	for name := range a {
		// model_set's enum is a hint from the configuration (D14); the
		// text is not.
		if a[name].Description != b[name].Description || !reflect.DeepEqual(fieldTexts(a[name].Parameters), fieldTexts(b[name].Parameters)) {
			t.Errorf("%s differs between configurations", name)
		}
		if name != RunbookOptionsName && strings.Contains(a[name].Description, "How to write a runbook") {
			t.Errorf("%s carries the guide", name)
		}
	}
	_, src := cmdSources(t)
	if !strings.Contains(src["startup.go"], "InstructionTools: []string{skills.ToolName},") {
		t.Error("InstructionTools is no longer load_skill alone")
	}
}

// Every field of propose_runbook has a description; a required one's
// starts with "Required." (design §28.5).
func TestProposeRunbookFieldDescriptions(t *testing.T) {
	d, _, _ := deskFor(t)
	p := registeredTools(t, d)[ProposeRunbookName].Parameters
	required := map[string]bool{}
	for _, r := range p["required"].([]string) {
		required[r] = true
	}
	n := 0
	var walk func(prefix string, props map[string]any)
	walk = func(prefix string, props map[string]any) {
		for name, v := range props {
			f := v.(map[string]any)
			s, _ := f["description"].(string)
			n++
			if s == "" {
				t.Errorf("%s%s has no description", prefix, name)
			}
			if prefix == "" && required[name] != strings.HasPrefix(s, "Required.") {
				t.Errorf("%s: required %v, description %q", name, required[name], s)
			}
			if inner := innerFields(f); inner != nil {
				walk(prefix+name+".", inner)
			}
		}
	}
	walk("", p["properties"].(map[string]any))
	if n != len(proposeFieldDescriptions(theGuideBounds())) {
		t.Errorf("%d fields, %d descriptions", n, len(proposeFieldDescriptions(theGuideBounds())))
	}
}

func TestWorkerStateLine(t *testing.T) {
	ok := worker.Desired{State: worker.Running, Readable: true}
	tripped := worker.BreakerState{TrippedAt: time.Now(), TrippedBy: "x"}
	for _, c := range []struct {
		s    worker.Situation
		br   worker.BreakerState
		err  error
		want string
	}{
		{worker.Situation{Process: worker.ProcNotRegistered, Desired: ok}, worker.BreakerState{}, nil, "not installed: after saving, the operator runs `nagent worker install`"},
		// Never installed: worker/desired is missing, which is no fault (§28.17).
		{worker.Situation{Process: worker.ProcNotRegistered, Desired: worker.ReadDesired(t.TempDir())}, worker.BreakerState{}, nil, "The worker: not installed: after saving, the operator runs `nagent worker install`."},
		{worker.Situation{Process: worker.ProcRunning, Desired: worker.Desired{State: worker.Stopped, Readable: true}}, worker.BreakerState{}, nil, "running; told to stop"},
		{worker.Situation{Process: worker.ProcStarting, Desired: worker.Desired{State: worker.Stopped, Readable: true}}, worker.BreakerState{}, nil, "starting; told to stop"},
		{worker.Situation{Process: worker.ProcByHand, Desired: ok}, worker.BreakerState{}, nil, "running by hand"},
		{worker.Situation{Process: worker.ProcRunning, Desired: ok}, worker.BreakerState{}, nil, "The worker: running."},
		{worker.Situation{Process: worker.ProcStarting, Desired: ok}, worker.BreakerState{}, nil, "starting"},
		{worker.Situation{Process: worker.ProcNotResponding, Desired: ok}, worker.BreakerState{}, nil, "not responding"},
		{worker.Situation{Process: worker.ProcRunning, Desired: worker.Desired{State: worker.Paused, Readable: true}}, worker.BreakerState{}, nil, "running; paused: nothing starts until `nagent worker resume`"},
		{worker.Situation{Process: worker.ProcStopped, Desired: worker.Desired{State: worker.Stopped, Readable: true}}, worker.BreakerState{}, nil, "stopped: `nagent worker resume` starts it"},
		{worker.Situation{Process: worker.ProcRunning, Desired: worker.Desired{Problem: "bad"}}, worker.BreakerState{}, nil, "desired state cannot be read"},
		{worker.Situation{Process: worker.ProcRunning, Desired: ok}, tripped, nil, "the breaker is tripped"},
		{worker.Situation{Process: worker.ProcRunning, Desired: ok}, worker.BreakerState{Unreadable: true}, nil, "breaker's record cannot be read"},
		{worker.Situation{Process: worker.ProcUnknown, Desired: ok}, worker.BreakerState{}, nil, "launchd could not be asked"},
		{worker.Situation{Process: worker.ProcNotRunning, Desired: ok}, worker.BreakerState{}, nil, "not running; launchd restarts it"},
		{worker.Situation{}, worker.BreakerState{}, errors.New("no home"), "The worker: cannot be read now."},
	} {
		if got := workerStateLine(c.s, c.br, c.err); !strings.Contains(got, c.want) {
			t.Errorf("%+v: got %q, want %q", c.s, got, c.want)
		}
	}
}

// Reading the worker's situation is bounded: a launchctl that hangs does
// not hold runbook_options (§28.17).
func TestWorkerStateLineWithin(t *testing.T) {
	if got := lineWithin(time.Second, func() string { return "The worker: running." }); got != "The worker: running." {
		t.Fatal(got)
	}
	block := make(chan struct{})
	defer close(block)
	start := time.Now()
	got := lineWithin(50*time.Millisecond, func() string { <-block; return "late" })
	if got != "The worker: cannot be read now." || time.Since(start) > 2*time.Second {
		t.Fatalf("%q after %v", got, time.Since(start))
	}
	_, src := cmdSources(t)
	if !strings.Contains(src["runbookdesk.go"], "return lineWithin(workerStateTimeout, func() string {") {
		t.Error("currentWorkerStateLine is not bounded")
	}
}

// runbook_options' answer ends with the worker's line, also when the
// set is missing (design §28.7).
func TestRunbookOptionsSaysTheWorker(t *testing.T) {
	d, _, _ := deskFor(t)
	d.workerState = func() string { return "The worker: running." }
	out, err := d.options()
	if err != nil || !strings.HasSuffix(out, "none yet: the first draft must give daily_tokens and daily_runs, the set's daily limits\n\nThe worker: running.\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	_, src := cmdSources(t)
	if !strings.Contains(src["runbookdesk.go"], "d.workerState = currentWorkerStateLine") {
		t.Error("the session's desk does not read the worker's state")
	}
}

// Nothing the model reads says a call cannot hand over data any more
// (design §29.11), and the guide says what an input is not for.
func TestRunbookGuideOnInputs(t *testing.T) {
	texts := []string{runbookGuide(theGuideBounds())}
	for _, s := range proposeFieldDescriptions(theGuideBounds()) {
		texts = append(texts, s)
	}
	for _, s := range texts {
		for _, old := range []string{"carry no data", "passes nothing", "no flag that hands", "passes no data"} {
			if strings.Contains(s, old) {
				t.Errorf("still said: %q", old)
			}
		}
	}
	for _, w := range []string{"Most runbooks take no input", "never taken from a text", "do not write {{issue}}, {issue} or $ISSUE",
		"There is no type for a URL", "pass it on exactly as it is", "never pass a secret", "[--input ...]"} {
		if !strings.Contains(texts[0], w) {
			t.Errorf("the guide lacks %q", w)
		}
	}
}
