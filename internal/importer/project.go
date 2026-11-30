package importer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/config"
)

// oldProjectFiles finds the older runtimes' project files in dir.
func oldProjectFiles(dir string) []Runtime {
	var found []Runtime
	for _, rt := range []Runtime{GemAgent, Lagent} {
		if info, err := os.Lstat(filepath.Join(dir, rt.ProjectFile())); err == nil && !info.IsDir() {
			found = append(found, rt)
		}
	}
	return found
}

// ProjectNotice is the startup line for a project the older runtimes
// configured and nagent has not (design §4.4): the fact, and the
// command that copies the file. "" when there is nothing to say.
func ProjectNotice(dir string) string {
	if present(filepath.Join(dir, config.ProjectFileName)) {
		return ""
	}
	found := oldProjectFiles(dir)
	if len(found) == 0 {
		return ""
	}
	name := found[0].ProjectFile()
	if len(found) > 1 {
		name = found[0].ProjectFile() + " and " + found[1].ProjectFile()
	}
	return fmt.Sprintf("this project has %s, which nagent does not read — `nagent import --project` copies it to %s", name, config.ProjectFileName)
}

// BuildProject plans copying the project's older file to .nagent.toml
// (design §4.4). rt may be empty when only one of the two is there.
// The file comes from a checked-out repository, so it is read through
// the project directory (a link leaving it is refused), bounded, and
// checked as nagent reads it before it is written.
func BuildProject(dir string, rt Runtime, home string) (*Plan, error) {
	p := &Plan{Title: "nagent import --project", home: home}
	dst := filepath.Join(dir, config.ProjectFileName)
	if present(dst) {
		p.add(Item{Kind: Note, What: dst + " exists; nothing to import"})
		return p, nil
	}
	found := oldProjectFiles(dir)
	if rt == "" {
		switch len(found) {
		case 0:
			p.add(Item{Kind: Note, What: "no " + GemAgent.ProjectFile() + " or " + Lagent.ProjectFile() + " in " + dir})
			return p, nil
		case 1:
			rt = found[0]
		default:
			return nil, fmt.Errorf("this project has both %s and %s — name the one to import: nagent import --project gem-agent (or lagent)",
				GemAgent.ProjectFile(), Lagent.ProjectFile())
		}
	}
	src := filepath.Join(dir, rt.ProjectFile())
	data, err := readInProject(dir, rt.ProjectFile())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			p.add(Item{Kind: Note, What: src + " does not exist; nothing to import"})
			return p, nil
		}
		p.add(Item{Kind: Skip, What: src, Why: err.Error()})
		return p, nil
	}
	if err := config.CheckProjectText(string(data)); err != nil {
		p.add(Item{Kind: Skip, What: src, Why: "nagent would not load it: " + err.Error()})
		return p, nil
	}
	perm := os.FileMode(0o644)
	if info, err := os.Stat(src); err == nil {
		perm = info.Mode().Perm()
	}
	p.add(Item{Kind: Copy, What: src + " → " + dst,
		Lines: []string{src + " is left as it is",
			"nagent pins " + config.ProjectFileName + " like the project's other files (gem-agent ADR-0074): in a trusted project the next start asks whether to trust it"},
		write: func() error { return writeNew(dst, data, perm, 0o755) }})
	return p, nil
}

// readInProject reads name through the project directory, bounded.
func readInProject(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	data, more, err := bounded.ReadAll(f, config.ProjectFileCap)
	if err != nil {
		return nil, err
	}
	if more {
		return nil, fmt.Errorf("%w (over %d bytes)", errTooLarge, config.ProjectFileCap)
	}
	return data, nil
}
