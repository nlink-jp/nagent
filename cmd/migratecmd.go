package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/migrate"
	"github.com/spf13/cobra"
)

// The migrate command (design §23.10) moves the model settings out of an
// old-shape config.toml into model settings files beside it.

var (
	flagMigrateConfig string
	flagMigrateSet    string
	flagMigrateDryRun bool
	flagMigrateYes    bool
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Move the model settings out of config.toml into a model settings file",
	Long: `Move the model settings of a config.toml written for nagent v0.11 or
earlier — the [backend.<name>], [model.<use>] and [models.<set>.<use>]
tables — into model settings files beside it, and leave config.toml
naming one of them. Run it with --dry-run first: it shows what it would
write and writes nothing.

Written, beside the configuration file:
  models/<name>.toml          the [backend.*] and [model.*] tables, as they
                              are written, comments included. <name> is the
                              name of the profile main runs on, or --set
  models/<set>.toml           one a named set: the set's tables as
                              [model.<use>], with the profiles they use
  config.toml.before-migrate  the configuration file as it was
  config.toml                 the same file without those tables, with
                              [model] set = "<name>" in their place. Every
                              other line stays as it is

Before anything is written, the new files are checked: they load, and each
use resolves to the same backend, model, thinking level and context window
as the file gives it now. If they do not, or the file writes its model
settings in a way that cannot be moved as text, nothing is written and the
message says what to do by hand. A file that is already there is never
replaced; config.toml is replaced last, so a run that stops part way is
finished by running it again.

It moves one configuration file: the default one, or the one --config
names. Run it once for each. With a worker installed, follow it with
` + "`nagent worker reload`" + ` and ` + "`nagent worker status`" + `.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE:         runMigrate,
}

func init() {
	migrateCmd.Flags().StringVar(&flagMigrateConfig, "config", "", "config file to migrate (default ~/.config/nagent/config.toml)")
	migrateCmd.Flags().StringVar(&flagMigrateSet, "set", "", "name of the model settings file config.toml will name (default: the name of main's profile)")
	migrateCmd.Flags().BoolVar(&flagMigrateDryRun, "dry-run", false, "show what would be written; write nothing")
	migrateCmd.Flags().BoolVar(&flagMigrateYes, "yes", false, "write without asking")
	rootCmd.AddCommand(migrateCmd)
}

// migrateStdinIsTerminal decides whether a typed answer counts; tests
// replace it, since a buffer is not a terminal.
var migrateStdinIsTerminal = stdinIsTerminal

func runMigrate(cmd *cobra.Command, _ []string) error {
	// `--config "$UNSET"` must not move the default file in place of the
	// one meant (design §22), and `--set "$UNSET"` must not name the
	// model settings file after main's profile without a word.
	if err := emptyConfigFlag(cmd); err != nil {
		return err
	}
	if f := cmd.Flags().Lookup("set"); f != nil && f.Changed && f.Value.String() == "" {
		return errors.New("--set was given an empty name: name the model settings file, or leave the flag out to name it after main's profile")
	}
	path := flagMigrateConfig
	if path == "" {
		var err error
		if path, err = config.DefaultPath(); err != nil {
			return err
		}
	}
	out := cmd.OutOrStdout()
	plan, err := migrate.Build(path, flagMigrateSet, os.Getenv)
	if errors.Is(err, migrate.ErrNothingToMove) {
		fmt.Fprintf(out, "nothing to move: %s holds no [backend.<name>], [model.<use>] or [models.<set>.<use>] table\n", abbreviateHome(path))
		return nil
	}
	if err != nil {
		return err
	}
	plan.Render(out, abbreviateHome)
	fmt.Fprintln(out)
	if flagMigrateDryRun {
		fmt.Fprintln(out, "dry run: nothing was written")
		return nil
	}
	if !flagMigrateYes {
		// A pipe has not said yes, whatever it says (the stance of
		// `nagent workdirs clean`): without a terminal only --yes writes.
		if !migrateStdinIsTerminal(cmd.InOrStdin()) {
			return fmt.Errorf("nothing was written: standard input is not a terminal, so there is no one to ask — pass --yes to write, or --dry-run to look")
		}
		fmt.Fprintf(out, "write %d file(s)? [y/N] ", plan.Writes())
		if !confirmYes(cmd.InOrStdin(), true) {
			fmt.Fprintln(out, "nothing was written")
			return nil
		}
	}
	if err := plan.Apply(); err != nil {
		return fmt.Errorf("%w\nrun `nagent migrate` again once that is put right: what is already written is kept, and config.toml is replaced last", err)
	}
	fmt.Fprintf(out, "done: %d file(s) written\n", plan.Writes())
	fmt.Fprintln(out, "next, with a worker installed: `nagent worker reload`, then `nagent worker status`")
	return nil
}
