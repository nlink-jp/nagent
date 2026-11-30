package ledger

import (
	"strings"
	"testing"
)

func TestCheckSubmission(t *testing.T) {
	ok := Submission{Runbook: "label", Key: " gh#1 ", Title: "t", Body: "b", Source: "gh"}
	got, err := CheckSubmission(ok, []string{"label"})
	if err != nil || got.Key != "gh#1" {
		t.Fatalf("%+v %v", got, err)
	}
	for name, s := range map[string]Submission{
		"not in feeds": {Runbook: "other", Key: "k", Body: "b"},
		"no key":       {Runbook: "label", Key: " ", Body: "b"},
		"long key":     {Runbook: "label", Key: strings.Repeat("k", MaxKeyBytes+1), Body: "b"},
		"long title":   {Runbook: "label", Key: "k", Title: strings.Repeat("あ", MaxTitleRunes+1), Body: "b"},
		"no body":      {Runbook: "label", Key: "k", Body: "  "},
		"long body":    {Runbook: "label", Key: "k", Body: strings.Repeat("b", MaxBodyBytes+1)},
		"long source":  {Runbook: "label", Key: "k", Body: "b", Source: strings.Repeat("s", MaxSourceBytes+1)},
		"not utf-8":    {Runbook: "label", Key: "k", Body: "b\xff"},
	} {
		if _, err := CheckSubmission(s, []string{"label"}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
