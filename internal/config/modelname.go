package config

import (
	"fmt"
	"strings"
)

// maxModelSetName is how long a model settings file's name may be.
const maxModelSetName = 32

// maxNamed bounds what an error lists one by one: characters a name may
// not have, and files whose names cannot be written in set.
const maxNamed = 5

func modelSetNameChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-'
}

// modelSetNameFault says what is wrong with name as a model settings
// file's, the rule, and a name that would do when one follows from it
// (design §23.2). It is "" for a name that fits the rule.
func modelSetNameFault(name string) string {
	if modelSetName.MatchString(name) {
		return ""
	}
	var bad []string
	seen := map[rune]bool{}
	for _, r := range name {
		if !modelSetNameChar(r) && !seen[r] {
			seen[r] = true
			bad = append(bad, fmt.Sprintf("%q", string(r)))
		}
	}
	var what string
	switch {
	case name == "":
		what = "it is empty"
	case len(bad) > maxNamed:
		what = fmt.Sprintf("%s and %d more characters cannot be used", strings.Join(bad[:maxNamed], ", "), len(bad)-maxNamed)
	case len(bad) > 0:
		what = strings.Join(bad, ", ") + " cannot be used"
	default:
		what = fmt.Sprintf("it is %d characters long", len(name))
	}
	s := what + " — a model settings file's name takes lowercase letters, digits and -, at most 32"
	if n := suggestModelSetName(name); n != "" {
		s += fmt.Sprintf(" (for example %q)", n)
	}
	return s
}

// suggestModelSetName is name made into one a model settings file may
// have: lower case, each run of other characters a single -, cut to the
// length. It is "" when nothing usable is left.
func suggestModelSetName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r == '-' || !modelSetNameChar(r) {
			dash = b.Len() > 0
			continue
		}
		if dash {
			b.WriteByte('-')
			dash = false
		}
		b.WriteRune(r)
	}
	s := b.String()
	if len(s) > maxModelSetName {
		s = strings.TrimRight(s[:maxModelSetName], "-")
	}
	if s == DefaultModelSet {
		return ""
	}
	return s
}

// misnamedNote says which files of models/ cannot be named in set and
// what to rename them to. names are the names in use there: a rename
// onto one of them, or onto another rename, is not suggested.
func misnamedNote(misnamed, names []string) string {
	taken := map[string]bool{}
	for _, n := range names {
		taken[n] = true
	}
	var b strings.Builder
	for i, n := range misnamed {
		if i == maxNamed {
			fmt.Fprintf(&b, "; %d more files there have such names", len(misnamed)-maxNamed)
			break
		}
		to := suggestModelSetName(n)
		if to == "" || taken[to] {
			fmt.Fprintf(&b, "; %q is there, but its name cannot be used: rename it, with lowercase letters, digits and - only", n+".toml")
			continue
		}
		taken[to] = true
		fmt.Fprintf(&b, "; %q is there, but its name cannot be used: rename it to %q", n+".toml", to+".toml")
	}
	return b.String()
}
