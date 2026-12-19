package cmd

import (
	"context"
	"errors"
	"fmt"
	"github.com/nlink-jp/nagent/internal/backend"
	"io"
	"os"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nlink-jp/nagent/internal/agent"
	"github.com/nlink-jp/nagent/internal/banner"
	"github.com/nlink-jp/nagent/internal/diagram"
	"github.com/nlink-jp/nagent/internal/mention"
	"github.com/nlink-jp/nagent/internal/skills"
	"github.com/nlink-jp/nagent/internal/termimg"
	"github.com/nlink-jp/nagent/internal/tui"
)

// The front ends (gem-agent ADR-0124 §1): each drives the assembled session, and
// all three start a turn through liveSession.turn.

// runOneShot is -p: one turn, quiet stderr, exit.
func runOneShot(sess *liveSession, cmd *cobra.Command, fl runFlags, rs runSettings, adm admission) error {
	// --- one-shot mode: single turn, quiet stderr, exit ---
	for _, n := range adm.policyNotes {
		fmt.Fprintf(sess.stderr, "warning: %s\n", n)
	}
	go sess.resolveWindow()
	// The measured state, all four branches: passing constants meant
	// one-shot printed nothing when the read lane was unverified —
	// and every shell_exec then needs an approval nobody is there to
	// give (pre-release review).
	if line := banner.SandboxLine(sess.registry.Confined(), sess.registry.ReadLane(), sess.cfg.Sandbox.ReadLanePrompts); line != "" {
		fmt.Fprintln(sess.stderr, line)
	}
	// One-shot returns before the banner is built, so the fact that
	// this run approves its own mutating tools had no surface at all
	// — in the mode where it matters most, since the ladder answers
	// and nobody is at a prompt (pre-release review).
	if sess.ag.AutoApprove() {
		fmt.Fprintln(sess.stderr, banner.AutoApproveOneShotLine())
	}
	// Same argument for the ceiling: one-shot has no footer to carry
	// it and no /readonly to type, so the only place this fact can
	// appear is here (gem-agent ADR-0080 §1, gem-agent ADR-0078's test for a line).
	if sess.ag.CeilingState().ReadOnly {
		fmt.Fprintln(sess.stderr, banner.ReadOnlyOneShotLine(sess.registry.Confined()))
	}
	// Piped stdin becomes a nonce-wrapped data attachment
	// (gem-agent ADR-0055) — never prompt text: the -p string alone is the
	// instruction the risk evaluator sees (gem-agent ADR-0038/0054). A
	// terminal stdin is never read, so an interactive `-p` cannot
	// hang waiting for input. A non-terminal stdin that never
	// closes (an idle pipe inherited from a scheduler or harness)
	// is read to EOF like any other, but the wait is announced
	// after a short grace so it cannot pass for a hang (gem-agent ADR-0067).
	if f, ok := cmd.InOrStdin().(*os.File); !ok || !term.IsTerminal(int(f.Fd())) {
		waited := false
		content, warning := readPipedStdinNoticing(cmd.InOrStdin(), stdinWaitNotice, func() {
			waited = true
			fmt.Fprintln(sess.stderr, stdinWaitMessage)
		})
		if warning != "" {
			fmt.Fprintf(sess.stderr, "warning: %s\n", warning)
		}
		if content != "" {
			sess.ag.AttachData("-", "stdin", content)
		}
		if line := stdinOutcomeLine(content, warning, waited); line != "" {
			fmt.Fprintln(sess.stderr, line)
		}
	}
	if w := fl.worker; w != nil {
		w.attachInputs(sess.ag)
	}
	wrote := false
	runErr := runTurnWith(sess.ctx, rs.ladder, func(turnCtx context.Context) error {
		return sess.turn(turnCtx, fl.prompt, func(s string) {
			wrote = wrote || s != ""
			fmt.Fprint(cmd.OutOrStdout(), s)
		})
	})
	// stdout is model text only: a turn that produced none (blocked
	// prompt, interrupt, backend error) leaves it empty rather than
	// a bare newline (review round 4).
	if wrote {
		fmt.Fprintln(cmd.OutOrStdout())
	}
	if errors.Is(runErr, errInterrupted) {
		return fmt.Errorf("interrupted")
	}
	return runErr
}

// buildBanner composes the startup banner, and reads the diagram font
// the TUI draws with: both happen where they did, after one-shot has
// returned and before a front end shows anything.
func buildBanner(sess *liveSession, cmd *cobra.Command, adm admission, op opened, ld loaded, fe frontEnd) ([]string, diagram.Picture) {
	// --- banner (gem-agent ADR-0078) ---
	// The rule, and the composition, live in internal/banner: a line
	// earns a place here only if nothing else will say it, and that
	// rule needs somewhere to be stated, tested and rendered for the
	// operator-text read-through.
	warnLines := make([]string, 0, len(adm.policyNotes))
	for _, n := range adm.policyNotes {
		warnLines = append(warnLines, string(n))
	}
	// The diagram font is read here, once, and only where pictures can be
	// drawn (gem-agent ADR-0092 §6); a setting that does not load is a warning.
	picture, fontNotes := diagramPicture(fe.images, sess.cfg.TUI.Diagram, systemFonts)
	warnLines = append(warnLines, fontNotes...)
	warnLines = append(warnLines, sess.formsOmittedNotes()...)
	shown, callable, declared := sess.mcpOnRequestCounts()
	bannerLines := banner.Lines(banner.Facts{
		MCPOnRequest: sess.cfg.MCP.OnRequest(), MCPShown: shown, MCPCallable: callable, Declared: declared,
		Version: cmd.Root().Version, Model: sess.cfg.Uses.Main.Model,
		ModelSettings: modelSettingsLabel(sess.cfg),
		Uses:          backend.GroupLines(sess.cfg.Uses),
		Instructions:  sess.contextLabels,
		Servers:       len(sess.mcpClients), Tools: mcpToolCount(sess.registry),
		Skills: len(sess.skillsList), Memories: len(ld.memories),
		ResumedID: op.resumedID, Restored: len(op.restored),
		// The measurement, not the intent: --no-sandbox is folded into
		// sandboxOn already, but a failed write-lane probe zeroes the
		// enforcement and left the banner saying "enabled" while
		// /settings said "DISABLED" — in the one case the row exists for.
		SandboxOn: sess.registry.Confined(), ReadLane: sess.registry.ReadLane(),
		ReadLanePrompts: sess.cfg.Sandbox.ReadLanePrompts,
		AutoApprove:     sess.ag.AutoApprove(),
		ReadOnly:        sess.ag.CeilingState(),
		Notes:           warnLines,
	})
	return bannerLines, picture
}

// runTUI runs the interactive TUI until the operator leaves.
func runTUI(sess *liveSession, cl *cleanups, notes *startupNotes, rs runSettings, adm admission, ld loaded, fe frontEnd, as assembled, bannerLines []string, picture diagram.Picture) error {
	// --- interactive TUI (gem-agent ADR-0002/0003) ---
	// prog is assigned before the TUI runs; the agent only executes
	// inside prog.Run, so the callbacks below never see it half-set.
	var prog *tea.Program
	// Every runner below works under tuiCtx and is counted in runners:
	// when the program ends with one still working — a hangup, a
	// SIGTERM, the last-resort third Ctrl+C — it is cancelled and given
	// a moment to end, so no shell_exec child outlives the session
	// (design §20.12).
	tuiCtx, stopRunners := context.WithCancel(sess.ctx)
	var runners sync.WaitGroup
	// The renderer writes through the sweep writer, which erases the
	// rows a narrowing re-wrapped (gem-agent ADR-0094); the model arms it.
	sweep := tui.NewSweepWriter(os.Stdout)
	// The session's title goes to the footer, and with [tui].window_title
	// to the window, written between two renderer flushes (design §26.8).
	var win *windowTitle
	if sess.cfg.TUI.WindowTitle {
		win = newWindowTitle(sweep.Inject)
	}
	// Automatic titling runs under tuiCtx too, counted in runners
	// (design §26.5).
	sess.title.bind(tuiCtx, func(title string) {
		if win != nil {
			win.Show(title)
		}
		sess.surf.titleChanged()
	})
	// An operator turn, whether or not it carries notices, may title the
	// session. Called before TurnDone: the next turn starts only after
	// it, so the history is read with nothing running (design §26.5).
	afterTurn := func(err error) {
		afterOperatorTurn(err, sess.cfg.Session.AutoTitle, sess.title, sess.ag, func(f func()) { runners.Go(f) }, titleRunFor(sess))
	}
	// The banner goes through the TUI (not stderr): bottom pinning
	// counts every printed line, and the startup clear would wipe a
	// pre-printed banner anyway. Startup warnings join it for the
	// same reason (gem-agent ADR-0021).
	// Nothing reads the tee after the banner; without the freeze the
	// stderr stream accumulated every line for the whole session
	// (review round 3).
	bannerLines = append(bannerLines, notes.freeze()...)
	// A dialog left waiting is told to the terminal (gem-agent ADR-0104): the
	// runtime's own fixed bytes, written between two renderer
	// flushes. "off" passes no notifier, so nothing is scheduled.
	notify := noticeWriter(sess.cfg.TUI.Notify, sweep.Inject)
	model := tui.New(tui.Options{
		Sweep:   sweep,
		Notify:  notify,
		BaseCtx: tuiCtx,
		// Msgs is the wiring gem-agent ADR-0029 shipped without: the catalog
		// was resolved here but never handed to the TUI, so the
		// whole chrome fell back to English (review round 2).
		Msgs:    sess.msgs,
		Theme:   resolveTheme(sess.cfg.TUI.Theme),
		Images:  fe.images,
		Picture: picture,
		// Bubble Tea draws on stdout; its cell size comes from an
		// ioctl there, never from a query (gem-agent ADR-0092 §4).
		CellSize:      func() (termimg.Cell, bool) { return termimg.CellSize(int(os.Stdout.Fd())) },
		ModelName:     sess.cfg.Uses.Main.Model,
		StallWarning:  sess.cfg.Uses.Main.Profile.Kind == backend.OpenAI,
		ProjectDir:    abbreviateHome(sess.projectDir),
		Banner:        bannerLines,
		InitialInput:  rs.initialInput,
		AutoMode:      sess.ag.AutoApprove(),
		AutoState:     sess.ag.AutoApprove,
		ReadOnlyState: sess.ag.CeilingState,
		Title:         sess.title.Get,
		ToggleAuto: func() bool {
			sess.ag.SetAutoApprove(!sess.ag.AutoApprove())
			return sess.ag.AutoApprove()
		},
		CompletePath: func(prefix string) []string {
			return mention.Complete(sess.projectDir, prefix, 24)
		},
		CompleteSlash:   slashCompletions(func() []skills.Skill { return sess.skillsList }),
		Settings:        &as.settingsData,
		ApplySetting:    sess.settings.Apply,
		RefreshSettings: sess.settings.data,
		ExpandInput:     sess.expandInput,
		Shell: func(shellCtx context.Context, command string) {
			runners.Go(func() {
				out := runDirectShell(shellCtx, sess.registry, sess.ag, command, adm.afterShell)
				// Interrupted runs hand a queued message back instead
				// of auto-sending it (gem-agent ADR-0007 via gem-agent ADR-0021).
				prog.Send(tui.ShellDone{Output: out, Interrupted: shellCtx.Err() != nil})
			})
		},
		Compact: func(compactCtx context.Context) {
			runners.Go(func() {
				note, replaced, err := compactNow(compactCtx, sess.ag, sess.msgs, sess.sink)
				if err == nil {
					// The gauge described the replaced history (design
					// B-cmd-30, from lagent 8c9ad65 cmd/frontends.go:206).
					if replaced > 0 {
						prog.Send(tui.Compacted{})
					}
					prog.Send(tui.Attached{Notes: []string{note}})
				}
				if err != nil && compactCtx.Err() != nil {
					// Mirror StartTurn's mapping: a cancellation-caused
					// failure is an interrupt, not a backend error.
					err = context.Canceled
				}
				prog.Send(tui.TurnDone{Err: err})
			})
		},
		StartTurn: func(turnCtx context.Context, input string) {
			runners.Go(func() {
				err := sess.turn(turnCtx, input, func(s string) { prog.Send(tui.TextDelta(s)) })
				if err != nil && turnCtx.Err() != nil {
					// Mirror runTurn's mapping: a cancellation-caused
					// failure is an interrupt, not a backend error.
					err = context.Canceled
				}
				afterTurn(err)
				prog.Send(tui.TurnDone{Err: err})
			})
		},
		Riskbook: func(learnCtx context.Context) {
			runners.Go(func() {
				as.rbRunner.Learn(learnCtx)
				// An interrupted pass says so: the TUI holds notices
				// after it rather than starting a turn (design §20.4).
				prog.Send(tui.TurnDone{Err: interruptedErr(learnCtx)})
			})
		},
		SlashTurn: tui.SlashTurn{
			// /model runs as a turn too: it may ask, and may wait for the
			// server's context length (design §30.5).
			Match: func(input string) bool { return runbookSlashTurn(input) || modelSlashTurn(input) },
			Run: func(slashCtx context.Context, input string) {
				runners.Go(func() {
					if modelSlashTurn(input) {
						sess.surf.output(sess.modelCommand(slashCtx, input))
					} else {
						sess.runbookCommands(rs.cfgPath).run(slashCtx, input)
					}
					prog.Send(tui.TurnDone{Err: interruptedErr(slashCtx)})
				})
			},
		},
		Notices: tuiNotices(sess, &runners, func(m tea.Msg) { prog.Send(m) }, func() string {
			out, _, _ := sess.slash("/clear", ld, as)
			return out
		}, afterTurn),
		Worker: sess.workerScreenFor(rs.cfgPath),
		Slash:  func(in string) (string, bool, bool) { return sess.slash(in, ld, as) },
	})
	prog = tea.NewProgram(model, tea.WithOutput(sweep))
	sess.surf.setProgram(prog)
	// The session ends with its alarms (design §20.12, decision E-Q5):
	// pushed here, after the telemetry and transcript steps, so it runs
	// before them and its records land.
	if sess.bg != nil {
		cl.push("stop the alarms", sess.bg.Close)
	}
	// A closed terminal window ends the session like /quit: Bubble Tea
	// quits on SIGTERM itself, and SIGHUP — the window closing — killed
	// the process before any cleanup ran (design §20.12).
	stopHup := quitOnHangup(prog)
	defer stopHup()
	fe.tuiGate.SetProgram(prog)
	ld.screen.SetProgram(prog)
	go sess.resolveWindow()
	cl.push("restore the standard logger", quietStdLog(func(line string) {
		_ = liveLog{get: func() agent.SessionLog { return sess.sessionLog }}.Log("library_log", map[string]any{"line": line})
	}))
	// A title the session started with (--title, a resumed one) is on the
	// window from the start.
	if win != nil {
		if title := sess.title.Get(); title != "" {
			win.Show(title)
		}
	}
	_, err := prog.Run()
	// Whatever ended the program — /quit, a signal, a panic Bubble Tea
	// recovered — the window gets its title back (design §26.8).
	if win != nil {
		win.Restore()
	}
	stopRunners()
	waitRunners(&runners, runnerGrace)
	// What the exit says — the session_end hooks run in the cleanups —
	// goes to the terminal: the ended program drops what it is sent
	// (gem-agent ADR-0124 addendum, Found 5). Nothing else does.
	sess.surf.endTUI()
	return err
}

// runPlain is the plain line REPL, the fallback when stdin or stdout is
// not a terminal.
func runPlain(sess *liveSession, cmd *cobra.Command, notes *startupNotes, rs runSettings, adm admission, ld loaded, fe frontEnd, as assembled, bannerLines []string) error {
	// Plain REPL / one-shot: the banner is printed, the tee is done.
	notes.freeze()
	for _, line := range bannerLines {
		fmt.Fprintln(sess.stderr, line)
	}
	fmt.Fprintf(sess.stderr, "/help for commands, Ctrl+D to quit\n")
	// After the banner: nothing the lookup reports can split it (it
	// reports nothing here; lagent's says when it fails).
	go sess.resolveWindow()
	// Automatic titling runs under a context cancelled, and waited for,
	// when the REPL ends (design §26.5): sess.ctx is not.
	titleCtx, stopTitle := context.WithCancel(sess.ctx)
	var titles sync.WaitGroup
	// Bounded as the TUI's runners are: a call that ignored its
	// cancellation would otherwise hold the exit.
	defer func() { stopTitle(); waitRunners(&titles, runnerGrace) }()
	sess.title.bind(titleCtx, nil)
	afterTurn := func(err error) {
		afterOperatorTurn(err, sess.cfg.Session.AutoTitle, sess.title, sess.ag, func(f func()) { titles.Go(f) }, titleRunFor(sess))
	}

	// --- plain REPL loop (non-TTY fallback) ---
	// The argv first message (gem-agent ADR-0064) runs before the first read,
	// through the same handling a read line gets; the echoed "> line"
	// keeps the terminal record showing what ran. Piped stdin lines
	// follow as they always have: without -p, a pipe is the operator's
	// own input (gem-agent ADR-0055 §3, gem-agent ADR-0110).
	pending := rs.initialInput
	for {
		var input string
		if pending != "" {
			input, pending = pending, ""
			fmt.Fprintf(sess.stderr, "\n> %s\n", input)
		} else {
			line, err := fe.reader.Read("\n> ")
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(sess.stderr, sess.msgs.Bye)
				return nil
			}
			if err != nil {
				return err
			}
			input = line
		}
		input = strings.TrimSpace(input)
		if input == "" {
			continue
		}
		if strings.HasPrefix(input, "!") {
			command := strings.TrimSpace(strings.TrimPrefix(input, "!"))
			if command == "" {
				continue
			}
			// runTurn's signal handling: Ctrl+C interrupts the command,
			// not the process (gem-agent ADR-0021 — outside it, the default action
			// killed the whole session).
			_ = runTurnWith(sess.ctx, rs.ladder, func(shellCtx context.Context) error {
				fmt.Fprintln(cmd.OutOrStdout(), runDirectShell(shellCtx, sess.registry, sess.ag, command, adm.afterShell))
				return nil
			})
			continue
		}
		if input == "/settings" {
			writeSettingsTable(sess.stderr, sess.settings.data())
			continue
		}
		if turn, handled, errMsg := sess.expandInput(input); handled {
			if errMsg != "" {
				fmt.Fprintln(sess.stderr, errMsg)
				continue
			}
			runErr := runTurnWith(sess.ctx, rs.ladder, func(turnCtx context.Context) error {
				return sess.turn(turnCtx, turn, func(s string) { fmt.Fprint(cmd.OutOrStdout(), s) })
			})
			afterTurn(runErr)
			fmt.Fprintln(cmd.OutOrStdout())
			if runErr != nil && !errors.Is(runErr, errInterrupted) {
				fmt.Fprintf(sess.stderr, "%s%v\n", sess.msgs.ErrorPrefix, runErr)
			}
			continue
		}
		// The plain REPL owns stdin on this goroutine, so the learn pass
		// runs inline: there is no event loop to deadlock, and Ctrl+C
		// reaches it through the shared context.
		if input == "/riskbook learn" {
			as.rbRunner.Learn(sess.ctx)
			continue
		}
		// /model: inline, its question reads the same stdin (design §30.5).
		if modelSlashTurn(input) {
			_ = runTurnWith(sess.ctx, rs.ladder, func(slashCtx context.Context) error {
				for _, l := range sess.modelCommand(slashCtx, input) {
					fmt.Fprintln(sess.stderr, l)
				}
				return nil
			})
			continue
		}
		// The /runbook family: inline, as /riskbook learn — its questions
		// read the same stdin (design §12.8).
		if runbookSlashTurn(input) || strings.TrimSpace(input) == "/worker" {
			_ = runTurnWith(sess.ctx, rs.ladder, func(slashCtx context.Context) error {
				sess.runbookCommands(rs.cfgPath).run(slashCtx, input)
				return nil
			})
			continue
		}
		if input == "/compact" {
			// Synchronous here: the plain REPL has no phase machine, and
			// nothing else can be happening while it waits for a line.
			// runTurn makes Ctrl+C interrupt the summariser call rather
			// than kill the process (gem-agent ADR-0021).
			runErr := runTurnWith(sess.ctx, rs.ladder, func(compactCtx context.Context) error {
				note, _, err := compactNow(compactCtx, sess.ag, sess.msgs, sess.sink)
				if err == nil {
					fmt.Fprintln(sess.stderr, note)
				}
				return err
			})
			if errors.Is(runErr, errInterrupted) {
				fmt.Fprintln(sess.stderr, sess.msgs.Interrupted)
			} else if runErr != nil {
				fmt.Fprintf(sess.stderr, "%s%v\n", sess.msgs.ErrorPrefix, runErr)
			}
			continue
		}
		if strings.HasPrefix(input, "/") {
			out, _, quit := sess.slash(input, ld, as)
			fmt.Fprint(sess.stderr, out)
			if quit {
				return nil
			}
			continue
		}

		// SIGINT cancels the in-flight turn, not the process.
		runErr := runTurnWith(sess.ctx, rs.ladder, func(turnCtx context.Context) error {
			return sess.turn(turnCtx, input, func(s string) { fmt.Fprint(cmd.OutOrStdout(), s) })
		})
		afterTurn(runErr)
		fmt.Fprintln(cmd.OutOrStdout())
		if runErr != nil {
			if errors.Is(runErr, errInterrupted) {
				fmt.Fprintln(sess.stderr, sess.msgs.Interrupted)
				continue
			}
			fmt.Fprintf(sess.stderr, "%s%v\n", sess.msgs.ErrorPrefix, runErr)
		}
	}
}
