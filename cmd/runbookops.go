package cmd

import (
	"errors"
	"fmt"
	"time"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/runbook"
)

// The operations on the runbook set, as runbook.change names them
// (design §12.10).
const (
	opCreate  = "create"
	opChange  = "change"
	opRemove  = "remove"
	opDisable = "disable"
	opEnable  = "enable"
	opRestore = "restore"
	opBudget  = "budget"
	opConfirm = "confirm"
)

// errAlreadyConfirmed is a confirm of a runbook confirmed as it is:
// said, not asked (design §14.13.5).
var errAlreadyConfirmed = errors.New("already confirmed")

// runbookPlan is one change to the runbook set, checked and ready to be
// shown and, on the operator's "save", written (design §12.4, §12.6).
// What is shown is what is written: Write carries the bytes shown and
// the versions they replace.
type runbookPlan struct {
	Op   string
	Name string // "" for a budget change
	// Old and New are the runbook's bytes before and after (nil: none).
	Old, New []byte
	// OldSet and NewSet are set.toml before and after, when it changes.
	OldSet, NewSet []byte
	// Before is the set on disk (nil when it does not load or does not
	// exist yet); After is the set as it would be.
	Before, After *runbook.Set
	Write         runbook.Write
	// SetRewritten is a budget change written from set.toml's
	// declaration, its comments not kept (pre-release pass 2, #7).
	SetRewritten bool
}

// NewFingerprint is the fingerprint the change gives the runbook ("" for
// a removal or a budget change).
func (p *runbookPlan) NewFingerprint() string {
	if p.Name == "" || p.New == nil || p.After == nil {
		return ""
	}
	rb, _ := p.After.Find(p.Name)
	return rb.Hash
}

// OldFingerprint is the runbook's fingerprint on disk ("" when there was
// none, or the set on disk does not load).
func (p *runbookPlan) OldFingerprint() string {
	if p.Name == "" || p.Before == nil {
		return ""
	}
	rb, _ := p.Before.Find(p.Name)
	return rb.Hash
}

// runbookTarget is the set the operations change: the worker's (design
// §12.7, G12).
type runbookTarget struct {
	Dir string
	Env runbook.Env
	// Sets are the model settings files a runbook may name, default
	// first (design §14.8, §23.4); nil when the worker's configuration
	// does not load.
	Sets []string
}

// targetFor is the set in dir judged against cfg, the configuration at
// path as the worker reads it (nil when it does not load).
func targetFor(dir string, cfg *config.Config, path string) runbookTarget {
	t := runbookTarget{Dir: dir, Env: runbookEnv(cfg, path)}
	if cfg != nil {
		t.Sets = append([]string{config.DefaultModelSet}, cfg.ModelSetNames()...)
	}
	return t
}

// plan checks a change to one runbook (newRaw nil removes it) and, when
// setTOML is not nil, to set.toml. op "" names it create or change.
func (t runbookTarget) plan(op, name string, newRaw, setTOML []byte) (*runbookPlan, error) {
	return t.planWith(op, name, newRaw, setTOML, nil)
}

// planWith is plan with other runbooks laid over the set when it is
// loaded, and only then: they are drafts of this session a draft's feeds
// names (design §28.8). Write never carries them, so nothing of them is
// written.
func (t runbookTarget) planWith(op, name string, newRaw, setTOML []byte, also map[string][]byte) (*runbookPlan, error) {
	p := &runbookPlan{Op: op, Name: name, New: newRaw, NewSet: setTOML}
	ov := runbook.Overlay{SetTOML: setTOML}
	if name != "" {
		old, err := runbook.ReadCurrent(t.Dir, t.Env.Home, name)
		if err != nil {
			return nil, err
		}
		if old == nil && newRaw == nil {
			return nil, fmt.Errorf("the set has no runbook %q", name)
		}
		p.Old = old
		ov.Runbooks = map[string][]byte{name: newRaw}
		p.Write.Prev = map[string]string{name: runbook.RawHash(old)}
		if p.Op == "" {
			p.Op = opChange
			if old == nil {
				p.Op = opCreate
			}
		}
	}
	if setTOML != nil {
		old, err := runbook.ReadCurrent(t.Dir, t.Env.Home, "")
		if err != nil {
			return nil, err
		}
		p.OldSet = old
		p.Write.PrevSet = runbook.RawHash(old)
	}
	p.Write.Overlay = ov
	before, err := t.before()
	if err != nil {
		return nil, err
	}
	p.Before = before
	load := ov
	if len(also) > 0 {
		load.Runbooks = map[string][]byte{}
		for k, v := range also {
			load.Runbooks[k] = v
		}
		for k, v := range ov.Runbooks {
			load.Runbooks[k] = v
		}
	}
	after, err := runbook.LoadWith(t.Dir, t.Env, load)
	if err != nil {
		return nil, err
	}
	p.After = after
	if fp := p.NewFingerprint(); fp != "" {
		p.Write.Want = map[string]string{name: fp}
		// The operation decides whether the operator's "yes" confirms
		// what was shown — a disable does not (design §14.13.4, V12).
		switch p.Op {
		case opCreate, opChange, opEnable, opRestore:
			p.Write.Confirm = []string{name}
		}
	}
	return p, nil
}

// planConfirm is the runbook as it is, to be confirmed (design
// §14.13.5): nothing but the confirmation is written.
func (t runbookTarget) planConfirm(name string) (*runbookPlan, error) {
	set, err := runbook.Load(t.Dir, t.Env)
	if err != nil {
		return nil, err
	}
	rb, ok := set.Find(name)
	switch {
	case !ok:
		return nil, fmt.Errorf("the set has no runbook %q", name)
	case rb.Disabled:
		return nil, errDisabled
	case set.IsConfirmed(rb):
		return nil, errAlreadyConfirmed
	}
	return &runbookPlan{Op: opConfirm, Name: name, New: rb.Raw, Before: set, After: set,
		Write: runbook.Write{Want: map[string]string{name: rb.Hash}, Confirm: []string{name}}}, nil
}

// errDisabled is a confirm of a disabled runbook: enabling it shows it.
var errDisabled = errors.New("disabled")

// planSave is a draft written to the set: a new set gets set.toml with
// the draft's daily limits (design §12.6).
func (t runbookTarget) planSave(name string, raw []byte, dailyTokens int64, dailyRuns int) (*runbookPlan, error) {
	return t.planDraft(name, raw, dailyTokens, dailyRuns, nil)
}

// planDraft is planSave with drafts of this session laid over the set
// when it is loaded (planWith; design §28.8).
func (t runbookTarget) planDraft(name string, raw []byte, dailyTokens int64, dailyRuns int, also map[string][]byte) (*runbookPlan, error) {
	var setTOML []byte
	cur, err := runbook.ReadCurrent(t.Dir, t.Env.Home, "")
	if err != nil {
		return nil, err
	}
	if cur == nil {
		if dailyTokens <= 0 || dailyRuns <= 0 {
			return nil, errors.New("the set has no set.toml yet, so it has no daily limits: pass daily_tokens and daily_runs as arguments")
		}
		setTOML = runbook.SetTOML(dailyTokens, dailyRuns)
	}
	return t.planWith("", name, raw, setTOML, also)
}

// planEnabled disables or enables a runbook by its head's first line
// alone (G5, G11).
func (t runbookTarget) planEnabled(name string, on bool) (*runbookPlan, error) {
	old, err := runbook.ReadCurrent(t.Dir, t.Env.Home, name)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, fmt.Errorf("the set has no runbook %q", name)
	}
	next, err := runbook.SetEnabled(old, on)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	op := opDisable
	if on {
		op = opEnable
	}
	// "Already" is what loading says, not whether the text edit changed
	// the bytes: a head the edit cannot read (enabled = false with a
	// comment, say) is disabled and the edit leaves it alone (pre-release
	// pass 2, #1).
	// From this runbook's head alone: a fault in another runbook, or the
	// lock, must not turn "already" into "edit it by hand" (pre-release
	// pass 3, #2).
	if disabled, err := runbook.HeadDisabled(old); err == nil && disabled != on {
		state := "disabled"
		if on {
			state = "enabled"
		}
		return nil, fmt.Errorf("%s is already %s", name, state)
	}
	if string(next) == string(old) {
		return nil, fmt.Errorf("%s: the head's enabled line could not be changed safely; edit it by hand (enabled = false as the head's first line)", name)
	}
	p, err := t.plan(op, name, next, nil)
	if err != nil {
		return nil, err
	}
	// What was written must be what was asked: a head whose enabled line
	// the text edit could not find would be reported as changed and
	// still run (pre-release pass 1, #1).
	if rb, ok := p.After.Find(name); !ok || rb.Disabled == on {
		return nil, fmt.Errorf("%s: the head's enabled line could not be changed safely; edit it by hand (enabled = false as the head's first line)", name)
	}
	return p, nil
}

// before is the set on disk for a plan: nil when there is none yet or it
// does not load as a set (a change may be what fixes it). Any other
// failure — the set's lock held past its wait — stops the plan: shown
// without the set as it is, a removal would render nothing and a budget
// change "none" (pre-release pass 2, #3).
func (t runbookTarget) before() (*runbook.Set, error) {
	set, err := runbook.Load(t.Dir, t.Env)
	var inv *runbook.Invalid
	switch {
	case err == nil:
		return set, nil
	case errors.As(err, &inv), runbookSetMissing(t):
		return nil, nil
	}
	return nil, err
}

func (t runbookTarget) planRemove(name string) (*runbookPlan, error) {
	return t.plan(opRemove, name, nil, nil)
}

// planRestore puts back the earlier version with this number in the
// history listing (G12).
func (t runbookTarget) planRestore(name string, number int) (*runbookPlan, error) {
	raw, err := runbook.ReadVersion(t.Dir, t.Env.Home, name, number, t.Env.UID)
	if err != nil {
		return nil, err
	}
	return t.plan(opRestore, name, raw, nil)
}

func (t runbookTarget) planBudget(dailyTokens int64, dailyRuns int) (*runbookPlan, error) {
	if dailyTokens <= 0 || dailyRuns <= 0 {
		return nil, errors.New("the daily limits must be positive: tokens, then runs")
	}
	// Only the two limits change: [intake] and the rest are kept
	// (design §15.4, I2).
	cur, err := runbook.ReadCurrent(t.Dir, t.Env.Home, "")
	if err != nil {
		return nil, err
	}
	setTOML, inPlace, err := runbook.WithBudget(cur, dailyTokens, dailyRuns)
	if err != nil {
		return nil, err
	}
	p, err := t.plan(opBudget, "", nil, setTOML)
	if err != nil {
		return nil, err
	}
	// The plan compares against the bytes it was made from (pre-release
	// pass 2, #7): a hand edit between the two reads is refused at apply,
	// not lost.
	p.Write.PrevSet, p.OldSet = runbook.RawHash(cur), cur
	p.SetRewritten = !inPlace
	return p, nil
}

// apply writes the plan under the set's lock (design §12.6).
func (t runbookTarget) apply(p *runbookPlan, now time.Time) (*runbook.Set, error) {
	w := p.Write
	w.Now = now
	return runbook.Apply(t.Dir, t.Env, w)
}
