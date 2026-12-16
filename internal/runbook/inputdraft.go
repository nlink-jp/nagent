package runbook

import (
	"fmt"
	"regexp"
	"strings"
)

// CheckDraftInputs refuses a draft whose body leaves a declared input out,
// or whose body or completion criteria are written as if its value were put
// into them (K-Q7, design §29.11). Only the drafting tool asks: a runbook
// written by hand may hold what it likes. Its errors are for the model to
// fix.
func CheckDraftInputs(d Draft) error {
	for _, in := range d.Trigger.Input {
		for _, at := range [][2]string{{"the body", d.Body}, {"criteria", d.Criteria}} {
			if found := embeddedInput(at[1], in.Name); found != "" {
				return fmt.Errorf("%s holds %s, as if a value were put there: nothing is substituted into the text. Refer to the input by its name, as in \"the value given as %s\". If you meant a shell variable, rename the variable or the input",
					at[0], found, in.Name)
			}
		}
	}
	for _, in := range d.Trigger.Input {
		if !hasWord(d.Body, in.Name, isNameByte) {
			return fmt.Errorf("the body never mentions the input %s: say what the child does with it, by its name (\"the value given as %s\"), or leave the input out", in.Name, in.Name)
		}
	}
	return nil
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isNameByte(c byte) bool { return c == '-' || isWordByte(c) }

// hasWord reports whether word stands in s with no byte of a longer word on
// either side.
func hasWord(s, word string, part func(byte) bool) bool {
	for from := 0; ; {
		i := strings.Index(s[from:], word)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(word)
		if (start == 0 || !part(s[start-1])) && (end == len(s) || !part(s[end])) {
			return true
		}
		from = start + 1
	}
}

// environmentNames are variables a body may well name in capitals while an
// input has the same name.
var environmentNames = map[string]bool{"PATH": true, "HOME": true, "USER": true, "SHELL": true, "PWD": true,
	"TMPDIR": true, "LANG": true, "LOGNAME": true}

var (
	doubleBraceRE = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	singleBraceRE = regexp.MustCompile(`\{\s*[A-Za-z][A-Za-z0-9_-]*\s*\}`)
)

// embeddedInput is the first place in s written as if the input's value were
// put there — {{ … name … }}, { name }, $name or ${name…} — or "". A "-" and
// a "_" are the same: a shell variable cannot hold a "-".
func embeddedInput(s, name string) string {
	fold := func(x string) string { return strings.ReplaceAll(x, "-", "_") }
	want := fold(name)
	for _, m := range doubleBraceRE.FindAllString(s, -1) {
		if hasWord(fold(strings.ToLower(m)), want, isWordByte) {
			return clip(m)
		}
	}
	for _, at := range singleBraceRE.FindAllStringIndex(s, -1) {
		if at[0] > 0 && s[at[0]-1] == '$' {
			continue // ${name}, judged below
		}
		m := s[at[0]:at[1]]
		if fold(strings.ToLower(strings.TrimSpace(m[1:len(m)-1]))) == want {
			return m
		}
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			continue
		}
		start := i + 1
		if start < len(s) && s[start] == '{' {
			start++
		}
		end := start + len(name)
		if end > len(s) || end < len(s) && isWordByte(s[end]) {
			continue
		}
		v := s[start:end]
		lower, upper := fold(v) == want, fold(v) == strings.ToUpper(want)
		if lower || upper && !environmentNames[v] {
			return s[i:end]
		}
	}
	return ""
}

// clip keeps what a refusal quotes short.
func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
