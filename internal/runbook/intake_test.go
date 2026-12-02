package runbook

import (
	"strings"
	"testing"

	"github.com/nlink-jp/toml"
)

const intakeTOML = setTOML + `daily_intake = 30

[intake]
operator_review = true

[intake.default.scope]
model_set = "pro"

[[intake.perspective]]
name = "no-billing"
prompt = """
Reject billing.
"""

[[intake.perspective]]
name = "no-secrets"
prompt = "Reject secrets."
model_set = "local"
`

func intakeSets() sets {
	return sets{
		DefaultModelSet: dests("vertex project=p location=l bucket=", "vertex project=p location=l bucket="),
		"pro":           dests("vertex project=p location=l bucket=", "vertex project=q location=l bucket="),
		"local":         dests("openai origin=http://localhost:1234", "openai origin=http://localhost:1234"),
	}
}

// [intake] loads: the five defaults first, a default given a set, the
// added ones in order; daily_intake and operator_review (design §15.4).
func TestIntakeLoads(t *testing.T) {
	f := newFixture(t)
	f.write(SetFile, intakeTOML)
	set, err := Load(f.set, intakeSets().env(f))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range set.Intake {
		names = append(names, p.Name+"/"+p.ModelSet)
	}
	if strings.Join(names, ",") != "injection/,scope/pro,exfiltration/,irreversible/,provenance/,no-billing/,no-secrets/local" {
		t.Fatal(names)
	}
	if set.Decl.Budget.DailyIntake != 30 || !set.Decl.Intake.OperatorReview {
		t.Fatalf("%+v", set.Decl)
	}
	if p := set.Intake[1]; RiskDest(p.Dests) != "vertex project=q location=l bucket=" || !p.Default {
		t.Fatalf("%+v", p)
	}
	if p := set.Intake[5]; p.Default || !strings.Contains(p.Persona, "Reject billing.") || p.Codes[0] != "reject" {
		t.Fatalf("%+v", p)
	}
	// Without [intake]: the five defaults, the default cap.
	f.write(SetFile, setTOML)
	set, err = Load(f.set, intakeSets().env(f))
	if err != nil || len(set.Intake) != 5 || set.Decl.Budget.DailyIntake != DefaultDailyIntake || set.Decl.Intake.OperatorReview {
		t.Fatalf("%v %+v", err, set)
	}
}

// Each fault of [intake] makes the set invalid, naming it.
func TestIntakeFaults(t *testing.T) {
	long := strings.Repeat("x", maxPerspectivePrompt+1)
	for name, tc := range map[string]struct{ toml, want string }{
		"daily_intake zero": {setTOML + "daily_intake = 0\n", "daily_intake"},
		"unknown default":   {setTOML + "[intake.default.tone]\nmodel_set = \"pro\"\n", "names no default perspective"},
		"unknown set":       {setTOML + "[intake.default.scope]\nmodel_set = \"nowhere\"\n", `"nowhere"`},
		"default name":      {setTOML + "[[intake.perspective]]\nname = \"scope\"\nprompt = \"x\"\n", "a default perspective's name"},
		"bad name":          {setTOML + "[[intake.perspective]]\nname = \"No Billing\"\nprompt = \"x\"\n", "is not [a-z0-9-]"},
		"twice":             {setTOML + "[[intake.perspective]]\nname = \"a\"\nprompt = \"x\"\n[[intake.perspective]]\nname = \"a\"\nprompt = \"y\"\n", "twice"},
		"no prompt":         {setTOML + "[[intake.perspective]]\nname = \"a\"\nprompt = \" \"\n", "no prompt"},
		"long prompt":       {setTOML + "[[intake.perspective]]\nname = \"a\"\nprompt = \"" + long + "\"\n", "over"},
		"added set":         {setTOML + "[[intake.perspective]]\nname = \"a\"\nprompt = \"x\"\nmodel_set = \"nowhere\"\n", `"nowhere"`},
		"unknown key":       {setTOML + "[intake]\nreview = true\n", "review"},
	} {
		f := newFixture(t)
		f.write(SetFile, tc.toml)
		_, err := Load(f.set, intakeSets().env(f))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var many strings.Builder
	many.WriteString(setTOML)
	for i := 0; i <= MaxAddedPerspectives; i++ {
		many.WriteString("[[intake.perspective]]\nname = \"p" + string(rune('a'+i)) + "\"\nprompt = \"x\"\n")
	}
	f := newFixture(t)
	f.write(SetFile, many.String())
	if _, err := Load(f.set, intakeSets().env(f)); err == nil || !strings.Contains(err.Error(), "at most 8") {
		t.Fatalf("%v", err)
	}
}

// A perspective's own set enters the fingerprint of the task runbooks
// some feeds names, and only theirs; a set naming none keeps every
// fingerprint (design §15.4, I3, I15).
func TestIntakeDestinationsInTheFingerprint(t *testing.T) {
	f := newFixture(t)
	f.write("label.md", taskWith(`can = ["read_project"]`))
	f.write("other.md", strings.Replace(taskWith(`can = ["read_project"]`), `description = "label"`, `description = "other"`, 1))
	f.write("find.md", discoveryWith(`can = ["read_project"]`))
	s := intakeSets()
	plain, err := Load(f.set, s.env(f))
	if err != nil {
		t.Fatal(err)
	}
	f.write(SetFile, setTOML+"[intake.default.scope]\nmodel_set = \"pro\"\n")
	named, err := Load(f.set, s.env(f))
	if err != nil {
		t.Fatal(err)
	}
	h := func(set *Set, n string) Runbook { r, _ := set.Find(n); return r }
	if h(named, "label").Hash == h(plain, "label").Hash || len(h(named, "label").IntakeDests) != 1 {
		t.Fatal("the fed task's fingerprint did not take the perspective's destination")
	}
	if h(named, "other").Hash != h(plain, "other").Hash || h(named, "find").Hash != h(plain, "find").Hash {
		t.Fatal("a runbook no discovery feeds, or the discovery itself, changed")
	}
	if e := h(named, "label").Elements; e.Intake["scope"] != "pro vertex project=q location=l bucket=" {
		t.Fatalf("%+v", e)
	}
	// Moving the perspective's destination moves the fingerprint, and
	// what changed names it.
	s["pro"] = dests("vertex project=p location=l bucket=", "openai origin=https://elsewhere.invalid:443")
	moved, err := Load(f.set, s.env(f))
	if err != nil {
		t.Fatal(err)
	}
	if h(moved, "label").Hash == h(named, "label").Hash {
		t.Fatal("not moved")
	}
	ch := Changes(h(named, "label").Elements, h(moved, "label").Elements)
	if len(ch) != 1 || ch[0].What != "intake" || ch[0].Key != "scope" || !strings.Contains(ch[0].Now, "elsewhere") {
		t.Fatalf("%+v", ch)
	}
}

// set.toml written from its declaration reads back as written; a budget
// change keeps [intake] (design §15.4, I2).
func TestEncodeSetDeclKeepsIntake(t *testing.T) {
	f := newFixture(t)
	f.write(SetFile, intakeTOML)
	raw := []byte(intakeTOML + "")
	out, inPlace, err := WithBudget(raw, 5, 6)
	if err != nil || !inPlace {
		t.Fatal(err)
	}
	var before, after SetDecl
	if _, err := toml.Decode(intakeTOML, &before); err != nil {
		t.Fatal(err)
	}
	if _, err := toml.Decode(string(out), &after); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if after.Budget.DailyTokens != 5 || after.Budget.DailyRuns != 6 || after.Budget.DailyIntake != 30 {
		t.Fatalf("%+v", after.Budget)
	}
	// Only the two lines change: everything else is as written (#10).
	wantText := strings.Replace(strings.Replace(intakeTOML, "daily_tokens = 1000000", "daily_tokens = 5", 1), "daily_runs = 50", "daily_runs = 6", 1)
	if string(out) != wantText || !after.Intake.OperatorReview || after.Intake.Default["scope"].ModelSet != "pro" ||
		len(after.Intake.Perspective) != 2 || after.Intake.Perspective[0].Prompt != "Reject billing.\n" || after.Intake.Perspective[1].ModelSet != "local" {
		t.Fatalf("%s", out)
	}
	_ = before
	// Comments and layout stay; a line inside a multi-line prompt that
	// looks like a limit is not one; a missing limit is added under
	// [budget].
	hand := "# our set\n[budget] # the day\ndaily_tokens = 7   # tokens\n\n[[intake.perspective]]\nname = \"p\"\nprompt = \"\"\"\n[budget]\ndaily_runs = 99\n\"\"\"\n"
	got, inPlace, err := WithBudget([]byte(hand), 8, 9)
	if err != nil || !inPlace {
		t.Fatal(err)
	}
	if string(got) != "# our set\n[budget] # the day\ndaily_runs = 9\ndaily_tokens = 8 # tokens\n\n[[intake.perspective]]\nname = \"p\"\nprompt = \"\"\"\n[budget]\ndaily_runs = 99\n\"\"\"\n" {
		t.Fatalf("%q", got)
	}
	// A set.toml that does not read is refused.
	if _, _, err := WithBudget([]byte("[budget]\ndaily_tokens = 1\ndaily_runs = 1\n[budget.extra]\n"), 2, 3); err == nil {
		t.Fatal("an unreadable set.toml was taken")
	}
	// Forms the line scan does not follow are written from the
	// declaration, reading the same with the new limits (pre-release
	// pass 2, #7); one the scan would misread — an escaped quote in a
	// multi-line prompt that holds a [budget] line — is not written in
	// place (#6 C).
	for name, in := range map[string]string{
		"dotted":         "budget.daily_tokens = 1\nbudget.daily_runs = 1\n",
		"inline":         "budget = { daily_tokens = 1, daily_runs = 1 }\n",
		"quotes comment": "# a \"\"\" in a comment\n[budget]\ndaily_tokens = 1\ndaily_runs = 1\n",
		"escaped quote":  "[budget]\ndaily_tokens = 1\ndaily_runs = 1\n[[intake.perspective]]\nname = \"p\"\nprompt = \"\"\"\nsay \\\"\"\" here\n[budget]\ndaily_runs = 99\n\"\"\"\n",
	} {
		out, inPlace, err := WithBudget([]byte(in), 7, 8)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var before, after SetDecl
		_, _ = toml.Decode(in, &before)
		if _, err := toml.Decode(string(out), &after); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		before.Budget.DailyTokens, before.Budget.DailyRuns = 7, 8
		if before.Budget.DailyIntake == 0 {
			before.Budget.DailyIntake = after.Budget.DailyIntake
		}
		if after.Budget.DailyTokens != 7 || after.Budget.DailyRuns != 8 || len(after.Intake.Perspective) != len(before.Intake.Perspective) ||
			(len(before.Intake.Perspective) > 0 && after.Intake.Perspective[0].Prompt != before.Intake.Perspective[0].Prompt) {
			t.Fatalf("%s (in place %v): %+v\n%s", name, inPlace, after, out)
		}
		if name == "escaped quote" && inPlace && strings.Contains(string(out), "daily_runs = 8\n\"\"\"") {
			t.Fatalf("the prompt was rewritten in place:\n%s", out)
		}
	}
	// It loads as a set.
	f.write(SetFile, string(out))
	if _, err := Load(f.set, intakeSets().env(f)); err != nil {
		t.Fatal(err)
	}
	// A prompt with quotes, backslashes and control characters survives.
	var d SetDecl
	d.Budget.DailyTokens, d.Budget.DailyRuns = 1, 1
	d.Intake.Perspective = []IntakePerspectiveDecl{{Name: "q", Prompt: "say \"no\" \\ \t\x01 ok"}}
	var back SetDecl
	if _, err := toml.Decode(string(EncodeSetDecl(d)), &back); err != nil || back.Intake.Perspective[0].Prompt != d.Intake.Perspective[0].Prompt {
		t.Fatalf("%v %+v", err, back)
	}
	// No [intake] and the default cap write budget alone.
	if got := string(SetTOML(7, 8)); got != "[budget]\ndaily_tokens = 7\ndaily_runs = 8\n" {
		t.Fatalf("%q", got)
	}
}
