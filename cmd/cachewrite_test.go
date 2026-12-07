package cmd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// From the wire to the record and to the operator, on a kind=openai main
// (design §21.4): the production client reads
// prompt_tokens_details.cache_write_tokens, the main call's usage record
// carries it, and /usage shows the session's total (/info's line reads the
// same total and has a test of its own; the plain REPL has no /info). The
// first figure is one Amazon Bedrock returned in the measurement of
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

// Token counts are copied in three functions and nowhere else (design
// §21.4): llm.Response.Usage and llm.Usage.Add in internal/llm,
// session.UsageRecord's SetTokens and Tokens in internal/session. Seven
// places once named the counts one by one, and a count added to llm.Usage
// had to find all seven; one that missed wrote a zero nobody measured,
// which a record written always cannot tell from a real one.
//
// This reads the runtime's source and fails on the two shapes of a copy by
// hand: a literal of llm.Usage or session.UsageRecord that names a count,
// and `x.Count += y.Count`. The counts are llm.Usage's fields, by
// reflection. It reads syntax, not types: the literal is told by its
// package qualifier (tui.Usage, the footer's own three figures, is another
// type), and the one other type summed count by count is exempted by name.
func TestTokenCountsAreCopiedInOnePlaceEach(t *testing.T) {
	counts := map[string]bool{}
	ut := reflect.TypeOf(llm.Usage{})
	for i := 0; i < ut.NumField(); i++ {
		counts[ut.Field(i).Name] = true
	}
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
	// typeName is "llm.Usage" or "session.UsageRecord" for a literal of
	// one of the two, written with its qualifier or, inside its own
	// package, without; "" for any other type.
	typeName := func(pkg string, e ast.Expr) string {
		switch x := e.(type) {
		case *ast.Ident:
			if pkg == "llm" && x.Name == "Usage" {
				return "llm.Usage"
			}
			if pkg == "session" && x.Name == "UsageRecord" {
				return "session.UsageRecord"
			}
		case *ast.SelectorExpr:
			if q, ok := x.X.(*ast.Ident); ok && (q.Name == "llm" && x.Sel.Name == "Usage" || q.Name == "session" && x.Sel.Name == "UsageRecord") {
				return q.Name + "." + x.Sel.Name
			}
		}
		return ""
	}
	fset := token.NewFileSet()
	var seen int
	for _, dir := range []string{"../cmd", "../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			rel := strings.TrimPrefix(filepath.ToSlash(path), "../")
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				if allowed[rel+":"+fn.Name.Name] {
					seen++
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.CompositeLit:
						tn := typeName(f.Name.Name, x.Type)
						if tn == "" {
							return true
						}
						for _, el := range x.Elts {
							kv, ok := el.(*ast.KeyValueExpr)
							if !ok {
								continue
							}
							if k, ok := kv.Key.(*ast.Ident); ok && counts[k.Name] {
								t.Errorf("%s: %s names the count %s in a %s literal — copy token counts with SetTokens, Tokens or Add",
									fset.Position(x.Pos()), fn.Name.Name, k.Name, tn)
							}
						}
					case *ast.AssignStmt:
						if x.Tok != token.ADD_ASSIGN || len(x.Lhs) != 1 || len(x.Rhs) != 1 {
							return true
						}
						l, lok := x.Lhs[0].(*ast.SelectorExpr)
						r, rok := x.Rhs[0].(*ast.SelectorExpr)
						if lok && rok && l.Sel.Name == r.Sel.Name && counts[l.Sel.Name] {
							t.Errorf("%s: %s adds the count %s by hand — add token counts with llm.Usage.Add",
								fset.Position(x.Pos()), fn.Name.Name, l.Sel.Name)
						}
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The exemptions must still name functions that exist: a rename would
	// otherwise leave the real copy unexempted — or this list unread.
	if seen != len(allowed) {
		t.Errorf("found %d of the %d functions exempted here; the list names one that moved", seen, len(allowed))
	}
}
