package cmd

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/nlink-jp/nagent/internal/ledger"
	"github.com/nlink-jp/nagent/internal/worker"
	"github.com/nlink-jp/nagent/internal/workerview"
)

// The answers for a program (design §31, nagent ADR-0010). Each is made
// whole before a byte is written: one that cannot be made writes nothing
// to stdout.

func writeAnswer(out io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = out.Write(append(b, '\n'))
	return err
}

// readLedger lists the ledger without making it: one not there is empty.
func readLedger(s *ledger.Store) ([]ledger.Entry, int, error) {
	all, bad, err := s.List()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	return all, bad, err
}

// workerStatusJSON is `worker status --json` (design §31.5). It is called
// every few seconds, so while the worker answers it reads neither the
// runbook set, nor the ledger's entries, nor the audit log.
func workerStatusJSON(out io.Writer) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	now := time.Now()
	in := workerview.StatusInput{Head: workerview.NewHead(appVersion, now), View: workerController(dir).Look(), Running: worker.ReadRunning(dir)}
	in.Tokens, in.Runs, in.Evals = worker.ReadDayCounts(dir, now)
	s := ledger.At(filepath.Join(dir, "ledger"))
	if in.View.ConditionsKnown() {
		in.Counted = in.View.Heartbeat.Ledger
	}
	if in.Counted == nil {
		// The mark first, so a change made meanwhile shows as one.
		mark, _ := s.Mark()
		all, bad, err := readLedger(s)
		if err != nil {
			in.LedgerError = err.Error()
		} else {
			in.Counted = &worker.LedgerCounts{Counts: worker.CountStates(all), Unreadable: bad, Counted: mark}
		}
	}
	in.Mark, _ = s.Mark()
	return writeAnswer(out, workerview.MakeStatus(in))
}

// addJSONFlag gives a command --json: the answer for a program.
func addJSONFlag(c *cobra.Command) {
	c.Flags().Bool("json", false, "answer as JSON, for a program (docs/en/reference/worker-json.md)")
}

// jsonFlag reads --json and resets it: the tests run a command again in
// one process.
func jsonFlag(cmd *cobra.Command) bool {
	f := cmd.Flags().Lookup("json")
	on := f.Value.String() == "true"
	_ = f.Value.Set(f.DefValue)
	f.Changed = false
	return on
}

// readForLedger reads what a ledger answer needs besides its entries: the
// runbook set on disk, whom the worker holds, and a call's tag. The set is
// read because someone opened the ledger, not on a timer.
func readForLedger(dir string, now time.Time) workerview.LedgerInput {
	in := workerview.LedgerInput{Head: workerview.NewHead(appVersion, now), Held: map[string]bool{},
		Tag: func(e ledger.Entry) string { return worker.CallTag(dir, e) }}
	set, err := loadRunbookSet()
	if err != nil {
		in.SetError = err.Error()
	} else {
		in.Set = set
	}
	if v := workerController(dir).Look(); v.ConditionsKnown() {
		for _, c := range v.Heartbeat.Conditions {
			if c.Code == worker.CondRunbookHeld && c.Subject != nil {
				in.Held[c.Subject.Name] = true
			}
		}
	}
	return in
}

// ledgerListJSON is `worker ledger --json` (design §31.6).
func ledgerListJSON(out io.Writer, state string) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	in := readForLedger(dir, time.Now())
	s := ledger.At(filepath.Join(dir, "ledger"))
	in.Mark, _ = s.Mark()
	if in.All, in.Bad, err = readLedger(s); err != nil {
		return err
	}
	return writeAnswer(out, workerview.MakeLedgerList(in, state))
}

// ledgerShowJSON is `worker ledger show <id> --json`.
func ledgerShowJSON(out io.Writer, id string) error {
	dir, err := workerDir()
	if err != nil {
		return err
	}
	s := ledger.At(filepath.Join(dir, "ledger"))
	e, err := s.Get(id)
	if err != nil {
		return err
	}
	in := workerview.ShowInput{LedgerInput: readForLedger(dir, time.Now()), Entry: e}
	unread := func(field string, err error) {
		if err != nil {
			in.Unreadable = append(in.Unreadable, field)
		}
	}
	in.Body, err = s.Body(id)
	unread("body", err)
	in.Inputs, err = s.Inputs(e)
	unread("inputs", err)
	in.Evaluations, err = s.Evaluations(id)
	unread("evaluations", err)
	for _, run := range e.Runs {
		if !ledger.ValidID(run) {
			continue
		}
		r := workerview.Run{RunID: run}
		if u, err := worker.ReadUsage(filepath.Join(worker.RunsDir(dir), run)); err == nil {
			r.Tokens, r.ModelCalls = &u.Tokens, &u.Calls
		}
		in.Runs = append(in.Runs, r)
	}
	if n := len(in.Runs); n > 0 {
		res, ok, err := worker.ReadResult(filepath.Join(worker.RunsDir(dir), in.Runs[n-1].RunID))
		unread("last_result", err)
		if ok {
			in.Result = &res
		}
	}
	return writeAnswer(out, workerview.MakeLedgerShow(in))
}
