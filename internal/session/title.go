package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nlink-jp/nagent/internal/inert"
)

// A session's title (design §26.3, nagent ADR-0006). This file is the
// title's one entrance: every title — set by hand, by --title, by the
// model, or read back from a transcript — is tidied by NormalizeTitle
// before anything shows it. The title reaches the terminal at places the
// two inerting ingresses do not cover (the window title, the sessions
// listing), so it is tidied here, where it is born, and nowhere else.

const (
	// KindTitle records a title. The last one in a transcript counts.
	KindTitle = "title"
	// KindTitleFailed records an automatic titling call that gave no
	// title. Diagnostic only.
	KindTitleFailed = "title_failed"

	// UsageSessionTitle is the usage source of the automatic titling
	// call (design §26.5).
	UsageSessionTitle = "session_title"

	// MaxTitleRunes is the longest title, in characters.
	MaxTitleRunes = 80

	// The sources a title record names.
	TitleManual = "manual"
	TitleFlag   = "flag"
	TitleAuto   = "auto"
)

// TitleRecord is a KindTitle record's data.
type TitleRecord struct {
	Title  string `json:"title"`
	Source string `json:"source"`
}

// TitleFailedRecord is a KindTitleFailed record's data.
type TitleFailedRecord struct {
	Reason string `json:"reason"`
}

// ErrTitleEmpty and ErrTitleTooLong are CheckTitle's refusals.
var (
	ErrTitleEmpty   = errors.New("the title is empty")
	ErrTitleTooLong = errors.New("the title is too long")
)

// NormalizeTitle tidies a title: the characters that drive a terminal
// are removed, tabs and newlines become spaces, runs of spaces become
// one, and the spaces at both ends go. It does not cut: a caller decides
// whether a long title is refused (by hand) or cut (automatic).
func NormalizeTitle(s string) string {
	s = inert.String(s)
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// CheckTitle tidies a title set by hand and refuses one that is empty
// after tidying or longer than MaxTitleRunes: cutting it silently would
// keep a title other than the one the operator thinks they set.
func CheckTitle(s string) (string, error) {
	t := NormalizeTitle(s)
	switch {
	case t == "":
		return "", ErrTitleEmpty
	case utf8.RuneCountInString(t) > MaxTitleRunes:
		return "", ErrTitleTooLong
	}
	return t, nil
}

// CutTitle tidies a title the model wrote and cuts it to limit
// characters (an automatic title is not the operator's text, so it is
// cut rather than refused).
func CutTitle(s string, limit int) string {
	t := NormalizeTitle(s)
	if r := []rune(t); len(r) > limit {
		t = strings.TrimSpace(string(r[:limit]))
	}
	return t
}

// titleMarker is what a title record's line holds: Logger.Log marshals
// Record with its kind as a plain field, so a line without this text
// cannot be a title record. A message whose content holds the same
// words has them escaped, so a line that matches is still decoded and
// checked before it counts.
var titleMarker = []byte(`"kind":"` + KindTitle + `"`)

// LastTitle returns the tidied title of the last title record in the
// transcript at path, or "" when it has none. It reads the whole file
// but decodes only the lines that can be title records (design §26.6).
func LastTitle(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	return lastTitle(f)
}

func lastTitle(rd io.Reader) (string, error) {
	r := bufio.NewReader(rd)
	title := ""
	for {
		line, readErr := r.ReadBytes('\n')
		if bytes.Contains(line, titleMarker) {
			var rec struct {
				Kind string      `json:"kind"`
				Data TitleRecord `json:"data"`
			}
			if json.Unmarshal(bytes.TrimSpace(line), &rec) == nil && rec.Kind == KindTitle {
				title = NormalizeTitle(rec.Data.Title)
				if r := []rune(title); len(r) > MaxTitleRunes {
					title = string(r[:MaxTitleRunes])
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return title, nil
			}
			return title, readErr
		}
	}
}
