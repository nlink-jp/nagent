package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestADRCitationsResolve: an `ADR-NNNN` in a comment or a string of
// cmd/ and internal/, or in any prose surface a maintainer reads, names one
// of this repository's records (docs/en/adr/NNNN-*.md) unless it is written
// `gem-agent ADR-NNNN` or `lagent ADR-NNNN`, a starting point's (nagent
// ADR-0001, design §1, §7.8). From lagent 8c9ad65
// internal/archtest/adr_test.go:23, with the second source added. The
// moved code keeps its sources' design references, and bare they point a
// maintainer at the wrong record: lagent's ADR-0004 is MCP loading,
// gem-agent's is auto-approve, and nagent's own numbers start at 0001.
func TestADRCitationsResolve(t *testing.T) {
	root := repoRoot(t)
	local := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(root, "docs", "en", "adr"))
	if err != nil {
		t.Fatal(err)
	}
	adrFile := regexp.MustCompile(`^(\d{4})-.*\.md$`)
	for _, e := range entries {
		if m := adrFile.FindStringSubmatch(e.Name()); m != nil {
			local[m[1]] = true
		}
	}
	if len(local) == 0 {
		t.Fatal("no ADR files found under docs/en/adr")
	}
	// A qualified citation names the porting source; a bare one must
	// resolve here. "pre-ADR-NNNN" and the like count as bare.
	cite := regexp.MustCompile(`((?:gem-agent|lagent)(?:'s)? )?ADR-(\d{4})`)
	check := func(pos token.Position, text string) {
		for _, m := range cite.FindAllStringSubmatch(text, -1) {
			if m[1] != "" || local[m[2]] {
				continue
			}
			t.Errorf("%s:%d: cites ADR-%s, which is not a record of this repository — write `gem-agent ADR-%s` or `lagent ADR-%s` for a starting point's, or add the ADR",
				pos.Filename, pos.Line, m[2], m[2], m[2])
		}
	}
	fset := token.NewFileSet()
	for _, dir := range []string{"internal", "cmd"} {
		abs := filepath.Join(root, dir)
		err := filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if p != abs && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") {
				return nil
			}
			f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
			if err != nil {
				return err
			}
			for _, cg := range f.Comments {
				for _, c := range cg.List {
					check(fset.Position(c.Pos()), c.Text)
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					check(fset.Position(lit.Pos()), lit.Value)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// The prose surfaces. The Go scan above left them out, and a
	// verification pass then found the porting source's own number
	// (gem-agent ADR-0089) written bare in AGENTS.md, where it read as one
	// of this repository's records.
	//
	// Prose qualifies differently from code: a paragraph names gem-agent
	// once and then writes "its gem-agent ADR-0063" a few lines later, and a reader
	// carries the context across the sentence. So the unit here is the
	// paragraph, not the line. That is deliberately weaker than the Go
	// rule and closes the class it can close — a number with no source
	// context anywhere near it — while a sentence that reads wrong INSIDE
	// a qualified paragraph is still a human's catch. One such (a gem-agent ADR-0063
	// whose Japanese carried no possessive) was fixed by hand the day this
	// scan was written.
	proseFiles := 0
	scan := func(rel string, b []byte) {
		proseFiles++
		lines := strings.Split(string(b), "\n")
		para := func(i int) string {
			a := i
			for a > 0 && strings.TrimSpace(lines[a-1]) != "" {
				a--
			}
			z := i
			for z < len(lines)-1 && strings.TrimSpace(lines[z+1]) != "" {
				z++
			}
			return strings.Join(lines[a:z+1], "\n")
		}
		for i, line := range lines {
			if p := para(i); !cite.MatchString(line) || strings.Contains(p, "gem-agent") || strings.Contains(p, "lagent") {
				continue
			}
			check(token.Position{Filename: rel, Line: i + 1}, line)
		}
	}
	for _, rel := range []string{"AGENTS.md", "README.md", "README.ja.md", "CHANGELOG.md"} {
		if b, err := os.ReadFile(filepath.Join(root, rel)); err == nil {
			scan(rel, b)
		}
	}
	err = filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Issue drafts are written to another repository, about its
			// own records: a bare number there is that repository's,
			// which is how its readers read it (docs/en/work/issues/, and
			// its Japanese in docs/ja/work/issues/).
			if p == filepath.Join(root, "docs", "en", "work", "issues") || p == filepath.Join(root, "docs", "ja", "work", "issues") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".md") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		scan(rel, b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if proseFiles == 0 {
		t.Fatal("no prose surface was scanned — the walk is broken, not the tree")
	}
}
