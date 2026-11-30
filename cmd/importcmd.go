package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/telemetry"

	"github.com/nlink-jp/nagent/internal/importer"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/spf13/cobra"
)

// The import command (design §4) copies what gem-agent or lagent built
// up into nagent's places, and a project's older file to .nagent.toml.

var (
	flagImportDryRun  bool
	flagImportProject bool
)

var importCmd = &cobra.Command{
	Use:   "import [gem-agent|lagent]",
	Short: "Copy gem-agent's or lagent's configuration and state into nagent's",
	Long: `Copy what gem-agent or lagent has — config.toml (converted), mcp.json,
the instruction files, the skills, the risk rules, policy.toml, the
memories and the persistent-file snapshots — into nagent's directories.
The older runtime's directories are only read, and a file nagent already
has is never replaced: that item is listed as not copied. When nagent's
config.toml is already there, the runtime's server is added at its end
as a profile of its own ([backend.gemini] or [backend.local]) and nothing
else in it changes. Transcripts, work directories, usage records and
caches are not imported.

With --project, copy this project's .gem-agent.toml or .lagent.toml to
.nagent.toml instead (name the runtime when both are there).

--dry-run lists what would be copied and writes nothing.`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE:         runImport,
}

func init() {
	importCmd.Flags().BoolVar(&flagImportDryRun, "dry-run", false, "list what would be copied; write nothing")
	importCmd.Flags().BoolVar(&flagImportProject, "project", false, "copy this project's .gem-agent.toml or .lagent.toml to .nagent.toml")
	rootCmd.AddCommand(importCmd)
}

func runImport(cmd *cobra.Command, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	var rt importer.Runtime
	if len(args) == 1 {
		if rt, err = importer.ParseRuntime(args[0]); err != nil {
			return err
		}
	}
	var plan *importer.Plan
	if flagImportProject {
		dir, err := currentProject()
		if err != nil {
			return err
		}
		if plan, err = importer.BuildProject(dir, rt, home); err != nil {
			return err
		}
	} else {
		if rt == "" {
			return fmt.Errorf("name the runtime to import from: nagent import gem-agent, or nagent import lagent")
		}
		state, err := statedir.Root()
		if err != nil {
			return err
		}
		from := importer.SourceDirs(rt, home, os.Getenv)
		to := importer.Dirs{Config: filepath.Join(home, ".config", "nagent"), State: state}
		plan = importer.Build(rt, from, to, home, os.Getenv)
	}
	return runPlan(plan, flagImportDryRun, cmd.OutOrStdout())
}

// runPlan prints the plan and, unless dryRun, writes it. The exit status
// is non-zero only for a failed write (design §4.3): an item that could
// not be copied is in the list, not an error.
func runPlan(plan *importer.Plan, dryRun bool, out io.Writer) error {
	plan.Render(out, dryRun)
	if dryRun {
		return nil
	}
	err := plan.Apply()
	counts := plan.Counts()
	if err != nil {
		counts["failed"] = 1
	}
	recordImport(plan.Title, counts)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "done: %d item(s) written\n", plan.Writes())
	return nil
}

// recordImport writes the import.done event (design §6.3): to the
// destinations nagent's config enables, or, when that config does not
// load — the import may just have written it, or not yet — to the local
// log alone, which is on by default. A telemetry failure is not the
// import's.
func recordImport(title string, counts map[string]int) {
	tcfg, loaded := telemetry.Config{}, false
	if path, err := config.DefaultPath(); err == nil {
		if cfg, err := config.Load(path); err == nil {
			if c, err := telemetryConfig(cfg); err == nil {
				tcfg, loaded = c, true
			}
		}
	}
	if !loaded {
		if root, err := statedir.Root(); err == nil {
			tcfg.Local = telemetry.LocalConfig{Enabled: true, Dir: telemetryDir(root), MaxFileBytes: 16 << 20, RetainDays: 30}
		}
	}
	sink, err := telemetry.New(context.Background(), tcfg, telemetry.Resource{Version: rootCmd.Version}, session.NewID(), func(string) {})
	if err != nil || sink == nil {
		return
	}
	sink.ImportDone(strings.TrimPrefix(title, "nagent import "), counts)
	sink.Shutdown()
}
