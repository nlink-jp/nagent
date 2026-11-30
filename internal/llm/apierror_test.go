package llm

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// A long error body is cut at 600 bytes on a rune boundary, so a body in
// a multi-byte script does not end inside a character (lagent 0664e9d).
func TestAPIErrorCutsTheBodyOnARune(t *testing.T) {
	e := &APIError{Status: 400, Body: strings.Repeat("a", 599) + "あいう"}
	got := e.Error()
	if !utf8.ValidString(got) {
		t.Errorf("the cut left a broken character: %q", got[len(got)-8:])
	}
	if want := "API error 400: " + strings.Repeat("a", 599) + "…"; got != want {
		t.Errorf("Error() ends %q, want it to end %q", got[len(got)-8:], want[len(want)-8:])
	}
	short := &APIError{Status: 500, Body: "  boom  "}
	if got := short.Error(); got != "API error 500: boom" {
		t.Errorf("short body = %q", got)
	}
}
