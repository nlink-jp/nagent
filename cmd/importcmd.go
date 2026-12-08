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
	Long: `Copy what gem-agent or lagent has into nagent's directories. Run it
with --dry-run first: it lists what it would copy and writes nothing.

Copied, from ~/.config/<runtime>/ and ~/.local/state/<runtime>/ (or where
GEMAGENT_STATE_DIR or LAGENT_STATE_DIR puts the latter):
  config.toml        converted to two files: the system settings in
                     config.toml, the profiles and uses in the model
                     settings file it names (models/gemini.toml from
                     gem-agent, models/local.toml from lagent)
  mcp.json           the MCP servers
  AGENTS.md etc.     the instruction files for every project
  skills/<name>/     each skill, copied (not linked)
  risk-rules.md      the risk rules (gem-agent: each project's layer too)
  policy.toml        the approval policy and trust
  memory/global/     the global memories (*.md)
  memory/projects/   each project's memories (*.md)
  <project>/persistent.json, added-persistent.json
                     the persistent-file snapshots

The older runtime's directories are only read, and nothing nagent already
has is replaced: a file, skill or memory nagent has by the same name is
listed as not copied, as is a memory over 64 KiB or a project's memory
directory without its .project file. That holds for the two configuration
files too: with a config.toml already there, only the model settings file
is written, and nagent runs on it once set in config.toml's [model] table
names it; with the model settings file already there, only config.toml is
written, and the list says that the file it names is not this import's.
Transcripts, work directories, usage records and caches are not imported.
The manual's Appendix H shows the list and how to read it.

With --project, copy this project's .gem-agent.toml or .lagent.toml to
.nagent.toml instead (name the runtime when both are there).`,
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
