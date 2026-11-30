// The extractor of the coverage table (docs/work/appendix/tools/coverage/
// extract, design §7.3), moved into the test so it runs on nagent's own
// tree: go/ast over the operator-facing surface, one TSV line per item,
// the last column file:line. _test.go, tools/, bench/, testdata/, docs/
// and scripts/ are not read.
package coverage

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type file struct {
	path string // repo-relative
	pkg  string // directory, repo-relative
	f    *ast.File
}

var (
	fset  = token.NewFileSet()
	root  string
	files []file
	// consts: package dir -> name -> string value
	consts = map[string]map[string]string{}
	// constsByName: name -> value (any package), for selector resolution
	constsByName = map[string]string{}
)

// out collects what a mode prints.
var out = &strings.Builder{}

// extract runs one mode on the loaded tree and returns its lines, split
// on tabs.
func extract(mode string) [][]string {
	out.Reset()
	switch mode {
	case "flags":
		flags()
	case "commands":
		commands()
	case "toml":
		tomlKeys()
	case "defaults":
		defaults()
	case "env":
		env()
	case "envlit":
		envlit()
	case "tools":
		toolsList()
	case "json":
		jsonStructs()
	case "slash":
		slash()
	case "telemetry":
		telemetry()
	case "paths":
		paths()
	case "records":
		records()
	default:
		panic("unknown mode " + mode)
	}
	var rows [][]string
	for _, l := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		if l != "" {
			rows = append(rows, strings.Split(l, "\t"))
		}
	}
	return rows
}

func skipDir(rel string) bool {
	for _, p := range []string{"tools", "bench", "dist", "docs", "scripts", ".git"} {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return strings.Contains(rel, "testdata")
}

func load() {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if info.IsDir() {
			if rel != "." && skipDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if err != nil {
			fmt.Fprintln(os.Stderr, "parse:", err)
			return nil
		}
		files = append(files, file{path: rel, pkg: filepath.Dir(rel), f: f})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	for _, fl := range files {
		for _, d := range fl.f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST && gd.Tok != token.VAR {
				continue
			}
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i < len(vs.Values) {
						if v, ok := strLit(vs.Values[i]); ok {
							if consts[fl.pkg] == nil {
								consts[fl.pkg] = map[string]string{}
							}
							consts[fl.pkg][n.Name] = v
							constsByName[n.Name] = v
						}
					}
				}
			}
		}
	}
}

func pos(n ast.Node) string {
	p := fset.Position(n.Pos())
	rel, _ := filepath.Rel(root, p.Filename)
	return fmt.Sprintf("%s:%d", rel, p.Line)
}

func src(n ast.Node) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, fset, n)
	s := strings.Join(strings.Fields(b.String()), " ")
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

func strLit(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			a, ok1 := strLit(x.X)
			b, ok2 := strLit(x.Y)
			if ok1 && ok2 {
				return a + b, true
			}
		}
	}
	return "", false
}

// resolve: literal, or a constant by name (ident or pkg.Ident).
func resolve(pkg string, e ast.Expr) (string, bool) {
	if s, ok := strLit(e); ok {
		return s, true
	}
	switch x := e.(type) {
	case *ast.Ident:
		if v, ok := consts[pkg][x.Name]; ok {
			return v, true
		}
		if v, ok := constsByName[x.Name]; ok {
			return v, true
		}
	case *ast.SelectorExpr:
		if v, ok := constsByName[x.Sel.Name]; ok {
			return v, true
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			a, ok1 := resolve(pkg, x.X)
			b, ok2 := resolve(pkg, x.Y)
			if ok1 && ok2 {
				return a + b, true
			}
		}
	}
	return "", false
}

// ---- flags ----

var flagFn = regexp.MustCompile(`^(String|Bool|Int|Int64|Float64|Duration|StringSlice|StringArray|IntSlice|Count)(Var)?(P)?$`)

func flags() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := ce.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			m := flagFn.FindStringSubmatch(sel.Sel.Name)
			if m == nil {
				return true
			}
			inner, ok := sel.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			isel, ok := inner.Fun.(*ast.SelectorExpr)
			if !ok || (isel.Sel.Name != "Flags" && isel.Sel.Name != "PersistentFlags") {
				return true
			}
			cmd := src(isel.X)
			args := ce.Args
			if m[2] == "Var" {
				args = args[1:]
			}
			name, _ := resolve(fl.pkg, args[0])
			short := ""
			if m[3] == "P" {
				short, _ = resolve(fl.pkg, args[1])
				args = args[1:]
			}
			def := src(args[1])
			usage, _ := resolve(fl.pkg, args[2])
			fmt.Fprintf(out, "%s\t--%s\t%s\t%s\t%s\t%s\t%s\t%s\n", cmd, name, short, m[1], def, isel.Sel.Name, usage, pos(ce))
			return true
		})
	}
}

// ---- commands ----

func commands() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CompositeLit:
				sel, ok := x.Type.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Command" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "cobra" {
					return true
				}
				var use, short, hidden, args string
				for _, el := range x.Elts {
					kv := el.(*ast.KeyValueExpr)
					k := kv.Key.(*ast.Ident).Name
					switch k {
					case "Use":
						use, _ = resolve(fl.pkg, kv.Value)
					case "Short":
						short, _ = resolve(fl.pkg, kv.Value)
					case "Hidden":
						hidden = src(kv.Value)
					case "Args":
						args = src(kv.Value)
					}
				}
				fmt.Fprintf(out, "CMD\t%s\t%s\thidden=%s\targs=%s\t%s\n", use, short, hidden, args, pos(x))
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "AddCommand" {
					fmt.Fprintf(out, "ADD\t%s\t%s\t\t\t%s\n", src(sel.X), src(x.Args[0]), pos(x))
				}
			}
			return true
		})
	}
}

// ---- toml ----

type sfield struct {
	name, tag, typ, pos string
	typeExpr            ast.Expr
}
type stype struct {
	pkg, name, pos string
	fields         []sfield
}

func structs(tagKey string) map[string]*stype {
	out := map[string]*stype{}
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			collect(fl, ts.Name.Name, st, tagKey, out)
			return true
		})
	}
	return out
}

func collect(fl file, name string, st *ast.StructType, tagKey string, out map[string]*stype) {
	t := &stype{pkg: fl.pkg, name: name, pos: pos(st)}
	has := false
	for _, f := range st.Fields.List {
		if f.Tag == nil {
			continue
		}
		tagv, _ := strconv.Unquote(f.Tag.Value)
		tg, ok := reflect.StructTag(tagv).Lookup(tagKey)
		if !ok {
			continue
		}
		has = true
		fname := ""
		if len(f.Names) > 0 {
			fname = f.Names[0].Name
		}
		t.fields = append(t.fields, sfield{name: fname, tag: tg, typ: src(f.Type), pos: pos(f), typeExpr: f.Type})
		// anonymous inline struct
		if ist, ok := f.Type.(*ast.StructType); ok {
			collect(fl, name+"."+fname, ist, tagKey, out)
		}
	}
	if has {
		out[fl.pkg+"."+name] = t
	}
}

func baseTypeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return baseTypeName(x.X)
	case *ast.ArrayType:
		return baseTypeName(x.Elt)
	case *ast.MapType:
		return baseTypeName(x.Value)
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

func findStruct(all map[string]*stype, pkg, name string) *stype {
	if t, ok := all[pkg+"."+name]; ok {
		return t
	}
	for k, t := range all {
		if strings.HasSuffix(k, "."+name) && t.name == name {
			return t
		}
	}
	return nil
}

func tomlKeys() {
	all := structs("toml")
	referenced := map[string]bool{}
	for _, t := range all {
		for _, f := range t.fields {
			if c := findStruct(all, t.pkg, baseTypeName(f.typeExpr)); c != nil {
				referenced[c.pkg+"."+c.name] = true
			}
			if _, ok := f.typeExpr.(*ast.StructType); ok {
				referenced[t.pkg+"."+t.name+"."+f.name] = true
			}
		}
	}
	var keys []string
	for k := range all {
		if !referenced[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		t := all[k]
		walkToml(all, t, "", k, 0)
	}
}

func walkToml(all map[string]*stype, t *stype, prefix, rootName string, depth int) {
	if depth > 6 {
		return
	}
	for _, f := range t.fields {
		tag := strings.Split(f.tag, ",")[0]
		if tag == "-" {
			continue
		}
		key := tag
		if prefix != "" {
			key = prefix + "." + tag
		}
		var child *stype
		if _, ok := f.typeExpr.(*ast.StructType); ok {
			child = all[t.pkg+"."+t.name+"."+f.name]
		} else {
			child = findStruct(all, t.pkg, baseTypeName(f.typeExpr))
		}
		if child != nil {
			mark := ""
			if _, ok := f.typeExpr.(*ast.MapType); ok {
				mark = ".<name>"
			}
			if _, ok := f.typeExpr.(*ast.ArrayType); ok {
				mark = "[]"
			}
			fmt.Fprintf(out, "%s\t%s\t(table%s)\t%s\t%s\n", rootName, key+mark, mark, f.typ, f.pos)
			walkToml(all, child, key+mark, rootName, depth+1)
			continue
		}
		fmt.Fprintf(out, "%s\t%s\tkey\t%s\t%s\n", rootName, key, f.typ, f.pos)
	}
}

// ---- defaults: composite literals inside func defaults()/Default*() ----

func defaults() {
	all := structs("toml")
	for _, fl := range files {
		for _, d := range fl.f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "defaults" && !strings.HasPrefix(fd.Name.Name, "Default") {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				cl, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				tn := baseTypeName(cl.Type)
				t := findStruct(all, fl.pkg, tn)
				if t == nil {
					return true
				}
				emitDefaults(all, fl, fd.Name.Name, t, cl, "")
				return false
			})
		}
	}
}

func emitDefaults(all map[string]*stype, fl file, fn string, t *stype, cl *ast.CompositeLit, prefix string) {
	for _, el := range cl.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		var f *sfield
		for i := range t.fields {
			if t.fields[i].name == id.Name {
				f = &t.fields[i]
			}
		}
		if f == nil {
			continue
		}
		key := strings.Split(f.tag, ",")[0]
		if prefix != "" {
			key = prefix + "." + key
		}
		if sub, ok := kv.Value.(*ast.CompositeLit); ok {
			if c := findStruct(all, t.pkg, baseTypeName(sub.Type)); c != nil && sub.Type != nil {
				emitDefaults(all, fl, fn, c, sub, key)
				continue
			}
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", fn, key, src(kv.Value), pos(kv))
	}
}

// ---- env ----

var envCalls = map[string]bool{"Getenv": true, "LookupEnv": true, "Setenv": true, "Unsetenv": true}

func env() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := ce.Fun.(*ast.SelectorExpr)
			if !ok || !envCalls[sel.Sel.Name] {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "os" {
				return true
			}
			name, ok := resolve(fl.pkg, ce.Args[0])
			if !ok {
				name = "<" + src(ce.Args[0]) + ">"
			}
			fmt.Fprintf(out, "%s\t%s\t%s\n", sel.Sel.Name, name, pos(ce))
			return true
		})
	}
}

var envLike = regexp.MustCompile(`^([A-Z][A-Z0-9]*_[A-Z0-9_]*[A-Z0-9])(=.*)?$`)

func envlit() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			bl, ok := n.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(bl.Value)
			if err != nil {
				return true
			}
			if m := envLike.FindStringSubmatch(s); m != nil {
				fmt.Fprintf(out, "%s\t%s\n", m[1], pos(bl))
			}
			return true
		})
	}
}

// ---- tools ----

func toolsList() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			cl, ok := n.(*ast.CompositeLit)
			if !ok || baseTypeName(cl.Type) != "Tool" {
				return true
			}
			var name, mut, mutWith, waits string
			var params ast.Expr
			for _, el := range cl.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				switch kv.Key.(*ast.Ident).Name {
				case "Name":
					if v, ok := resolve(fl.pkg, kv.Value); ok {
						name = v
					} else {
						name = "<" + src(kv.Value) + ">"
					}
				case "Parameters":
					params = kv.Value
				case "Mutating":
					mut = src(kv.Value)
				case "MutatesWith":
					mutWith = "yes"
				case "WaitsOnOperator":
					waits = src(kv.Value)
				}
			}
			if params == nil {
				return true
			}
			props, req := schema(fl.pkg, params)
			fmt.Fprintf(out, "%s\tmutating=%s\tmutatesWith=%s\twaits=%s\t%s\trequired=%s\t%s\n", name, mut, mutWith, waits, props, req, pos(cl))
			return true
		})
	}
}

// schema: keys of "properties" and the "required" list in a map[string]any literal.
func schema(pkg string, e ast.Expr) (string, string) {
	var props []string
	var req []string
	walk := func(e ast.Expr) {
		cl, ok := e.(*ast.CompositeLit)
		if !ok {
			if ce, ok := e.(*ast.CallExpr); ok {
				props = append(props, "<"+src(ce)+">")
			}
			return
		}
		for _, el := range cl.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			k, _ := resolve(pkg, kv.Key)
			switch k {
			case "properties":
				if pc, ok := kv.Value.(*ast.CompositeLit); ok {
					for _, pe := range pc.Elts {
						pkv := pe.(*ast.KeyValueExpr)
						pn, _ := resolve(pkg, pkv.Key)
						ty := ""
						if tc, ok := pkv.Value.(*ast.CompositeLit); ok {
							for _, te := range tc.Elts {
								tkv := te.(*ast.KeyValueExpr)
								if tk, _ := resolve(pkg, tkv.Key); tk == "type" {
									ty, _ = resolve(pkg, tkv.Value)
								}
							}
						}
						props = append(props, pn+":"+ty)
					}
				} else {
					props = append(props, "<"+src(kv.Value)+">")
				}
			case "required":
				if rc, ok := kv.Value.(*ast.CompositeLit); ok {
					for _, re := range rc.Elts {
						v, _ := resolve(pkg, re)
						req = append(req, v)
					}
				} else {
					req = append(req, "<"+src(kv.Value)+">")
				}
			}
		}
	}
	walk(e)
	return strings.Join(props, ","), strings.Join(req, ",")
}

// ---- json structs ----

func jsonStructs() {
	all := structs("json")
	var keys []string
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t := all[k]
		for _, f := range t.fields {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\n", k, f.name, f.tag, f.typ, f.pos)
		}
	}
}

// ---- slash ----

var slashRe = regexp.MustCompile(`^/[a-z][a-z-]*( [a-z<>|\[\]-]+)*$`)

func slash() {
	for _, fl := range files {
		if !strings.HasPrefix(fl.pkg, "cmd") && !strings.HasPrefix(fl.pkg, "internal/tui") {
			continue
		}
		ast.Inspect(fl.f, func(n ast.Node) bool {
			bl, ok := n.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return true
			}
			s, _ := strconv.Unquote(bl.Value)
			if slashRe.MatchString(s) && !strings.HasPrefix(s, "/dev") && !strings.HasPrefix(s, "/bin") && !strings.HasPrefix(s, "/usr") && !strings.HasPrefix(s, "/tmp") && !strings.HasPrefix(s, "/private") {
				fmt.Fprintf(out, "%s\t%s\n", s, pos(bl))
			}
			return true
		})
	}
}

// ---- telemetry: s.emit("name", attribute.X("key", ...)) ----

func telemetry() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := ce.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "emit" && len(ce.Args) > 0 {
				name, _ := resolve(fl.pkg, ce.Args[0])
				var attrs []string
				for _, a := range ce.Args[1:] {
					attrs = append(attrs, attrKeys(fl.pkg, a)...)
				}
				fmt.Fprintf(out, "EVENT\t%s\t%s\t%s\n", name, strings.Join(attrs, ","), pos(ce))
			}
			return true
		})
		// attributes appended to a slice before emit, and resource attributes
		ast.Inspect(fl.f, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := ce.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && (x.Name == "attribute" || x.Name == "semconv") && len(ce.Args) > 0 {
				k, ok := resolve(fl.pkg, ce.Args[0])
				if x.Name == "semconv" {
					k, ok = sel.Sel.Name, true
				}
				if ok {
					fmt.Fprintf(out, "ATTR\t%s\t%s.%s\t%s\n", k, x.Name, sel.Sel.Name, pos(ce))
				}
			}
			return true
		})
	}
}

func attrKeys(pkg string, e ast.Expr) []string {
	ce, ok := e.(*ast.CallExpr)
	if !ok {
		return []string{"<" + src(e) + ">"}
	}
	sel, ok := ce.Fun.(*ast.SelectorExpr)
	if !ok || len(ce.Args) == 0 {
		return []string{"<" + src(e) + ">"}
	}
	k, ok := resolve(pkg, ce.Args[0])
	if !ok {
		return []string{"<" + src(e) + ">"}
	}
	return []string{k + ":" + sel.Sel.Name}
}

// ---- paths: filepath.Join / path literals naming files or dirs ----

var pathLit = regexp.MustCompile(`(\.(toml|json|jsonl|md|lock|log|txt|ndjson)$)|^\.[a-z]|^(state|config|memory|sessions|workdirs?|riskbook|trust|pins|media|telemetry|cache|skills|logs?)$|\.config|\.local|\.claude|\.agents`)

func paths() {
	for _, fl := range files {
		ast.Inspect(fl.f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "Join" {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "filepath" {
						lit := false
						for _, a := range x.Args {
							if _, ok := resolve(fl.pkg, a); ok {
								lit = true
							}
						}
						if lit {
							var parts []string
							for _, a := range x.Args {
								if v, ok := resolve(fl.pkg, a); ok {
									parts = append(parts, strconv.Quote(v))
								} else {
									parts = append(parts, src(a))
								}
							}
							fmt.Fprintf(out, "JOIN\t%s\t%s\n", strings.Join(parts, ", "), pos(x))
						}
					}
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					s, _ := strconv.Unquote(x.Value)
					if len(s) < 60 && !strings.ContainsAny(s, " \n%") && pathLit.MatchString(s) {
						fmt.Fprintf(out, "LIT\t%q\t%s\n", s, pos(x))
					}
				}
			}
			return true
		})
	}
}

// ---- records: transcript records written as X.Log(kind, data) / log(kind, data) /
// logRecord(kind, data) / record(kind, data) ----

var recFns = map[string]bool{"Log": true, "log": true, "logRecord": true, "record": true}

func records() {
	for _, fl := range files {
		for _, d := range fl.f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			// map literals bound to identifiers in this function, and m["k"] = assignments
			bound := map[string][]string{}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				as, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for i, l := range as.Lhs {
					if id, ok := l.(*ast.Ident); ok && i < len(as.Rhs) {
						if cl, ok := as.Rhs[i].(*ast.CompositeLit); ok {
							bound[id.Name] = append(bound[id.Name], litKeys(fl.pkg, cl)...)
						}
					}
					if ix, ok := l.(*ast.IndexExpr); ok {
						if id, ok := ix.X.(*ast.Ident); ok {
							if k, ok := resolve(fl.pkg, ix.Index); ok {
								bound[id.Name] = append(bound[id.Name], k)
							}
						}
					}
				}
				return true
			})
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				ce, ok := n.(*ast.CallExpr)
				if !ok || len(ce.Args) != 2 {
					return true
				}
				var fn string
				switch f := ce.Fun.(type) {
				case *ast.Ident:
					fn = f.Name
				case *ast.SelectorExpr:
					fn = f.Sel.Name
					if id, ok := f.X.(*ast.Ident); ok && (id.Name == "fmt" || id.Name == "t" || id.Name == "slog") {
						return true
					}
				}
				if !recFns[fn] {
					return true
				}
				kind, ok := resolve(fl.pkg, ce.Args[0])
				if !ok {
					kind = "<" + src(ce.Args[0]) + ">"
				}
				var keys []string
				switch x := ce.Args[1].(type) {
				case *ast.CompositeLit:
					if baseTypeName(x.Type) != "" && !isMapType(x.Type) {
						keys = []string{"type:" + src(x.Type)}
					} else {
						keys = litKeys(fl.pkg, x)
					}
				case *ast.Ident:
					if b, ok := bound[x.Name]; ok {
						keys = b
					} else {
						keys = []string{"<" + x.Name + ">"}
					}
				default:
					keys = []string{"<" + src(x) + ">"}
				}
				fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", kind, strings.Join(keys, ","), fd.Name.Name, pos(ce))
				return true
			})
		}
	}
}

func isMapType(e ast.Expr) bool { _, ok := e.(*ast.MapType); return ok }

func litKeys(pkg string, cl *ast.CompositeLit) []string {
	var ks []string
	for _, el := range cl.Elts {
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			if k, ok := resolve(pkg, kv.Key); ok {
				ks = append(ks, k)
			} else if id, ok := kv.Key.(*ast.Ident); ok {
				ks = append(ks, "."+id.Name)
			}
		}
	}
	return ks
}
