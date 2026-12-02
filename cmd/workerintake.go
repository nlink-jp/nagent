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
	if err := worker.WriteChildInfo(runDir, worker.ChildInfo{PID: os.Getpid(), Start: proctree.StartOf(os.Getpid())}); err != nil {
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
	cfg, err := config.LoadAsWorker(spec.Config)
	if err != nil {
		return fmt.Errorf("the configuration: %w", err)
	}
	evals, err := intakeEvaluators(cfg, spec, runDir)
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
			j, usage := callEvaluator(ctx, ev, m)
			line.Verdict, line.Confidence, line.Code, line.Reason, line.Problem = string(j.Verdict), j.Confidence, j.Code, j.Reason, j.Problem
			rejected = j.Verdict == intake.Rejected
			if log != nil && !usage.Empty() {
				_ = log.Log(session.KindUsage, session.UsageRecord{Source: session.UsageIntake, Purpose: string(backend.Risk),
					Backend: ev.use.Profile.Name, BackendKind: string(ev.use.Profile.Kind), Model: ev.model,
					Prompt: usage.Prompt, Output: usage.Output, Thoughts: usage.Thoughts, Cached: usage.Cached, ToolPrompt: usage.ToolPrompt, Total: usage.Total})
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

// intakeEvaluators compares every perspective's set with the one the
// worker loaded, before any model is called (design §15.2, I3): a set
// gone or sending data elsewhere stops the child, naming the
// perspective whose own set it was.
func intakeEvaluators(cfg *config.Config, spec worker.Spec, runDir string) ([]intakeEvaluator, error) {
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
			info, _ := worker.ReadChildInfo(runDir)
			info.Stopped = reason
			if own {
				info.Perspective = p.Name
			}
			_ = worker.WriteChildInfo(runDir, info)
			return err
		}
		a, ok := cfg.ModelSet(name)
		if !ok {
			return nil, stopped(worker.ReasonModelSetMissing, fmt.Errorf("the model set %q the perspective %q evaluates on is not in the configuration any more; nothing was evaluated", name, p.Name))
		}
		if changes := destChanges(dests, useDests(a)); len(changes) > 0 {
			return nil, stopped(worker.ReasonModelSetChanged, fmt.Errorf("the model set %q the perspective %q evaluates on sends data elsewhere than when the worker loaded it (%s); nothing was evaluated", name, p.Name, strings.Join(changes, "; ")))
		}
		use := a.Get(backend.Risk)
		out = append(out, intakeEvaluator{p: p, set: name, use: use, model: use.Model})
	}
	return out, nil
}

// callEvaluator makes one evaluator call, bounded in time, and reads the
// answer strictly (design §15.3). A failed call is no answer.
func callEvaluator(ctx context.Context, ev intakeEvaluator, m intake.Material) (intake.Judgment, llm.Usage) {
	p := ev.p.Perspective()
	none := func(problem string) intake.Judgment {
		return intake.Judgment{Perspective: p.Name, Verdict: intake.None, Problem: problem}
	}
	system, user, err := intake.Prompt(p, m)
	if err != nil {
		return none(err.Error()), llm.Usage{}
	}
	client, err := newModelClient(ctx, ev.use, false)
	if err != nil {
		return none("the model: " + err.Error()), llm.Usage{}
	}
	client = client.WithModel(ev.use.Model).WithThinking(ev.use.Thinking, "intake")
	callCtx, cancel := context.WithTimeout(ctx, worker.IntakeCallCap)
	defer cancel()
	resp, err := client.ChatStream(llm.WithSource(callCtx, session.UsageIntake), system,
		[]llm.Message{{Role: llm.RoleUser, Content: user}}, nil, nil)
	if err != nil {
		return none("the call: " + err.Error()), llm.Usage{}
	}
	return intake.WhyNone(intake.Read(p, resp.Content), resp.FinishReason, resp.BlockReason), resp.Usage()
}
