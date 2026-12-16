package runbook

import (
	"strings"
	"testing"
)

// What a draft's text may and may not hold of an input (design §29.11).
func TestCheckDraftInputs(t *testing.T) {
	draft := func(name, body, criteria string) Draft {
		d := Draft{Body: body, Criteria: criteria}
		d.Trigger.Input = []Input{{Name: name, Type: InputID}}
		return d
	}
	const ok = " The value given as NAME is used."
	for _, tc := range []struct{ name, text string }{
		{"issue", "{{issue}}"}, {"issue", "{{ issue }}"}, {"issue", "{{.issue}}"}, {"issue", "{{inputs.issue}}"}, {"issue", "{{ Inputs.Issue | quote }}"},
		{"issue", "{issue}"}, {"issue", "{ Issue }"},
		{"issue", "$issue"}, {"issue", "gh issue view $ISSUE now"}, {"issue", "${issue}"}, {"issue", "${ISSUE:-x}"}, {"issue", "$issue."}, {"issue", "\"$issue\""},
		{"alert-id", "{{alert_id}}"}, {"alert-id", "$ALERT_ID"}, {"alert_id", "${alert-id}"}, {"alert-id", "{alert_id}"},
		{"path", "$path"}, {"path", "{PATH}"},
	} {
		good := strings.ReplaceAll(ok, "NAME", tc.name)
		for _, d := range []Draft{draft(tc.name, "Do it with "+tc.text+good, ""), draft(tc.name, good, "done when "+tc.text)} {
			if err := CheckDraftInputs(d); err == nil || !strings.Contains(err.Error(), "nothing is substituted") || !strings.Contains(err.Error(), "the value given as "+tc.name) {
				t.Errorf("%s, %q: %v", tc.name, tc.text, err)
			}
		}
	}
	for _, tc := range []struct{ name, text string }{
		{"path", "export PATH=$PATH:/x and ${PATH}"}, {"home", "$HOME/x"}, {"user", "$USER"}, {"file", "$filename"}, {"issue", "$issues ${issue_count}"},
		{"issue", "{issue: 1}"}, {"issue", "{{issues}}"}, {"issue", "{ }"}, {"issue", "awk '{print $1}'"}, {"issue", "$Issue"}, {"id", "{identify}"}, {"issue", "a $"},
	} {
		good := strings.ReplaceAll(ok, "NAME", tc.name)
		if err := CheckDraftInputs(draft(tc.name, tc.text+good, tc.text)); err != nil {
			t.Errorf("%s, %q: %v", tc.name, tc.text, err)
		}
	}
	// The name has to be there as a word.
	for _, tc := range []struct{ name, body string }{
		{"id", "Identify it, with the id-number and id_x and grid."}, {"issue", "Do the issues."}, {"issue", ""},
	} {
		if err := CheckDraftInputs(draft(tc.name, tc.body, "issue id")); err == nil || !strings.Contains(err.Error(), "never mentions the input "+tc.name) {
			t.Errorf("%s, %q: %v", tc.name, tc.body, err)
		}
	}
	for _, body := range []string{"issueの番号を見る", "(issue)", "issue"} {
		if err := CheckDraftInputs(draft("issue", body, "")); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
	if err := CheckDraftInputs(Draft{Body: "{{x}} $y"}); err != nil {
		t.Error(err)
	}
}
