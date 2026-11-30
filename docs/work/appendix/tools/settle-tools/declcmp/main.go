// declcmp: compare two Go package directories at top-level-declaration granularity,
// with comments stripped (go/parser without ParseComments + go/printer) and product
// names normalised. Usage: declcmp <dirA> <dirB> <outdir>
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type decl struct {
	key, file string
	line      int
	text      string
}

var repl = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`github\.com/nlink-jp/(gem-agent|lagent)`), "MODULE"},
	{regexp.MustCompile(`gem-agent|lagent`), "PRODUCT"},
	{regexp.MustCompile(`GEM_AGENT|GEMAGENT|LAGENT`), "PRODUCTENV"},
	{regexp.MustCompile(`GemAgent|Lagent|LAgent`), "Product"},
	{regexp.MustCompile(`gemagent|gem_agent`), "product"},
	{regexp.MustCompile(`\.gem-agent\.toml|\.lagent\.toml`), ".PRODUCT.toml"},
}

func norm(s string) string {
	for _, r := range repl {
		s = r.re.ReplaceAllString(s, r.to)
	}
	return s
}

func recv(f *ast.FuncDecl) string {
	if f.Recv == nil || len(f.Recv.List) == 0 {
		return ""
	}
	t := f.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	switch x := t.(type) {
	case *ast.Ident:
		return x.Name + "."
	case *ast.IndexExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name + "."
		}
	}
	return "?."
}

func load(dir string, tests bool) []decl {
	fset := token.NewFileSet()
	var out []decl
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") != tests {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, 0)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		for _, d := range f.Decls {
			var key string
			switch x := d.(type) {
			case *ast.FuncDecl:
				key = "func " + recv(x) + x.Name.Name
			case *ast.GenDecl:
				if x.Tok == token.IMPORT {
					continue
				}
				var names []string
				for _, sp := range x.Specs {
					switch s := sp.(type) {
					case *ast.TypeSpec:
						names = append(names, s.Name.Name)
					case *ast.ValueSpec:
						for _, nm := range s.Names {
							names = append(names, nm.Name)
						}
					}
				}
				if len(names) == 0 {
					continue
				}
				key = x.Tok.String() + " " + names[0]
				if len(names) > 1 {
					key += "+"
				}
			}
			var buf bytes.Buffer
			printer.Fprint(&buf, fset, d)
			out = append(out, decl{key, n, fset.Position(d.Pos()).Line, norm(buf.String())})
		}
	}
	return out
}

func main() {
	a, b, outdir := os.Args[1], os.Args[2], os.Args[3]
	os.MkdirAll(outdir, 0o755)
	for _, tests := range []bool{false, true} {
		suffix := "src"
		if tests {
			suffix = "test"
		}
		da, db := load(a, tests), load(b, tests)
		ma, mb := map[string]decl{}, map[string]decl{}
		for _, d := range da {
			if _, dup := ma[d.key]; dup {
				d.key += "#" + d.file
			}
			ma[d.key] = d
		}
		for _, d := range db {
			if _, dup := mb[d.key]; dup {
				d.key += "#" + d.file
			}
			mb[d.key] = d
		}
		var keys []string
		seen := map[string]bool{}
		for k := range ma {
			keys = append(keys, k)
			seen[k] = true
		}
		for k := range mb {
			if !seen[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		var rep bytes.Buffer
		same, diffN, onlyA, onlyB := 0, 0, 0, 0
		os.MkdirAll(filepath.Join(outdir, suffix), 0o755)
		for _, k := range keys {
			x, okA := ma[k]
			y, okB := mb[k]
			switch {
			case okA && okB && x.text == y.text:
				same++
			case okA && okB:
				diffN++
				fmt.Fprintf(&rep, "DIFF  %-50s gem %s:%d  lag %s:%d\n", k, x.file, x.line, y.file, y.line)
				fn := strings.NewReplacer(" ", "_", "/", "_", "#", "_").Replace(k)
				os.WriteFile(filepath.Join(outdir, suffix, fn+".gem"), []byte(x.text+"\n"), 0o644)
				os.WriteFile(filepath.Join(outdir, suffix, fn+".lag"), []byte(y.text+"\n"), 0o644)
			case okA:
				onlyA++
				fmt.Fprintf(&rep, "GEM   %-50s gem %s:%d (%d lines)\n", k, x.file, x.line, strings.Count(x.text, "\n")+1)
			default:
				onlyB++
				fmt.Fprintf(&rep, "LAG   %-50s lag %s:%d (%d lines)\n", k, y.file, y.line, strings.Count(y.text, "\n")+1)
			}
		}
		hdr := fmt.Sprintf("# %s: same=%d diff=%d gem-only=%d lagent-only=%d\n", suffix, same, diffN, onlyA, onlyB)
		os.WriteFile(filepath.Join(outdir, suffix+".report"), append([]byte(hdr), rep.Bytes()...), 0o644)
		fmt.Print(hdr)
	}
}
