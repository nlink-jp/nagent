package migrate

import (
	"errors"
	"flag"
	"os"
	"strings"
	"testing"
)

// split is Split with the block check, which every case must pass.
func split(t *testing.T, text string) *Doc {
	t.Helper()
	d, err := Split(text)
	if err != nil {
		t.Fatalf("Split: %v\n%s", err, text)
	}
	if err := d.Check(text); err != nil {
		t.Fatalf("Check: %v\n%s", err, text)
	}
	return d
}

func moved(d *Doc) string {
	var b strings.Builder
	for _, s := range d.Moved() {
		b.WriteString(s.Text())
	}
	return b.String()
}

func headers(d *Doc) []string {
	var out []string
	for _, s := range d.Moved() {
		out = append(out, s.Header())
	}
	return out
}

// The three shapes move, with what is under them; everything else stays,
// byte for byte, in the order it was written.
func TestSplitMovesTheModelTables(t *testing.T) {
	text := `# nagent
top = 1

[backend.gemini]
kind = "vertex"
project = "p"

[model.main]
name = "m"

[sandbox]
enabled = true

[models.local.main]
backend = "gemini"
name = "n"

[model.risk]
name = "r"
[mcp]
enabled = true
`
	d := split(t, text)
	if got, want := strings.Join(headers(d), " "), "[backend.gemini] [model.main] [models.local.main] [model.risk]"; got != want {
		t.Errorf("moved = %s, want %s", got, want)
	}
	if got, want := d.Kept(), "# nagent\ntop = 1\n\n[sandbox]\nenabled = true\n[mcp]\nenabled = true\n"; got != want {
		t.Errorf("kept:\n%q\nwant\n%q", got, want)
	}
	if got, want := moved(d), "\n[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n\n[models.local.main]\nbackend = \"gemini\"\nname = \"n\"\n\n[model.risk]\nname = \"r\"\n"; got != want {
		t.Errorf("moved:\n%q\nwant\n%q", got, want)
	}
}

// Where a comment between two tables goes (design §23.10, step 3). The
// first rule that applies decides.
func TestSplitCommentsFollowTheBlankLine(t *testing.T) {
	for _, tc := range []struct {
		name, text, moved string
	}{
		{"directly above the header: the header's",
			"[sandbox]\nenabled = true\n\n# about the backend\n[backend.a]\nkind = \"openai\"\n",
			"\n# about the backend\n[backend.a]\nkind = \"openai\"\n"},
		{"directly below the last key: that table's",
			"[backend.a]\nkind = \"openai\"\n# still about a\n\n[sandbox]\nenabled = true\n",
			"[backend.a]\nkind = \"openai\"\n# still about a\n"},
		{"after a blank line: the next header's",
			"[backend.a]\nkind = \"openai\"\n\n# about the sandbox\n\n[sandbox]\nenabled = true\n",
			"[backend.a]\nkind = \"openai\"\n"},
		// The last key of a table that stays, a comment and a header that
		// moves, with no blank line anywhere: rule 1 comes first.
		{"between a key and a header with no blank line: the header's",
			"[sandbox]\nenabled = true\n# about the backend\n[backend.a]\nkind = \"openai\"\n",
			"# about the backend\n[backend.a]\nkind = \"openai\"\n"},
		{"below the key, a blank line, above the header: one each",
			"[backend.a]\nkind = \"openai\"\n# a's\n\n# b's\n[backend.b]\nkind = \"openai\"\n[sandbox]\nenabled = true\n",
			"[backend.a]\nkind = \"openai\"\n# a's\n\n# b's\n[backend.b]\nkind = \"openai\"\n"},
		// At the end of the file there is no header to follow: what comes
		// after a blank line stays in config.toml.
		{"after a blank line at the end of the file: stays",
			"[backend.a]\nkind = \"openai\"\n# a's\n\n# [models.old.main]\n# name = \"x\"\n",
			"[backend.a]\nkind = \"openai\"\n# a's\n"},
		{"the file's opening comment stays",
			"# nagent configuration\n\n[backend.a]\nkind = \"openai\"\n",
			"\n[backend.a]\nkind = \"openai\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := split(t, tc.text)
			if got := moved(d); got != tc.moved {
				t.Errorf("moved:\n%q\nwant\n%q", got, tc.moved)
			}
		})
	}
}

// A line that looks like a header inside a value over several lines is
// not one: a multi-line string of either quote, and an array.
func TestSplitDoesNotReadAHeaderInsideAValue(t *testing.T) {
	for name, text := range map[string]string{
		"basic string":          "[agent]\nnote = \"\"\"\n[backend.fake]\nkind = \"x\"\n\"\"\"\nmax_turns = 5\n\n[backend.a]\nkind = \"openai\"\n",
		"literal string":        "[agent]\nnote = '''\n[backend.fake]\n'''\n\n[backend.a]\nkind = \"openai\"\n",
		"quotes before the end": "[agent]\nnote = \"\"\"\n[backend.fake]\nsays \"\"\"\"\"\n[backend.a]\nkind = \"openai\"\n",
		"escaped quote":         "[agent]\nnote = \"\"\"\n\\\"\"\"\n[backend.fake]\n\"\"\"\n[backend.a]\nkind = \"openai\"\n",
		"array":                 "[sandbox]\nrows = [\n  [1, 2],\n  [3, 4],\n]\n\n[backend.a]\nkind = \"openai\"\n",
		"a hash in a string":    "[agent]\nnote = \"a # b [\"\n\n[backend.a]\nkind = \"openai\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			d := split(t, text)
			if got := strings.Join(headers(d), " "); got != "[backend.a]" {
				t.Errorf("moved = %q, want only [backend.a]", got)
			}
		})
	}
}

// An array of tables after the tables that move is a header like any
// other: it ends the block before it, and stays.
func TestSplitLeavesAnArrayOfTables(t *testing.T) {
	text := "[model.main]\nname = \"m\"\n\n[[hooks.pre_tool_use]]\nmatcher = \"*\"\ncommand = \"true\"\n\n[[hooks.pre_tool_use]]\nmatcher = \"a\"\ncommand = \"true\"\n"
	d := split(t, text)
	if got, want := moved(d), "[model.main]\nname = \"m\"\n"; got != want {
		t.Errorf("moved:\n%q\nwant\n%q", got, want)
	}
	if !strings.Contains(d.Kept(), "matcher = \"a\"") {
		t.Errorf("kept:\n%s", d.Kept())
	}
}

// Model settings under a header that is not one of the three shapes
// cannot be cut out as a block: Split stops, and names the line.
func TestSplitRefusesAHeaderItCannotMove(t *testing.T) {
	for name, text := range map[string]string{
		"bare backend":      "[backend]\ngemini.kind = \"vertex\"\n",
		"bare model":        "[model]\nmain.name = \"m\"\n",
		"bare models":       "[models]\nlocal.main.name = \"m\"\n",
		"a set's own table": "[models.local]\nmain.name = \"m\"\n",
		"quoted":            "[\"backend\".gemini]\nkind = \"vertex\"\n",
		"quoted name":       "[backend.\"my server\"]\nkind = \"openai\"\n",
		"blanks":            "[ backend . gemini ]\nkind = \"vertex\"\n",
		"array of tables":   "[[backend.gemini]]\nkind = \"vertex\"\n",
		"deeper":            "[backend.gemini.more]\nx = 1\n",
		"not a use":         "[model.other]\nname = \"m\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Split("[sandbox]\nenabled = true\n\n" + text)
			var un *UnmovableError
			if !errors.As(err, &un) || un.Line != 4 {
				t.Fatalf("err = %v, want an UnmovableError at line 4", err)
			}
		})
	}
}

// What the check is for: a table of the model settings that is also
// written somewhere a block does not carry. Split has no way to see it;
// Check does.
func TestCheckCatchesWhatSplitCannotSee(t *testing.T) {
	// A dotted key before the first table writes into [backend.a]'s
	// parent: it stays, and the file read without the block is not the
	// file without the table.
	text := "backend.b.kind = \"openai\"\n\n[backend.a]\nkind = \"openai\"\n"
	d, err := Split(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Check(text); err != nil {
		t.Fatalf("a dotted key for another backend is the load's to refuse, not the split's: %v", err)
	}
	if !strings.Contains(d.Kept(), "backend.b.kind") {
		t.Errorf("kept:\n%s", d.Kept())
	}
	// The pieces are held to the text they came from.
	other := strings.Replace(text, "openai", "vertex", 1)
	if err := d.Check(other); err == nil {
		t.Error("Check passed against another text")
	}
	// A comment the pieces do not hold changes no table, and is caught
	// all the same: what is written is the pieces, so they must be the
	// whole file.
	if err := d.Check(text + "# a comment the pieces do not have\n"); err == nil || !strings.Contains(err.Error(), "do not add up") {
		t.Errorf("err = %v, want the pieces not to add up", err)
	}
	// A split that took a line of one table for another's is caught.
	d.Segments[1].Lines, d.Segments[0].Lines = d.Segments[1].Lines[:2], append(d.Segments[0].Lines, d.Segments[1].Lines[2])
	if err := d.Check(text); err == nil {
		t.Error("Check passed with a key in the wrong piece")
	}
}

// A file with no table, and an empty one, split into themselves.
func TestSplitWithoutTables(t *testing.T) {
	for _, text := range []string{"", "# only a comment\n", "a = 1\n# x\n\n# y\n", "a = 1"} {
		d := split(t, text)
		if len(d.Moved()) != 0 || d.Kept() != text {
			t.Errorf("%q: kept %q, moved %d", text, d.Kept(), len(d.Moved()))
		}
	}
}

// CRLF line endings are carried as they are.
func TestSplitKeepsLineEndings(t *testing.T) {
	text := "[sandbox]\r\nenabled = true\r\n\r\n[backend.a]\r\nkind = \"openai\"\r\n"
	d := split(t, text)
	if got, want := moved(d), "\r\n[backend.a]\r\nkind = \"openai\"\r\n"; got != want {
		t.Errorf("moved = %q, want %q", got, want)
	}
}

// operatorFiles names real configuration files to hold Split and Check
// to (design §23.13): `go test ./internal/migrate -run OperatorFiles -args
// -migrate.files=a.toml,b.toml`. The test prints headers and line counts,
// never a value.
var operatorFiles = flag.String("migrate.files", "", "comma-separated config files to split and check")

func TestOperatorFilesSplitAndCheck(t *testing.T) {
	if *operatorFiles == "" {
		t.Skip("no -migrate.files given")
	}
	for _, path := range strings.Split(*operatorFiles, ",") {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Split(string(data))
		if err != nil {
			t.Fatalf("%s: Split: %v", path, err)
		}
		if err := d.Check(string(data)); err != nil {
			t.Fatalf("%s: Check: %v", path, err)
		}
		for _, s := range d.Segments {
			what := map[Kind]string{Preamble: "(preamble)", Tail: "(tail)"}[s.Kind]
			if s.Path != nil {
				what = s.Header()
			}
			mark := "stays"
			if s.Move {
				mark = "moves"
			}
			t.Logf("%s: %-34s %3d lines  %s", path, what, len(s.Lines), mark)
		}
	}
}
