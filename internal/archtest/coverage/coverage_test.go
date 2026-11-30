package coverage

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// The coverage table's rows against nagent's own code (design §7.3): every
// operator-facing item gem-agent 97eb24f or lagent 8c9ad65 had is in
// nagent as the table's "nagent での扱い" — the same name, the settled
// new form, or deliberately absent. testdata/coverage.tsv is written by
// docs/work/appendix/tools/coverage/expect.py from the table; a row that
// fails names the item and how it was looked for.

var (
	loadOnce sync.Once
	byMode   = map[string][][]string{}
	sources  []string // non-test Go source, one string per file
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func setup(t *testing.T) {
	loadOnce.Do(func() {
		root = repoRoot(t)
		load()
		for _, m := range []string{"flags", "commands", "toml", "env", "envlit", "tools", "json", "telemetry", "records"} {
			byMode[m] = extract(m)
		}
		for _, fl := range files {
			data, err := os.ReadFile(filepath.Join(root, fl.path))
			if err == nil {
				sources = append(sources, string(data))
			}
		}
	})
}

// has reports whether one condition holds on nagent's tree.
func has(cond string) (bool, string) {
	mode, arg, _ := strings.Cut(cond, ":")
	switch mode {
	case "flag":
		v, name, _ := strings.Cut(arg, " ")
		for _, r := range byMode["flags"] {
			if r[0] == v && r[1] == name {
				return true, ""
			}
		}
	case "cmd":
		for _, r := range byMode["commands"] {
			if r[0] == "CMD" && strings.Fields(r[1])[0] == arg {
				return true, ""
			}
		}
	case "toml":
		rootType, path, _ := strings.Cut(arg, "|")
		for _, r := range byMode["toml"] {
			if strings.HasSuffix(r[0], "."+rootType) && r[1] == path {
				return true, ""
			}
		}
	case "env":
		for _, r := range byMode["env"] {
			if r[1] == arg {
				return true, ""
			}
		}
		for _, r := range byMode["envlit"] {
			if r[0] == arg {
				return true, ""
			}
		}
	case "tool":
		for _, r := range byMode["tools"] {
			if r[0] == arg {
				return true, ""
			}
		}
	case "tel":
		for _, r := range byMode["telemetry"] {
			if r[0] == "EVENT" && r[1] == arg {
				return true, ""
			}
		}
	case "json":
		typ, field, _ := strings.Cut(arg, "|")
		return jsonField(typ, field), ""
	case "record":
		kind, list, _ := strings.Cut(arg, "|")
		return recordHas(kind, list)
	case "re":
		re, err := regexp.Compile("(?m)" + arg)
		if err != nil {
			return false, "bad pattern: " + err.Error()
		}
		for _, s := range sources {
			if re.MatchString(s) {
				return true, ""
			}
		}
	default:
		return false, "unknown condition " + mode
	}
	return false, ""
}

func jsonField(typ, field string) bool {
	for _, r := range byMode["json"] {
		if r[0] == typ && strings.Split(r[2], ",")[0] == field {
			return true
		}
	}
	return false
}

// recordHas finds the kind among the transcript records and checks it
// carries every key listed: a map literal's keys, or the json fields of
// the struct it writes. gem-agent writes the two ceiling records through
// one "ceiling_" + outcome call.
func recordHas(kind, list string) (bool, string) {
	var keys []string
	found := false
	for _, r := range byMode["records"] {
		name := r[0]
		if name == `<"ceiling_" + outcome>` && strings.HasPrefix(kind, "ceiling_") && kind != "ceiling_auto" {
			name = kind
		}
		if name != kind {
			continue
		}
		found = true
		switch {
		case strings.HasPrefix(r[1], "type:"):
			typ := strings.TrimPrefix(r[1], "type:")
			for _, j := range byMode["json"] {
				if strings.HasSuffix(j[0], "/"+typ) {
					keys = append(keys, strings.Split(j[2], ",")[0])
				}
			}
		case r[1] == "<m>":
			for _, j := range byMode["json"] {
				if j[0] == "internal/llm.Message" {
					keys = append(keys, strings.Split(j[2], ",")[0])
				}
			}
		default:
			keys = append(keys, strings.Split(r[1], ",")...)
		}
	}
	if !found {
		return false, "no record of that kind"
	}
	var missing []string
	for _, want := range strings.Split(list, ",") {
		if want == "" {
			continue
		}
		ok := false
		for _, k := range keys {
			if k == want {
				ok = true
			}
		}
		if !ok {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return false, "lacks " + strings.Join(missing, ",")
	}
	return true, ""
}

func TestEveryCoverageRowHoldsInNagent(t *testing.T) {
	setup(t)
	f, err := os.Open(filepath.Join("testdata", "coverage.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || line == "" {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 5 {
			t.Fatalf("malformed row: %q", line)
		}
		n++
		for _, cond := range strings.Split(c[3], ";") {
			want := !strings.HasPrefix(cond, "!")
			ok, why := has(strings.TrimPrefix(cond, "!"))
			if ok != want {
				verb := "is missing"
				if !want {
					verb = "is present, and must not be"
				}
				t.Errorf("row %s (§%s %s): %s %s %s [%s]", c[0], c[1], c[2], cond, verb, why, c[4])
			}
		}
	}
	if n != 324 {
		t.Errorf("%d rows, want the table's 324", n)
	}
}

// The extraction itself finds things: a check that matched nothing
// because a mode returned nothing would pass every absent row.
func TestTheExtractionFindsTheSurface(t *testing.T) {
	setup(t)
	for mode, min := range map[string]int{"flags": 15, "commands": 5, "toml": 80, "env": 5, "envlit": 20, "tools": 20, "json": 50, "telemetry": 20, "records": 30} {
		if got := len(byMode[mode]); got < min {
			t.Errorf("extract %s found %d lines, want at least %d", mode, got, min)
		}
	}
	if len(sources) < 100 {
		t.Errorf("%d source files", len(sources))
	}
}
