package cmd

import (
	"github.com/nlink-jp/nagent/internal/backend"
	"slices"
	"strings"
	"testing"
	"unicode"

	"google.golang.org/genai"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tui"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// fakeDial stands in for the main backend's level.
type fakeDial struct{ level string }

func (f *fakeDial) Thinking() string         { return f.level }
func (f *fakeDial) SetThinking(level string) { f.level = level }

func thinkingCfg(level, source string) *config.Config {
	cfg := &config.Config{}
	cfg.Uses.Main = backend.Use{Purpose: backend.Main, Thinking: level, Own: true, Profile: backend.Profile{Kind: backend.Vertex}}
	if source != "" {
		cfg.Sources = map[string]string{"model.main.thinking": source}
	}
	return cfg
}

// gem-agent ADR-0098 §1: a level sets it, default clears it, bare shows it with
// its source.
func TestThinkingCmdSetsAndShows(t *testing.T) {
	en := uitext.For(uitext.EN)
	cfg := thinkingCfg("high", config.FromFlag)
	dial := &fakeDial{level: "high"}

	out, isErr := thinkingCmd(nil, dial, cfg, en)
	if isErr || !strings.Contains(out, "high") || !strings.Contains(out, config.FromFlag) {
		t.Errorf("bare at startup = %q (err %v), want high with the flag's source", out, isErr)
	}
	// Nothing set a level: say whose default it is, not "default (default)".
	if out, _ = thinkingCmd(nil, &fakeDial{}, thinkingCfg("", ""), en); out != en.ThinkingNowDefault {
		t.Errorf("bare with nothing set = %q", out)
	}
	if out, isErr = thinkingCmd([]string{"low"}, dial, cfg, en); isErr || dial.level != "low" || !strings.Contains(out, "low") {
		t.Errorf("/thinking low = %q (err %v), level %q", out, isErr, dial.level)
	}
	if out, _ = thinkingCmd(nil, dial, cfg, en); !strings.Contains(out, "low (session)") {
		t.Errorf("bare after a change = %q, want the session as source", out)
	}
	if _, isErr = thinkingCmd([]string{"default"}, dial, cfg, en); isErr || dial.level != "" {
		t.Errorf("/thinking default left %q (err %v)", dial.level, isErr)
	}
	// Back at the startup value reads the startup source again.
	thinkingCmd([]string{"high"}, dial, cfg, en)
	if out, _ = thinkingCmd(nil, dial, cfg, en); !strings.Contains(out, config.FromFlag) {
		t.Errorf("bare back at the startup level = %q", out)
	}
}

// A typo, an empty word, or trailing words change nothing and say how
// to use it (the /auto and /readonly grammar).
func TestThinkingCmdRejectsWithoutChanging(t *testing.T) {
	en := uitext.For(uitext.EN)
	for _, args := range [][]string{{"hgh"}, {"HIGH"}, {"low", "now"}, {"none"}} {
		dial := &fakeDial{level: "medium"}
		out, isErr := thinkingCmd(args, dial, thinkingCfg("medium", ""), en)
		if !isErr || out != en.ThinkingUsage || dial.level != "medium" {
			t.Errorf("%v: out %q err %v level %q", args, out, isErr, dial.level)
		}
	}
}

// Every word the panel cycles through is one /thinking accepts, and
// each maps to a level config accepts.
func TestThinkingValuesAllParse(t *testing.T) {
	for _, kind := range []backend.Kind{backend.Vertex, backend.OpenAI} {
		for _, w := range thinkingValuesFor(kind) {
			level, ok := parseThinking(kind, w)
			if !ok || !config.ValidThinking(kind, level) || thinkingWord(level) != w {
				t.Errorf("kind=%s %q: level %q ok %v", kind, w, level, ok)
			}
		}
	}
}

// /thinking takes a kind=openai-only word on a kind=openai main and
// answers with the usage line on a Vertex one, changing nothing (design
// §21.3): the choices come from the kind's list, not from a list of every
// word nagent knows.
func TestThinkingTakesMaxOnAnOpenAIMainOnly(t *testing.T) {
	en := uitext.For(uitext.EN)
	for _, word := range []string{"none", "max"} {
		cfg := thinkingCfg("medium", "")
		cfg.Uses.Main.Profile.Kind = backend.OpenAI
		dial := &fakeDial{level: "medium"}
		if out, isErr := thinkingCmd([]string{word}, dial, cfg, en); isErr || dial.level != word {
			t.Errorf("kind=openai /thinking %s: out %q err %v level %q", word, out, isErr, dial.level)
		}
		cfg = thinkingCfg("medium", "")
		cfg.Uses.Main.Profile.Kind = backend.Vertex
		dial = &fakeDial{level: "medium"}
		if out, isErr := thinkingCmd([]string{word}, dial, cfg, en); !isErr || out != en.ThinkingUsage || dial.level != "medium" {
			t.Errorf("kind=vertex /thinking %s: out %q err %v level %q", word, out, isErr, dial.level)
		}
	}
}

// The shared slash handler routes /thinking, and without the closure
// it is an unknown command rather than a silent no-op.
func TestSlashThinkingRoutes(t *testing.T) {
	en := uitext.For(uitext.EN)
	dial := &fakeDial{}
	reload := slashReloads{thinking: func(args []string) (string, bool) {
		return thinkingCmd(args, dial, thinkingCfg("", ""), en)
	}}
	if _, isErr, _ := slashOutput("/thinking medium", nil, nil, nil, nil, reload, nil, nil, nil, "", en, nil); isErr || dial.level != "medium" {
		t.Errorf("routed /thinking: err %v level %q", isErr, dial.level)
	}
	if _, isErr, _ := slashOutput("/thinking", nil, nil, nil, nil, slashReloads{}, nil, nil, nil, "", en, nil); !isErr {
		t.Error("/thinking without a dial should be an error")
	}
}

// gem-agent ADR-0098 §2: the panel row is editable, turns the live dial, and its
// source follows the live value.
func TestSettingsThinkingRowTurnsTheDial(t *testing.T) {
	s := newStore(t)
	s.cfg.Uses.Main.Thinking = "high"
	s.cfg.Sources = map[string]string{"model.main.thinking": config.FromFile}
	dial := &fakeDial{level: "high"}
	s.thinking = dial

	row, ok := rowFor(s.data(), "model.main.thinking")
	if !ok || len(row.Values) == 0 || row.Value != "high" || row.Source != config.FromFile {
		t.Fatalf("row at startup = %+v", row)
	}
	d, note := s.Apply(tui.SettingChange{Label: "model.main.thinking", Value: "default"})
	if dial.level != "" || !strings.Contains(note, "default") {
		t.Errorf("apply default: level %q note %q", dial.level, note)
	}
	if row, _ = rowFor(d, "model.main.thinking"); row.Value != "default" || row.Source != "session" {
		t.Errorf("row after the edit = %+v", row)
	}
	// A value outside the cycle is ignored, not stored.
	s.Apply(tui.SettingChange{Label: "model.main.thinking", Value: "bogus"})
	if dial.level != "" {
		t.Errorf("bogus value stored: %q", dial.level)
	}
}

// Without a backend (tests that build none) the row stays read-only.
func TestSettingsThinkingRowReadOnlyWithoutADial(t *testing.T) {
	row, ok := rowFor(newStore(t).data(), "model.main.thinking")
	if !ok || len(row.Values) != 0 {
		t.Errorf("row = %+v", row)
	}
}

// gem-agent ADR-0118 §1: /thinking and the panel row take xhigh, and the row's
// cycle ends on it.
func TestXHighTurnsTheDial(t *testing.T) {
	en := uitext.For(uitext.EN)
	dial := &fakeDial{}
	out, isErr := thinkingCmd([]string{"xhigh"}, dial, thinkingCfg("", ""), en)
	if isErr || dial.level != "xhigh" || !strings.Contains(out, "xhigh") {
		t.Errorf("/thinking xhigh = %q (err %v), level %q", out, isErr, dial.level)
	}
	if !strings.Contains(en.ThinkingUsage, "xhigh") || !strings.Contains(uitext.For(uitext.JA).ThinkingUsage, "xhigh") {
		t.Error("the usage line does not list xhigh in both languages")
	}

	s := newStore(t)
	paneled := &fakeDial{}
	s.thinking = paneled
	row, ok := rowFor(s.data(), "model.main.thinking")
	if !ok || len(row.Values) == 0 || row.Values[len(row.Values)-1] != "xhigh" {
		t.Fatalf("row cycle = %v", row.Values)
	}
	s.Apply(tui.SettingChange{Label: "model.main.thinking", Value: "xhigh"})
	if paneled.level != "xhigh" {
		t.Errorf("the panel left the level at %q", paneled.level)
	}
}

// The /settings row turns through the words of main's kind (design §21.3):
// on a kind=openai main its cycle ends on max and max turns the dial; on a
// Vertex main the cycle ends on xhigh and max is ignored, as any value
// outside the cycle is.
func TestSettingsThinkingRowEndsOnMaxForOpenAIOnly(t *testing.T) {
	s := newStore(t)
	s.cfg.Uses.Main.Profile.Kind = backend.OpenAI
	dial := &fakeDial{level: "high"}
	s.thinking = dial
	row, ok := rowFor(s.data(), "model.main.thinking")
	if !ok || strings.Join(row.Values, " ") != "default none minimal low medium high xhigh max" {
		t.Fatalf("kind=openai row cycle = %v", row.Values)
	}
	if _, note := s.Apply(tui.SettingChange{Label: "model.main.thinking", Value: "max"}); dial.level != "max" || !strings.Contains(note, "max") {
		t.Errorf("kind=openai apply max: level %q note %q", dial.level, note)
	}

	s = newStore(t)
	s.cfg.Uses.Main.Profile.Kind = backend.Vertex
	dial = &fakeDial{level: "high"}
	s.thinking = dial
	row, ok = rowFor(s.data(), "model.main.thinking")
	if !ok || strings.Join(row.Values, " ") != "default minimal low medium high xhigh" {
		t.Fatalf("kind=vertex row cycle = %v", row.Values)
	}
	if s.Apply(tui.SettingChange{Label: "model.main.thinking", Value: "max"}); dial.level != "high" {
		t.Errorf("kind=vertex stored max: level %q", dial.level)
	}
}

// A level is a word in config's one list; everything else that spells
// it is held here, so a level added to the list fails this test until
// the wire value, the usage and help lines in both languages, and the
// flag's help say it too (gem-agent ADR-0118).
func TestEveryLevelIsSpelledWhereverItIsRead(t *testing.T) {
	// Whole words only: "high" inside "xhigh" must not count as "high".
	words := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
	}
	helpLine := func(help string) string {
		for _, line := range strings.Split(help, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "/thinking") {
				return line
			}
		}
		return ""
	}
	flagHelp := words(rootCmd.Flags().Lookup("thinking").Usage)
	wire := map[genai.ThinkingLevel]string{}
	for _, level := range config.ThinkingLevels() {
		w := llm.ThinkingLevel(level)
		if w == "" {
			t.Errorf("%q has no wire value", level)
		} else if other, dup := wire[w]; dup {
			t.Errorf("%q and %q share the wire value %q", level, other, w)
		}
		wire[w] = level
		if !slices.Contains(flagHelp, level) {
			t.Errorf("--thinking help does not list %q: %v", level, flagHelp)
		}
		for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
			msgs := uitext.For(lang)
			if !slices.Contains(words(msgs.ThinkingUsage), level) {
				t.Errorf("%v usage line does not list %q", lang, level)
			}
			if !slices.Contains(words(helpLine(msgs.Help)), level) {
				t.Errorf("%v /help line for /thinking does not list %q: %q", lang, level, helpLine(msgs.Help))
			}
		}
	}
	// The words only kind=openai takes ("none", "max" — design §21.3) are
	// spelled where the operator is told what to type for that kind: the
	// flag's help and the usage line in both languages. They have no Vertex
	// wire value, and the /help line names only the words every kind takes.
	var only []string
	for _, level := range backend.ThinkingWords(backend.OpenAI) {
		if !backend.OpenAIOnlyThinking(level) {
			continue
		}
		only = append(only, level)
		if llm.ThinkingLevel(level) != "" {
			t.Errorf("%q is a kind=openai word and has a Vertex wire value", level)
		}
		if !slices.Contains(flagHelp, level) {
			t.Errorf("--thinking help does not list %q: %v", level, flagHelp)
		}
		for _, lang := range []uitext.Lang{uitext.EN, uitext.JA} {
			if !slices.Contains(words(uitext.For(lang).ThinkingUsage), level) {
				t.Errorf("%v usage line does not list %q", lang, level)
			}
		}
	}
	if strings.Join(only, " ") != "none max" {
		t.Errorf("the kind=openai-only words are %v; this test was written for none and max", only)
	}
	for _, kind := range []backend.Kind{backend.Vertex, backend.OpenAI} {
		cycle := thinkingValuesFor(kind)
		if cycle[0] != "default" || len(cycle) != len(backend.ThinkingWords(kind))+1 {
			t.Errorf("kind=%s: the cycle is not default plus every word of the kind: %v", kind, cycle)
		}
	}
}

// The /settings row cycles through "none" on a kind=openai main, the
// word /thinking takes there; a vertex main has no none (design §2.3).
func TestTheThinkingCycleFollowsTheKind(t *testing.T) {
	has := func(vs []string, w string) bool {
		for _, v := range vs {
			if v == w {
				return true
			}
		}
		return false
	}
	if got, want := strings.Join(thinkingValuesFor(backend.OpenAI), " "), "default none minimal low medium high xhigh max"; got != want {
		t.Errorf("kind=openai cycle = %q, want %q", got, want)
	}
	if got, want := strings.Join(thinkingValuesFor(backend.Vertex), " "), "default minimal low medium high xhigh"; got != want {
		t.Errorf("kind=vertex cycle = %q, want %q", got, want)
	}
	for _, w := range []string{"none", "max"} {
		if has(thinkingValuesFor(backend.Vertex), w) {
			t.Errorf("kind=vertex cycles to %s, which it refuses", w)
		}
	}
	for _, w := range thinkingValuesFor(backend.OpenAI) {
		if _, ok := parseThinking(backend.OpenAI, w); !ok {
			t.Errorf("%q is in the cycle and /thinking refuses it", w)
		}
	}
}
