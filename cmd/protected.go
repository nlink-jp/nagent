package cmd

import (
	"path/filepath"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// protectedPlaces lists nagent's own places (design §12.7, G1), as the
// sandbox matches them: the configuration home, the state directory,
// the configuration file in effect, and the runbook set of the worker
// (the default configuration's — the worker reads no other) and of
// cfgPath. Later sessions, the worker and its children trust what is in
// them, so the model writes none of them from any project.
func protectedPlaces(ctx sandbox.RootContext, cfgPath string) []string {
	var places []string
	add := func(p string) {
		if p == "" {
			return
		}
		r := sandbox.ResolvePlace(p)
		for _, q := range places {
			if pathid.Same(q, r) {
				return
			}
		}
		places = append(places, r)
	}
	add(ctx.ConfigHome)
	add(ctx.StateDir)
	add(ctx.ConfigFile)
	for _, p := range runbookDirsOf(cfgPath) {
		add(p)
	}
	return places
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
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		dirs = append(dirs, d)
	}
	return dirs
}
