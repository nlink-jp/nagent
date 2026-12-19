package agent

import (
	"context"
	"os"

	"github.com/nlink-jp/nagent/internal/llm"
)

// Moving the conversation to another model mid-session (design §30.6,
// §30.7; nagent ADR-0009).

// CauseModelSwitch is the recomposition cause a switch names (design
// §19.3, §30.6): the call after a switch misses the cache because the
// model changed, not because the prefix or the history did.
const CauseModelSwitch = "model_switch"

// ModelSpec is everything the agent holds that belongs to the model in
// use: what New takes from Options for main and the model tier.
type ModelSpec struct {
	Backend     llm.Backend
	Model       string
	RiskBackend llm.Backend
	RiskModel   string
	RiskInOrder bool
	// ImagesOnly, PredictCompaction and EmptyReasks are the profile's
	// properties (Options of the same names).
	ImagesOnly        bool
	PredictCompaction bool
	EmptyReasks       int
	MediaUpload       func(ctx context.Context, f *os.File, name, mime string) (string, error)
	// ContextWindow is the new model's input limit when the settings name
	// one, 0 when a lookup will report it (WindowLookup) or when it stays
	// unknown.
	ContextWindow int
	WindowLookup  bool
}

// FitVerdict is FitWindow's answer.
type FitVerdict int

const (
	// FitUnknown: the window is not known; nothing was judged.
	FitUnknown FitVerdict = iota
	// FitOK: the request fits the window as it stands.
	FitOK
	// FitCompact: the request is over the window, and automatic
	// compaction will bring it under before the first round.
	FitCompact
	// FitCompactOff: over the window, with automatic compaction off.
	FitCompactOff
	// FitCannot: over the window, and compacting cannot bring it under
	// (the fixed part and the retained tail alone are over the line, or no
	// head fits half the window).
	FitCannot
)

// Fit is what FitWindow found: the verdict, the request's estimate and
// the fixed part's estimate, in tokens.
type Fit struct {
	Verdict FitVerdict
	Request int
	Fixed   int
	// FixedOver: under FitCannot, the fixed part with the summary's
	// allowance is over the threshold by itself — no conversation could
	// go on there. Otherwise it is the conversation: the latest turns a
	// compaction keeps verbatim leave no room, or too little lies before
	// them to summarise.
	FixedOver bool
}

// FitWindow judges whether the conversation would go on at window without
// calling the summariser (design §30.7): the request as it stands now is
// estimated, and, over the window, the compaction plan is tried at the
// new length with maybeAutoCompact's own "cannot get under" test. The
// system prompt and the tool declarations are today's: a switch changes
// the web tools, so the judgment is an estimate, as every size here is.
// Called between turns only.
//
// It judges for the next model: the calibration is taken as an earlier
// model's, with its margin, whatever model measured it (design §30.19).
func (a *Agent) FitWindow(window int) Fit {
	saved := a.calibForeign
	a.calibForeign = true
	defer func() { a.calibForeign = saved }()
	// In tokens as the server would count them (design §30.19).
	f := Fit{Request: a.calibrated(a.estimateRequest()), Fixed: a.calibrated(a.estimateFixed())}
	switch {
	case window <= 0:
		f.Verdict = FitUnknown
	case f.Request <= window:
		f.Verdict = FitOK
	case !a.AutoCompact():
		f.Verdict = FitCompactOff
	case !a.compactionFits(window):
		f.Verdict = FitCannot
		// In compactionFits's units: estimates against the window
		// in estimate units.
		f.FixedOver = (a.estimateFixed()+summaryAllowance)*100 >= a.compactAtPct*a.estWindow(window)
	default:
		f.Verdict = FitCompact
	}
	return f
}

// compactionFits reports whether a compaction at window would leave the
// request under the threshold — the test maybeAutoCompact declines by.
func (a *Agent) compactionFits(window int) bool {
	cut, _, err := a.planCompaction(window)
	if err != nil {
		return false
	}
	after := a.estimateFixed() + sizeTokens(a.history[cut:]) + summaryAllowance
	return after*100 < a.compactAtPct*a.estWindow(window)
}

// SetModel replaces the model fields together (design §30.6). Called
// between turns only, like RefreshTools: the agent goroutine is the only
// reader of most of them. The window goes to the new value or back to
// "being looked up", and a new generation begins, so a lookup started for
// the earlier model is dropped (SetContextWindowAt). The measured counts
// are decided again as SetHistory decides them — the earlier model counted
// in its own way — but on the whole request, since the new window is
// judged on it (FitWindow). The prefix tracking forgets: the next main
// call's miss is the switch's.
//
// It returns the new generation.
func (a *Agent) SetModel(spec ModelSpec) int {
	a.backend = spec.Backend
	a.model = spec.Model
	a.riskBackend = spec.RiskBackend
	a.riskModel = spec.RiskModel
	a.riskInOrder = spec.RiskInOrder
	a.imagesOnly = spec.ImagesOnly
	a.predictCompaction = spec.PredictCompaction
	a.emptyReasks = spec.EmptyReasks
	a.mediaUpload = spec.MediaUpload

	a.compactedAt = 0
	// The calibration is kept, marked as the earlier model's, until the
	// new one measures (design §30.19).
	a.calibForeign = true
	a.lastPrompt = a.calibrated(a.estimateRequest())
	a.measuredPrompt, a.estAtMeasure = 0, 0
	a.warnedNoCut, a.warnedNoRoom = false, false
	a.track.forget(CauseModelSwitch)

	gate := newWindowGate(spec.WindowLookup && spec.ContextWindow <= 0)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.window = spec.ContextWindow
	a.windowGate = gate
	a.modelGen++
	return a.modelGen
}

// ModelGeneration is the current model's generation: 0 for the model the
// agent was built with, one more at each SetModel.
func (a *Agent) ModelGeneration() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.modelGen
}

// SetContextWindowAt records the window a lookup found for generation
// gen, and reports whether it was taken: a lookup that comes back after a
// switch is for the earlier model and is dropped (design §30.6).
func (a *Agent) SetContextWindowAt(gen, tokens int) bool {
	a.mu.Lock()
	if gen != a.modelGen {
		a.mu.Unlock()
		return false
	}
	a.window = tokens
	gate := a.windowGate
	a.mu.Unlock()
	gate.release()
	return true
}

// Model is the main model's name now.
func (a *Agent) Model() string { return a.model }
