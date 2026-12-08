package cmd

import (
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/trustpin"
	"github.com/spf13/cobra"
)

// The trust command shows and refreshes the content pins of gem-agent ADR-0074
// without starting a model session: a scripted `-p` flow that edited
// AGENTS.md re-pins with `--accept` instead of running interactively.

var flagTrustAccept bool

var trustCmd = &cobra.Command{
	Use:   "trust",
	Short: "Show this project's trust state and trusted files",
	Long: `Show whether this project is trusted, which of its files are recorded
as trusted, and which of them changed since. With --accept, the current
content is recorded as trusted — the answer an interactive start asks for.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE:         runTrust,
}

func init() {
	trustCmd.Flags().BoolVar(&flagTrustAccept, "accept", false, "record the current content of the project's files as trusted")
	// --config is a root-command flag; the subcommand takes the same
	// one so a scripted flow can name the config it runs with.
	trustCmd.Flags().StringVar(&flagConfig, "config", "", "config file path (default ~/.config/nagent/config.toml)")
	rootCmd.AddCommand(trustCmd)
}

func runTrust(cmd *cobra.Command, _ []string) error {
	if err := emptyConfigFlag(cmd); err != nil {
		return err
	}
	projectDir, err := currentProject()
	if err != nil {
		return err
	}
	cfgPath, err := configPath(flagConfig)
	if err != nil {
		return err
	}
	return trustReport(projectDir, cfgPath, flagTrustAccept, cmd.OutOrStdout())
}

// pinsOffLine is what `nagent trust` says of the trusted files when the
// configuration turns the comparison off.
const pinsOffLine = "trusted files: not compared — [approval].pin_trusted_files is false in the configuration, so a start loads the project's files as they are"

// trustReport is the trust command's body: the trust state, the pins
// and what differs for projectDir under the config at cfgPath; with
// accept, the current content is recorded as trusted. Untrusted with
// accept is an error — there is no trust for the pins to record.
func trustReport(projectDir, cfgPath string, accept bool, out io.Writer) error {
	policyPath := config.PolicyPath(cfgPath)
	policyFile, err := config.LoadPolicyFile(policyPath)
	if err != nil {
		return err
	}
	trust := policyFile.TrustFor(projectDir)
	granted := trust == config.TrustGranted
	// [approval].trusted_projects is the stronger, hand-written grant
	// (gem-agent ADR-0023 §4); it counts as trust here as it does at startup.
	// The file is read for that list and for pin_trusted_files alone,
	// and one that cannot be read or decoded stops the command (design
	// §22): the whole configuration was loaded here and any error of it
	// dropped, so a broken file, or one whose model settings do not
	// resolve, answered without the list.
	fileTrust, err := config.ReadFileTrust(cfgPath, projectDir)
	if err != nil {
		return err
	}
	if fileTrust.Listed {
		granted = true
		trust = config.TrustGranted + " (config: trusted_projects)"
	}
	if trust == "" {
		trust = "undecided"
	}
	fmt.Fprintf(out, "project: %s\ntrust: %s\n", projectDir, trust)
	if !granted {
		if accept {
			return fmt.Errorf("this project is not trusted — start nagent interactively once to decide")
		}
		fmt.Fprintln(out, "trusted files: none — the project is not trusted (start nagent interactively once to decide)")
		return nil
	}
	// With pin_trusted_files off a start compares nothing (checkPins), so
	// a record of what changed, and "not loaded until re-trusted", would
	// be false of it (design §22).
	if !fileTrust.Pins && !accept {
		fmt.Fprintln(out, pinsOffLine)
		return nil
	}
	current, notes := trustpin.Compute(projectDir)
	for _, n := range notes {
		fmt.Fprintf(out, "note: %s\n", n)
	}
	if accept {
		if err := savePins(policyPath, projectDir, current, policyFile); err != nil {
			return err
		}
		fmt.Fprintf(out, "%d file(s) recorded as trusted: %s\n", len(current), pinNames(current))
		if !fileTrust.Pins {
			// Recorded as asked; a start will not read the record.
			fmt.Fprintln(out, pinsOffLine)
		}
		return nil
	}
	if !policyFile.HasPins(projectDir) {
		fmt.Fprintln(out, "trusted files: none recorded yet — start interactively once, or run `nagent trust --accept`")
		return nil
	}
	recorded := policyFile.PinsFor(projectDir)
	names := make([]string, 0, len(recorded))
	for n := range recorded {
		names = append(names, n)
	}
	sort.Strings(names)
	changes := trustpin.Diff(recorded, current)
	changed := map[string]string{}
	for _, c := range changes {
		changed[c.Name] = c.Kind
	}
	fmt.Fprintf(out, "trusted files: %d recorded", len(recorded))
	if at := policyFile.Projects[policyFile.ProjectKey(projectDir)].PinnedAt; at != "" {
		fmt.Fprintf(out, " (%s)", at)
	}
	fmt.Fprintln(out)
	for _, n := range names {
		state := "unchanged"
		if k, ok := changed[n]; ok {
			state = k
		}
		fmt.Fprintf(out, "  %-40s %s\n", n, state)
	}
	for _, c := range changes {
		if c.Kind == "added" {
			fmt.Fprintf(out, "  %-40s %s (not yet pinned)\n", c.Name, c.Kind)
		}
	}
	pending := 0
	for _, c := range changes {
		if c.Kind != "removed" {
			pending++
		}
	}
	if pending > 0 {
		fmt.Fprintln(out, "changed files are not loaded until re-trusted: `nagent trust --accept`, or the prompt at the next interactive start")
	}
	return nil
}

// configPath resolves the config file for the root command and for
// `nagent trust`: the file --config named, which must exist, and the
// default location otherwise, which need not. One function for both: the
// policy file, the trust records and the protected places are all found
// beside the path it returns.
func configPath(named string) (string, error) {
	if named != "" {
		return config.NamedPath(named)
	}
	return config.DefaultPath()
}

// emptyConfigFlag refuses --config given with an empty value, which is
// what `--config "$UNSET"` passes. configPath reads an empty name as
// "nothing named" — that is how a worker's spec says "the default one" —
// so the flag would have started the session on the default config, not
// the one the operator meant, without a word.
func emptyConfigFlag(cmd *cobra.Command) error {
	if f := cmd.Flags().Lookup("config"); f != nil && f.Changed && f.Value.String() == "" {
		return errors.New("--config was given an empty path: name the config file, or leave the flag out for the default location")
	}
	return nil
}
