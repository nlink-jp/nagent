// Package importer is `nagent import` (design §4): it copies what an
// operator of gem-agent or lagent has built up — the configuration,
// converted; the MCP servers, instructions, skills, risk rules, approval
// policy and memories; the persistent-file snapshots — into nagent's
// places, and copies a project's .gem-agent.toml or .lagent.toml to
// .nagent.toml.
//
// Three rules hold throughout (design §4.3). The older runtime's
// directories are only read. A file nagent already has is never
// replaced: that item is not copied, and the list says so. A plan is
// built first and shown whole; --dry-run stops there, and a write goes
// only through the plan, so what the list says is what happens.
package importer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/instructions"
	"github.com/nlink-jp/nagent/internal/statedir"
)

// Runtime is an older runtime nagent imports from.
type Runtime string

const (
	GemAgent Runtime = "gem-agent"
	Lagent   Runtime = "lagent"
)

// ParseRuntime accepts the two names `nagent import` takes.
func ParseRuntime(s string) (Runtime, error) {
	switch Runtime(s) {
	case GemAgent, Lagent:
		return Runtime(s), nil
	}
	return "", fmt.Errorf("import from gem-agent or lagent (got %q)", s)
}

// Profile is the [backend.<name>] the runtime's server settings become.
// The two differ, so importing both keeps both (design §4.3).
func (r Runtime) Profile() string {
	if r == Lagent {
		return "local"
	}
	return "gemini"
}

// ProjectFile is the runtime's project configuration file.
func (r Runtime) ProjectFile() string { return "." + string(r) + ".toml" }

// stateEnv is the variable the runtime moved its state root with.
func (r Runtime) stateEnv() string {
	if r == Lagent {
		return "LAGENT_STATE_DIR"
	}
	return "GEMAGENT_STATE_DIR"
}

// OwnEnv is the runtime's own variables (gem-agent 97eb24f's and lagent
// 8c9ad65's runtimeOwnEnv, design §2.4). nagent does not read them, and
// as another product's namespace it does not take them from a child
// either; the import names the ones set so the operator can unset them.
func (r Runtime) OwnEnv() []string {
	if r == Lagent {
		return []string{"LAGENT_STATE_DIR", "LAGENT_PROVIDER", "LAGENT_BASE_URL", "LAGENT_MODEL", "LAGENT_API_KEY", "LAGENT_REASONING_EFFORT", "LAGENT_LLM_TRACE", "LAGENT_MCP_STDERR"}
	}
	return []string{"GEMAGENT_STATE_DIR", "GEMAGENT_PROJECT", "GEMAGENT_LOCATION", "GEMAGENT_MODEL", "GEMAGENT_MCP_STDERR"}
}

// Dirs is one runtime's two homes: the configuration directory and the
// state root.
type Dirs struct {
	Config string
	State  string
}

// SourceDirs are the older runtime's homes, the state root moved by its
// own variable as it moved it.
func SourceDirs(rt Runtime, home string, getenv func(string) string) Dirs {
	d := Dirs{
		Config: filepath.Join(home, ".config", string(rt)),
		State:  filepath.Join(home, ".local", "state", string(rt)),
	}
	if s := getenv(rt.stateEnv()); s != "" {
		d.State = filepath.Clean(s)
	}
	return d
}

// Kind is what the plan does with one item.
type Kind string

const (
	Convert Kind = "convert" // config.toml rewritten in nagent's shape: its two files
	Copy    Kind = "copy"
	Skip    Kind = "skip" // not copied, with the reason
	Note    Kind = "note" // nothing to copy; something to know
)

// Item is one line of the list, with what it says under it.
type Item struct {
	Kind  Kind
	What  string
	Why   string
	Lines []string
	write func() error
}

// Plan is the whole import, before anything is written.
type Plan struct {
	Title string
	Items []Item
	home  string
}

func (p *Plan) add(it Item) { p.Items = append(p.Items, it) }

// Counts is how many items of each kind the plan has — what the
// import.done event records, never the items (design §6.3).
func (p *Plan) Counts() map[string]int {
	out := map[string]int{}
	for _, it := range p.Items {
		out[string(it.Kind)]++
	}
	return out
}

// Writes counts the items that write.
func (p *Plan) Writes() int {
	n := 0
	for _, it := range p.Items {
		if it.write != nil {
			n++
		}
	}
	return n
}

// Apply writes the plan, item by item, and stops at the first failure:
// what was written before it stays, and the error names the item.
func (p *Plan) Apply() error {
	for _, it := range p.Items {
		if it.write == nil {
			continue
		}
		if err := it.write(); err != nil {
			return fmt.Errorf("%s: %w", it.What, err)
		}
	}
	return nil
}

// Render prints the list: one line per item, and what it says under it.
func (p *Plan) Render(w io.Writer, dryRun bool) {
	title := p.Title
	if dryRun {
		title += " — dry run, nothing written"
	}
	fmt.Fprintln(w, title)
	for _, it := range p.Items {
		line := fmt.Sprintf("%-8s %s", it.Kind, p.short(it.What))
		if it.Why != "" {
			line += ": " + p.short(it.Why)
		}
		fmt.Fprintln(w, line)
		for _, l := range it.Lines {
			fmt.Fprintf(w, "         %s\n", p.short(l))
		}
	}
}

// short writes the home directory as ~, so the list reads the same on
// every machine and a pasted list does not carry the account name.
func (p *Plan) short(s string) string {
	if p.home == "" {
		return s
	}
	return strings.ReplaceAll(s, p.home+string(filepath.Separator), "~"+string(filepath.Separator))
}

// Caps. Each file the import reads is bounded; a file over its cap is
// not copied, and the list says so.
const (
	configCap     = 1 << 20
	skillFileCap  = 16 << 20
	skillFilesCap = 2000
	dirEntriesCap = 20000
	memoryFileCap = 64 << 10
)

// errTooLarge is a file over its cap.
var errTooLarge = errors.New("too large")

// readFile reads at most limit bytes of a regular file. exists is false
// for a missing file and for anything that is not a regular file.
func readFile(path string, limit int) (data []byte, exists bool, err error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = f.Close() }()
	data, more, err := bounded.ReadAll(f, limit)
	if err != nil {
		return nil, true, err
	}
	if more {
		return nil, true, fmt.Errorf("%w (over %d bytes)", errTooLarge, limit)
	}
	return data, true, nil
}

// present reports whether anything — a file, a directory, a link — has
// the name, which is what "nagent already has it" means.
func present(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// writeNew creates path with data, never replacing what is there: the
// bytes go to a temporary file first and are linked to the name, which
// fails if the name was taken in the meantime.
func writeNew(path string, data []byte, perm, dirPerm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".nagent-import-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return linkNew(tmp.Name(), path, data, perm)
}

// linkFile is os.Link; a test replaces it to stand for a file system
// without hard links.
var linkFile = os.Link

// linkNew puts tmp's bytes at path, never over what is there: a hard
// link, which fails when the name is taken; on a file system with no
// hard links (exFAT, some network shares), an exclusive create, which
// fails the same way (pre-release review).
func linkNew(tmp, path string, data []byte, perm os.FileMode) error {
	err := linkFile(tmp, path)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s appeared while importing; left as it is", path)
	}
	f, cerr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if cerr != nil {
		if errors.Is(cerr, fs.ErrExist) {
			return fmt.Errorf("%s appeared while importing; left as it is", path)
		}
		return fmt.Errorf("%w (and without a hard link: %v)", err, cerr)
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return werr
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(path)
		return cerr
	}
	return nil
}

// Build plans the import of rt from `from` into `to`. getenv reads the
// operator's environment, for the variables the list names.
func Build(rt Runtime, from, to Dirs, home string, getenv func(string) string) *Plan {
	p := &Plan{Title: "nagent import " + string(rt), home: home}
	p.add(Item{Kind: Note, What: "from " + from.Config + " and " + from.State})
	p.add(Item{Kind: Note, What: "to " + to.Config + " and " + to.State})
	p.planConfig(rt, from, to)
	p.planFile("mcp.json", filepath.Join(from.Config, "mcp.json"), filepath.Join(to.Config, "mcp.json"), configCap, 0o600)
	for _, name := range instructions.Names {
		p.planFile(name, filepath.Join(from.Config, name), filepath.Join(to.Config, name), configCap, 0)
	}
	p.planSkills(filepath.Join(from.Config, "skills"), filepath.Join(to.Config, "skills"))
	p.planFile("risk-rules.md (the base layer of the risk rules)", filepath.Join(from.Config, "risk-rules.md"), filepath.Join(to.Config, "risk-rules.md"), configCap, 0)
	if rt == GemAgent {
		p.planProjectFiles("risk rules of project", filepath.Join(from.State, "risk-rules", "projects"), filepath.Join(to.State, "risk-rules", "projects"), []string{"rules.md"}, configCap)
	}
	p.planPolicy(rt, filepath.Join(from.Config, config.PolicyFileName), filepath.Join(to.Config, config.PolicyFileName))
	p.planMemory(filepath.Join(from.State, "memory"), filepath.Join(to.State, "memory"))
	p.planSnapshots(from.State, to.State)
	var set []string
	for _, name := range rt.OwnEnv() {
		if getenv(name) != "" {
			set = append(set, name)
		}
	}
	if len(set) > 0 {
		p.add(Item{Kind: Note, What: "set in this shell, read by " + string(rt) + " and not by nagent: " + strings.Join(set, ", "),
			Lines: []string{"nagent leaves them in a child's environment (they are another product's names); unset them once you stop using " + string(rt)}})
	}
	p.add(Item{Kind: Note, What: "not imported: transcripts, work directories, usage records, caches"})
	return p
}

// configHeader opens a converted config.toml.
func configHeader(rt Runtime, src string) string {
	return "# nagent configuration, converted by `nagent import " + string(rt) + "` from\n" +
		"# " + src + ", which is left as it was. Its comments are not carried;\n" +
		"# read that file for them. The reference: docs/en/reference/configuration.md.\n\n"
}

// modelHeader opens a converted model settings file.
func modelHeader(rt Runtime, src string) string {
	return "# nagent model settings, converted by `nagent import " + string(rt) + "` from\n" +
		"# " + src + ", which is left as it was. config.toml names this file\n" +
		"# with [model] set. The reference: docs/en/reference/configuration.md.\n\n"
}

// texts are the two files a conversion becomes (design §23.9):
// config.toml, with the system settings and [model].set, and the model
// settings file it names, with the profile and the uses.
func (c *conversion) texts(rt Runtime, src string) (cfg, model string, err error) {
	sys, mod := map[string]any{}, map[string]any{}
	for k, v := range c.doc {
		if k == "backend" || k == "model" {
			mod[k] = v
		} else {
			sys[k] = v
		}
	}
	sys["model"] = map[string]any{"set": rt.Profile()}
	if cfg, err = writeTOML(sys, sectionOrder); err != nil {
		return "", "", err
	}
	if model, err = writeTOML(mod, sectionOrder); err != nil {
		return "", "", err
	}
	return configHeader(rt, src) + cfg, modelHeader(rt, src) + model, nil
}

// setOnly is a config.toml that says nothing but which model settings
// file it names: what a model settings file is checked beside when
// config.toml is not this import's to write.
func setOnly(name string) string { return "[model]\nset = " + quote(name) + "\n" }

func (p *Plan) planConfig(rt Runtime, from, to Dirs) {
	src := filepath.Join(from.Config, "config.toml")
	dst := filepath.Join(to.Config, "config.toml")
	name := rt.Profile()
	dstModel := config.ModelSetPath(dst, name)
	data, ok, err := readFile(src, configCap)
	switch {
	case err != nil:
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return
	case !ok:
		p.add(Item{Kind: Note, What: src + " does not exist; nothing to convert"})
		return
	}
	conv, err := convertConfig(rt, data)
	if err != nil {
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return
	}
	// A file nagent already has is never replaced (design §4.3), each of
	// the two on its own.
	_, haveConfig, err := readFile(dst, configCap)
	if err != nil {
		p.add(Item{Kind: Skip, What: src, Why: dst + ": " + err.Error()})
		return
	}
	existingModel, haveModel, err := readFile(dstModel, configCap)
	if err != nil {
		p.add(Item{Kind: Skip, What: src, Why: dstModel + ": " + err.Error()})
		return
	}
	held := append([]string{src + " held:"}, conv.lines...)
	if haveConfig && haveModel {
		p.add(Item{Kind: Skip, What: src, Why: dst + " and " + dstModel + " exist; neither is replaced", Lines: held})
		return
	}
	cfgText, modelText, err := conv.texts(rt, p.short(src))
	if err != nil {
		p.add(Item{Kind: Skip, What: src, Why: err.Error(), Lines: conv.lines})
		return
	}
	// What is about to be written must load (design §23.9): the model
	// settings file resolves under its name, and config.toml passes the
	// system part's checks.
	check := func(cfgText, modelText string) error {
		if !haveModel {
			if err := config.CheckText(setOnly(name), dst, modelText, dstModel); err != nil {
				return err
			}
		}
		if !haveConfig {
			return config.CheckSystemText(cfgText, dst)
		}
		return nil
	}
	var said []string
	if err := check(cfgText, modelText); err != nil {
		// The older runtime may have taken the project or the model
		// from its environment, which the file then never named. With
		// only those missing, the files are written without them and the
		// list says what to write; anything else is not written
		// (pre-release review: the whole file was skipped).
		var missing []envValue
		for _, m := range envSupplied(rt, conv.doc, dst, dstModel) {
			if (m.model && !haveModel) || (!m.model && !haveConfig) {
				missing = append(missing, m)
			}
		}
		if len(missing) == 0 || !conv.loadsWith(missing, rt, p.short(src), check) {
			p.add(Item{Kind: Skip, What: src, Why: "what it converts to would not load: " + err.Error(), Lines: conv.lines})
			return
		}
		for _, m := range missing {
			said = append(said, m.say)
		}
	}
	lines := append(append([]string{}, conv.lines...), said...)
	if !haveModel {
		l := lines
		if haveConfig {
			// The second import (design §4.3, §23.9): config.toml is not
			// replaced, and the model settings file, which has a name of
			// its own, is written beside the first one.
			l = append([]string{dst + " exists and is not replaced, so the rest of " + src + " is not carried; it held:"}, lines...)
			l = append(l, fmt.Sprintf("to use these models, write set = %s in the [model] table of %s", quote(name), dst))
		}
		p.add(Item{Kind: Convert, What: src + " → " + dstModel, Lines: l,
			write: func() error { return writeNew(dstModel, []byte(modelText), 0o600, 0o755) }})
	}
	if haveConfig {
		return
	}
	l := []string{fmt.Sprintf("[model] set = %s names %s", quote(name), dstModel)}
	if haveModel {
		// A model settings file that was there before this import: not
		// replaced, and not what this conversion would have written.
		l = append(lines, fmt.Sprintf("%s exists and is not replaced: this import did not write it, and [model] set = %s names it as it is", dstModel, quote(name)))
		// The pair is the new config.toml and this file (design §23.9).
		// config.toml's own part passed `check` above, or is written with
		// a value missing that the list already names; so the file is
		// held beside a config.toml that says the name and nothing else,
		// and what is reported here is the file's fault alone.
		if err := config.CheckText(setOnly(name), dst, string(existingModel), dstModel); err != nil {
			l = append(l, "nagent does not start with it as it is: "+err.Error())
		}
	}
	p.add(Item{Kind: Convert, What: src + " → " + dst, Lines: l,
		write: func() error { return writeNew(dst, []byte(cfgText), 0o600, 0o755) }})
}

// envValue is a value the converted files need and the older runtime's
// file did not name, because the runtime took it from its environment.
type envValue struct {
	path  []string // where it goes in the converted document
	model bool     // in the model settings file; config.toml otherwise
	say   string   // what the list tells the operator
}

// envSupplied lists the required values absent from the converted
// document that the older runtime could take from a variable: the vertex
// profile's project, Cloud Logging's, which followed it, and main's model
// name. nagent reads none of them from a variable (design §23.5), so the
// list says where each is written.
func envSupplied(rt Runtime, doc map[string]any, dst, dstModel string) []envValue {
	var out []envValue
	name := rt.Profile()
	be, _ := doc["backend"].(map[string]any)[name].(map[string]any)
	main, _ := doc["model"].(map[string]any)["main"].(map[string]any)
	if rt == GemAgent && be["project"] == nil {
		out = append(out, envValue{[]string{"backend", name, "project"}, true,
			"[backend.gemini].project is not written: gem-agent's config.toml did not name it (gem-agent can take it from GEMAGENT_PROJECT or GOOGLE_CLOUD_PROJECT) — nagent starts once you write it in " + dstModel})
	}
	tl, _ := doc["telemetry"].(map[string]any)
	cl, _ := tl["cloud_logging"].(map[string]any)
	if on, _ := cl["enabled"].(bool); rt == GemAgent && on && cl["project"] == nil {
		out = append(out, envValue{[]string{"telemetry", "cloud_logging", "project"}, false,
			"[telemetry.cloud_logging].project is not written: gem-agent's Cloud Logging followed [gcp].project, which its config.toml did not name — nagent starts once you write it in " + dst})
	}
	if main["name"] == nil {
		v := "GEMAGENT_MODEL"
		if rt == Lagent {
			v = "LAGENT_MODEL"
		}
		out = append(out, envValue{[]string{"model", "main", "name"}, true,
			fmt.Sprintf("[model.main].name is not written: %s's config.toml did not name the model (it can take it from %s) — nagent starts once you write it in %s", rt, v, dstModel)})
	}
	return out
}

// loadsWith reports whether the converted files pass check once the
// given values are filled in with placeholders: that only they are
// missing. The placeholders are taken out again before anything is
// written.
func (c *conversion) loadsWith(missing []envValue, rt Runtime, src string, check func(cfg, model string) error) bool {
	for _, m := range missing {
		ensure(c.doc, m.path[:len(m.path)-1]...)[m.path[len(m.path)-1]] = "placeholder"
	}
	defer func() {
		for _, m := range missing {
			delete(ensure(c.doc, m.path[:len(m.path)-1]...), m.path[len(m.path)-1])
		}
	}()
	cfg, model, err := c.texts(rt, src)
	return err == nil && check(cfg, model) == nil
}

// planFile plans one file copied as it is. perm 0 keeps the source's.
func (p *Plan) planFile(what, src, dst string, limit int, perm os.FileMode) {
	data, ok, err := readFile(src, limit)
	switch {
	case err != nil:
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return
	case !ok:
		return
	case present(dst):
		p.add(Item{Kind: Skip, What: src, Why: dst + " exists"})
		return
	}
	if perm == 0 {
		perm = 0o644
		if info, err := os.Stat(src); err == nil {
			perm = info.Mode().Perm()
		}
	}
	p.add(Item{Kind: Copy, What: src + " → " + dst, Lines: nonEmpty(what != filepath.Base(src), what),
		write: func() error { return writeNew(dst, data, perm, 0o755) }})
}

func nonEmpty(keep bool, s string) []string {
	if !keep {
		return nil
	}
	return []string{s}
}

// planSkills copies each skill directory (gem-agent ADR-0076: copied,
// not linked). A skill reached through a link is copied from where the
// link points; a link inside a skill is not followed, and the list names
// it. A skill nagent has by that name is left alone whole.
func (p *Plan) planSkills(src, dst string) {
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return
	}
	entries, err := readDir(root, dirEntriesCap)
	if err != nil {
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		from := filepath.Join(src, e.Name())
		to := filepath.Join(dst, e.Name())
		dir, err := filepath.EvalSymlinks(from)
		if err != nil {
			p.add(Item{Kind: Skip, What: from, Why: err.Error()})
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		if present(to) {
			p.add(Item{Kind: Skip, What: from, Why: to + " exists"})
			continue
		}
		files, skipped, err := skillTree(dir)
		if err != nil {
			p.add(Item{Kind: Skip, What: from, Why: err.Error()})
			continue
		}
		var lines []string
		for _, s := range skipped {
			lines = append(lines, "not followed, a link: "+s)
		}
		p.add(Item{Kind: Copy, What: from + " → " + to, Lines: lines,
			write: func() error { return copySkill(dir, to, files) }})
	}
}

// skillFile is one file of a skill, relative to its directory.
type skillFile struct {
	rel  string
	dir  bool
	perm os.FileMode
}

// skillTree lists a skill's directories and regular files, bounded.
func skillTree(dir string) (files []skillFile, links []string, err error) {
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			files = append(files, skillFile{rel: rel, dir: true, perm: info.Mode().Perm()})
		case info.Mode().IsRegular():
			if info.Size() > skillFileCap {
				return fmt.Errorf("%s: %w (over %d bytes)", rel, errTooLarge, skillFileCap)
			}
			files = append(files, skillFile{rel: rel, perm: info.Mode().Perm()})
		default:
			links = append(links, rel)
		}
		if len(files) > skillFilesCap {
			return fmt.Errorf("more than %d files", skillFilesCap)
		}
		return nil
	})
	return files, links, err
}

// copySkill copies the listed files into a temporary directory beside
// the destination and renames it into place, so a skill is either all
// there or not there.
func copySkill(dir, dst string, files []skillFile) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".nagent-import-")
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(tmp)
		}
	}()
	for _, f := range files {
		to := filepath.Join(tmp, f.rel)
		if f.dir {
			if err := os.Mkdir(to, 0o755); err != nil {
				return err
			}
			continue
		}
		// Lstat first: readFile follows a link, and a file that became one
		// after the plan must not be followed (pre-release review).
		info, err := os.Lstat(filepath.Join(dir, f.rel))
		if err != nil {
			return err
		}
		data, ok, err := readFile(filepath.Join(dir, f.rel), skillFileCap)
		if err != nil {
			return err
		}
		if !ok || !info.Mode().IsRegular() {
			// It was a regular file when planned; a link or anything else
			// now is not followed, and not written empty either.
			return fmt.Errorf("%s changed while importing; the skill is left out", f.rel)
		}
		if err := os.WriteFile(to, data, f.perm|0o600); err != nil {
			return err
		}
	}
	if present(dst) {
		return fmt.Errorf("%s appeared while importing; left as it is", dst)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	done = true
	return nil
}

// readDir reads at most n entries, sorted by name.
func readDir(dir string, n int) ([]os.DirEntry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(n + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > n {
		return nil, fmt.Errorf("more than %d entries", n)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

// projectOf reads a per-project state directory's marker: the project
// it belongs to (gem-agent ADR-0022). "" when there is none.
func projectOf(dir string) string {
	data, ok, err := readFile(filepath.Join(dir, statedir.Marker), 64<<10)
	if err != nil || !ok {
		return ""
	}
	// A marker names an absolute, clean path; anything else (".", "..")
	// would escape to a name the destination must not take, so the
	// directory counts as naming no project (pre-release review).
	p := strings.TrimSpace(string(data))
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return ""
	}
	return p
}

// noProject is the reason a per-project directory is not copied: its
// marker is missing or names no absolute path.
const noProject = "its " + statedir.Marker + " marker is missing or names no absolute path, so it names no project"

// planProjectFiles copies files kept per project under a state root
// (the risk rules' project layer): each directory's marker names its
// project, and the destination is made with nagent's own marker.
func (p *Plan) planProjectFiles(what, src, dst string, names []string, limit int) {
	entries, err := readDir(src, dirEntriesCap)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		}
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(src, e.Name())
		project := projectOf(dir)
		for _, name := range names {
			from := filepath.Join(dir, name)
			data, ok, err := readFile(from, limit)
			if err != nil {
				p.add(Item{Kind: Skip, What: from, Why: err.Error()})
				continue
			}
			if !ok {
				continue
			}
			if project == "" {
				p.add(Item{Kind: Skip, What: from, Why: noProject})
				continue
			}
			toDir := filepath.Join(dst, statedir.EscapeProject(project))
			to := filepath.Join(toDir, name)
			if present(to) {
				p.add(Item{Kind: Skip, What: from, Why: to + " exists"})
				continue
			}
			p.add(Item{Kind: Copy, What: from + " → " + to, Lines: []string{what + " " + project},
				write: func() error {
					if err := statedir.EnsureProjectDir(toDir, project); err != nil {
						return err
					}
					return writeNew(to, data, 0o600, 0o755)
				}})
		}
	}
}

// planPolicy copies the approval policy and the trust it records
// (gem-agent ADR-0009, gem-agent ADR-0074). The pin on the older runtime's own
// project file is left out: nagent does not read that file, so it pins
// .nagent.toml in its place, and a pin it never computes would read as a
// removed file at the first start.
func (p *Plan) planPolicy(rt Runtime, src, dst string) {
	if _, ok, err := readFile(src, configCap); err != nil {
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return
	} else if !ok {
		return
	}
	if present(dst) {
		p.add(Item{Kind: Skip, What: src, Why: dst + " exists"})
		return
	}
	pf, err := config.LoadPolicyFile(src)
	if err != nil {
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return
	}
	dropped := 0
	for dir, entry := range pf.Projects {
		if _, ok := entry.Pins[rt.ProjectFile()]; ok {
			delete(entry.Pins, rt.ProjectFile())
			pf.Projects[dir] = entry
			dropped++
		}
	}
	var lines []string
	if dropped > 0 {
		lines = append(lines, fmt.Sprintf("the trust pin on %s left out in %d project(s): nagent reads .nagent.toml instead", rt.ProjectFile(), dropped))
	}
	p.add(Item{Kind: Copy, What: src + " → " + dst, Lines: lines,
		write: func() error { return savePolicy(pf, dst) }})
}

// savePolicy writes the policy with its own writer (which reads back
// what it wrote) to a temporary name, then links it into place.
func savePolicy(pf *config.PolicyFile, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(dst), ".nagent-import-policy.toml")
	_ = os.Remove(tmp)
	if err := pf.Save(tmp); err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	data, _, err := readFile(tmp, configCap)
	if err != nil {
		return err
	}
	return linkNew(tmp, dst, data, 0o600)
}

// planMemory copies the memories (gem-agent ADR-0018): the global scope
// and each project's, one item per scope with what it copied and what
// nagent already had by the same name.
func (p *Plan) planMemory(src, dst string) {
	p.planMemoryDir("memories (global)", filepath.Join(src, "global"), filepath.Join(dst, "global"), "")
	entries, err := readDir(filepath.Join(src, "projects"), dirEntriesCap)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			p.add(Item{Kind: Skip, What: filepath.Join(src, "projects"), Why: err.Error()})
		}
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(src, "projects", e.Name())
		project := projectOf(dir)
		if project == "" {
			p.add(Item{Kind: Skip, What: dir, Why: noProject})
			continue
		}
		p.planMemoryDir("memories of project "+project, dir, filepath.Join(dst, "projects", statedir.EscapeProject(project)), project)
	}
}

func (p *Plan) planMemoryDir(what, src, dst, project string) {
	entries, err := readDir(src, dirEntriesCap)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		}
		return
	}
	type mem struct {
		name string
		data []byte
	}
	var copies []mem
	var lines []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".md") {
			continue
		}
		data, ok, err := readFile(filepath.Join(src, name), memoryFileCap)
		if err != nil {
			lines = append(lines, "not copied, "+name+": "+err.Error())
			continue
		}
		if !ok {
			continue
		}
		if present(filepath.Join(dst, name)) {
			lines = append(lines, "not copied, "+name+": nagent has a memory by that name")
			continue
		}
		copies = append(copies, mem{name, data})
	}
	if len(copies) == 0 && len(lines) == 0 {
		return
	}
	kind := Copy
	if len(copies) == 0 {
		kind = Skip
	}
	it := Item{Kind: kind, What: fmt.Sprintf("%s: %d file(s) → %s", what, len(copies), dst), Lines: lines}
	if len(copies) > 0 {
		it.write = func() error {
			if project != "" {
				if err := statedir.EnsureProjectDir(dst, project); err != nil {
					return err
				}
			}
			for _, m := range copies {
				if err := writeNew(filepath.Join(dst, m.name), m.data, 0o644, 0o755); err != nil {
					return err
				}
			}
			return nil
		}
	}
	p.add(it)
}

// snapshotFiles are the persistent-file snapshot and its added-directory
// counterpart (gem-agent ADR-0074 §3/§4). Copying them keeps the first
// nagent start in a project from reporting every persistent file as new.
var snapshotFiles = []string{"persistent.json", "added-persistent.json"}

// planSnapshots copies every project's snapshots, as one item.
func (p *Plan) planSnapshots(src, dst string) {
	entries, err := readDir(src, dirEntriesCap)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			p.add(Item{Kind: Skip, What: "persistent-file snapshots in " + src, Why: err.Error()})
		}
		return
	}
	type snap struct {
		dir, project string
		files        map[string][]byte
	}
	var copies []snap
	var lines []string
	for _, e := range entries {
		// A per-project directory's name is the escaped absolute path,
		// so it starts with the escaped separator.
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "-") {
			continue
		}
		dir := filepath.Join(src, e.Name())
		s := snap{files: map[string][]byte{}}
		for _, name := range snapshotFiles {
			data, ok, err := readFile(filepath.Join(dir, name), 8<<20)
			switch {
			case err != nil:
				lines = append(lines, "not copied, "+filepath.Join(e.Name(), name)+": "+err.Error())
			case ok:
				s.files[name] = data
			}
		}
		if len(s.files) == 0 {
			continue
		}
		s.project = projectOf(dir)
		if s.project == "" {
			lines = append(lines, "not copied, "+e.Name()+": "+noProject)
			continue
		}
		s.dir = filepath.Join(dst, statedir.EscapeProject(s.project))
		for name := range s.files {
			if present(filepath.Join(s.dir, name)) {
				delete(s.files, name)
			}
		}
		if len(s.files) == 0 {
			lines = append(lines, "not copied, "+s.project+": nagent has its snapshot")
			continue
		}
		copies = append(copies, s)
	}
	if len(copies) == 0 && len(lines) == 0 {
		return
	}
	kind := Copy
	if len(copies) == 0 {
		kind = Skip
	}
	it := Item{Kind: kind, What: fmt.Sprintf("persistent-file snapshots: %d project(s) → %s", len(copies), dst), Lines: lines}
	if len(copies) > 0 {
		it.write = func() error {
			for _, s := range copies {
				if err := statedir.EnsureProjectDir(s.dir, s.project); err != nil {
					return err
				}
				for name, data := range s.files {
					if err := writeNew(filepath.Join(s.dir, name), data, 0o600, 0o755); err != nil {
						return err
					}
				}
			}
			return nil
		}
	}
	p.add(it)
}
