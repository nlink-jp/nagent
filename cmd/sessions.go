package cmd

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/pathid"
	"github.com/nlink-jp/nagent/internal/session"

	"github.com/spf13/cobra"
)

var flagSessionsAll bool

var sessionsCmd = &cobra.Command{
	Use:   "sessions",
	Short: "List resumable sessions for this project",
	Long: `List the recorded sessions for the current project, newest first.
A one-shot (-p) run is marked [-p], a worker run [worker].

Resume one with --resume <id>, or the most recent interactive one with
--continue (it passes over [-p] and [worker] sessions).
Sessions from other project directories are not listed: a session
resumes only into the directory it was recorded in.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE:         runSessions,
}

func init() {
	sessionsCmd.Flags().BoolVar(&flagSessionsAll, "all", false, "list sessions from every project, not just this one")
	rootCmd.AddCommand(sessionsCmd)
}

func runSessions(cmd *cobra.Command, args []string) error {
	dir, err := session.DefaultDir()
	if err != nil {
		return err
	}
	projectDir := ""
	if !flagSessionsAll {
		var err error
		if projectDir, err = currentProject(); err != nil {
			return err
		}
	}
	metas, more, err := session.List(dir, projectDir)
	if err != nil {
		return err
	}
	// The worker's children, kept apart (design §13.4), are listed too,
	// marked; resume reaches them by id.
	worker, wmore, err := session.ListWorker(dir, projectDir)
	if err != nil {
		return err
	}
	metas = append(metas, worker...)
	more = more || wmore
	sort.Slice(metas, func(i, j int) bool { return metas[i].LastActive.After(metas[j].LastActive) })
	out := cmd.OutOrStdout()
	if more {
		fmt.Fprintf(cmd.ErrOrStderr(), "note: more than %d session files — the listing is cut; --resume takes a full id\n", session.ListCap)
	}
	if len(metas) == 0 {
		if flagSessionsAll {
			fmt.Fprintf(out, "no sessions recorded yet (%s)\n", dir)
			return nil
		}
		fmt.Fprintf(out, "no sessions recorded for %s\n(nagent sessions --all lists every project)\n", projectDir)
		return nil
	}
	writeSessions(out, metas, sessionTrails(metas, cmd.ErrOrStderr()), flagSessionsAll)
	return nil
}

// sessionTrails reads, for each session listed, what one read of its
// transcript tells (design §26.6, §30.9): its title and its latest
// model. Only the listing reads them: a title or a switch can be anywhere
// in a transcript, so finding them reads the whole file, and --continue
// and --resume do not need it. A -p run and a worker's child are read
// too: --resume opens them interactively, where they can be titled
// (independent verification, F3).
func sessionTrails(metas []session.Meta, errOut io.Writer) map[string]session.Trail {
	trails := map[string]session.Trail{}
	for _, m := range metas {
		tr, err := session.ReadTrail(m.Path)
		if err != nil {
			fmt.Fprintf(errOut, "warning: cannot read the title of session %s: %v\n", session.Short(m.ID), err)
			continue
		}
		trails[m.Path] = tr
	}
	return trails
}

// writeSessions renders the listing. Separate from runSessions so the
// formatting is testable without a home directory or a cwd.
// A session with a title shows it where the first message's clip goes.
// The model column is the latest assignment's main model, marked "*" when
// the session switched models on the way (design §30.9).
func writeSessions(out io.Writer, metas []session.Meta, trails map[string]session.Trail, showProject bool) {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, m := range metas {
		// The id no longer carries the start time (gem-agent ADR-0071 §1): the
		// listing shows both, the id shortened to what resume accepts.
		tr := trails[m.Path]
		model := m.Header.Model
		if tr.HasHeader {
			model = tr.LatestModel()
			if len(tr.Switches) > 0 {
				model += "*"
			}
		}
		row := []string{session.Short(m.ID) + originMark(m.Header.Origin), m.Started.Local().Format("2006-01-02 15:04"), ago(m.LastActive), humanBytes(m.Size), model}
		if showProject {
			row = append(row, abbreviateHome(m.Header.Project))
		}
		if title := tr.Title; title != "" {
			row = append(row, title)
		} else {
			row = append(row, m.Preview)
		}
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	_ = tw.Flush()
	fmt.Fprintln(out, "\nresume with:  nagent --resume <id or its first characters>   (or --continue for the most recent interactive one)")
}

// originMark is the listing's mark for a session that did not start
// interactively (design §13.3): --continue passes it over.
func originMark(origin string) string {
	switch origin {
	case session.OriginOneShot:
		return " [-p]"
	case session.OriginWorker:
		return " [worker]"
	case "":
		return ""
	}
	// An origin this version does not know (a later one wrote it):
	// shown as it is, since --continue passes it over too.
	return " [" + origin + "]"
}

// resolveResume finds the session --continue / --resume names and loads
// it, refusing rather than warning when it does not belong here.
//
// The refusal is deliberate (gem-agent ADR-0005): a transcript replayed in
// the wrong tree describes files that are not there. A session recorded on
// another model is not refused (nagent ADR-0009): the destinations it has
// not been sent to are confirmed under the transcript's lock
// (confirmResume). The message names what to do instead.
func resolveResume(dir, projectDir, id string) (session.Meta, error) {
	var meta session.Meta
	if id == "" {
		latest, ok, more, others, err := session.Latest(dir, projectDir)
		if err != nil {
			return meta, err
		}
		if more {
			// The newest of a cut listing is not the latest session
			// (review A-04): name one instead of guessing. Checked
			// before "not found", which a cut listing would otherwise
			// be blamed on (design §13.3).
			return meta, fmt.Errorf("more than %d session files — --continue cannot tell which is latest; pass --resume <id>", session.ListCap)
		}
		if !ok {
			if others {
				return meta, fmt.Errorf("no previous interactive session recorded for %s — --continue does not resume one-shot (-p) or worker sessions; `nagent sessions` lists them, and --resume <id> opens one", projectDir)
			}
			return meta, fmt.Errorf("no previous session recorded for %s — start one without --continue", projectDir)
		}
		meta = latest
	} else {
		// A full id or an unambiguous prefix of one (gem-agent ADR-0071 §1): the
		// listing shows eight characters, and eight is what one types.
		found, err := session.FindByPrefix(dir, projectDir, id)
		if err != nil {
			return meta, fmt.Errorf("%v — `nagent sessions` lists what is there", err)
		}
		meta = found
	}

	if meta.Header.Project != "" && !pathid.Same(meta.Header.Project, projectDir) {
		return meta, fmt.Errorf("session %s belongs to %s, not %s — cd there and run nagent --resume %s",
			meta.ID, meta.Header.Project, projectDir, meta.ID)
	}

	// The history itself is NOT loaded here: loading before Reopen's
	// flock left a window where another process's final appends landed
	// between our read and our lock — we then appended after records
	// we never replayed (review round 2). loadResumedHistory runs
	// under the lock.
	return meta, nil
}

// loadResumedHistory reads the resumed transcript UNDER the flock that
// Reopen already holds — path comes from the open Logger, so the file
// read is exactly the file being appended to.
func loadResumedHistory(lg *session.Logger, id string) ([]llm.Message, []string, error) {
	history, _, skipped, err := session.Load(lg.Path())
	if err != nil {
		return nil, nil, err
	}
	if len(history) == 0 {
		return nil, nil, fmt.Errorf("session %s has no conversation to resume — start without --resume", id)
	}
	var notes []string
	if skipped > 0 {
		// A shorter conversation that says nothing looks complete; the
		// count is the honest version (gem-agent ADR-0021).
		notes = append(notes, fmt.Sprintf("session %s: %d unreadable line(s) skipped — likely a torn write from a crash; the rest of the conversation is intact", id, skipped))
	}
	return history, notes, nil
}

// reopenSessionLog reopens the transcript being resumed. confirm, when
// set, runs under the lock Reopen took, before anything is written
// (design §30.4): an error from it closes the file with nothing appended.
func reopenSessionLog(dir, projectDir, id, version, origin string, uses []session.UseRef, onUsage func(session.UsageRecord), confirm func(lg *session.Logger) error) (*session.Logger, error) {
	lg, err := session.Reopen(dir, projectDir, id)
	if err != nil {
		return nil, err
	}
	if confirm != nil {
		if err := confirm(lg); err != nil {
			_ = lg.Close()
			return nil, err
		}
	}
	lg.SetUses(uses)
	lg.SetUsageHook(onUsage)
	// Best-effort marker: a transcript that shows where a resume
	// happened is far easier to read back than one that does not.
	// The header keeps the origin of the run that began it; the
	// marker names the resuming run's (design §13.2).
	resumedBy := origin
	if resumedBy == "" {
		resumedBy = "interactive"
	}
	_ = lg.Log(session.KindResumed, map[string]string{"version": version, "origin": resumedBy})
	return lg, nil
}

// openSessionLog starts a new transcript, or reopens the one being
// resumed. A resumed session appends to its own file: one file is one
// conversation, however many processes it took (gem-agent ADR-0005).
//
// uses is the session's assignment: the header records it, and the logger
// adds each use's profile to the usage records that name it (design §6.3).
// set is the model settings file the session starts on (design §30.3).
//
// onUsage, when set, sees every usage record the logger writes.
func openSessionLog(dir, resumeID, projectDir, model, location, version, origin, set string, uses []session.UseRef, onUsage func(session.UsageRecord)) (*session.Logger, error) {
	if resumeID != "" {
		return reopenSessionLog(dir, projectDir, resumeID, version, origin, uses, onUsage, nil)
	}
	open := session.Open
	if origin == session.OriginWorker {
		open = session.OpenWorker
	}
	lg, err := open(dir, projectDir)
	if err != nil {
		return nil, err
	}
	lg.SetUses(uses)
	lg.SetUsageHook(onUsage)
	if err := lg.Log(session.KindHeader, session.Header{
		Schema:   session.SchemaVersion,
		Version:  version,
		Model:    model,
		Project:  projectDir,
		Location: location,
		Uses:     uses,
		Origin:   origin,
		Set:      set,
	}); err != nil {
		_ = lg.Close()
		return nil, err
	}
	if origin == session.OriginWorker {
		// The worker's transcripts are kept 90 days (design §13.4); each
		// child sweeps its project's on the way in. Best effort: a
		// failed sweep is retried by the next child. The transcript just
		// opened is new and held, so it is never one of them.
		_, _ = session.PruneWorker(dir, projectDir, session.WorkerKeep, time.Now())
	}
	return lg, nil
}

// ago renders a coarse age; a session list is scanned, not read.
func ago(t time.Time) string {
	if t.IsZero() {
		return "?"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%dKB", n/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}
