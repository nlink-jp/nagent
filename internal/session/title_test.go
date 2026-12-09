package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

func TestNormalizeTitleTidies(t *testing.T) {
	cases := map[string]string{
		"plain":                          "plain",
		"  both ends  ":                  "both ends",
		"tab\tand\nnewline":              "tab and newline",
		"runs   of \t\n spaces":          "runs of spaces",
		"bel\a esc\x1b]0;x\a end":        "bel esc]0;x end",
		"c1 \u009c st \u0085 nel":        "c1 st nel",
		"bidi \u202e over \u2066 iso":    "bidi over iso",
		"日本語の　題":                         "日本語の 題", // a full-width space is a space too
		"\x1b\a\t\n":                     "",
		"invalid \xff byte":              "invalid � byte",
		"del\x7fete":                     "delete",
		"cr\r\nlf":                       "cr lf", // a CRLF line break is one space
		"osc\x1b]2;evil\x1b\\after":      "osc]2;evil\\after",
		"\u0090dcs\u009b csi \u009d osc": "dcs csi osc",
	}
	for in, want := range cases {
		if got := NormalizeTitle(in); got != want {
			t.Errorf("NormalizeTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

// noControls reports whether s holds no character a terminal acts on.
func noControls(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	return true
}

func TestNormalizeTitleLeavesNoControls(t *testing.T) {
	var b strings.Builder
	for r := rune(0); r < 0xa0; r++ {
		b.WriteRune(r)
		b.WriteString("x")
	}
	if got := NormalizeTitle(b.String()); !noControls(got) {
		t.Errorf("a control survived: %q", got)
	}
}

func TestCheckTitle(t *testing.T) {
	if got, err := CheckTitle("  a  title "); err != nil || got != "a title" {
		t.Errorf("CheckTitle = %q, %v", got, err)
	}
	if _, err := CheckTitle(" \t\x1b "); !errors.Is(err, ErrTitleEmpty) {
		t.Errorf("empty after tidying: %v, want ErrTitleEmpty", err)
	}
	edge := strings.Repeat("題", MaxTitleRunes)
	if got, err := CheckTitle(edge); err != nil || got != edge {
		t.Errorf("at the limit: %q, %v", got, err)
	}
	if _, err := CheckTitle(edge + "x"); !errors.Is(err, ErrTitleTooLong) {
		t.Errorf("past the limit: %v, want ErrTitleTooLong", err)
	}
	// The limit is counted after tidying: spaces that collapse do not count.
	if _, err := CheckTitle(strings.Repeat("a ", MaxTitleRunes/2) + "   "); err != nil {
		t.Errorf("a title that tidies under the limit was refused: %v", err)
	}
}

func TestCutTitle(t *testing.T) {
	if got := CutTitle(strings.Repeat("あ", 50), 40); got != strings.Repeat("あ", 40) {
		t.Errorf("CutTitle = %q", got)
	}
	if got := CutTitle("a b c d e", 4); got != "a b" {
		t.Errorf("a cut that ends on a space is trimmed: %q", got)
	}
	if got := CutTitle("\x1b\a", 40); got != "" {
		t.Errorf("CutTitle of controls = %q", got)
	}
}

// writeTranscript writes records as Logger.Log would and returns the path.
func writeTranscript(t *testing.T, recs ...Record) string {
	t.Helper()
	var b strings.Builder
	for _, r := range recs {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLastTitleIsTheLast(t *testing.T) {
	path := writeTranscript(t,
		Record{Kind: KindHeader, Data: Header{Schema: SchemaVersion}},
		Record{Kind: KindTitle, Data: TitleRecord{Title: "first", Source: TitleAuto}},
		Record{Kind: KindMessage, Data: llm.Message{Role: llm.RoleUser, Content: "hi"}},
		Record{Kind: KindTitle, Data: TitleRecord{Title: "second", Source: TitleManual}},
	)
	if got, err := LastTitle(path); err != nil || got != "second" {
		t.Errorf("LastTitle = %q, %v", got, err)
	}
}

func TestLastTitleNone(t *testing.T) {
	path := writeTranscript(t, Record{Kind: KindHeader, Data: Header{Schema: SchemaVersion}})
	if got, err := LastTitle(path); err != nil || got != "" {
		t.Errorf("LastTitle = %q, %v", got, err)
	}
}

// A message that holds the marker's words is not a title: its content
// is escaped on the line, and the line is decoded before it counts.
func TestLastTitleIgnoresAMessageThatQuotesIt(t *testing.T) {
	path := writeTranscript(t,
		Record{Kind: KindTitle, Data: TitleRecord{Title: "real", Source: TitleManual}},
		Record{Kind: KindMessage, Data: llm.Message{Role: llm.RoleUser,
			Content: `{"ts":"2026-01-01T00:00:00Z","kind":"title","data":{"title":"forged"}}`}},
	)
	if got, _ := LastTitle(path); got != "real" {
		t.Errorf("LastTitle = %q, want real", got)
	}
}

// A transcript can be edited by hand: a title read back is tidied.
func TestLastTitleTidiesWhatItReads(t *testing.T) {
	path := writeTranscript(t,
		Record{Kind: KindTitle, Data: TitleRecord{Title: "evil\x1b]0;x\a\nline " + strings.Repeat("z", 200)}},
	)
	got, _ := LastTitle(path)
	if !noControls(got) || !strings.HasPrefix(got, "evil]0;x line ") {
		t.Errorf("LastTitle = %q", got)
	}
	if n := len([]rune(got)); n > MaxTitleRunes {
		t.Errorf("LastTitle is %d characters, past the limit", n)
	}
}

func TestLastTitleSkipsATornLine(t *testing.T) {
	path := writeTranscript(t, Record{Kind: KindTitle, Data: TitleRecord{Title: "kept"}})
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"ts":"x","kind":"title","data":{"title":"torn`)
	_ = f.Close()
	if got, _ := LastTitle(path); got != "kept" {
		t.Errorf("LastTitle = %q, want kept", got)
	}
}

// A title set far past the listing's preview scan is still found.
func TestLastTitleFoundPastThePreviewScan(t *testing.T) {
	recs := []Record{{Kind: KindHeader, Data: Header{Schema: SchemaVersion}}}
	for i := 0; i < previewScanLimit*2; i++ {
		recs = append(recs, Record{Kind: KindMessage, Data: llm.Message{Role: llm.RoleUser, Content: "m"}})
	}
	recs = append(recs, Record{Kind: KindTitle, Data: TitleRecord{Title: "late"}})
	if got, _ := LastTitle(writeTranscript(t, recs...)); got != "late" {
		t.Errorf("LastTitle = %q, want late", got)
	}
}

// Load does not read title records: the conversation is the same with
// and without them.
func TestLoadIgnoresTitleRecords(t *testing.T) {
	base := []Record{
		{Kind: KindHeader, Data: Header{Schema: SchemaVersion}},
		{Kind: KindMessage, Data: llm.Message{Role: llm.RoleUser, Content: "q"}},
		{Kind: KindMessage, Data: llm.Message{Role: llm.RoleAssistant, Content: "a"}},
	}
	with := append([]Record{}, base[:2]...)
	with = append(with,
		Record{Kind: KindTitle, Data: TitleRecord{Title: "t"}},
		Record{Kind: KindTitleFailed, Data: TitleFailedRecord{Reason: "error"}},
		base[2])
	h1, _, s1, err1 := Load(writeTranscript(t, base...))
	h2, _, s2, err2 := Load(writeTranscript(t, with...))
	if err1 != nil || err2 != nil || s1 != 0 || s2 != 0 || len(h1) != len(h2) {
		t.Fatalf("Load: %v %v skipped %d %d, len %d %d", err1, err2, s1, s2, len(h1), len(h2))
	}
	for i := range h1 {
		if h1[i].Role != h2[i].Role || h1[i].Content != h2[i].Content {
			t.Errorf("message %d differs: %+v vs %+v", i, h1[i], h2[i])
		}
	}
}

// The limit the documents give: 80 characters (design §26.3). Written as
// a number, so a change to the constant is a change to this test too.
func TestTitleLimitIsEighty(t *testing.T) {
	if _, err := CheckTitle(strings.Repeat("題", 80)); err != nil {
		t.Errorf("80 characters refused: %v", err)
	}
	if _, err := CheckTitle(strings.Repeat("題", 81)); err == nil {
		t.Error("81 characters accepted")
	}
}
