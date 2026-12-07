package cmd

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// From the wire to the record and to the operator, on a kind=openai main
// (design §21.4): the production client reads
// prompt_tokens_details.cache_write_tokens, the main call's usage record
// carries it, and /usage shows the session's total (the line of the
// agent_info tool's report reads the same total and has a test of its own).
// The first figure is one Amazon Bedrock returned in the measurement of
// 2026-12-07.
func TestCacheWriteFromTheWireToTheRecordAndUsage(t *testing.T) {
	e := newCharEnvOn(t, openaiCharProfile, "")
	turns := []scriptTurn{
		{Text: "Hello.", Usage: 8715, CacheWrite: 105},
		{Text: "Hello again.", Usage: 8800, CacheWrite: 33},
	}
	r := runCharacterize(t, e, turns, []string{"hi", "hi again", "/usage"}, "--no-sandbox")
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stderr)
	}
	for _, want := range []string{`"prompt":8715,"output":10,"thoughts":0,"cached":0,"cache_write":105,`, `"prompt":8800,"output":10,"thoughts":0,"cached":0,"cache_write":33,`} {
		if !strings.Contains(r.transcripts, want) {
			t.Errorf("no main usage record with %s:\n%s", want, r.transcripts)
		}
	}
	if out, want := r.stdout+r.stderr, "  cached 0 of prompt (0%) · cache written 138\n"; !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
}

// Token counts are copied in four functions and nowhere else (design
// §21.4): llm.Response.Usage and llm.Usage.Add in internal/llm,
// session.UsageRecord's SetTokens and Tokens in internal/session. Seven
// places once named the counts one by one, and a count added to llm.Usage
// had to find all seven; one that missed wrote a zero nobody measured,
// which a record written always cannot tell from a real one.
//
// This reads the runtime's source — cmd, internal and main.go — and fails
// on a copy by hand, whose shapes handCopies lists. The counts are
// llm.Usage's fields, by reflection.
func TestTokenCountsAreCopiedInOnePlaceEach(t *testing.T) {
	counts := usageCounts()
	// The functions that are the one place, and the one that reads
	// Vertex AI's own usage metadata into llm.Usage (no response of ours
	// to copy from).
	allowed := map[string]bool{
		"internal/llm/types.go:Usage":           true, // Response.Usage
		"internal/llm/types.go:Add":             true,
		"internal/llm/web.go:sideUsage":         true,
		"internal/session/session.go:Tokens":    true,
		"internal/session/session.go:SetTokens": true,
		// Not llm.Usage: the measurement corpus's own Result, summed into
		// its own report for tools/work/intakemeasure.
		"internal/intake/corpus.go:Tally": true,
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	read := func(file string) error {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(file), "../")
		for _, v := range handCopies(fset, f, rel, counts, allowed, seen) {
			t.Error(v)
		}
		return nil
	}
	if err := read("../main.go"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"../cmd", "../internal"} {
		err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return err
			}
			return read(file)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The exemptions must still name functions that exist: a rename would
	// otherwise leave the real copy unexempted — or this list unread.
	for name := range allowed {
		if !seen[name] {
			t.Errorf("the exemption %s names no function; it moved or was renamed", name)
		}
	}
}

// usageCounts is the names of llm.Usage's fields: the token counts.
func usageCounts() map[string]bool {
	counts := map[string]bool{}
	ut := reflect.TypeOf(llm.Usage{})
	for i := 0; i < ut.NumField(); i++ {
		counts[ut.Field(i).Name] = true
	}
	return counts
}

// handCopies returns one line for each place in f, outside the functions
// in allowed ("<file>:<function>"; each one met is marked in seen), that
// copies or sums token counts by hand. rel is f's path from the module
// root. It reads syntax, not types, and sees these shapes:
//
//   - an assignment to a field named as a count — `x.Prompt = …`,
//     `x.Prompt += …` whatever the right side is called, a tuple
//     assignment, `x.Total++`. A string on the right is no count
//     (the input line's `ti.Prompt = "> "`); any other field that shares
//     a count's name needs an exemption by function, with its reason;
//   - a literal of llm.Usage or session.UsageRecord that names a count or
//     lists its values by position, the type told by the import path
//     behind its qualifier (so an alias is seen, and tui.Usage, the
//     footer's own three figures, is another type), also where a slice,
//     array or map literal leaves the element's type out.
//
// It reads functions and package-level declarations alike.
func handCopies(fset *token.FileSet, f *ast.File, rel string, counts, allowed, seen map[string]bool) []string {
	typeOf := map[string]string{"llm": "Usage", "session": "UsageRecord"}
	// local maps the name this file knows a package by to the package;
	// "" is the file's own package, "." a dot import.
	local := map[string]string{}
	if pkg := path.Base(path.Dir(rel)); typeOf[pkg] != "" && path.Dir(rel) == "internal/"+pkg {
		local[""] = pkg
	}
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		pkg := path.Base(p)
		if typeOf[pkg] == "" || p != "github.com/nlink-jp/nagent/internal/"+pkg {
			continue
		}
		name := pkg
		if im.Name != nil {
			name = im.Name.Name
		}
		local[name] = pkg
	}
	// typeName is "llm.Usage" or "session.UsageRecord" for an expression
	// that names one of the two types; "" for anything else.
	typeName := func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.Ident:
			for _, name := range []string{"", "."} {
				if pkg, ok := local[name]; ok && typeOf[pkg] == x.Name {
					return pkg + "." + x.Name
				}
			}
		case *ast.SelectorExpr:
			if q, ok := x.X.(*ast.Ident); ok {
				if pkg, ok := local[q.Name]; ok && typeOf[pkg] == x.Sel.Name {
					return pkg + "." + x.Sel.Name
				}
			}
		}
		return ""
	}
	var out []string
	report := func(pos token.Pos, where, format string, args ...any) {
		out = append(out, fmt.Sprintf("%s: %s %s — copy token counts with SetTokens, Tokens, Response.Usage or Usage.Add",
			fset.Position(pos), where, fmt.Sprintf(format, args...)))
	}
	literal := func(where string, lit *ast.CompositeLit, tn string) {
		for _, el := range lit.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				report(lit.Pos(), where, "lists the counts of a %s literal by position", tn)
				return
			}
			if k, ok := kv.Key.(*ast.Ident); ok && counts[k.Name] {
				report(lit.Pos(), where, "names the count %s in a %s literal", k.Name, tn)
			}
		}
	}
	check := func(where string, root ast.Node) {
		ast.Inspect(root, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CompositeLit:
				if tn := typeName(x.Type); tn != "" {
					literal(where, x, tn)
					return true
				}
				// []llm.Usage{{…}} and map[K]llm.Usage{k: {…}}: the
				// elements leave their type out.
				var elem ast.Expr
				switch ct := x.Type.(type) {
				case *ast.ArrayType:
					elem = ct.Elt
				case *ast.MapType:
					elem = ct.Value
				}
				if elem == nil {
					return true
				}
				if st, ok := elem.(*ast.StarExpr); ok {
					elem = st.X
				}
				tn := typeName(elem)
				if tn == "" {
					return true
				}
				for _, el := range x.Elts {
					if kv, ok := el.(*ast.KeyValueExpr); ok {
						el = kv.Value
					}
					if inner, ok := el.(*ast.CompositeLit); ok && inner.Type == nil {
						literal(where, inner, tn)
					}
				}
			case *ast.AssignStmt:
				for i, l := range x.Lhs {
					sel, ok := l.(*ast.SelectorExpr)
					if !ok || !counts[sel.Sel.Name] {
						continue
					}
					if len(x.Rhs) == len(x.Lhs) {
						if lit, ok := x.Rhs[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							continue
						}
					}
					report(x.Pos(), where, "assigns the count %s by hand (%s)", sel.Sel.Name, x.Tok)
				}
			case *ast.IncDecStmt:
				if sel, ok := x.X.(*ast.SelectorExpr); ok && counts[sel.Sel.Name] {
					report(x.Pos(), where, "assigns the count %s by hand (%s)", sel.Sel.Name, x.Tok)
				}
			}
			return true
		})
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body == nil {
				continue
			}
			if key := rel + ":" + d.Name.Name; allowed[key] {
				seen[key] = true
				continue
			}
			check(d.Name.Name, d.Body)
		case *ast.GenDecl:
			check("a package-level declaration", d)
		}
	}
	return out
}

// The reader above is only worth what it sees. Each shape of a copy by
// hand is given to it as source, and each shape that is not one. The
// first is what main's running total looked like before design §21.4;
// the first version of this reader let it through, and the next two with
// it.
func TestHandCopiesSeesEveryShape(t *testing.T) {
	const imports = `import (
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tui"
)
var _ = tui.Usage{}
var _ llm.Usage
var _ session.UsageRecord
`
	cases := []struct {
		name string
		rel  string
		src  string
		want int
	}{
		{"a sum from a field of another name", "internal/agent/x.go",
			"package agent\n" + imports + "func f(a *stats, r *llm.Response) { a.Prompt += r.PromptTokens }", 1},
		{"a tuple assignment", "cmd/x.go",
			"package cmd\n" + imports + "func f(rec *session.UsageRecord, u llm.Usage) { rec.Prompt, rec.Output = u.Prompt, u.Output }", 2},
		{"one assignment a count", "cmd/x.go",
			"package cmd\n" + imports + "func f(rec *session.UsageRecord, u llm.Usage) { rec.CacheWrite = u.CacheWrite }", 1},
		{"a sum written out", "cmd/x.go",
			"package cmd\n" + imports + "func f(a, b *llm.Usage) { a.Total = a.Total + b.Total }", 1},
		{"a sum of the same name", "cmd/x.go",
			"package cmd\n" + imports + "func f(a, b *llm.Usage) { a.Cached += b.Cached }", 1},
		{"an increment", "cmd/x.go",
			"package cmd\n" + imports + "func f(a *llm.Usage) { a.Total++ }", 1},
		{"a keyed literal", "cmd/x.go",
			"package cmd\n" + imports + "func f(n int) llm.Usage { return llm.Usage{Prompt: n} }", 1},
		{"a literal by position", "cmd/x.go",
			"package cmd\n" + imports + "func f(n int) llm.Usage { return llm.Usage{n, n, n, n, n, n, n} }", 1},
		{"a record's keyed literal", "cmd/x.go",
			"package cmd\n" + imports + "func f(n int) any { return &session.UsageRecord{Source: \"main\", ToolPrompt: n} }", 1},
		{"a literal under an alias", "cmd/x.go",
			"package cmd\nimport m \"github.com/nlink-jp/nagent/internal/llm\"\nfunc f(n int) m.Usage { return m.Usage{Output: n} }", 1},
		{"a literal under a dot import", "cmd/x.go",
			"package cmd\nimport . \"github.com/nlink-jp/nagent/internal/llm\"\nfunc f(n int) Usage { return Usage{Output: n} }", 1},
		{"a literal inside its own package", "internal/session/x.go",
			"package session\nfunc f(n int) UsageRecord { return UsageRecord{Thoughts: n} }", 1},
		{"a literal at package level", "cmd/x.go",
			"package cmd\n" + imports + "var zero = llm.Usage{Total: 1}", 1},
		{"elements of a slice literal", "cmd/x.go",
			"package cmd\n" + imports + "func f(n int) any { return []llm.Usage{{Prompt: n}, {Output: n}} }", 2},
		{"values of a map literal", "cmd/x.go",
			"package cmd\n" + imports + "func f(n int) any { return map[string]*session.UsageRecord{\"a\": {Cached: n}} }", 1},

		{"the one place, exempted by name", "internal/session/session.go",
			"package session\nfunc (u *UsageRecord) SetTokens(p int) { u.Prompt = p }", 0},
		{"the functions that are the one place", "cmd/x.go",
			"package cmd\n" + imports + "func f(rec *session.UsageRecord, a, b llm.Usage) llm.Usage { rec.SetTokens(a.Add(b)); return rec.Tokens() }", 0},
		{"empty literals and other fields", "cmd/x.go",
			"package cmd\n" + imports + "func f() any { return []any{llm.Usage{}, session.UsageRecord{Source: \"main\", Model: \"m\"}} }", 0},
		{"another type called Usage", "cmd/x.go",
			"package cmd\n" + imports + "func f(u llm.Usage) any { return tui.Usage{Prompt: u.Prompt, Output: u.Output, Cached: u.Cached} }", 0},
		{"another package's Usage in its own package", "internal/worker/x.go",
			"package worker\nfunc f() Usage { return Usage{Total: 1} }", 0},
		{"reading a count", "cmd/x.go",
			"package cmd\n" + imports + "func f(u llm.Usage) int { n := u.Prompt; n += u.Output; return n }", 0},
		{"a string is no count", "internal/tui/x.go",
			"package tui\nfunc f(ti *input) { ti.Prompt = \"> \" }", 0},
		{"another module's package of the same name", "cmd/x.go",
			"package cmd\nimport \"example.com/other/llm\"\nfunc f(n int) any { return llm.Usage{Prompt: n} }", 0},

		// Counted once each, and read without a right side to pair with.
		{"elements that name their type", "cmd/x.go",
			"package cmd\n" + imports + "func f(n int) any { return []llm.Usage{llm.Usage{Prompt: n}} }", 1},
		{"a tuple from one call", "cmd/x.go",
			"package cmd\n" + imports + "func f(rec *session.UsageRecord) { rec.Prompt, rec.Output = g() }", 2},
	}
	counts := usageCounts()
	allowed := map[string]bool{"internal/session/session.go:SetTokens": true}
	for _, c := range cases {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, c.rel, c.src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := handCopies(fset, f, c.rel, counts, allowed, map[string]bool{})
		if len(got) != c.want {
			t.Errorf("%s: %d found, want %d\n%s\n%s", c.name, len(got), c.want, c.src, strings.Join(got, "\n"))
		}
	}
}
