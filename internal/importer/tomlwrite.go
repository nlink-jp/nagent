package importer

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// writeTOML renders a decoded document — the map[string]any the toml
// package gives an `any` target — back to TOML. It covers what a
// config.toml holds: tables, arrays of tables (the hooks), strings,
// integers, booleans and arrays of those. Anything else is refused by
// name rather than written in a form nagent might read differently.
//
// order names the top-level tables to write first, in that order; the
// rest follow sorted, so the same input always gives the same file.
func writeTOML(doc map[string]any, order []string) (string, error) {
	var b strings.Builder
	if err := writeTable(&b, nil, doc, order); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeTable(b *strings.Builder, path []string, t map[string]any, order []string) error {
	var plain, tables, arrays []string
	for k, v := range t {
		switch {
		case isTable(v):
			tables = append(tables, k)
		case isTableArray(v):
			arrays = append(arrays, k)
		default:
			plain = append(plain, k)
		}
	}
	sort.Strings(plain)
	tables = ordered(tables, order)
	sort.Strings(arrays)
	for _, k := range plain {
		val, err := writeValue(t[k])
		if err != nil {
			return fmt.Errorf("%s: %w", dotted(append(path, k)), err)
		}
		fmt.Fprintf(b, "%s = %s\n", writeKey(k), val)
	}
	for _, k := range tables {
		sub := t[k].(map[string]any)
		p := append(append([]string{}, path...), k)
		// A table that holds only tables needs no header of its own:
		// [backend.gemini] says what [backend] would.
		if hasPlain(sub) || len(sub) == 0 {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(b, "[%s]\n", dotted(p))
		}
		if err := writeTable(b, p, sub, nil); err != nil {
			return err
		}
	}
	for _, k := range arrays {
		p := append(append([]string{}, path...), k)
		for _, item := range t[k].([]any) {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(b, "[[%s]]\n", dotted(p))
			if err := writeTable(b, p, item.(map[string]any), nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// ordered puts the names in order first, as listed, then the rest sorted.
func ordered(names, order []string) []string {
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	var out []string
	for _, n := range order {
		if have[n] {
			out = append(out, n)
			delete(have, n)
		}
	}
	var rest []string
	for n := range have {
		rest = append(rest, n)
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func hasPlain(t map[string]any) bool {
	for _, v := range t {
		if !isTable(v) && !isTableArray(v) {
			return true
		}
	}
	return false
}

func isTable(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

// isTableArray reports a non-empty array whose every element is a table.
func isTableArray(v any) bool {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return false
	}
	for _, e := range arr {
		if !isTable(e) {
			return false
		}
	}
	return true
}

func writeValue(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return quote(x), nil
	case bool:
		return strconv.FormatBool(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case int:
		return strconv.Itoa(x), nil
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if isTable(e) {
				return "", fmt.Errorf("an array mixing tables and values is not written")
			}
			s, err := writeValue(e)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	}
	return "", fmt.Errorf("a value of type %T is not written", v)
}

// bareKey is TOML's bare-key alphabet.
func bareKey(k string) bool {
	if k == "" {
		return false
	}
	for _, r := range k {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func writeKey(k string) string {
	if bareKey(k) {
		return k
	}
	return quote(k)
}

func dotted(path []string) string {
	parts := make([]string, len(path))
	for i, k := range path {
		parts[i] = writeKey(k)
	}
	return strings.Join(parts, ".")
}

// quote renders a TOML basic string: the two characters that end or
// escape it, the named escapes, and every other control character as
// \uXXXX, which TOML forbids raw.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
