package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/intake"
	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/proctree"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/spf13/cobra"
)

// intakeEvaluator is one perspective's evaluator: its point of view, the
// set it runs on and that set's risk use.
type intakeEvaluator struct {
	p     worker.IntakeSpecPerspective
	set   string
	use   backend.Use
	model string
}

// runIntakeChild is the evaluation child (design §15.2, I8): a path of
// its own, never runSession. It reads the configuration as the worker
// does, compares every perspective's set with the one the worker loaded,
// calls the perspectives in order — stopping at a rejection — and adds
// each verdict to intake.jsonl as it arrives. It reads none of the
// project's instructions, memory, skills, hooks or MCP, has no tools, and
// keeps no conversation: its session record holds usage only.
func runIntakeChild(cmd *cobra.Command, spec worker.Spec, runDir string) error {
	record := worker.NewChildRecord(runDir)
	if err := record.Update(func(c *worker.ChildInfo) { c.PID, c.Start = os.Getpid(), proctree.StartOf(os.Getpid()) }); err != nil {
		return err
	}
	if spec.Intake == nil || spec.EntryID == "" {
		return errors.New("an evaluation spec without its perspectives or entry")
	}
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := signal.NotifyContext(parent, syscall.SIGTERM)
	defer stop()
	// The evaluators' calls count against what is left of the day; at
	// the cap no further perspective is called (design §16.2).
	ctx, capped := context.WithCancel(ctx)
	defer capped()
	meter := worker.NewMeter(runDir, spec, record, capped)
	if meter.Refuse() {
		return errors.New("the spec gives no token cap; nothing was evaluated")
	}
	childMeter = func(s llm.Spend) { meter.Add(s.Usage.Amount(), s.Local, s.WebSearch) }
	defer func() { childMeter = nil }()
	// The worker's spec names no configuration ("" is the default one,
	// which is all the worker reads), so the path is resolved as the
	// session child's is. Handing the empty name to the loader read no
	// file at all: every evaluation stopped on "no backend profile".
	cfgPath, err := configPath(spec.Config)
	if err != nil {
		return fmt.Errorf("the configuration: %w", err)
	}
	// The system part alone: each perspective's model settings file is
	// read by its name below, and no other (design §23.4).
	cfg, err := config.LoadSystemWithOverrides(cfgPath, config.Overrides{})
	if err != nil {
		return fmt.Errorf("the configuration: %w", err)
	}
	evals, err := intakeEvaluators(cfg, spec, record)
	if err != nil {
		return err
	}
	body, _, err := bounded.ReadAll(cmd.InOrStdin(), ledger.MaxBodyBytes)
	if err != nil {
		return fmt.Errorf("the task's body: %w", err)
	}
	m := intake.Material{Title: spec.Intake.Title, Body: string(body), Key: spec.Intake.Key, Source: spec.Intake.Source,
		Taking: spec.Intake.Taking, Discovery: spec.Intake.Discovery}
	log, err := session.OpenWorker(sessionsDirOrEmpty(), spec.Project)
	if err == nil {
		defer func() { _ = log.Close() }()
	}
	rejected := false
	for _, ev := range evals {
		line := worker.IntakeLine{RunID: spec.RunID, EntryID: spec.EntryID, Perspective: ev.p.Name, ModelSet: ev.set, Model: ev.model}
		if rejected {
			line.Verdict = string(intake.Skipped)
		} else {
			if log != nil {
				_ = log.Log(session.KindIntake, session.IntakeRecord{EntryID: spec.EntryID, RunID: spec.RunID, Perspective: ev.p.Name})
			}
			j, usage, timing := callEvaluator(ctx, ev, m)
			line.Verdict, line.Confidence, line.Code, line.Reason, line.Problem = string(j.Verdict), j.Confidence, j.Code, j.Reason, j.Problem
			rejected = j.Verdict == intake.Rejected
			if log != nil && !usage.Empty() {
				rec := session.UsageRecord{Source: session.UsageIntake, Purpose: string(backend.Risk),
					Backend: ev.use.Profile.Name, BackendKind: string(ev.use.Profile.Kind), Model: ev.model}
				rec.SetTokens(usage)
				rec.SetTiming(timing)
				_ = log.Log(session.KindUsage, rec)
			}
		}
		if err := worker.AppendIntake(runDir, line); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

// sessionsDirOrEmpty is the state directory's sessions, "" when it
// cannot be found (the record is then not written; the verdicts are).
func sessionsDirOrEmpty() string {
	d, err := session.DefaultDir()
	if err != nil {
		return ""
	}
	return d
}

// intakeEvaluators reads every perspective's model settings file and
// compares it with the one the worker loaded, before any model is called
// (design §15.2, I3; §23.4): a file that cannot be used, or one sending
// data elsewhere, stops the child, naming the perspective whose own file
// it was.
func intakeEvaluators(cfg *config.Config, spec worker.Spec, record *worker.ChildRecord) ([]intakeEvaluator, error) {
	var out []intakeEvaluator
	for _, p := range spec.Intake.Perspectives {
		name, dests, own := p.ModelSet, p.Dests, p.ModelSet != ""
		if !own {
			name, dests = spec.ModelSet, spec.Dests
		}
		if name == "" {
			name = config.DefaultModelSet
		}
		stopped := func(reason string, err error) error {
			_ = record.Update(func(c *worker.ChildInfo) {
				c.Stopped = reason
				if own {
					c.Perspective = p.Name
				}
			})
			return err
		}
		a, err := cfg.ModelSet(name)
		if err != nil {
			return nil, stopped(worker.ReasonModelSetMissing, fmt.Errorf("the model settings file (model_set %q) the perspective %q evaluates on cannot be used now: %w; nothing was evaluated", name, p.Name, err))
		}
		if changes := destChanges(dests, useDests(a)); len(changes) > 0 {
			return nil, stopped(worker.ReasonModelSetChanged, fmt.Errorf("the model settings file (model_set %q) the perspective %q evaluates on sends data elsewhere than when the worker loaded it (%s); nothing was evaluated", name, p.Name, strings.Join(changes, "; ")))
		}
		use := a.Get(backend.Risk)
		out = append(out, intakeEvaluator{p: p, set: name, use: use, model: use.Model})
	}
	return out, nil
}

// callEvaluator makes one evaluator call, bounded in time, and reads the
// answer strictly (design §15.3). A failed call is no answer. The
// Timing is the call's, for its usage record (design §19.5).
func callEvaluator(ctx context.Context, ev intakeEvaluator, m intake.Material) (intake.Judgment, llm.Usage, llm.Timing) {
	p := ev.p.Perspective()
	none := func(problem string) intake.Judgment {
		return intake.Judgment{Perspective: p.Name, Verdict: intake.None, Problem: problem}
	}
	system, user, err := intake.Prompt(p, m)
	if err != nil {
		return none(err.Error()), llm.Usage{}, llm.Timing{}
	}
	client, err := newMeteredClient(ctx, ev.use, false)
	if err != nil {
		return none("the model: " + err.Error()), llm.Usage{}, llm.Timing{}
	}
	client = client.WithModel(ev.use.Model).WithThinking(ev.use.Thinking, "intake")
	callCtx, cancel := context.WithTimeout(ctx, worker.IntakeCallCap)
	defer cancel()
	resp, err := client.ChatStream(llm.WithSource(callCtx, session.UsageIntake), system,
		[]llm.Message{{Role: llm.RoleUser, Content: user}}, nil, nil)
	if err != nil {
		return none("the call: " + err.Error()), llm.Usage{}, llm.Timing{}
	}
	return intake.WhyNone(intake.Read(p, resp.Content), resp.FinishReason, resp.BlockReason), resp.Usage(), resp.Timing
}
