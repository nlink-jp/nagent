package ledger

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Submission is one task a discovery reported with submit_task
// (design §11.8).
type Submission struct {
	Runbook string `json:"runbook"`
	Key     string `json:"key"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Source  string `json:"source"`
}

// MaxSourceBytes bounds a submission's source name.
const MaxSourceBytes = 256

// CheckSubmission is the one check a submission passes: in the tool
// that takes it, and again when the worker ingests it, since the file
// between the two is one an MCP server outside the sandbox could write
// (F14). Text is kept as it came: it is made inert where it is shown, by
// the terminal streams (gem-agent ADR-0093), not here.
func CheckSubmission(s Submission, feeds []string) (Submission, error) {
	ok := false
	for _, f := range feeds {
		if s.Runbook == f {
			ok = true
		}
	}
	if !ok {
		return s, fmt.Errorf("runbook %q is not one this discovery may feed (%s)", s.Runbook, strings.Join(feeds, ", "))
	}
	for name, v := range map[string]string{"key": s.Key, "title": s.Title, "body": s.Body, "source": s.Source} {
		if !utf8.ValidString(v) {
			return s, fmt.Errorf("%s is not UTF-8", name)
		}
	}
	s.Key = strings.TrimSpace(s.Key)
	s.Title = strings.TrimSpace(s.Title)
	s.Source = strings.TrimSpace(s.Source)
	switch {
	case s.Key == "":
		return s, errors.New("key is required: the name the task has at its source")
	case len(s.Key) > MaxKeyBytes:
		return s, fmt.Errorf("key is longer than %d bytes", MaxKeyBytes)
	case utf8.RuneCountInString(s.Title) > MaxTitleRunes:
		return s, fmt.Errorf("title is longer than %d characters", MaxTitleRunes)
	case strings.TrimSpace(s.Body) == "":
		return s, errors.New("body is required")
	case len(s.Body) > MaxBodyBytes:
		return s, fmt.Errorf("body is longer than %d bytes", MaxBodyBytes)
	case len(s.Source) > MaxSourceBytes:
		return s, fmt.Errorf("source is longer than %d bytes", MaxSourceBytes)
	}
	return s, nil
}
