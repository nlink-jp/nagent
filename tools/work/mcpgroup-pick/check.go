package main

// The argument check of design §18.12: whether a call's arguments fit
// the tool's input form, at the top level — the required arguments
// present, no argument outside the form (unless the form allows more),
// each argument's type and enum. Nested objects are not walked: the
// Slack tools' arguments are flat, and what is measured is whether the
// model reads the form, not a JSON Schema validator.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// checkArgs returns "" when args fit schema, else the first reason.
func checkArgs(schema map[string]any, args map[string]any) string {
	props, _ := schema["properties"].(map[string]any)
	for _, r := range stringsOf(schema["required"]) {
		if _, ok := args[r]; !ok {
			return "missing required " + r
		}
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p, ok := props[k].(map[string]any)
		if !ok {
			if extra, _ := schema["additionalProperties"].(bool); extra {
				continue
			}
			return "argument " + k + " is not in the form"
		}
		if why := checkValue(p, args[k]); why != "" {
			return k + ": " + why
		}
	}
	return ""
}

func stringsOf(v any) []string {
	var out []string
	switch x := v.(type) {
	case []string:
		out = append(out, x...)
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func checkValue(p map[string]any, v any) string {
	var types []string
	switch t := p["type"].(type) {
	case string:
		types = []string{t}
	case []any:
		types = stringsOf(t)
	}
	if len(types) > 0 {
		ok := false
		for _, t := range types {
			if typeFits(t, v) {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Sprintf("want %s, got %s", strings.Join(types, "|"), typeOf(v))
		}
	}
	if enum, ok := p["enum"].([]any); ok && len(enum) > 0 {
		for _, e := range enum {
			if fmt.Sprint(e) == fmt.Sprint(v) {
				return ""
			}
		}
		return fmt.Sprintf("%v is not one of the enum", v)
	}
	return ""
}

func typeFits(t string, v any) bool {
	switch t {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == float64(int64(f))
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "null":
		return v == nil
	}
	return true // a type this check does not know is not held against the call
}

func typeOf(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	}
	return fmt.Sprintf("%T", v)
}

// valueRE finds the values a request writes out that the call should
// carry: Slack channel and user IDs, and message timestamps.
var valueRE = regexp.MustCompile(`\b(?:[CU]0[A-Z0-9]{7}|\d{10}\.\d{6})\b`)

// wantValues lists them, once each.
func wantValues(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range valueRE.FindAllString(text, -1) {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// valuesFound counts how many of want appear in args' JSON.
func valuesFound(want []string, args map[string]any) int {
	b, _ := json.Marshal(args)
	n := 0
	for _, v := range want {
		if strings.Contains(string(b), v) {
			n++
		}
	}
	return n
}
