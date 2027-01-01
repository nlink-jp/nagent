package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/toml"
)

// A model settings file is models/<name>.toml beside the configuration
// file (design §23.2). It holds the backends and the four uses, and
// nothing else: which models are used and where the data is sent. It is
// complete in itself, so reading one file says every destination.

// ModelsDirName is the directory the model settings files are in.
const ModelsDirName = "models"

// modelSetName is what a model settings file's name may be (design §23.2).
var modelSetName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// DefaultModelSet is the reserved name a runbook or a perspective writes
// for the file [model].set names (design §23.4). No file has it.
const DefaultModelSet = "default"

// ModelsDir is where the model settings files of the configuration file at
// configPath are: models/ in its directory. Like the policy file's place,
// it follows the path as named, links unresolved.
func ModelsDir(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), ModelsDirName)
}

// ModelSetPath is the model settings file name names for the configuration
// file at configPath.
func ModelSetPath(configPath, name string) string {
	return filepath.Join(ModelsDir(configPath), name+".toml")
}

// ModelSetSource is what Sources says of a key written in the model
// settings file name names.
func ModelSetSource(name string) string { return ModelsDirName + "/" + name + ".toml" }

// ModelSetNames are the names of the model settings files of the
// configuration file at configPath, sorted: the <name>.toml directly in
// its models/ whose name is one a file may have. default.toml is not
// one, and a directory that is not there has none.
func ModelSetNames(configPath string) []string {
	names, _, _ := listModelSets(ModelsDir(configPath))
	return names
}

// maxModelSetEntries bounds the listing of models/: the names past it are
// not listed, though a file there is still read when it is named.
const maxModelSetEntries = 4096

// listModelSets is ModelSetNames for dir, the <name>.toml there whose name
// is not one a file may have (without the hidden ones), and whether a
// default.toml is there, which is never read.
func listModelSets(dir string) (names, misnamed []string, reserved bool) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, nil, false
	}
	defer func() { _ = d.Close() }()
	entries, _, err := bounded.ReadDir(d, maxModelSetEntries)
	if err != nil {
		return nil, nil, false
	}
	for _, e := range entries {
		n, ok := strings.CutSuffix(e.Name(), ".toml")
		switch {
		case !ok || e.IsDir() || !leadsToAFile(dir, e):
		case n == DefaultModelSet:
			reserved = true
		case modelSetName.MatchString(n):
			names = append(names, n)
		case !strings.HasPrefix(n, ".") && n != "":
			misnamed = append(misnamed, n)
		}
	}
	sort.Strings(names)
	sort.Strings(misnamed)
	return names, misnamed, reserved
}

// leadsToAFile reports whether e, an entry of dir, is a file, or a link
// that leads to one. A link is followed when the file is read (design
// §23.7); one that leads nowhere, or to a directory, is not a model
// settings file to list — "x does not exist (there now: x)" said both.
func leadsToAFile(dir string, e os.DirEntry) bool {
	if e.Type()&os.ModeSymlink == 0 {
		return true
	}
	fi, err := os.Stat(filepath.Join(dir, e.Name()))
	return err == nil && fi.Mode().IsRegular()
}

// there is what an error says is in dir.
func there(dir string, names, misnamed []string, reserved bool) string {
	var b strings.Builder
	switch {
	case len(names) > 0:
		fmt.Fprintf(&b, "in %s now: %s", dir, strings.Join(names, ", "))
	case len(misnamed) > 0:
		fmt.Fprintf(&b, "no file in %s has a usable name", dir)
	default:
		fmt.Fprintf(&b, "no model settings file is in %s yet: write one there (examples are in examples/models/ of nagent's repository and in the manual's chapter on models)", dir)
	}
	b.WriteString(misnamedNote(misnamed, names))
	if reserved {
		fmt.Fprintf(&b, "; %s is there and is not read, %q being reserved", filepath.Join(dir, DefaultModelSet+".toml"), DefaultModelSet)
	}
	return b.String()
}

// NoModelSetError is a name with no model settings file.
type NoModelSetError struct {
	Name     string
	Dir      string
	Names    []string // the names that are there
	Misnamed []string // the files there whose names cannot be written in set
	Reserved bool     // a default.toml is there
}

func (e *NoModelSetError) Error() string {
	return fmt.Sprintf("there is no model settings file %q: %s does not exist (%s)", e.Name, filepath.Join(e.Dir, e.Name+".toml"), there(e.Dir, e.Names, e.Misnamed, e.Reserved))
}

// checkSet holds [model].set to what it must be (design §23.3, step 4): a
// name, and one a file may have. It does not look for the file, and no
// other file is used in its place.
func (c *Config) checkSet() error {
	name := c.Model.Set
	switch {
	case name == "":
		dir := ModelsDir(c.path)
		names, misnamed, reserved := listModelSets(dir)
		what := fmt.Sprintf("%s names no model settings file: write [model] set = \"<name>\" in it", c.path)
		if c.missing {
			what = fmt.Sprintf("%s does not exist, so nothing names a model settings file: create it with [model] set = \"<name>\"", c.path)
		}
		return fmt.Errorf("%s, for the file %s (%s)", what, filepath.Join(dir, "<name>.toml"), there(dir, names, misnamed, reserved))
	case name == DefaultModelSet:
		return fmt.Errorf("[model].set = %q in %s: %q is reserved — a runbook writes it for the file named here — and cannot name a model settings file", name, c.path, DefaultModelSet)
	case !modelSetName.MatchString(name):
		dir := ModelsDir(c.path)
		names, misnamed, reserved := listModelSets(dir)
		return fmt.Errorf("[model].set = %q in %s: %s; set and the file's name must be the same (%s)", name, c.path, modelSetNameFault(name), there(dir, names, misnamed, reserved))
	}
	return nil
}

// modelDoc is what a model settings file may hold.
type modelDoc struct {
	Backend map[string]BackendConfig `toml:"backend"`
	Model   ModelConfig              `toml:"model"`
}

// modelFile is a model settings file being read: its tables, and where
// each value came from.
type modelFile struct {
	modelDoc
	name    string
	path    string
	sources map[string]string
}

func (m *modelFile) note(key, source string) { m.sources[key] = source }

func (m *modelFile) source(key string) string {
	if s, ok := m.sources[key]; ok {
		return s
	}
	return FromDefault
}

// backendFields are the keys a [backend.<name>] table may set, for
// provenance and for the per-kind check.
var backendFields = []string{"kind", "project", "location", "safety", "bucket", "provider", "base_url", "api_key", "api_key_file", "trace"}

// modelKeys are the keys of the uses /settings displays with provenance.
var modelKeys = []string{
	"model.main.backend", "model.main.name", "model.main.thinking", "model.main.context_window",
	"model.risk.backend", "model.risk.name", "model.risk.thinking",
	"model.summary.backend", "model.summary.name", "model.summary.thinking",
	"model.librarian.backend", "model.librarian.name", "model.librarian.thinking",
}

// readModelFile reads the model settings file name names for the
// configuration file at configPath, strictly, and fills its profiles'
// defaults (design §23.3, steps 5 and 6). A file that is not there is a
// *NoModelSetError; nothing is read in its place. The file is read as
// config.toml is (design §23.7): through its path as named, a link
// followed.
func readModelFile(configPath, name string) (*modelFile, error) {
	path := ModelSetPath(configPath, name)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		dir := ModelsDir(configPath)
		names, misnamed, reserved := listModelSets(dir)
		return nil, &NoModelSetError{Name: name, Dir: dir, Names: names, Misnamed: misnamed, Reserved: reserved}
	} else if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	m := &modelFile{name: name, path: path, sources: map[string]string{}}
	md, err := toml.DecodeFile(path, &m.modelDoc)
	return m, m.decoded(md, err)
}

// decodeModelText is readModelFile for a text: path is what the errors
// call it.
func decodeModelText(text, path, name string) (*modelFile, error) {
	m := &modelFile{name: name, path: path, sources: map[string]string{}}
	md, err := toml.Decode(text, &m.modelDoc)
	return m, m.decoded(md, err)
}

// decoded takes a decode of the file's tables: its faults as errors
// naming the file, where each value came from, and the profiles'
// defaults.
func (m *modelFile) decoded(md toml.MetaData, err error) error {
	path, name := m.path, m.name
	var unknown *toml.UnknownKeysError
	var syntax *toml.ParseError
	if errors.As(err, &syntax) {
		// The decoder repeats up to 40 characters of a value it cannot
		// read as a number or a date. In this file that can be a key
		// written without its quotes, and this error is shown where a
		// model reads it (the runbook desk's list, a runbook's notes): the
		// place is given, and what is written there is not (measured:
		// `api_key = 9…` came back whole in "invalid number").
		return fmt.Errorf("parse %s: line %d, column %d is not valid TOML (what is written there is not repeated here, since this file may hold a key)", path, syntax.Line, syntax.Column)
	}
	if err != nil && !errors.As(err, &unknown) {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if unknown != nil {
		keys := make([]string, len(unknown.Keys))
		hint := ""
		for i, k := range unknown.Keys {
			keys[i] = k.String()
			if keys[i] == "model.set" {
				hint = " — `set` is config.toml's key: it names this file, and is not written in it"
			}
		}
		return fmt.Errorf("unknown key(s) in %s: %s (a model settings file takes the tables [backend.<name>] and [model.<use>] only)%s", path, strings.Join(keys, ", "), hint)
	}
	m.noteWritten(md, ModelSetSource(name))
	m.applyProfileDefaults()
	return nil
}

// noteWritten records from as the source of each key of the uses and of
// the profiles that md says is written.
func (m *modelFile) noteWritten(md toml.MetaData, from string) {
	for _, key := range modelKeys {
		if md.IsDefined(strings.Split(key, ".")...) {
			m.note(key, from)
		}
	}
	for profile := range m.Backend {
		for _, field := range backendFields {
			if md.IsDefined("backend", profile, field) {
				m.note("backend."+profile+"."+field, from)
			}
		}
	}
}

// applyProfileDefaults fills each profile's defaults by kind. "global":
// Vertex AI serves the Gemini 3 and 4 families from the global endpoint
// and the "us" / "eu" multi-regions; single regions such as us-central1
// 404 them (measured 2026-08 with gemini-3-flash-preview and
// gemini-3.7-flash, re-measured 2026-09-04 with gemini-3.8-flash).
// Gemini 2.5 users set a regional location. An explicit empty value is
// left empty and refused by validateProfiles, so it does not read as the
// default.
func (m *modelFile) applyProfileDefaults() {
	for name, b := range m.Backend {
		if b.Kind == string(backend.Vertex) {
			if m.source("backend."+name+".location") == FromDefault && b.Location == "" {
				b.Location = "global"
			}
			if m.source("backend."+name+".safety") == FromDefault && b.Safety == "" {
				b.Safety = "default"
			}
		}
		// lagent's [llm] defaults, now per profile (lagent 8c9ad65
		// internal/config/config.go:436): LM Studio on its own port.
		if b.Kind == string(backend.OpenAI) {
			if m.source("backend."+name+".provider") == FromDefault && b.Provider == "" {
				b.Provider = "lmstudio"
			}
			if m.source("backend."+name+".base_url") == FromDefault && b.BaseURL == "" {
				b.BaseURL = "http://localhost:1234/v1"
			}
		}
		m.Backend[name] = b
	}
}

// profiles converts the tables for internal/backend.
func (m *modelFile) profiles() map[string]backend.Profile {
	out := map[string]backend.Profile{}
	for name, b := range m.Backend {
		out[name] = backend.Profile{
			Name: name, Kind: backend.Kind(b.Kind),
			Project: b.Project, Location: b.Location, Safety: b.Safety, Bucket: b.Bucket,
			Provider: b.Provider, BaseURL: b.BaseURL, APIKey: b.APIKey, Trace: b.Trace,
		}
	}
	return out
}

// validateProfiles checks each [backend.<name>] table against its kind.
func (m *modelFile) validateProfiles() error {
	names := make([]string, 0, len(m.Backend))
	for name := range m.Backend {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		b := m.Backend[name]
		key := "[backend." + name + "]"
		var other []string
		switch backend.Kind(b.Kind) {
		case backend.Vertex:
			other = []string{"provider", "base_url", "api_key", "api_key_file", "trace"}
			if b.Project == "" {
				return fmt.Errorf("missing required config: %s.project — write the Google Cloud project ID there", key)
			}
			// An explicit `location = ""` in the file used to surface as
			// a backend-shaped error far from its cause (gem-agent review
			// round 2) — the exact failure the strict decode exists to
			// prevent.
			if b.Location == "" {
				return fmt.Errorf("%s.location must not be empty — \"global\" is the default; delete the key to use it", key)
			}
			switch b.Safety {
			case "default", "relaxed", "off":
			default:
				return fmt.Errorf("%s.safety must be default, relaxed, or off (got %q)", key, b.Safety)
			}
		case backend.OpenAI:
			other = []string{"project", "location", "safety", "bucket"}
			if b.APIKeyFile != "" {
				if m.source("backend."+name+".api_key") != FromDefault {
					return fmt.Errorf("%s: write api_key or api_key_file, not both", key)
				}
				k, err := readAPIKeyFile(b.APIKeyFile)
				if err != nil {
					return fmt.Errorf("%s.api_key_file: %w", key, err)
				}
				b.APIKey = k
				m.Backend[name] = b
			}
			// lagent's checks, per profile (lagent 8c9ad65
			// internal/config/config.go:647-657): an explicit base_url = ""
			// overwrites the default and would surface as a dial error
			// far from its cause.
			switch b.Provider {
			case "lmstudio", "mlxserve", "ollama", "openai":
			default:
				return fmt.Errorf("%s.provider must be lmstudio, mlxserve, ollama, or openai (got %q)", key, b.Provider)
			}
			if u, err := url.Parse(b.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("%s.base_url must be an absolute http(s) URL (got %q; delete the key for the default)", key, backend.ShownURL(b.BaseURL))
			}
		case "":
			return fmt.Errorf("%s.kind is required: \"vertex\" or \"openai\"", key)
		default:
			return fmt.Errorf("%s.kind must be vertex or openai (got %q)", key, b.Kind)
		}
		// Written is the test, not a value: `bucket = ""` in a kind=openai
		// profile is a key of the other kind all the same (pre-release
		// review), and the manual says such a key stops the start.
		for _, f := range other {
			if m.source("backend."+name+"."+f) != FromDefault {
				return fmt.Errorf("%s.%s does not apply to a kind=%s profile", key, f, b.Kind)
			}
		}
	}
	return nil
}

// modelSet is a model settings file resolved: its profiles and their
// assignment to the uses, or why it has none.
type modelSet struct {
	name    string
	path    string
	backend map[string]BackendConfig
	uses    backend.Assignment
	sources map[string]string
	err     error
}

// settle validates the profiles and resolves the uses to them (design
// §23.3, step 8). An error names the file.
func (m *modelFile) settle() *modelSet {
	s := &modelSet{name: m.name, path: m.path}
	uses, err := m.resolve()
	if err != nil {
		s.err = fmt.Errorf("%s: %w", m.path, err)
		return s
	}
	s.backend, s.uses, s.sources = m.Backend, uses, m.sources
	return s
}

func (m *modelFile) resolve() (backend.Assignment, error) {
	for _, p := range backend.Purposes() {
		if m.Model.table(p).ContextWindow < 0 {
			return backend.Assignment{}, fmt.Errorf("[model.%s].context_window must not be negative", p)
		}
	}
	if err := m.validateProfiles(); err != nil {
		return backend.Assignment{}, err
	}
	uses, err := backend.Resolve(m.profiles(), m.Model.useConfigs())
	if err != nil {
		return backend.Assignment{}, err
	}
	return uses, checkContextWindow(uses)
}

// checkContextWindow: a plain OpenAI-compatible server has no endpoint
// that reports the context length, so main's window must be written
// (lagent 8c9ad65 internal/config/config.go:708). Only main's: the window
// is what compaction and the gauge measure, and they measure main.
func checkContextWindow(a backend.Assignment) error {
	if m := a.Main; m.Profile.Kind == backend.OpenAI && m.Profile.Provider == "openai" && m.ContextWindow == 0 {
		return fmt.Errorf("[model.main].context_window is required when main's profile %q has provider = \"openai\": that server has no endpoint to ask", m.Profile.Name)
	}
	return nil
}

func (m ModelConfig) table(p backend.Purpose) *UseTable {
	switch p {
	case backend.Risk:
		return &m.Risk
	case backend.Summary:
		return &m.Summary
	case backend.Librarian:
		return &m.Librarian
	}
	return &m.Main
}

func (m ModelConfig) useConfigs() map[backend.Purpose]backend.UseConfig {
	return map[backend.Purpose]backend.UseConfig{
		backend.Main:      m.Main.useConfig(),
		backend.Risk:      m.Risk.useConfig(),
		backend.Summary:   m.Summary.useConfig(),
		backend.Librarian: m.Librarian.useConfig(),
	}
}

func (u UseTable) useConfig() backend.UseConfig {
	return backend.UseConfig{Backend: u.Backend, Name: u.Name, Thinking: u.Thinking, ContextWindow: u.ContextWindow}
}

// setCache holds the model settings files a configuration has read by
// name. Shared by copies of the Config, and safe to ask from several
// goroutines.
type setCache struct {
	mu sync.Mutex
	m  map[string]*modelSet
}

func (c *setCache) get(name string, read func() *modelSet) *modelSet {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.m[name]; ok {
		return s
	}
	s := read()
	c.m[name] = s
	return s
}

func (c *setCache) put(name string, s *modelSet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[name] = s
}

// modelSet is the model settings file name names, as written — no flag —
// read once for this configuration. "default" is the file [model].set
// names.
func (c *Config) modelSet(name string) *modelSet {
	if name == DefaultModelSet {
		name = c.Model.Set
	}
	if err := CheckModelSetName(name); err != nil {
		return &modelSet{name: name, err: err}
	}
	if c.sets == nil {
		c.sets = &setCache{m: map[string]*modelSet{}}
	}
	return c.sets.get(name, func() *modelSet {
		mf, err := readModelFile(c.path, name)
		if err != nil {
			return &modelSet{name: name, path: ModelSetPath(c.path, name), err: err}
		}
		return mf.settle()
	})
}

// ModelSetNames are the names of this configuration's model settings
// files, sorted (design §23.2).
func (c *Config) ModelSetNames() []string { return ModelSetNames(c.path) }

// ModelsDir is where this configuration's model settings files are.
func (c *Config) ModelsDir() string { return ModelsDir(c.path) }

// ModelSet is the resolved assignment of the model settings file name
// names (design §23.4): for "default", the one [model].set names. The
// file is read when it is first asked for, so a fault in a file nothing
// names stops nothing. A name with no file is a *NoModelSetError; a file
// that cannot be read or does not resolve is an error naming it.
func (c *Config) ModelSet(name string) (backend.Assignment, error) {
	s := c.modelSet(name)
	return s.uses, s.err
}

// UseModelSet puts the model settings file name names in use (design
// §23.4). Everything else stays as loaded; on an error nothing changes.
func (c *Config) UseModelSet(name string) error {
	s := c.modelSet(name)
	if s.err != nil {
		return s.err
	}
	c.use(s)
	return nil
}

// ModelChoice is a model settings file read for /model (design §30.5):
// read fresh, not through the names a configuration has read, since the
// operator may have edited it since. UseModelChoice puts it in use.
type ModelChoice struct{ set *modelSet }

// Name and Path are the file's; Uses its resolved assignment, as written.
func (m *ModelChoice) Name() string             { return m.set.name }
func (m *ModelChoice) Path() string             { return m.set.path }
func (m *ModelChoice) Uses() backend.Assignment { return m.set.uses }

// ReadModelChoice reads the model settings file name names, as written
// — no flag — without asking the files this configuration has read
// (design §30.5, step 1). "default" is the one [model].set names. A name
// with no file is a *NoModelSetError; nothing changes either way.
func (c *Config) ReadModelChoice(name string) (*ModelChoice, error) {
	if name == DefaultModelSet {
		name = c.Model.Set
	}
	if err := CheckModelSetName(name); err != nil {
		return nil, err
	}
	mf, err := readModelFile(c.path, name)
	if err != nil {
		return nil, err
	}
	s := mf.settle()
	if s.err != nil {
		return nil, s.err
	}
	return &ModelChoice{set: s}, nil
}

// UseModelChoice puts m in use (design §30.6): the assignment and the
// profiles are replaced as UseModelSet replaces them, the name now reads
// as m for anyone who asks, and model.set says /model chose it — or, back
// on the file config.toml names, the source it was loaded with.
func (c *Config) UseModelChoice(m *ModelChoice) {
	if c.setSource == "" {
		c.setSource = c.Source("model.set")
	}
	if c.sets == nil {
		c.sets = &setCache{m: map[string]*modelSet{}}
	}
	c.sets.put(m.set.name, m.set)
	c.use(m.set)
	if m.set.name == c.Model.Set {
		c.note("model.set", c.setSource)
	} else {
		c.note("model.set", FromModelCommand)
	}
}

// use makes s the model settings in use.
func (c *Config) use(s *modelSet) {
	for k := range c.Sources {
		if strings.HasPrefix(k, "backend.") || (strings.HasPrefix(k, "model.") && k != "model.set") {
			delete(c.Sources, k)
		}
	}
	for k, v := range s.sources {
		c.note(k, v)
	}
	c.Backend, c.Uses, c.SetName, c.SetPath = s.backend, s.uses, s.name, s.path
}

// CheckSystemText reports whether text, as a config.toml, would load as
// the system part does (design §23.3, steps 1, 3 and 4): the strict
// decode, the validation and [model].set, without the flags and without
// any model settings file. name is what the errors call the text.
func CheckSystemText(text, name string) error {
	_, err := checkSystemText(text, name)
	return err
}

func checkSystemText(text, name string) (Config, error) {
	cfg := defaults()
	cfg.path = name
	md, err := toml.Decode(text, &cfg)
	if err := cfg.decoded(md, err, name); err != nil {
		return cfg, err
	}
	if err := cfg.validate(); err != nil {
		return cfg, err
	}
	return cfg, cfg.checkSet()
}

// CheckText reports whether text, as a config.toml, and modelText, as the
// model settings file it names, would load together: the same decodes,
// profile defaults, validation and use resolution as Load, without the
// flags, which belong to a run and not to a file. nagent import checks
// the files it is about to write with it (design §23.9), so what it
// writes is a configuration nagent starts with. name and modelName are
// what the errors call the two texts.
func CheckText(text, name, modelText, modelName string) error {
	cfg, err := checkSystemText(text, name)
	if err != nil {
		return err
	}
	mf, err := decodeModelText(modelText, modelName, cfg.Model.Set)
	if err != nil {
		return err
	}
	return mf.settle().err
}
