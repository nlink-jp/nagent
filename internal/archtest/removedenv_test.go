package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
)

// The eight variables nagent no longer reads (design §23.5) are named in
// the code for one purpose: to refuse a start that has one set, and to
// keep them from a child. So the names occur in the two lists that do
// that, in the tests of those lists, and nowhere else in the code or the
// shipped examples — not in a message that recommends one, not in a
// comment that describes a reading that is gone.
//
// A text that names one is how the next reader comes to rely on it; the
// lists below are the whole of where that may happen. The working
// scripts under tools/work/coverage and the documents are outside this
// test: they record what the older runtimes had.
func TestRemovedVariablesAreNamedOnlyToRefuseThem(t *testing.T) {
	lists := map[string]bool{
		"internal/config/removedenv.go": true, // the check
		"internal/sandbox/lane.go":      true, // kept from every child
	}
	tests := map[string]bool{
		"internal/config/removedenv_test.go":       true, // the check stops a load
		"cmd/removedenv_test.go":                   true, // and every command
		"internal/sandbox/sandbox_test.go":         true, // a child does not get them
		"cmd/laneenv_test.go":                      true,
		"internal/worker/dispatch_test.go":         true, // nor a worker's child
		"internal/worker/install_test.go":          true, // nor the worker's own environment
		"internal/worker/state_test.go":            true,
		"internal/archtest/envpartition_test.go":   true, // the partition they sit in
		"internal/importer/importer_test.go":       true, // import does not recommend one
		"tools/work/telemetry-bench/bench_test.go": true, // the bench refuses to run with one
	}
	var res []*regexp.Regexp
	for _, n := range config.RemovedEnvNames() {
		res = append(res, regexp.MustCompile(`\b`+n+`\b`))
	}
	root := repoRoot(t)
	found := map[string][]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "dist" || rel == "docs") {
				return filepath.SkipDir
			}
			return nil
		}
		shipped := strings.HasPrefix(rel, "examples/") || !strings.Contains(rel, "/") && (strings.HasSuffix(rel, ".toml") || strings.HasSuffix(rel, ".json"))
		if !strings.HasSuffix(rel, ".go") && !shipped {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, re := range res {
			if m := re.Find(data); m != nil {
				found[rel] = append(found[rel], string(m))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for f := range found {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		if !lists[f] && !tests[f] {
			t.Errorf("%s names %s: a removed variable is named only where nagent refuses it or keeps it from a child (design §23.5)", f, strings.Join(found[f], ", "))
		}
	}
	// Each list holds all eight, and no entry here is stale.
	for f := range lists {
		if len(found[f]) != len(res) {
			t.Errorf("%s names %d of the %d removed variables: %v", f, len(found[f]), len(res), found[f])
		}
	}
	for f := range tests {
		if len(found[f]) == 0 {
			t.Errorf("%s names none of the removed variables: drop it from this test's list", f)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "config.example.toml")); err != nil {
		t.Fatalf("the shipped example was not where the scan looks: %v", err)
	}
}

// GOOGLE_CLOUD_PROJECT and GOOGLE_CLOUD_LOCATION are neither read nor
// refused (design §23.5): the Vertex AI SDK and gcloud share them, so a
// shell may well set them, and nagent takes nothing from them. As a
// name a program can ask the environment for — a string that is exactly
// the name — each occurs in one place: the list `nagent migrate` goes
// through to say that one is set, because sessions from that shell ran
// on its value until now (design §23.10). A second place would be a
// reading come back.
func TestGoogleCloudVariablesAreNamedInOnePlace(t *testing.T) {
	const only = "internal/migrate/plan.go"
	name := regexp.MustCompile(`"GOOGLE_CLOUD_(PROJECT|LOCATION)"`)
	root := repoRoot(t)
	found := map[string]int{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "dist" || rel == "docs") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if n := len(name.FindAll(data, -1)); n > 0 {
			found[rel] = n
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for f, n := range found {
		if f != only {
			t.Errorf("%s names a GOOGLE_CLOUD_ variable %d time(s): nagent reads neither, and only %s names them, to say one is set (design §23.5, §23.10)", f, n, only)
		}
	}
	if found[only] != 2 {
		t.Errorf("%s names the two variables %d time(s), want each once: the list this test keeps the only one moved", only, found[only])
	}
}

// --model is gone with the variables (design §23.5). The flag stays
// defined so that a start with it is refused with what to do; nothing
// else in the code names it. A message that still said "resume it with
// --model" sent the operator to a flag that refuses them — found while
// the manual was rewritten, with no test to have caught it.
func TestTheRemovedFlagIsNamedOnlyWhereItIsRefused(t *testing.T) {
	const only = "cmd/root.go"
	flag := regexp.MustCompile(`--model([^-\w]|$)`)
	root := repoRoot(t)
	var found []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "dist" || rel == "docs") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if flag.Match(data) {
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0] != only {
		t.Errorf("--model is named in %v, want %s alone: the flag is refused there, and nothing else may send an operator to it (design §23.5)", found, only)
	}
}
