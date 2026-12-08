package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/migrate"
	"github.com/nlink-jp/nagent/internal/runbook"
	"github.com/spf13/cobra"
)

const migrateOldConfig = `[backend.gemini]
kind = "vertex"
project = "example-project"

[model.main]
name = "gemini-x"

[sandbox]
enabled = true
`

// migrateFixture writes an old-shape config.toml as the default one of a
// home of its own, and returns its path.
func migrateFixture(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, name := range config.RemovedEnvNames() {
		t.Setenv(name, "")
	}
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(migrateOldConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runMigrateWith runs the command with its flags as given and stdin as
// typed; terminal says whether that stdin counts as one.
func runMigrateWith(t *testing.T, stdin string, terminal bool, set func()) (string, error) {
	t.Helper()
	prev := migrateStdinIsTerminal
	migrateStdinIsTerminal = func(io.Reader) bool { return terminal }
	flagMigrateConfig, flagMigrateSet, flagMigrateDryRun, flagMigrateYes = "", "", false, false
	t.Cleanup(func() {
		migrateStdinIsTerminal = prev
		flagMigrateConfig, flagMigrateSet, flagMigrateDryRun, flagMigrateYes = "", "", false, false
	})
	if set != nil {
		set()
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	cmd.SetIn(strings.NewReader(stdin))
	err := runMigrate(cmd, nil)
	return out.String(), err
}

func migrated(t *testing.T, path string) bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(config.ModelSetPath(path, "gemini"))
	switch {
	case string(data) == migrateOldConfig && os.IsNotExist(statErr):
		return false
	case strings.Contains(string(data), `set = "gemini"`) && statErr == nil:
		return true
	}
	t.Fatalf("half written: %v\n%s", statErr, data)
	return false
}

// --dry-run shows what would be written and writes nothing.
func TestMigrateDryRunWritesNothing(t *testing.T) {
	path := migrateFixture(t)
	out, err := runMigrateWith(t, "y\n", true, func() { flagMigrateDryRun = true })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"nagent migrate: ~/.config/nagent/config.toml", "write   ~/.config/nagent/models/gemini.toml", "removes  [backend.gemini] (line 1)", "dry run: nothing was written"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[y/N]") {
		t.Errorf("a dry run asked:\n%s", out)
	}
	if migrated(t, path) {
		t.Error("a dry run wrote")
	}
	if _, err := os.Stat(path + migrate.BackupSuffix); !os.IsNotExist(err) {
		t.Error("a dry run kept a copy")
	}
}

// Without a terminal there is no one to ask: nothing is written and the
// command fails, whatever the pipe says, unless --yes is given.
func TestMigrateWithoutATerminalNeedsYes(t *testing.T) {
	path := migrateFixture(t)
	out, err := runMigrateWith(t, "y\n", false, nil)
	if err == nil || !strings.Contains(err.Error(), "--yes") || !strings.Contains(err.Error(), "nothing was written") {
		t.Errorf("err = %v\n%s", err, out)
	}
	if migrated(t, path) {
		t.Fatal("a pipe's y wrote")
	}

	out, err = runMigrateWith(t, "", false, func() { flagMigrateYes = true })
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !migrated(t, path) {
		t.Error("--yes did not write")
	}
	if !strings.Contains(out, "done: 3 file(s) written") || !strings.Contains(out, "nagent worker reload") || strings.Contains(out, "[y/N]") {
		t.Errorf("out:\n%s", out)
	}
	if _, err := config.Load(path); err != nil {
		t.Errorf("the migrated configuration does not load: %v", err)
	}

	// Again: there is nothing left to move, and that is not a failure.
	out, err = runMigrateWith(t, "", false, func() { flagMigrateYes = true })
	if err != nil || !strings.Contains(out, "nothing to move") {
		t.Errorf("a second run: %v\n%s", err, out)
	}
}

// At a terminal the command shows the list, asks, and writes on yes
// alone.
func TestMigrateAsks(t *testing.T) {
	path := migrateFixture(t)
	for _, answer := range []string{"\n", "n\n", "", "yes please\n"} {
		out, err := runMigrateWith(t, answer, true, nil)
		if err != nil {
			t.Errorf("answer %q: %v", answer, err)
		}
		if !strings.Contains(out, "write 3 file(s)? [y/N] ") || !strings.Contains(out, "nothing was written") {
			t.Errorf("answer %q:\n%s", answer, out)
		}
		if migrated(t, path) {
			t.Fatalf("answer %q wrote", answer)
		}
	}
	out, err := runMigrateWith(t, "y\n", true, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !migrated(t, path) {
		t.Error("y did not write")
	}
	// The list comes before the question.
	if strings.Index(out, "removes  [model.main]") > strings.Index(out, "[y/N]") {
		t.Errorf("the question came before the list:\n%s", out)
	}
}

// --config names another file, and --set the model settings file.
func TestMigrateConfigAndSet(t *testing.T) {
	def := migrateFixture(t)
	other := filepath.Join(t.TempDir(), "other.toml")
	if err := os.WriteFile(other, []byte(migrateOldConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runMigrateWith(t, "", false, func() {
		flagMigrateConfig, flagMigrateSet, flagMigrateYes = other, "work", true
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, err := config.Load(other)
	if err != nil || cfg.SetName != "work" {
		t.Errorf("the named file: %v", err)
	}
	if _, err := os.Stat(other + migrate.BackupSuffix); err != nil {
		t.Errorf("the copy: %v", err)
	}
	if migrated(t, def) {
		t.Error("the default file was migrated too")
	}
}

// A configuration of the shape through v0.11 with two profiles, a use on
// each, and two named sets. Placeholders only.
const migrateOldConfigWithSets = `[backend.gemini]
kind = "vertex"
project = "example-project"
bucket = "example-bucket"

[backend.local]
kind = "openai"
base_url = "http://localhost:1234/v1"

[model.main]
backend = "gemini"
name = "gemini-x"
thinking = "high"

[model.risk]
backend = "local"
name = "judge"

[models.local.main]
backend = "local"
name = "local-model"

[models.mixed.main]
backend = "gemini"
name = "gemini-y"
[models.mixed.summary]
backend = "local"
name = "small"

[sandbox]
enabled = true
`

// An approved runbook entry runs only while each use's destination is
// the one the worker loaded (useDests, destChanges). What the command
// itself writes gives every use of every set, and of the file config.toml
// names, the destination the old file gave — so the entries approved
// before the move stay approved after it (design §23.10). This is the
// command's own output, not a stand-in split.
func TestMigratedFilesKeepTheDestinationsApprovedEntriesRunOn(t *testing.T) {
	path := migrateFixture(t)
	if err := os.WriteFile(path, []byte(migrateOldConfigWithSets), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := config.ResolveOldShape(migrateOldConfigWithSets, path)
	if err != nil {
		t.Fatal(err)
	}
	was := map[string][]runbook.UseDest{config.DefaultModelSet: useDests(old.Main)}
	for name, a := range old.Sets {
		was[name] = useDests(a)
	}
	if len(was) != 3 {
		t.Fatalf("%d assignments in the old file; want [model.*] and two sets", len(was))
	}
	if out, err := runMigrateWith(t, "", false, func() { flagMigrateYes = true }); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, before := range was {
		a, err := cfg.ModelSet(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		after := useDests(a)
		if changes := destChanges(before, after); len(changes) > 0 {
			t.Errorf("%s: a run would be stopped as sending data elsewhere: %v", name, changes)
		}
		// And what the operator was shown when approving: the profile,
		// the model and the level of each use.
		if !reflect.DeepEqual(before, after) {
			t.Errorf("%s:\n was %+v\n now %+v", name, before, after)
		}
	}
	// The check is not blind: another project is a change it reports.
	other := strings.Replace(migrateOldConfigWithSets, "example-project", "other-project", 1)
	moved, err := config.ResolveOldShape(other, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(destChanges(was[config.DefaultModelSet], useDests(moved.Main))) == 0 {
		t.Error("a changed project is not seen as a change")
	}
}

// `--config ""` and `--set ""` are what an unset shell variable passes.
// Neither falls back to the default: with --yes the default file would
// be moved in place of the one meant, without a word (design §22).
func TestMigrateRefusesAnEmptyConfigOrSet(t *testing.T) {
	for flag, want := range map[string]string{
		"config": "--config was given an empty path",
		"set":    "--set was given an empty name",
	} {
		t.Run(flag, func(t *testing.T) {
			def := migrateFixture(t)
			prev := migrateStdinIsTerminal
			migrateStdinIsTerminal = func(io.Reader) bool { return false }
			f := migrateCmd.Flags().Lookup(flag)
			if f == nil {
				t.Fatalf("migrate has no --%s", flag)
			}
			reset := func() {
				migrateStdinIsTerminal = prev
				_ = migrateCmd.Flags().Set(flag, "")
				f.Changed = false
				flagMigrateConfig, flagMigrateSet, flagMigrateDryRun, flagMigrateYes = "", "", false, false
			}
			t.Cleanup(reset)
			flagMigrateYes = true
			if err := migrateCmd.Flags().Set(flag, ""); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			migrateCmd.SetOut(&out)
			t.Cleanup(func() { migrateCmd.SetOut(nil) })
			// As the command runs: its entry, then its work.
			err := emptyFlag(migrateCmd)
			if err == nil {
				err = runMigrate(migrateCmd, nil)
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("--%s \"\": %v; want it refused\n%s", flag, err, out.String())
			}
			if migrated(t, def) {
				t.Error("the default file was migrated")
			}
			// Left out, the flag is not this check's business.
			reset()
			flagMigrateYes = true
			if err := runMigrate(migrateCmd, nil); err != nil || !migrated(t, def) {
				t.Errorf("without --%s: %v", flag, err)
			}
		})
	}
}

// What cannot be migrated fails the command and writes nothing.
func TestMigrateFailsWhereItCannotWrite(t *testing.T) {
	path := migrateFixture(t)
	if err := os.WriteFile(path, []byte("[backend.gemini]\nkind = \"vertex\"\n\n[model.main]\nname = \"gemini-x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runMigrateWith(t, "", false, func() { flagMigrateYes = true })
	if err == nil || !strings.Contains(err.Error(), "[backend.gemini].project") {
		t.Errorf("err = %v\n%s", err, out)
	}
	if _, err := os.Stat(config.ModelsDir(path)); !os.IsNotExist(err) {
		t.Error("models/ was made")
	}
}

// The command is reached from the root, and its flags are its own.
func TestMigrateFromTheRoot(t *testing.T) {
	path := migrateFixture(t)
	t.Cleanup(func() {
		flagMigrateConfig, flagMigrateSet, flagMigrateDryRun, flagMigrateYes = "", "", false, false
		for _, name := range []string{"dry-run", "yes", "set", "config"} {
			if f := migrateCmd.Flags().Lookup(name); f != nil {
				f.Changed = false
			}
		}
	})
	out, err := runCmd(t, "migrate", "--dry-run")
	if err != nil || !strings.Contains(out, "dry run: nothing was written") {
		t.Errorf("%v\n%s", err, out)
	}
	if migrated(t, path) {
		t.Error("a dry run wrote")
	}
	if _, err := runCmd(t, "migrate", "extra"); err == nil {
		t.Error("the command took an argument")
	}
}

// The start that an old-shape file stops says which command moves it.
func TestAnOldShapeStartNamesMigrate(t *testing.T) {
	path := migrateFixture(t)
	_, err := config.Load(path)
	if err == nil || !strings.Contains(err.Error(), "nagent migrate") {
		t.Errorf("err = %v", err)
	}
}
