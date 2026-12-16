package runbook

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Draft is a runbook as the drafting tool takes it: every item of the
// declaration in structured form, and the body (design §12.3, G11).
type Draft struct {
	Name        string
	Kind        string
	Description string
	Project     string
	// ModelSet is the configuration's model set the child runs on
	// (design §14.8); written whenever given, "default" included.
	ModelSet string
	AddDirs  []string
	ReadDirs []string
	Can      []string
	Tools    []string
	Feeds    []string
	MaxTasks int
	Trigger  Trigger
	Limits   Limits
	Budget   Budget
	Criteria string
	// Enabled false writes enabled = false; nil and true write nothing.
	Enabled *bool
	Body    string
}

// tomlString is a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func tomlList(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = tomlString(s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// Bytes is the runbook file the draft makes, in the form the TUI writes:
// the head's keys in a fixed order, only those given.
func (d Draft) Bytes() []byte {
	var b strings.Builder
	b.WriteString("+++\n")
	if d.Enabled != nil && !*d.Enabled {
		b.WriteString(enabledLine + "\n")
	}
	kv := func(k, v string) { b.WriteString(k + " = " + v + "\n") }
	kv("kind", tomlString(d.Kind))
	kv("description", tomlString(d.Description))
	kv("project", tomlString(d.Project))
	if d.ModelSet != "" {
		kv("model_set", tomlString(d.ModelSet))
	}
	if len(d.AddDirs) > 0 {
		kv("add_dirs", tomlList(d.AddDirs))
	}
	if len(d.ReadDirs) > 0 {
		kv("read_dirs", tomlList(d.ReadDirs))
	}
	if len(d.Can) > 0 {
		kv("can", tomlList(d.Can))
	}
	if len(d.Tools) > 0 {
		kv("tools", tomlList(d.Tools))
	}
	if len(d.Feeds) > 0 {
		kv("feeds", tomlList(d.Feeds))
	}
	if d.MaxTasks != 0 {
		kv("max_tasks", strconv.Itoa(d.MaxTasks))
	}
	t := d.Trigger
	if t.Cron != "" || t.Every != "" || t.CatchUp != nil || t.IdleAfter != "" || t.External || t.MinInterval != "" || len(t.Input) > 0 {
		b.WriteString("\n[trigger]\n")
		if t.Cron != "" {
			kv("cron", tomlString(t.Cron))
		}
		if t.Every != "" {
			kv("every", tomlString(t.Every))
		}
		if t.CatchUp != nil {
			kv("catch_up", strconv.FormatBool(*t.CatchUp))
		}
		if t.IdleAfter != "" {
			kv("idle_after", tomlString(t.IdleAfter))
		}
		if t.External {
			kv("external", "true")
		}
		if t.MinInterval != "" {
			kv("min_interval", tomlString(t.MinInterval))
		}
		writeInputs(&b, t.Input)
	}
	b.WriteString("\n[limits]\n")
	kv("max_awake", tomlString(d.Limits.MaxAwake))
	if d.Limits.MaxTurns != 0 {
		kv("max_turns", strconv.Itoa(d.Limits.MaxTurns))
	}
	if d.Limits.MaxAttempts != 0 {
		kv("max_attempts", strconv.Itoa(d.Limits.MaxAttempts))
	}
	b.WriteString("\n[budget]\n")
	kv("tokens_per_run", strconv.FormatInt(d.Budget.TokensPerRun, 10))
	if d.Criteria != "" {
		b.WriteString("\n[done]\n")
		kv("criteria", tomlString(d.Criteria))
	}
	b.WriteString("+++\n")
	b.WriteString(strings.TrimSpace(d.Body))
	b.WriteString("\n")
	return []byte(b.String())
}

// CheckDraft checks that the runbook loaded from the draft's bytes gives
// the draft back: the declaration item by item, and the body with its
// surrounding whitespace dropped, as loading drops it (design §12.3,
// G11). A draft that does not survive the trip is refused: what is shown
// and saved must be what the model drafted.
func CheckDraft(d Draft, rb Runbook) error {
	if !utf8.ValidString(d.Body) {
		return errors.New("the body is not UTF-8")
	}
	h := rb.Head
	enabled := d.Enabled == nil || *d.Enabled
	got := []any{h.Kind, h.Description, h.Project, h.ModelSet, h.AddDirs, h.ReadDirs, h.Can, h.Tools, h.Feeds, h.MaxTasks,
		h.Trigger.Cron, h.Trigger.Every, h.Trigger.CatchUp, h.Trigger.IdleAfter, h.Trigger.External, h.Trigger.MinInterval, h.Trigger.Input, h.Limits, h.Budget, h.Done.Criteria, !rb.Disabled, rb.Body}
	want := []any{d.Kind, d.Description, d.Project, d.ModelSet, d.AddDirs, d.ReadDirs, d.Can, d.Tools, d.Feeds, d.MaxTasks,
		d.Trigger.Cron, d.Trigger.Every, d.Trigger.CatchUp, d.Trigger.IdleAfter, d.Trigger.External, d.Trigger.MinInterval, d.Trigger.Input, d.Limits, d.Budget, d.Criteria, enabled, strings.TrimSpace(d.Body)}
	names := []string{"kind", "description", "project", "model_set", "add_dirs", "read_dirs", "can", "tools", "feeds", "max_tasks",
		"trigger.cron", "trigger.every", "trigger.catch_up", "trigger.idle_after", "trigger.external", "trigger.min_interval", "trigger.input", "limits", "budget", "criteria", "enabled", "body"}
	for i := range got {
		if !reflect.DeepEqual(emptyAsNil(got[i]), emptyAsNil(want[i])) {
			return fmt.Errorf("%s does not survive being written and read back", names[i])
		}
	}
	return nil
}

func emptyAsNil(v any) any {
	if l, ok := v.([]string); ok && len(l) == 0 {
		return []string(nil)
	}
	if l, ok := v.([]Input); ok {
		out := []Input(nil)
		for _, in := range l {
			if len(in.Values) == 0 {
				in.Values = nil
			}
			out = append(out, in)
		}
		return out
	}
	return v
}
