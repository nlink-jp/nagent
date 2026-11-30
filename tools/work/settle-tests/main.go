// normalise (step 7): Phase 1's settle-agent/tool/main.go with nagent among the
// product names, so lagent's tests can be compared with nagent's. Strips
// comments, prints each top-level decl, normalises product names.
// usage: normalise <out-dir> <file.go>...
// writes <out-dir>/<file>.norm (whole file) and <out-dir>/decls/<file>__<key>.go per decl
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
	"strings"
)

var repl = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`gem-agent|lagent|nagent`), "PRODUCT"},
	{regexp.MustCompile(`GEMAGENT|GEM_AGENT|LAGENT|NAGENT`), "PRODUCTENV"},
	{regexp.MustCompile(`gemagent|gem_agent`), "PRODUCT"},
	{regexp.MustCompile(`Gem-agent|Lagent|GemAgent|Nagent`), "Product"},
}

func norm(s string) string {
	for _, r := range repl {
		s = r.re.ReplaceAllString(s, r.to)
	}
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n") + "\n"
}

func key(d ast.Decl) string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv != nil && len(d.Recv.List) > 0 {
			t := d.Recv.List[0].Type
			if s, ok := t.(*ast.StarExpr); ok {
				t = s.X
			}
			if ix, ok := t.(*ast.IndexExpr); ok {
				t = ix.X
			}
			if id, ok := t.(*ast.Ident); ok {
				return id.Name + "." + d.Name.Name
			}
		}
		return d.Name.Name
	case *ast.GenDecl:
		var names []string
		for _, sp := range d.Specs {
			switch sp := sp.(type) {
			case *ast.TypeSpec:
				names = append(names, sp.Name.Name)
			case *ast.ValueSpec:
				for _, n := range sp.Names {
					names = append(names, n.Name)
				}
			case *ast.ImportSpec:
				return "import"
			}
		}
		if len(names) == 0 {
			return d.Tok.String()
		}
		k := names[0]
		if len(names) > 1 {
			k += "+"
		}
		return d.Tok.String() + "_" + k
	}
	return "unknown"
}

func main() {
	out := os.Args[1]
	os.MkdirAll(filepath.Join(out, "decls"), 0o755)
	for _, f := range os.Args[2:] {
		fs := token.NewFileSet()
		af, err := parser.ParseFile(fs, f, nil, 0)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		base := filepath.Base(f)
		var whole bytes.Buffer
		cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
		seen := map[string]int{}
		for _, d := range af.Decls {
			var b bytes.Buffer
			cfg.Fprint(&b, fs, d)
			txt := norm(b.String())
			whole.WriteString(txt)
			k := key(d)
			seen[k]++
			if seen[k] > 1 {
				k = fmt.Sprintf("%s#%d", k, seen[k])
			}
			os.WriteFile(filepath.Join(out, "decls", base+"__"+k+".go"), []byte(txt), 0o644)
		}
		os.WriteFile(filepath.Join(out, base+".norm"), whole.Bytes(), 0o644)
	}
}
