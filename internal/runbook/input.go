package runbook

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// The types of input a call from outside may hand over (RFP addendum K,
// design §29.3).
const (
	InputInteger = "integer"
	InputChoice  = "choice"
	InputID      = "id"
	InputFile    = "file"
	InputText    = "text"
)

// InputTypes are the types, in the order they are listed.
func InputTypes() []string {
	return []string{InputInteger, InputChoice, InputID, InputFile, InputText}
}

// Bounds of [[trigger.input]] (design §29.3). MaxInputBytes bounds the
// declared inputs' largest sizes together, so a value that fits its
// declaration is never refused for the total.
const (
	MaxInputs           = 8
	MaxInputBytes       = 16 << 10
	MinInputTextBytes   = 2 << 10
	MaxInputNameLen     = 32
	MaxInputDescription = 120 // characters
	MaxInputValues      = 16
	maxInputValueBytes  = 32
	maxInputInteger     = 20
	maxInputID          = 128
	maxInputFile        = 1024
)

// Input is one [[trigger.input]]: a value a call from outside may hand
// the child, as data.
type Input struct {
	Name        string   `toml:"name"`
	Type        string   `toml:"type"`
	Description string   `toml:"description"`
	Values      []string `toml:"values"`
	MaxBytes    int      `toml:"max_bytes"`
	Required    *bool    `toml:"required"`
}

// IsRequired reports whether a call must give the input; the default.
func (in Input) IsRequired() bool { return in.Required == nil || *in.Required }

// maxSize is the largest value the declaration takes, in bytes.
func (in Input) maxSize() int {
	switch in.Type {
	case InputInteger:
		return maxInputInteger
	case InputChoice:
		return maxInputValueBytes
	case InputID:
		return maxInputID
	case InputFile:
		return maxInputFile
	}
	return in.MaxBytes
}

// NeedsInput reports whether a runbook starts only on a call from
// outside: an input it declares is required (K-Q4).
func (r Runbook) NeedsInput() bool {
	return slices.ContainsFunc(r.Head.Trigger.Input, Input.IsRequired)
}

// TextInputs are the names of the inputs of type text.
func (r Runbook) TextInputs() []string {
	var out []string
	for _, in := range r.Head.Trigger.Input {
		if in.Type == InputText {
			out = append(out, in.Name)
		}
	}
	return out
}

var (
	inputNameRE    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	inputIntegerRE = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,17})$`)
	inputIDRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@+-]{0,127}$`)
)

// ValidInputName reports whether s has the shape of an input's name.
func ValidInputName(s string) bool { return inputNameRE.MatchString(s) }

// FindInput is the declared input of this name.
func (r Runbook) FindInput(name string) (Input, bool) {
	for _, in := range r.Head.Trigger.Input {
		if in.Name == name {
			return in, true
		}
	}
	return Input{}, false
}

// breaksLine is a character that would end or disturb a line the
// declaration or a path is shown on.
func breaksLine(r rune) bool {
	return unicode.IsControl(r) || r == ' ' || r == ' '
}

// inputs judges [[trigger.input]] (design §29.3).
func (c *checker) inputs(rb *Runbook) {
	n, tr := rb.Name, rb.Head.Trigger
	if len(tr.Input) == 0 {
		return
	}
	if !tr.External {
		c.bad("%s: [[trigger.input]] needs external = true. A task a discovery feeds declares no input: the item arrives as its data", n)
	}
	if len(tr.Input) > MaxInputs {
		c.bad("%s: at most %d [[trigger.input]]", n, MaxInputs)
	}
	if rb.NeedsInput() && (tr.Cron != "" || tr.Every != "") {
		c.bad("%s: a required input cannot go with cron or every: a run started by time has no input. Set required = false on every input and say in the body what to do without it, or drop the schedule", n)
	}
	seen := map[string]bool{}
	total, text := 0, 0
	for i, in := range tr.Input {
		if !inputNameRE.MatchString(in.Name) {
			c.bad("%s: [[trigger.input]] number %d: name must be lowercase letters, digits, - and _, starting with a letter, at most %d", n, i+1, MaxInputNameLen)
			continue
		}
		at := fmt.Sprintf("%s: the input %s", n, in.Name)
		if seen[in.Name] {
			c.bad("%s is declared twice", at)
		}
		seen[in.Name] = true
		if !slices.Contains(InputTypes(), in.Type) {
			c.bad("%s: type must be one of %s", at, strings.Join(InputTypes(), ", "))
			continue
		}
		switch d := in.Description; {
		case strings.TrimSpace(d) == "":
			c.bad("%s needs a description", at)
		case utf8.RuneCountInString(d) > MaxInputDescription || strings.ContainsFunc(d, breaksLine):
			c.bad("%s: description must be one line of at most %d characters", at, MaxInputDescription)
		}
		c.inputValues(at, in)
		switch {
		case in.Type != InputText && in.MaxBytes != 0:
			c.bad("%s: max_bytes is for text only", at)
		case in.Type == InputText && (in.MaxBytes < MinInputTextBytes || in.MaxBytes > MaxInputBytes):
			c.bad("%s: a text is prose or a record to read and needs max_bytes, %d to %d; a number is an integer, and a date, a ticket or a name is an id (neither takes max_bytes)", at, MinInputTextBytes, MaxInputBytes)
		default:
			total += in.maxSize()
			if in.Type == InputText {
				text += in.MaxBytes
			}
		}
	}
	if over := total - MaxInputBytes; over > 0 {
		c.bad("%s: the inputs may be at most %d bytes together, and these may be %d (integer counts %d, choice %d, id %d, file %d, text its max_bytes): the texts' max_bytes may add up to at most %d",
			n, MaxInputBytes, total, maxInputInteger, maxInputValueBytes, maxInputID, maxInputFile, text-over)
	}
}

func (c *checker) inputValues(at string, in Input) {
	if (in.Type == InputChoice) != (len(in.Values) > 0) {
		c.bad("%s: values is required for choice, and only for choice", at)
		return
	}
	if len(in.Values) > MaxInputValues {
		c.bad("%s: at most %d values", at, MaxInputValues)
	}
	seen := map[string]bool{}
	for _, v := range in.Values {
		switch {
		case v == "" || len(v) > maxInputValueBytes || strings.ContainsFunc(v, unicode.IsSpace) || strings.ContainsFunc(v, breaksLine):
			c.bad("%s: each of values is one word with no space, at most %d bytes", at, maxInputValueBytes)
		case seen[v]:
			c.bad("%s: values lists %q twice", at, v)
		}
		seen[v] = true
	}
}

// Why a call's inputs do not fit the declaration (design §29.4). They are
// the reason codes of the worker's answer and of telemetry.
const (
	InputUndeclared = "input_undeclared"
	InputMissing    = "input_missing"
	InputInvalid    = "input_invalid"
	InputTooLarge   = "input_too_large"
)

// InputProblem is why inputs do not fit a declaration. It names the input
// and never holds the value: the caller's message may be logged.
type InputProblem struct {
	Code string
	Name string
	// Want is what the declaration asks for, in words.
	Want string
}

func (e *InputProblem) Error() string {
	switch e.Code {
	case InputUndeclared:
		return "an input the runbook does not declare was given"
	case InputMissing:
		return fmt.Sprintf("the input %s is required", e.Name)
	case InputTooLarge:
		return fmt.Sprintf("the input %s is too large: %s", e.Name, e.Want)
	}
	return fmt.Sprintf("the input %s does not fit: %s", e.Name, e.Want)
}

// CheckInputs judges the values a call handed over against the
// declaration, and returns them normalized (design §29.4). The CLI and
// the worker both call it; the worker's judgment is the one that counts.
func (r Runbook) CheckInputs(given map[string]string) (map[string]string, *InputProblem) {
	decl := r.Head.Trigger.Input
	names := make([]string, 0, len(given))
	for name := range given {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !slices.ContainsFunc(decl, func(in Input) bool { return in.Name == name }) {
			return nil, &InputProblem{Code: InputUndeclared, Name: name}
		}
	}
	var out map[string]string
	for _, in := range decl {
		v, ok := given[in.Name]
		if !ok {
			if in.IsRequired() {
				return nil, &InputProblem{Code: InputMissing, Name: in.Name}
			}
			continue
		}
		norm, p := r.checkInput(in, v)
		if p != nil {
			return nil, p
		}
		if out == nil {
			out = map[string]string{}
		}
		out[in.Name] = norm
	}
	return out, nil
}

func (r Runbook) checkInput(in Input, v string) (string, *InputProblem) {
	bad := func(want string) (string, *InputProblem) {
		return "", &InputProblem{Code: InputInvalid, Name: in.Name, Want: want}
	}
	if v == "" {
		return bad("it is empty; call without it when there is nothing to hand over")
	}
	if len(v) > in.maxSize() {
		return "", &InputProblem{Code: InputTooLarge, Name: in.Name, Want: fmt.Sprintf("at most %d bytes", in.maxSize())}
	}
	switch in.Type {
	case InputInteger:
		if !inputIntegerRE.MatchString(v) || v == "-0" {
			return bad("it must be a whole number")
		}
	case InputChoice:
		if !slices.Contains(in.Values, v) {
			return bad("it must be one of " + strings.Join(in.Values, ", "))
		}
	case InputID:
		if !inputIDRE.MatchString(v) || strings.Contains(v, "..") {
			return bad("it must be letters, digits and . _ : @ + -, starting with a letter or a digit, with no .. in it")
		}
	case InputFile:
		p, err := r.inputFile(v)
		if err != nil {
			return bad(err.Error())
		}
		if len(p) > maxInputFile {
			return "", &InputProblem{Code: InputTooLarge, Name: in.Name, Want: fmt.Sprintf("a path of at most %d bytes", maxInputFile)}
		}
		return p, nil
	case InputText:
		if !utf8.ValidString(v) {
			return bad("it must be UTF-8")
		}
	default:
		return bad("its type is not known")
	}
	return v, nil
}

// inputFile checks a path's form (design §29.4): a regular file, not a
// link, whose directory really lies where the child may read. The worker
// neither opens it nor keeps it from being replaced before the child
// reads it: what bounds the child is the directories it was given. Its
// errors do not hold the path.
func (r Runbook) inputFile(v string) (string, error) {
	base := filepath.Base(v)
	if !utf8.ValidString(v) || strings.ContainsFunc(v, breaksLine) || !filepath.IsAbs(v) || base == "." || base == ".." || base == string(filepath.Separator) {
		return "", errors.New("it must be the absolute path of a file, on one line")
	}
	dir, err := sandbox.CanonicalDir(filepath.Dir(v))
	if err != nil {
		return "", errors.New("the directory it names cannot be opened")
	}
	inside := false
	for _, root := range append(append([]string{r.Project}, r.AddDirs...), r.ReadDirs...) {
		if root != "" && pathid.Within(root, dir) {
			inside = true
		}
	}
	if !inside {
		return "", errors.New("it must lie inside the runbook's project, add_dirs or read_dirs")
	}
	p := filepath.Join(dir, base)
	st, err := os.Lstat(p)
	if err != nil {
		return "", errors.New("there is no such file")
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("it must be a regular file, not a link or a directory")
	}
	return p, nil
}

// CallLine is the line that calls a runbook from outside, built from its
// declaration so that nobody has to put it together (K-Q7, design
// §29.10); "" when it cannot be called.
func CallLine(name string, tr Trigger) string {
	if !tr.External {
		return ""
	}
	var b strings.Builder
	b.WriteString("nagent worker fire " + name)
	for _, in := range tr.Input {
		arg := "--input " + in.Name + "=<" + in.Type + ">"
		switch in.Type {
		case InputText:
			arg = "--input-file " + in.Name + "=<path, or - for standard input>"
		case InputFile:
			arg = "--input " + in.Name + "=<path>"
		case InputChoice:
			if words := strings.Join(in.Values, "|"); len(words) <= 80 {
				arg = "--input " + in.Name + "=<" + words + ">"
			}
		}
		if !in.IsRequired() {
			arg = "[" + arg + "]"
		}
		b.WriteString(" " + arg)
	}
	return b.String()
}

// inputElements is what a confirmation records of the inputs (design
// §29.10): enough to name the one that changed. Its size is bounded by
// MaxInputs, so a compact entry keeps it too.
func inputElements(list []Input) map[string]string {
	if len(list) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, in := range list {
		s := in.Type
		switch in.Type {
		case InputText:
			s += " up to " + strconv.Itoa(in.MaxBytes) + " bytes"
		case InputChoice:
			s += fmt.Sprintf(" of %d (%s)", len(in.Values), Fingerprint(sha256Hex(strings.Join(in.Values, " "))))
		}
		if !in.IsRequired() {
			s += ", optional"
		}
		out[in.Name] = s
	}
	return out
}

// writeInputs writes the draft's inputs as TOML.
func writeInputs(b *strings.Builder, list []Input) {
	for _, in := range list {
		b.WriteString("\n[[trigger.input]]\n")
		b.WriteString("name = " + tomlString(in.Name) + "\n")
		b.WriteString("type = " + tomlString(in.Type) + "\n")
		b.WriteString("description = " + tomlString(in.Description) + "\n")
		if len(in.Values) > 0 {
			b.WriteString("values = " + tomlList(in.Values) + "\n")
		}
		if in.MaxBytes != 0 {
			b.WriteString("max_bytes = " + strconv.Itoa(in.MaxBytes) + "\n")
		}
		if in.Required != nil {
			b.WriteString("required = " + strconv.FormatBool(*in.Required) + "\n")
		}
	}
}
