package cmd

import (
	"os"
	"path/filepath"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/riskbook"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// protectedPlaces lists nagent's own places (design §12.7, G1), as the
// sandbox matches them: the configuration home, the state directory,
// the configuration file in effect with the policy, the risk rules and
// the model settings files beside it (design §23.7), and the runbook set
// of the worker (the default configuration's — the worker reads no
// other) and of cfgPath. Each in every spelling the
// kernel may meet (sandbox.PlaceSpellings): a place reached through a
// link has the link's entry protected too. Later sessions, the worker and its children trust what is in
// them, so the model writes none of them from any project.
func protectedPlaces(ctx sandbox.RootContext, cfgPath string) []string {
	var places []string
	var add func(p string, entries bool)
	add = func(p string, entries bool) {
		if p == "" {
			return
		}
		for _, r := range sandbox.PlaceSpellings(p) {
			dup := false
			for _, q := range places {
				dup = dup || pathid.Same(q, r)
			}
			if !dup {
				places = append(places, r)
			}
			if entries {
				// A place's own entries kept as links elsewhere — the
				// per-file links a dotfiles manager makes, config.toml or
				// skills in ~/.config/nagent — lead out of the place's
				// subpath; each is a place of its own (pre-release pass 2,
				// #6, measured). One level: a link deeper down is not
				// followed.
				for _, e := range linkEntries(r) {
					add(e, false)
				}
			}
		}
	}
	add(ctx.ConfigHome, true)
	if ctx.ConfigHome != "" {
		// The skills, one directory per skill: a link per skill into a
		// dotfiles tree leads out of the configuration home, and every
		// session loads a skill's SKILL.md as instructions — so skills is
		// read one level further (design §12.7, upstream reconciliation).
		add(filepath.Join(ctx.ConfigHome, "skills"), true)
		// The model settings files, likewise one level further (design
		// §23.7): a file there decides where a session, the worker and
		// its children send everything, and a link per file into a
		// dotfiles tree leads out of the configuration home.
		add(filepath.Join(ctx.ConfigHome, config.ModelsDirName), true)
	}
	add(ctx.StateDir, true)
	add(ctx.ConfigFile, false)
	// What nagent loads or writes beside the configuration file in
	// effect, which --config may put outside the configuration home
	// (pre-release review, #2): the approval policy, the temporary file
	// and lock its save writes there (os.WriteFile follows a link planted
	// at the temporary name; design §12.7, upstream reconciliation), and
	// the risk rules.
	if cfgPath != "" {
		// A relative --config is made absolute by PlaceSpellings.
		policy := config.PolicyPath(cfgPath)
		add(policy, false)
		add(policy+".tmp", false)
		add(policy+".lock", false)
		add(riskbook.BasePath(cfgPath), false)
		// The model settings files of the configuration in effect, and
		// the links among them: models/ beside cfgPath as it is named,
		// which is where they are read from (design §23.2), there or
		// not yet.
		add(config.ModelsDir(cfgPath), true)
	}
	for _, p := range runbookDirsOf(cfgPath) {
		add(p, true)
	}
	return places
}

// linkEntries returns the entries of the directory dir that are symbolic
// links, by their path in dir. A dir that is not a directory, or cannot
// be read, has none. Every entry is read: a cap left the links past it
// unprotected, and a place that grows (the state directory, one entry
// per project) would pass it in time (automated review of 71ac570). One
// listing at startup costs little even then.
func linkEntries(dir string) []string {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	ents, _ := f.ReadDir(-1)
	var out []string
	for _, e := range ents {
		if e.Type()&os.ModeSymlink != 0 {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// runbookDirsOf returns the runbook sets named by the default
// configuration and by cfgPath. Only [worker].runbooks is read, so a
// file that would not validate (no backend, say) still names its set; a
// file that is not TOML names none — the session that reads it stops on
// that error, and the worker does not start on one.
func runbookDirsOf(cfgPath string) []string {
	paths := []string{cfgPath}
	if def, err := config.DefaultPath(); err == nil && !pathid.Same(filepath.Clean(def), filepath.Clean(cfgPath)) {
		paths = append(paths, def)
	}
	var dirs []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		d, err := config.WorkerRunbooks(p)
		if err != nil || d == "" {
			continue
		}
		dirs = append(dirs, d) // absolute: a relative one does not load
	}
	return dirs
}
