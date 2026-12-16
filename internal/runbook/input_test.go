package runbook

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const callable = "[trigger]\nexternal = true\nmin_interval = \"1m\"\n"

func input(lines ...string) string {
	return "[[trigger.input]]\n" + strings.Join(lines, "\n") + "\n"
}

func inputLines(name, typ string, extra ...string) string {
	return input(append([]string{`name = "` + name + `"`, `type = "` + typ + `"`, `description = "d"`}, extra...)...)
}

// The bounds of [[trigger.input]], each from both sides (design §29.3).
func TestInputDeclaration(t *testing.T) {
	words := func(n int) string {
		var w []string
		for i := range n {
			w = append(w, fmt.Sprintf(`"w%d"`, i))
		}
		return "values = [" + strings.Join(w, ", ") + "]"
	}
	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(inputLines(fmt.Sprintf("n%d", i), "integer"))
		}
		return b.String()
	}
	for _, tc := range []struct{ name, trigger, want string }{
		{"all five types", callable + inputLines("issue", "integer") + inputLines("kind", "choice", `values = ["bug", "feature"]`) +
			inputLines("ticket", "id") + inputLines("log", "file") + inputLines("body", "text", "max_bytes = 2048"), ""},
		{"longest name", callable + inputLines("a"+strings.Repeat("b", 31), "id"), ""},
		{"name too long", callable + inputLines("a"+strings.Repeat("b", 32), "id"), "name must be lowercase"},
		{"name opening with a digit", callable + inputLines("1a", "id"), "name must be lowercase"},
		{"name in capitals", callable + inputLines("Issue", "id"), "name must be lowercase"},
		{"declared twice", callable + inputLines("a", "id") + inputLines("a", "integer"), "declared twice"},
		{"unknown type", callable + inputLines("a", "url"), "type must be one of integer, choice, id, file, text"},
		{"no description", callable + input(`name = "a"`, `type = "id"`), "needs a description"},
		{"description of 120", callable + input(`name = "a"`, `type = "id"`, `description = "`+strings.Repeat("あ", 120)+`"`), ""},
		{"description of 121", callable + input(`name = "a"`, `type = "id"`, `description = "`+strings.Repeat("あ", 121)+`"`), "one line of at most 120"},
		{"description of two lines", callable + input(`name = "a"`, `type = "id"`, `description = "x\ny"`), "one line of at most 120"},
		{"description with a line separator", callable + input(`name = "a"`, `type = "id"`, `description = "x y"`), "one line of at most 120"},
		{"choice without values", callable + inputLines("a", "choice"), "values is required for choice"},
		{"values on an id", callable + inputLines("a", "id", words(1)), "values is required for choice"},
		{"16 values", callable + inputLines("a", "choice", words(16)), ""},
		{"17 values", callable + inputLines("a", "choice", words(17)), "at most 16 values"},
		{"a value with a space", callable + inputLines("a", "choice", `values = ["a b"]`), "one word with no space"},
		{"a value of 33 bytes", callable + inputLines("a", "choice", `values = ["`+strings.Repeat("x", 33)+`"]`), "at most 32 bytes"},
		{"the same value twice", callable + inputLines("a", "choice", `values = ["x", "x"]`), "twice"},
		{"text without max_bytes", callable + inputLines("a", "text"), "needs max_bytes, 2048 to 16384"},
		{"text of 2047", callable + inputLines("a", "text", "max_bytes = 2047"), "a date, a ticket or a name is an id"},
		{"text of 16384", callable + inputLines("a", "text", "max_bytes = 16384"), ""},
		{"text of 16385", callable + inputLines("a", "text", "max_bytes = 16385"), "needs max_bytes"},
		{"max_bytes on an integer", callable + inputLines("a", "integer", "max_bytes = 4096"), "max_bytes is for text only"},
		{"together at the bound", callable + inputLines("a", "text", "max_bytes = 16364") + inputLines("b", "integer"), ""},
		{"together one over", callable + inputLines("a", "text", "max_bytes = 16365") + inputLines("b", "integer"), "may add up to at most 16364"},
		{"8 inputs", callable + many(8), ""},
		{"9 inputs", callable + many(9), "at most 8"},
		{"no external", inputLines("a", "id"), "needs external = true"},
		{"unknown key", callable + inputLines("a", "id", `default = "x"`), "default"},
		{"required with every", strings.Replace(callable, "external", "every = \"1h\"\nexternal", 1) + inputLines("a", "id"), "cannot go with cron or every"},
		{"required with cron", strings.Replace(callable, "external", "cron = \"0 8 * * *\"\nexternal", 1) + inputLines("a", "id"), "cannot go with cron or every"},
		{"optional with every", strings.Replace(callable, "external", "every = \"1h\"\nexternal", 1) + inputLines("a", "id", "required = false"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.write("label.md", task(tc.trigger))
			if tc.want != "" {
				f.wantProblem(tc.want)
				return
			}
			if _, err := f.load(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A task with a required input cannot be fed: a task a discovery found
// has none (K-Q4).
func TestFeedsCannotNameARequiredInput(t *testing.T) {
	f := newFixture(t)
	f.write("find.md", discovery())
	f.write("label.md", task(callable+inputLines("issue", "integer")))
	f.wantProblem("has a required input")
	f.write("label.md", task(callable+inputLines("issue", "integer", "required = false")))
	if _, err := f.load(); err != nil {
		t.Fatal(err)
	}
}

func withInputs(proj string, in ...Input) Runbook {
	return Runbook{Name: "label", Project: proj, Head: Head{Kind: KindTask, Trigger: Trigger{External: true, Input: in}}}
}

// Each type's values, and no refusal holds the value (design §29.4).
func TestCheckInputsValues(t *testing.T) {
	rb := withInputs("", Input{Name: "v"})
	for _, tc := range []struct {
		typ, v, code string
	}{
		{InputInteger, "123", ""}, {InputInteger, "-5", ""}, {InputInteger, "0", ""}, {InputInteger, strings.Repeat("9", 18), ""},
		{InputInteger, "-0", InputInvalid}, {InputInteger, "007", InputInvalid}, {InputInteger, "1.5", InputInvalid},
		{InputInteger, "+5", InputInvalid}, {InputInteger, "12\n", InputInvalid}, {InputInteger, "１２", InputInvalid},
		{InputInteger, strings.Repeat("9", 19), InputInvalid}, {InputInteger, strings.Repeat("9", 21), InputTooLarge},
		{InputChoice, "bug", ""}, {InputChoice, "Bug", InputInvalid}, {InputChoice, "bug ", InputInvalid},
		{InputID, "ABC-123", ""}, {InputID, "192.0.2.1", ""}, {InputID, "a:b@c+d_e", ""}, {InputID, strings.Repeat("a", 128), ""},
		{InputID, strings.Repeat("a", 129), InputTooLarge}, {InputID, "-rf", InputInvalid}, {InputID, "a..b", InputInvalid},
		{InputID, "a/b", InputInvalid}, {InputID, "a b", InputInvalid}, {InputID, "a\n", InputInvalid}, {InputID, ":main", InputInvalid},
		{InputID, "::1", InputInvalid}, {InputID, "$(id)", InputInvalid},
		{InputText, "any\ntext \x1b[31m", ""}, {InputText, "\xff", InputInvalid},
		{InputText, strings.Repeat("x", 2048), ""}, {InputText, strings.Repeat("x", 2049), InputTooLarge},
		{InputInteger, "", InputInvalid}, {InputChoice, "", InputInvalid}, {InputID, "", InputInvalid}, {InputFile, "", InputInvalid}, {InputText, "", InputInvalid},
	} {
		rb.Head.Trigger.Input[0] = Input{Name: "v", Type: tc.typ, Values: []string{"bug", "feature"}, MaxBytes: 2048}
		out, p := rb.CheckInputs(map[string]string{"v": tc.v})
		if tc.code == "" {
			if p != nil || out["v"] != tc.v {
				t.Errorf("%s %.20q: %v %v", tc.typ, tc.v, out, p)
			}
			continue
		}
		if p == nil || p.Code != tc.code || p.Name != "v" {
			t.Errorf("%s %.20q: want %s, got %+v", tc.typ, tc.v, tc.code, p)
			continue
		}
		if len(tc.v) > 3 && strings.Contains(p.Error(), tc.v) {
			t.Errorf("%s: the message holds the value: %s", tc.typ, p)
		}
	}
}

func TestCheckInputsNames(t *testing.T) {
	no := false
	rb := withInputs("", Input{Name: "issue", Type: InputInteger}, Input{Name: "note", Type: InputID, Required: &no})
	for _, tc := range []struct {
		given map[string]string
		code  string
		want  map[string]string
	}{
		{map[string]string{"issue": "1"}, "", map[string]string{"issue": "1"}},
		{map[string]string{"issue": "1", "note": "a"}, "", map[string]string{"issue": "1", "note": "a"}},
		{nil, InputMissing, nil},
		{map[string]string{"note": "a"}, InputMissing, nil},
		{map[string]string{"issue": "1", "other": "x"}, InputUndeclared, nil},
	} {
		out, p := rb.CheckInputs(tc.given)
		if (p == nil) != (tc.code == "") || (p != nil && p.Code != tc.code) || !reflect.DeepEqual(out, tc.want) {
			t.Errorf("%v: %v %+v", tc.given, out, p)
		}
	}
	// A runbook that declares nothing takes nothing, and needs nothing.
	if out, p := (Runbook{}).CheckInputs(nil); out != nil || p != nil {
		t.Errorf("%v %v", out, p)
	}
	if _, p := (Runbook{}).CheckInputs(map[string]string{"a": "1"}); p == nil || p.Code != InputUndeclared {
		t.Errorf("%+v", p)
	}
}

// A file is judged on where it really is (design §29.4).
func TestCheckInputsFile(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	proj, read, out := filepath.Join(root, "proj"), filepath.Join(root, "read"), filepath.Join(root, "projx")
	for _, d := range []string{proj, read, out, filepath.Join(proj, "sub")} {
		must(os.Mkdir(d, 0o700))
	}
	for _, p := range []string{"proj/a.txt", "proj/sub/b.txt", "read/c.txt", "projx/d.txt"} {
		must(os.WriteFile(filepath.Join(root, p), nil, 0o600))
	}
	must(os.Symlink(filepath.Join(out, "d.txt"), filepath.Join(proj, "link")))
	must(os.Symlink(out, filepath.Join(proj, "outside")))
	must(os.Symlink(proj, filepath.Join(root, "alias")))
	must(mkfifo(filepath.Join(proj, "pipe")))
	rb := withInputs(proj, Input{Name: "f", Type: InputFile})
	rb.ReadDirs = []string{read}
	for _, tc := range []struct{ given, want string }{
		{proj + "/a.txt", proj + "/a.txt"},
		{proj + "/sub/b.txt", proj + "/sub/b.txt"},
		{read + "/c.txt", read + "/c.txt"},
		{root + "/alias/a.txt", proj + "/a.txt"},
		{proj + "/sub/../a.txt", proj + "/a.txt"},
		{out + "/d.txt", ""},
		{proj + "/outside/d.txt", ""},
		{proj + "/link", ""},
		{proj + "/sub", ""},
		{proj + "/pipe", ""},
		{proj + "/missing", ""},
		{proj + "/none/a.txt", ""},
		{proj + "/..", ""},
		{"a.txt", ""},
		{"/", ""},
		{proj + "/a\n.txt", ""},
	} {
		got, p := rb.CheckInputs(map[string]string{"f": tc.given})
		if tc.want == "" {
			if p == nil || p.Code != InputInvalid {
				t.Errorf("%q: want a refusal, got %v %+v", tc.given, got, p)
			} else if strings.Contains(p.Error(), root) {
				t.Errorf("the message holds the path: %s", p)
			}
			continue
		}
		if p != nil || got["f"] != tc.want {
			t.Errorf("%q: %v %+v", tc.given, got, p)
		}
	}
	if _, p := rb.CheckInputs(map[string]string{"f": proj + "/" + strings.Repeat("a", 1024)}); p == nil || p.Code != InputTooLarge {
		t.Errorf("a long path: %+v", p)
	}
}

// The project is named through the kernel, so /tmp and /private/tmp are
// one place.
func TestCheckInputsFileThroughTmp(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "nagent-input-")
	if err != nil {
		t.Skip(err)
	}
	file := filepath.Join(dir, "a.txt")
	t.Cleanup(func() {
		_ = os.Remove(file)
		_ = os.Remove(dir)
	})
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, p := withInputs(real, Input{Name: "f", Type: InputFile}).CheckInputs(map[string]string{"f": file})
	if p != nil || got["f"] != filepath.Join(real, "a.txt") {
		t.Fatalf("%v %+v", got, p)
	}
}

func TestDraftWithInputsRoundTrips(t *testing.T) {
	f := newFixture(t)
	no := false
	d := Draft{Name: "label", Kind: KindTask, Description: "d", Project: f.proj, Can: []string{"read_project"},
		Limits: Limits{MaxAwake: "5m"}, Budget: Budget{TokensPerRun: 9}, Criteria: "done", Body: "b",
		Trigger: Trigger{External: true, MinInterval: "1m", Input: []Input{
			{Name: "issue", Type: InputInteger, Description: `the "number"`},
			{Name: "kind", Type: InputChoice, Description: "k", Values: []string{"bug", "feature"}},
			{Name: "body", Type: InputText, Description: "b", MaxBytes: 4096, Required: &no},
		}}}
	set, err := LoadWith(f.set, f.canEnv(), Overlay{Runbooks: map[string][]byte{"label": d.Bytes()}})
	if err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	rb, _ := set.Find("label")
	if err := CheckDraft(d, rb); err != nil {
		t.Fatalf("%v\n%s", err, d.Bytes())
	}
	if !rb.NeedsInput() || !reflect.DeepEqual(rb.TextInputs(), []string{"body"}) {
		t.Fatalf("%+v", rb.Head.Trigger)
	}
	other := d
	other.Trigger.Input = append([]Input(nil), d.Trigger.Input...)
	other.Trigger.Input[0].Description = "else"
	if err := CheckDraft(other, rb); err == nil || !strings.Contains(err.Error(), "trigger.input") {
		t.Fatalf("got %v", err)
	}
	const line = "nagent worker fire label --input issue=<integer> --input kind=<bug|feature> [--input-file body=<path, or - for standard input>]"
	if got := CallLine(d.Name, d.Trigger); got != line {
		t.Fatalf("line %q", got)
	}
	if got := CallLine("x", Trigger{}); got != "" {
		t.Fatalf("a runbook nobody can call has a line: %q", got)
	}
}

// The confirmation's record names the input that changed, and that of a
// runbook without inputs keeps its form (design §29.10).
func TestChangesNameTheInput(t *testing.T) {
	load := func(trigger string) Elements {
		f := newFixture(t)
		f.write("label.md", task(trigger))
		set, err := f.load()
		if err != nil {
			t.Fatal(err)
		}
		rb, _ := set.Find("label")
		return rb.Elements
	}
	was := load(callable + inputLines("issue", "integer") + inputLines("body", "text", "max_bytes = 2048") + inputLines("kind", "choice", `values = ["a", "b"]`))
	now := load(callable + inputLines("issue", "id") + inputLines("note", "id", "required = false") + inputLines("kind", "choice", `values = ["a", "c"]`))
	got := map[string][2]string{}
	for _, c := range Changes(was, now) {
		if c.What == "input" {
			got[c.Key] = [2]string{c.Was, c.Now}
		}
	}
	if got["issue"] != [2]string{"integer", "id"} || got["note"] != [2]string{"", "id, optional"} ||
		got["body"] != [2]string{"text up to 2048 bytes", ""} || got["kind"][0] == got["kind"][1] || len(got) != 4 {
		t.Fatalf("%v", got)
	}
	plain := load(callable)
	b, err := encodeConfirmed(map[string]Confirmation{"label": {Elements: plain}})
	if err != nil || strings.Contains(string(b), "inputs") {
		t.Fatalf("%v\n%s", err, b)
	}
	// A large entry is written compact and keeps the inputs.
	big := Runbook{Name: "label", Head: Head{Trigger: Trigger{External: true, Input: []Input{{Name: "issue", Type: InputInteger}}}}}
	for i := range 400 {
		big.Tools = append(big.Tools, fmt.Sprintf("mcp__server__function_number_%d", i))
	}
	if e := elementsOf(big); !e.Compact || e.Inputs["issue"] != "integer" {
		t.Fatalf("%+v", e)
	}
}

func TestInputProblemIsAnError(t *testing.T) {
	var err error = &InputProblem{Code: InputMissing, Name: "issue"}
	var p *InputProblem
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "issue") {
		t.Fatal(err)
	}
}

// Every kind a comparison makes is one of ChangeKinds, which the screens
// have words for.
func TestChangesMakeOnlyTheListedKinds(t *testing.T) {
	a := Elements{FingerprintVersion: "1", ModelSet: "a", Dests: map[string]string{"main": "a"}, Tools: []string{"a"}, ShellLane: "a",
		MCP: map[string]string{"m": "a"}, Intake: map[string]string{"scope": "a"}, Call: "a", Inputs: map[string]string{"issue": "a"}, Head: "a", Body: "a", File: "a", Rest: "a"}
	small := a
	small.Compact, small.Rest = true, "b"
	seen := map[string]bool{}
	for _, c := range append(append(Changes(a, Elements{}), Changes(a, small)...), Changes(Elements{File: "a"}, Elements{File: "b"})...) {
		if !slices.Contains(ChangeKinds(), c.What) {
			t.Errorf("%s is not listed", c.What)
		}
		seen[c.What] = true
	}
	for _, k := range ChangeKinds() {
		if !seen[k] {
			t.Errorf("%s was not made", k)
		}
	}
}
