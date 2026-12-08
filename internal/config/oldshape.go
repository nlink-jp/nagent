package config

import (
	"errors"
	"fmt"
	"maps"
	"sort"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/toml"
)

// The old shape of config.toml held the model settings itself: the
// [backend.<name>] and [model.<use>] tables, and a named set as
// [models.<set>.<use>]. Nothing starts on it any more (design §23.10);
// this file reads what such a text meant, for `nagent migrate`, which
// holds what it writes to that meaning before it writes anything.

// OldShape is what an old-shape config.toml said of the models.
type OldShape struct {
	// Main is the assignment of [model.*].
	Main backend.Assignment
	// Sets are the assignments of the named sets, [models.<set>.*].
	Sets map[string]backend.Assignment
	// CloudLoggingProject is the project Cloud Logging wrote to when its
	// table is enabled and names none: the old rule took it from the
	// profiles (design §6.1 before §23.6). "" when there is nothing to
	// write — the table is not enabled, or it names its project.
	CloudLoggingProject string
}

// SetNames are the names of the sets, sorted.
func (o *OldShape) SetNames() []string {
	names := make([]string, 0, len(o.Sets))
	for name := range o.Sets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// oldDoc is the part of an old-shape config.toml this file reads.
type oldDoc struct {
	Backend   map[string]BackendConfig `toml:"backend"`
	Model     ModelConfig              `toml:"model"`
	Models    map[string]ModelConfig   `toml:"models"`
	Telemetry struct {
		CloudLogging CloudLoggingTelemetry `toml:"cloud_logging"`
	} `toml:"telemetry"`
}

// ResolveOldShape resolves the model settings of text, an old-shape
// config.toml, by the rules a model settings file is resolved by (design
// §23.10, step 2): [model.*] against the profiles, and each named set,
// complete in itself, against the same profiles. Nothing is taken from
// the environment. name is what the errors call the text. The rest of
// the file is not judged here.
func ResolveOldShape(text, name string) (*OldShape, error) {
	var doc oldDoc
	md, err := toml.Decode(text, &doc)
	var unknown *toml.UnknownKeysError
	if err != nil && !errors.As(err, &unknown) {
		return nil, fmt.Errorf("parse %s: %w", name, err)
	}

	// The profiles as written, with where each key came from and the
	// defaults of their kind: what every table of uses resolves against.
	base := &modelFile{modelDoc: modelDoc{Backend: doc.Backend}, path: name, sources: map[string]string{}}
	base.noteWritten(md, name)
	base.applyProfileDefaults()
	on := func(uses ModelConfig) *modelFile {
		return &modelFile{
			modelDoc: modelDoc{Backend: maps.Clone(base.Backend), Model: uses},
			path:     name, sources: base.sources,
		}
	}

	out := &OldShape{Sets: map[string]backend.Assignment{}}
	if out.Main, err = on(doc.Model).resolve(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	sets := make([]string, 0, len(doc.Models))
	for set := range doc.Models {
		sets = append(sets, set)
	}
	sort.Strings(sets)
	for _, set := range sets {
		table := "[models." + set + "]"
		switch {
		case set == DefaultModelSet:
			return nil, fmt.Errorf("%s: %s: %q is reserved and cannot name a model set", name, table, DefaultModelSet)
		case !modelSetName.MatchString(set):
			return nil, fmt.Errorf("%s: %s: a model set's name takes lowercase letters, digits and -, at most 32", name, table)
		case doc.Models[set].Main == (UseTable{}):
			return nil, fmt.Errorf("%s: %s has no main: a model set is complete in itself — write [models.%s.main]", name, table, set)
		}
		a, err := on(doc.Models[set]).resolve()
		if err != nil {
			return nil, fmt.Errorf("%s: %s, read as the [model.<use>] tables of a file of its own: %w", name, table, err)
		}
		out.Sets[set] = a
	}

	cl := doc.Telemetry.CloudLogging
	if cl.Enabled && cl.Project == "" {
		if md.IsDefined("telemetry", "cloud_logging", "project") {
			return nil, fmt.Errorf("%s: [telemetry.cloud_logging].project is written empty while the table is enabled — write the project there", name)
		}
		p, ok := oldCloudLoggingProject(out.Main, base.Backend)
		if !ok {
			return nil, fmt.Errorf("%s: [telemetry.cloud_logging] is enabled and names no project, and none followed from the profiles (main is not kind=vertex, and there is not exactly one vertex profile) — write [telemetry.cloud_logging].project", name)
		}
		out.CloudLoggingProject = p
	}
	return out, nil
}

// oldCloudLoggingProject is the project Cloud Logging wrote to when its
// table named none, as nagent decided it before design §23.6: main's
// profile's when it is kind=vertex, else the one vertex profile's.
func oldCloudLoggingProject(a backend.Assignment, profiles map[string]BackendConfig) (string, bool) {
	if m := a.Main.Profile; m.Kind == backend.Vertex && m.Project != "" {
		return m.Project, true
	}
	var vertex []string
	for name, b := range profiles {
		if b.Kind == string(backend.Vertex) {
			vertex = append(vertex, name)
		}
	}
	if len(vertex) == 1 && profiles[vertex[0]].Project != "" {
		return profiles[vertex[0]].Project, true
	}
	return "", false
}

// ResolveModelText resolves text as the model settings file name names
// would be (design §23.10, step 5): the strict decode, the profiles'
// defaults, their validation and the resolution of the uses. path is
// what the errors call the text.
func ResolveModelText(text, path, name string) (backend.Assignment, error) {
	mf, err := decodeModelText(text, path, name)
	if err != nil {
		return backend.Assignment{}, err
	}
	s := mf.settle()
	return s.uses, s.err
}

// CheckModelSetName reports whether name may be a model settings file's
// (design §23.2).
func CheckModelSetName(name string) error {
	switch {
	case name == DefaultModelSet:
		return fmt.Errorf("%q is reserved — a runbook writes it for the file [model].set names — and cannot name a model settings file", name)
	case !modelSetName.MatchString(name):
		return fmt.Errorf("%q cannot name a model settings file: a name takes lowercase letters, digits and -, at most 32", name)
	}
	return nil
}
