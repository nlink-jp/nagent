package migrate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/config"
)

// lineEnding is how most of text's lines end: CRLF where more of them
// end with it than without, LF otherwise. One CRLF line in an LF file
// does not make the file a CRLF one.
func lineEnding(text string) string {
	if crlf := strings.Count(text, "\r\n"); crlf*2 > strings.Count(text, "\n") {
		return "\r\n"
	}
	return "\n"
}

// ErrNothingToMove is a configuration file with no model settings in it:
// one already moved, or one that never held any (design §23.10, step 1).
var ErrNothingToMove = errors.New("nothing to move")

// BackupSuffix is what the copy of the configuration file as it was is
// named by, after the file's own name.
const BackupSuffix = ".before-migrate"

// maxFileBytes bounds the files read: a configuration file is a few
// kilobytes, and the model settings files are cut from one.
const maxFileBytes = 1 << 20

// googleEnv are the two variables the Vertex AI SDK and gcloud share.
// nagent read them to complete main's profile and reads them no more
// (design §23.5), so a shell that sets one ran its sessions on other
// values than the file's. They are named here to say so and for nothing
// else: only whether one is set is asked, never its value.
var googleEnv = []string{"GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION"}

// File is a model settings file a migration writes.
type File struct {
	// Name is the name [model].set, or a runbook's model_set, calls it by.
	Name string
	Path string
	Text string
	// Tables are the headers of the tables in it, in order.
	Tables []string
	// From is the set it was, "[models.<name>]"; "" for the file
	// config.toml names.
	From string
	// Present says the file is already there with exactly this text, so
	// it is not written.
	Present bool
}

// Removed is a table that leaves config.toml.
type Removed struct {
	Header string
	Line   int
}

// Plan is a migration worked out and checked: what Apply writes, and
// nothing in it is in doubt (design §23.10, steps 1 to 5).
type Plan struct {
	// ConfigPath is the configuration file as it was named.
	ConfigPath string
	// Target is the file that is replaced: ConfigPath, or where it leads
	// when it is a link.
	Target string
	// Set is the name config.toml gives its model settings file.
	Set string
	// Files are the model settings files: the one Set names, then one a
	// set, sorted.
	Files []File
	// Old and New are config.toml before and after.
	Old, New string
	// Inserted is the text put where the first table left.
	Inserted string
	// Removed are the tables that leave, in the file's order.
	Removed []Removed
	// CloudLoggingProject is the project written under
	// [telemetry.cloud_logging], which named none; "" when nothing is.
	CloudLoggingProject string
	// Backup is where the file as it was is kept, and BackupPresent says
	// it is already there with exactly that text.
	Backup        string
	BackupPresent bool
	// EnvSet are the names of googleEnv that are set.
	EnvSet []string

	mode os.FileMode
	// nl ends the lines this command writes itself: the file's own line
	// ending, so a file written with CRLF is not left with both.
	nl string
	// added are the spans of New that are not in the old text: [model]
	// and the project line, as offsets in New, in order.
	added [][2]int
}

// Build works out the migration of the configuration file at configPath
// (design §23.10, steps 1 to 5). set names the model settings file
// config.toml will name; "" takes the name of the profile main resolves
// to. Nothing is written. A file with nothing to move is
// ErrNothingToMove; any other error says why nothing can be written.
func Build(configPath, set string, getenv func(string) string) (*Plan, error) {
	// The file that is replaced is the one named, or, when that is a
	// link, the file it leads to: the link stays. A link on the way to
	// the file's directory changes nothing — the name is replaced where
	// it is.
	target := configPath
	li, err := os.Lstat(configPath)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%s does not exist: there is no configuration file to migrate", configPath)
	}
	if err == nil && li.Mode()&os.ModeSymlink != 0 {
		target, err = filepath.EvalSymlinks(configPath)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configPath, err)
	}
	fi, err := os.Stat(target)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configPath, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", configPath)
	}
	text, err := readText(target)
	if err != nil {
		return nil, err
	}
	p := &Plan{ConfigPath: configPath, Target: target, Old: text, mode: fi.Mode().Perm(), nl: lineEnding(text)}

	// Step 1: is there anything of the old shape?
	whole, err := decode(text)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", configPath, err)
	}
	if !hasOldShape(whole) {
		return nil, ErrNothingToMove
	}

	// Step 2: what the file means now.
	old, err := config.ResolveOldShape(text, configPath)
	if err != nil {
		return nil, fmt.Errorf("%w\nthe model settings of this file do not resolve as they are written, so there is nothing to hold the new files to: write what is missing in %s and run `nagent migrate` again", err, configPath)
	}

	// Step 3: the file as blocks of text.
	doc, err := splitFile(text)
	if err != nil {
		return nil, byHand(configPath, err)
	}
	if err := doc.Check(text); err != nil {
		return nil, byHand(configPath, err)
	}

	// Step 4: what is written.
	if p.Set = set; p.Set == "" {
		p.Set = old.Main.Main.Profile.Name
		if err := config.CheckModelSetName(p.Set); err != nil {
			return nil, fmt.Errorf("main's profile is named %q, and the model settings file would take that name: %w — name the file with --set <name>", p.Set, err)
		}
	} else if err := config.CheckModelSetName(p.Set); err != nil {
		return nil, fmt.Errorf("--set: %w", err)
	}
	if _, clash := old.Sets[p.Set]; clash {
		return nil, fmt.Errorf("the model settings file %s names and the set [models.%s] would both be written to %s — name the first with --set <name>", filepath.Base(configPath), p.Set, config.ModelSetPath(configPath, p.Set))
	}
	if err := p.assemble(doc, old); err != nil {
		return nil, err
	}

	// Step 5: hold what is written to what the file meant.
	if err := p.verify(doc, old); err != nil {
		return nil, err
	}
	for _, name := range googleEnv {
		if getenv(name) != "" {
			p.EnvSet = append(p.EnvSet, name)
		}
	}
	return p, nil
}

// splitFile is Split; a test replaces it with a splitter that is wrong,
// to hold that such a one writes nothing.
var splitFile = Split

// byHand is an error for a file written in a way that cannot be moved as
// text.
func byHand(configPath string, err error) error {
	return fmt.Errorf("%s: %w\nnothing was written: move the model settings of this file by hand — the tables [backend.<name>] and [model.<use>] to a file models/<name>.toml beside it, and [model] set = \"<name>\" in their place (the manual's migration guide shows the two files)", configPath, err)
}

// hasOldShape reports whether doc, a config.toml, holds model settings:
// a backend, a named set, or one of the four uses.
func hasOldShape(doc map[string]any) bool {
	if _, ok := doc["backend"]; ok {
		return true
	}
	if _, ok := doc["models"]; ok {
		return true
	}
	if m, ok := doc["model"].(map[string]any); ok {
		for use := range uses {
			if _, ok := m[use]; ok {
				return true
			}
		}
	}
	return false
}

// assemble builds the texts (design §23.10, step 4).
func (p *Plan) assemble(doc *Doc, old *config.OldShape) error {
	backends := map[string][]Segment{}
	sets := map[string][]Segment{}
	var main []Segment
	for _, s := range doc.Moved() {
		p.Removed = append(p.Removed, Removed{Header: s.Header(), Line: s.Line})
		switch s.Path[0] {
		case "backend":
			backends[s.Path[1]] = append(backends[s.Path[1]], s)
			main = append(main, s)
		case "model":
			main = append(main, s)
		case "models":
			sets[s.Path[1]] = append(sets[s.Path[1]], s)
		}
	}
	p.Files = append(p.Files, newFile(p.ConfigPath, p.Set, "", main, p.nl))

	for _, set := range old.SetNames() {
		if len(sets[set]) == 0 {
			return byHand(p.ConfigPath, fmt.Errorf("the set [models.%s] is not written as tables headed [models.%s.<use>]", set, set))
		}
		// The profiles the set's uses resolve to, in the file's order.
		var used []string
		for _, u := range old.Sets[set].Uses() {
			if !slices.Contains(used, u.Profile.Name) {
				used = append(used, u.Profile.Name)
			}
		}
		var segs []Segment
		for _, s := range doc.Moved() {
			if s.Path[0] == "backend" && slices.Contains(used, s.Path[1]) {
				segs = append(segs, s)
			}
		}
		for _, s := range sets[set] {
			segs = append(segs, asModel(s))
		}
		p.Files = append(p.Files, newFile(p.ConfigPath, set, "[models."+set+"]", segs, p.nl))
	}

	// config.toml: what stays, with [model] where the first table left
	// and the Cloud Logging project under its table's header.
	p.CloudLoggingProject = old.CloudLoggingProject
	var b strings.Builder
	placed, wrote := false, p.CloudLoggingProject == ""
	for i, s := range doc.Segments {
		switch {
		case s.Move && !placed:
			placed = true
			p.Inserted = insertion(b.String(), nextKept(doc.Segments[i+1:]), p.Set, p.nl)
			p.added = append(p.added, [2]int{b.Len(), b.Len() + len(p.Inserted)})
			b.WriteString(p.Inserted)
		case s.Move:
		case !wrote && s.Kind == Table && slices.Equal(s.Path, []string{"telemetry", "cloud_logging"}):
			line, err := projectLine(p.CloudLoggingProject, p.nl)
			if err != nil {
				return err
			}
			wrote = true
			h := headerIndex(s)
			b.WriteString(strings.Join(s.Lines[:h+1], ""))
			at := b.Len()
			if !strings.HasSuffix(s.Lines[h], "\n") {
				b.WriteString(p.nl)
			}
			b.WriteString(line)
			p.added = append(p.added, [2]int{at, b.Len()})
			b.WriteString(strings.Join(s.Lines[h+1:], ""))
		default:
			b.WriteString(s.Text())
		}
	}
	if !wrote {
		return fmt.Errorf("%s: [telemetry.cloud_logging] is enabled and names no project. nagent took it from the profiles, and now writes to the project the table names (design §23.6); the table is not written under a [telemetry.cloud_logging] header here, so the line cannot be added for you\nnothing was written: write `project` in that table and run `nagent migrate` again", p.ConfigPath)
	}
	p.New = b.String()
	p.Backup = p.ConfigPath + BackupSuffix
	return nil
}

// newFile is the model settings file name of the configuration file at
// configPath, made of segs as they are written; nl ends a line this
// command has to end itself.
func newFile(configPath, name, from string, segs []Segment, nl string) File {
	f := File{Name: name, Path: config.ModelSetPath(configPath, name), From: from}
	var b strings.Builder
	for _, s := range segs {
		f.Tables = append(f.Tables, s.Header())
		t := s.Text()
		b.WriteString(t)
		// Only the file's last line can be without its newline, and the
		// table it ends may be followed by another here.
		if !strings.HasSuffix(t, "\n") {
			b.WriteString(nl)
		}
	}
	// A table brings the blank lines above it; the first has nothing to
	// be set apart from.
	f.Text = strings.TrimLeft(b.String(), "\r\n")
	return f
}

// asModel is s, a table of a named set, as the table of a model settings
// file of its own: [models.<set>.<use>] becomes [model.<use>], and
// nothing else changes.
func asModel(s Segment) Segment {
	h := headerIndex(s)
	out := s
	out.Lines = slices.Clone(s.Lines)
	out.Lines[h] = strings.Replace(s.Lines[h], "[models."+s.Path[1]+".", "[model.", 1)
	out.Path = []string{"model", s.Path[2]}
	return out
}

// headerIndex is where s's header line is among its lines: the first
// that is neither blank nor a comment.
func headerIndex(s Segment) int {
	for i, line := range s.Lines {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			return i
		}
	}
	return 0
}

// nextKept is the text of the first of segs that stays.
func nextKept(segs []Segment) string {
	for _, s := range segs {
		if !s.Move {
			return s.Text()
		}
	}
	return ""
}

// insertion is the [model] table that names the model settings file,
// set apart by a blank line from what is before it and what follows. nl
// ends each line written.
func insertion(before, after, set, nl string) string {
	var b strings.Builder
	if before != "" && !strings.HasSuffix(before, "\n") {
		b.WriteString(nl)
	}
	if before != "" && !endsWithBlankLine(before) {
		b.WriteString(nl)
	}
	fmt.Fprintf(&b, "[model]%sset = %q%s", nl, set, nl)
	if after != "" && strings.TrimSpace(strings.SplitN(after, "\n", 2)[0]) != "" {
		b.WriteString(nl)
	}
	return b.String()
}

// endsWithBlankLine reports whether text ends with an empty line: the
// line ending twice, LF or CRLF. A last line left without its ending is
// not one.
func endsWithBlankLine(text string) bool {
	last := strings.TrimSuffix(strings.TrimSuffix(text, "\n"), "\r")
	return strings.HasSuffix(last, "\n")
}

// plainProject is a project a line can be written for without a rule of
// quoting to get wrong: what a GCP project ID is made of.
var plainProject = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

// projectLine is the line that names the Cloud Logging project.
func projectLine(project, nl string) (string, error) {
	if !plainProject.MatchString(project) {
		return "", fmt.Errorf("the project Cloud Logging wrote to holds characters this command does not write for you\nnothing was written: write [telemetry.cloud_logging].project and run `nagent migrate` again")
	}
	return fmt.Sprintf("project = %q%s", project, nl), nil
}

// verify holds the texts to what the file meant (design §23.10, step 5).
// Each failure says that nothing was written.
func (p *Plan) verify(doc *Doc, old *config.OldShape) error {
	stop := func(format string, a ...any) error {
		return fmt.Errorf("%s: "+format+"\nnothing was written: this is a fault of `nagent migrate`, not of the file — move the model settings by hand (the manual's migration guide shows the two files) and report it", append([]any{p.ConfigPath}, a...)...)
	}

	// The two files load together, and main resolves as it did.
	main := p.Files[0]
	if err := config.CheckText(p.New, p.ConfigPath, main.Text, main.Path); err != nil {
		var unmoved string
		if kept, derr := decode(doc.Kept()); derr == nil && hasOldShape(kept) {
			unmoved = " (model settings are written in it outside the tables [backend.<name>], [model.<use>] and [models.<set>.<use>] — as dotted keys or an inline table — and those are not moved)"
		}
		return fmt.Errorf("%s: the files this would write do not load together%s: %w\nnothing was written: move the model settings of this file by hand (the manual's migration guide shows the two files)", p.ConfigPath, unmoved, err)
	}
	got, err := config.ResolveModelText(main.Text, main.Path, main.Name)
	if err != nil {
		return stop("%v", err)
	}
	if d := differing(old.Main, got); len(d) > 0 {
		return stop("%s would not resolve %s as [model.*] does now", main.Path, strings.Join(d, ", "))
	}
	// Each set's file resolves as the set did.
	for _, f := range p.Files[1:] {
		got, err := config.ResolveModelText(f.Text, f.Path, f.Name)
		if err != nil {
			return stop("%v", err)
		}
		if d := differing(old.Sets[f.Name], got); len(d) > 0 {
			return stop("%s would not resolve %s as %s does now", f.Path, strings.Join(d, ", "), f.From)
		}
	}

	// config.toml is what stayed, and [model].set and the project. The
	// file is named as the operator named it: it may be another
	// configuration file (`--config local.toml`).
	name := filepath.Base(p.ConfigPath)
	now, err := decode(p.New)
	if err != nil {
		return stop("the new %s does not parse: %v", name, err)
	}
	if v, _ := lookup(now, []string{"model", "set"}); v != p.Set {
		return stop("the new %s does not name %q", name, p.Set)
	}
	remove(now, []string{"model", "set"})
	if p.CloudLoggingProject != "" {
		path := []string{"telemetry", "cloud_logging", "project"}
		if v, _ := lookup(now, path); v != p.CloudLoggingProject {
			return stop("the new %s does not name the Cloud Logging project", name)
		}
		deleteKey(now, path)
	}
	kept, err := decode(doc.Kept())
	if err != nil {
		return stop("what stays does not parse: %v", err)
	}
	if !reflect.DeepEqual(now, kept) {
		return stop("the new %s is not what stayed with [model].set added", name)
	}
	// And as text: without what was added, it is what stayed, to the byte.
	plain := p.New
	for i := len(p.added) - 1; i >= 0; i-- {
		plain = plain[:p.added[i][0]] + plain[p.added[i][1]:]
	}
	if plain != doc.Kept() {
		return stop("the text that stays in %s changed", name)
	}

	// A file already there is left alone, and must be this one.
	for i := range p.Files {
		f := &p.Files[i]
		same, there, err := sameFile(f.Path, f.Text)
		switch {
		case err != nil:
			return fmt.Errorf("%w\nnothing was written", err)
		case there && !same && i == 0:
			return fmt.Errorf("%s is already there and is not what this would write\nnothing was written: name the model settings file with --set <name>, or move that file away", f.Path)
		case there && !same:
			return fmt.Errorf("%s is already there and is not what this would write for the set %s\nnothing was written: move that file away, or rename the set in %s and in the runbooks that name it", f.Path, f.From, p.ConfigPath)
		}
		f.Present = there
	}
	same, there, err := sameFile(p.Backup, p.Old)
	switch {
	case err != nil:
		return fmt.Errorf("%w\nnothing was written", err)
	case there && !same:
		return fmt.Errorf("%s is already there and is not a copy of %s as it is now\nnothing was written: it is the copy an earlier run kept — move it away and run `nagent migrate` again", p.Backup, p.ConfigPath)
	}
	p.BackupPresent = there
	return nil
}

// differing names the uses a and b do not resolve alike: the profile and
// every field of it, the model, the thinking level and the window. Names
// only — a profile holds a key.
func differing(a, b backend.Assignment) []string {
	var out []string
	au, bu := a.Uses(), b.Uses()
	for i := range au {
		if !reflect.DeepEqual(au[i], bu[i]) {
			out = append(out, string(au[i].Purpose))
		}
	}
	return out
}

// deleteKey takes the key at path out of doc, leaving the tables above
// it.
func deleteKey(doc map[string]any, path []string) {
	for _, k := range path[:len(path)-1] {
		sub, ok := doc[k].(map[string]any)
		if !ok {
			return
		}
		doc = sub
	}
	delete(doc, path[len(path)-1])
}

// readText reads the file at path, which must be within maxFileBytes.
func readText(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	data, more, err := bounded.ReadAll(f, maxFileBytes)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if more {
		return "", fmt.Errorf("%s is larger than %d bytes: not a configuration file this command reads", path, maxFileBytes)
	}
	return string(data), nil
}

// sameFile reports whether path is there, and holds exactly text.
func sameFile(path, text string) (same, there bool, err error) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return false, false, nil
	}
	got, err := readText(path)
	if err != nil {
		return false, true, err
	}
	return got == text, true, nil
}

// Render writes what the migration does (design §23.10, step 6). show is
// how a path is written.
func (p *Plan) Render(w io.Writer, show func(string) string) {
	fmt.Fprintf(w, "nagent migrate: %s\n\n", show(p.ConfigPath))
	for _, f := range p.Files {
		verb := "write  "
		if f.Present {
			verb = "keep   "
		}
		fmt.Fprintf(w, "  %s %s\n", verb, show(f.Path))
		what := "the model settings file " + filepath.Base(p.ConfigPath) + " names"
		if f.From != "" {
			what = "the set " + f.From + ", for a runbook's model_set = \"" + f.Name + "\""
		}
		fmt.Fprintf(w, "            %s\n", what)
		fmt.Fprintf(w, "            %s\n", strings.Join(f.Tables, " "))
		if f.Present {
			fmt.Fprintf(w, "            already there with exactly this text\n")
		}
	}
	verb := "copy   "
	if p.BackupPresent {
		verb = "keep   "
	}
	fmt.Fprintf(w, "  %s %s\n            %s as it is now\n", verb, show(p.Backup), filepath.Base(p.ConfigPath))
	fmt.Fprintf(w, "  rewrite %s\n", show(p.Target))
	if p.Target != p.ConfigPath {
		fmt.Fprintf(w, "            %s is a link to it, and stays one\n", show(p.ConfigPath))
	}
	fmt.Fprintf(w, "            adds     [model] set = %q\n", p.Set)
	if p.CloudLoggingProject != "" {
		fmt.Fprintf(w, "            adds     project = %q under [telemetry.cloud_logging]: Cloud Logging wrote there, taking it from the profiles, and now takes it from this line alone\n", p.CloudLoggingProject)
	}
	for _, r := range p.Removed {
		fmt.Fprintf(w, "            removes  %s (line %d)\n", r.Header, r.Line)
	}
	fmt.Fprintf(w, "            every other line stays as it is\n\n")
	fmt.Fprintf(w, "Checked: the new files load, and each use resolves to the same backend, model, thinking level and context window as %s gives it now", filepath.Base(p.ConfigPath))
	if len(p.Files) > 1 {
		fmt.Fprintf(w, " — for each set too")
	}
	fmt.Fprintf(w, ". Approved runbook entries keep their fingerprints.\n")
	for _, name := range p.EnvSet {
		fmt.Fprintf(w, "\nNote: %s is set in this shell. A session started from it has been using the variable's value for main's backend, and for the Cloud Logging project that followed from it; nagent no longer reads the variable, so from now on such a session uses what the files say. The files are written from %s alone.\n", name, filepath.Base(p.ConfigPath))
	}
}

// Writes is how many files Apply writes.
func (p *Plan) Writes() int {
	n := 1
	for _, f := range p.Files {
		if !f.Present {
			n++
		}
	}
	if !p.BackupPresent {
		n++
	}
	return n
}

// Apply writes the migration (design §23.10, step 7): the model settings
// files, the copy of the configuration file as it was, and last the new
// configuration file in the old one's place. A file that is already
// there is never replaced, the configuration file excepted; a run that
// stops part way is finished by running again.
func (p *Plan) Apply() error {
	if got, err := readText(p.Target); err != nil {
		return err
	} else if got != p.Old {
		return fmt.Errorf("%s changed while this was being worked out: nothing was written — run `nagent migrate` again", p.ConfigPath)
	}
	dir := config.ModelsDir(p.ConfigPath)
	dirMode := os.FileMode(0o700)
	if fi, err := os.Stat(filepath.Dir(p.ConfigPath)); err == nil {
		dirMode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	for _, f := range p.Files {
		if f.Present {
			continue
		}
		if err := writeNew(f.Path, f.Text, p.mode); err != nil {
			return err
		}
	}
	if !p.BackupPresent {
		if err := writeNew(p.Backup, p.Old, p.mode); err != nil {
			return err
		}
	}
	return replace(p.Target, p.New, p.mode)
}

// linkFile is os.Link; a test replaces it to stand for a file system
// without hard links.
var linkFile = os.Link

// writeText writes text to an open file; a test replaces it to stand
// for a write that fails part way (a full disk).
var writeText = func(f *os.File, text string) error {
	_, err := f.WriteString(text)
	return err
}

// writeNew writes text to path, which must not be there: a file that
// appeared since the plan was made is left as it is. A hard link fails
// where a rename would replace; on a file system with no hard links
// (exFAT, some network shares) an exclusive create fails the same way,
// as the importer's does. That second way is not all or nothing: the
// name is there before its text is, so a run killed between the two
// leaves a part of the file. The next run does not write over it — it
// stops and says the file there is not what it would write — and the
// operator removes it; config.toml has not been replaced by then.
func writeNew(path, text string, mode os.FileMode) error {
	tmp, err := writeTemp(path, text, mode)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	linkErr := linkFile(tmp, path)
	if linkErr == nil {
		return nil
	}
	if errors.Is(linkErr, fs.ErrExist) {
		return fmt.Errorf("write %s: %w", path, linkErr)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("write %s: %w", path, err)
	} else if err != nil {
		return fmt.Errorf("write %s: %w (and without a hard link: %v)", path, linkErr, err)
	}
	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(path)
		return fmt.Errorf("write %s: %w", path, err)
	}
	// A write that fails takes the name back, so the next run can
	// write it: a part left here would be refused as a file that is
	// not what this would write.
	if err := writeText(f, text); err != nil {
		return fail(err)
	}
	if err := f.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// replace puts text in path's place in one step.
func replace(path, text string, mode os.FileMode) error {
	tmp, err := writeTemp(path, text, mode)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// writeTemp writes text to a new file beside path and returns its name.
func writeTemp(path, text string, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".migrate-*")
	if err != nil {
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	name := f.Name()
	fail := func(err error) (string, error) {
		_ = f.Close()
		_ = os.Remove(name)
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := f.WriteString(text); err != nil {
		return fail(err)
	}
	if err := f.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return name, nil
}
