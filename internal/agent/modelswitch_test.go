package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nlk/guard"
)

// fill gives a a history of n exchanges of about size bytes each.
func fill(a *Agent, n, size int) {
	body := strings.Repeat("x", size)
	for range n {
		a.history = append(a.history, user(body), assistant(body))
	}
}

// SetModel replaces the model fields and decides the measured counts
// again (design §30.6, §30.7): compactedAt 0, lastPrompt the request's
// estimate, no measurement, the prefix tracking forgotten.
func TestSetModelReplacesTheModelAndForgetsTheMeasurements(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 100_000, 5, nil)
	fill(a, 4, 400)
	a.compactedAt, a.lastPrompt, a.measuredPrompt, a.estAtMeasure = len(a.history), 99, 50, 40
	a.track.on = true
	nb := &mockBackend{}
	gen := a.SetModel(ModelSpec{Backend: nb, Model: "inkling", ImagesOnly: true, PredictCompaction: true, EmptyReasks: 2, ContextWindow: 8000})
	if gen != 1 || a.ModelGeneration() != 1 {
		t.Errorf("generation = %d", gen)
	}
	if a.backend != nb || a.Model() != "inkling" || !a.imagesOnly || !a.predictCompaction || a.emptyReasks != 2 {
		t.Errorf("model fields not replaced: %+v", a)
	}
	if a.compactedAt != 0 || a.lastPrompt != a.estimateRequest() || a.measuredPrompt != 0 || a.estAtMeasure != 0 {
		t.Errorf("counts: compactedAt %d lastPrompt %d measured %d/%d", a.compactedAt, a.lastPrompt, a.measuredPrompt, a.estAtMeasure)
	}
	if a.contextWindow() != 8000 {
		t.Errorf("window = %d", a.contextWindow())
	}
	if a.track.histCause != CauseModelSwitch {
		t.Errorf("history cause = %q", a.track.histCause)
	}
}

// A lookup started for the earlier model is dropped (design §30.6).
func TestALookupForTheEarlierModelIsDropped(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 0, 5, nil)
	before := a.ModelGeneration()
	gen := a.SetModel(ModelSpec{Backend: &mockBackend{}, Model: "m2", WindowLookup: true})
	if a.SetContextWindowAt(before, 1_000_000) {
		t.Error("the earlier model's window was taken")
	}
	if a.contextWindow() != 0 {
		t.Errorf("window = %d after a stale lookup", a.contextWindow())
	}
	if !a.SetContextWindowAt(gen, 32_000) || a.contextWindow() != 32_000 {
		t.Errorf("the new model's window was not taken: %d", a.contextWindow())
	}
}

// The window gate opens again for a new lookup: the first round after a
// switch waits for the new model's window.
func TestTheFirstRoundAfterASwitchWaitsForTheNewWindow(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 100_000, 5, nil)
	gen := a.SetModel(ModelSpec{Backend: &mockBackend{}, Model: "m2", WindowLookup: true})
	got := make(chan int, 1)
	go func() { got <- a.awaitWindow(context.Background()) }()
	select {
	case w := <-got:
		t.Fatalf("awaitWindow returned %d before the lookup", w)
	case <-time.After(30 * time.Millisecond):
	}
	a.SetContextWindowAt(gen, 4096)
	if w := <-got; w != 4096 {
		t.Errorf("awaitWindow = %d", w)
	}
}

// FitWindow's four answers (design §30.7).
func TestFitWindow(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 100_000, 5, nil)
	fill(a, 20, 4000) // about 40k tokens
	if f := a.FitWindow(0); f.Verdict != FitUnknown {
		t.Errorf("unknown window: %v", f.Verdict)
	}
	if f := a.FitWindow(200_000); f.Verdict != FitOK {
		t.Errorf("a large window: %v (%d)", f.Verdict, f.Request)
	}
	if f := a.FitWindow(30_000); f.Verdict != FitCompact {
		t.Errorf("a smaller window that compaction reaches: %v (%d)", f.Verdict, f.Request)
	}
	a.system = strings.Repeat("s", 4*40_000) // the fixed part alone over the window
	if f := a.FitWindow(30_000); f.Verdict != FitCannot || f.Fixed < 30_000 || !f.FixedOver {
		t.Errorf("fixed part over the window: %v (fixed %d, over %v)", f.Verdict, f.Fixed, f.FixedOver)
	}
	a.system = "s"
	// A small fixed part, and too few turns before the latest to
	// summarise: the conversation is in the way, not the fixed part.
	b := compactingAgent(t, &mockBackend{}, 100_000, 5, nil)
	fill(b, 2, 40_000)
	if f := b.FitWindow(30_000); f.Verdict != FitCannot || f.FixedOver {
		t.Errorf("too little to compact: %v (over %v)", f.Verdict, f.FixedOver)
	}
	a.SetAutoCompact(false)
	if f := a.FitWindow(30_000); f.Verdict != FitCompactOff {
		t.Errorf("automatic compaction off: %v", f.Verdict)
	}
}

// Right after a compaction, a switch to a shorter window still compacts
// before the first round — compactedAt is not left to say "already
// compacted at this size" (design §30.7; independent verification V2).
func TestASwitchRightAfterACompactionCompactsAgain(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "SUMMARY"}}}
	a := compactingAgent(t, mb, 1_000_000, 5, nil)
	fill(a, 20, 4000)
	a.compactedAt = len(a.history)
	a.SetModel(ModelSpec{Backend: mb, Model: "small", ContextWindow: 30_000})
	if f := a.FitWindow(30_000); f.Verdict != FitCompact {
		t.Fatalf("fit = %v", f.Verdict)
	}
	before := len(a.history)
	a.maybeAutoCompact(context.Background())
	if len(a.history) >= before || len(a.history[0].Attachments) != 1 || a.history[0].Attachments[0].Content != "SUMMARY" {
		t.Errorf("no compaction: %d → %d messages", before, len(a.history))
	}
}

// On a model that takes images only, a document read before a switch is
// not announced as following: the LLM layer's note replaces it (design
// §30.10). An image is announced as before, and Vertex announces both.
func TestAnAttachmentTheModelWillNotReceiveIsNotAnnounced(t *testing.T) {
	doc := llm.Attachment{Kind: "document", Ref: "report.pdf", MIME: "application/pdf", Data: []byte("%PDF")}
	img := llm.Attachment{Kind: "image", Ref: "shot.png", MIME: "image/png", Data: []byte("png")}
	history := []llm.Message{
		{Role: llm.RoleUser, Content: "read these", Attachments: []llm.Attachment{doc, img}},
		{Role: llm.RoleTool, ToolName: "read_document", Content: "ok", Attachments: []llm.Attachment{doc}},
	}
	tag := guard.NewTag()
	for _, tc := range []struct {
		imagesOnly bool
		docSaid    bool
	}{{false, true}, {true, false}} {
		out := wrapToolMessagesFor(history, tag, nil, tc.imagesOnly)
		if got := strings.Contains(out[0].Content, "report.pdf) follows"); got != tc.docSaid {
			t.Errorf("imagesOnly=%v: user document announced %v:\n%s", tc.imagesOnly, got, out[0].Content)
		}
		if got := strings.Contains(out[1].Content, "report.pdf) follows"); got != tc.docSaid {
			t.Errorf("imagesOnly=%v: tool document announced %v:\n%s", tc.imagesOnly, got, out[1].Content)
		}
		if !strings.Contains(out[0].Content, "shot.png) follows as image input") {
			t.Errorf("imagesOnly=%v: the image is not announced:\n%s", tc.imagesOnly, out[0].Content)
		}
		if len(out[0].Attachments) != 2 {
			t.Errorf("imagesOnly=%v: an attachment was dropped before the LLM layer", tc.imagesOnly)
		}
	}
}

// The calibration ratio (design §30.19): 1 until measured, a measured
// ratio held within 0.5 to 2, a count under half its estimate not taken,
// and a tenth of margin while it is an earlier model's.
func TestTheCalibrationRatio(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 100_000, 5, nil)
	if c := a.calibration(); c != 1000 {
		t.Fatalf("unmeasured: %d", c)
	}
	a.noteCalibration(740, 1000)
	if c := a.calibration(); c != 740 {
		t.Errorf("measured: %d", c)
	}
	a.noteCalibration(400, 1000) // the uncached share, not the request
	if c := a.calibration(); c != 740 {
		t.Errorf("a count under half its estimate was taken: %d", c)
	}
	a.noteCalibration(3000, 1000)
	if c := a.calibration(); c != 2000 {
		t.Errorf("above the range: %d", c)
	}
	a.noteCalibration(950, 1000)
	a.calibForeign = true
	if c := a.calibration(); c != 1000 {
		t.Errorf("the margin goes up to 1, no further: %d", c)
	}
	a.noteCalibration(740, 1000)
	a.calibForeign = true
	if c := a.calibration(); c != 840 {
		t.Errorf("an earlier model's ratio: %d", c)
	}
	a.noteCalibration(1200, 1000)
	if a.calibForeign || a.calibration() != 1200 {
		t.Errorf("the new model's measurement replaces it: %d, foreign %v", a.calibration(), a.calibForeign)
	}
}

// The live example (realcheck-addendumL-2026-12-19): the fixed part
// estimated at three quarters of a 65536 window is refused by the raw
// estimate; with the ratio measured on the earlier model, compaction
// makes it fit.
func TestTheCalibratedFitTakesTheMeasurement(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 1_000_000, 5, nil)
	a.system = strings.Repeat("s", 3*50_000)
	fill(a, 20, 4000)
	if f := a.FitWindow(65_536); f.Verdict != FitCannot {
		t.Fatalf("raw: %v (fixed %d)", f.Verdict, f.Fixed)
	}
	// Measured on the model in use: FitWindow judges for the next one,
	// so the margin applies without the switch having happened.
	a.noteCalibration(740, 1000)
	f := a.FitWindow(65_536)
	if a.calibForeign {
		t.Error("FitWindow left the calibration marked as an earlier model's")
	}
	if f.Verdict != FitCompact {
		t.Errorf("calibrated: %v (fixed %d, request %d)", f.Verdict, f.Fixed, f.Request)
	}
	if want := 50_000 * 840 / 1000; f.Fixed < want-50 || f.Fixed > want+50 {
		t.Errorf("the fixed part is reported calibrated: %d, want about %d", f.Fixed, want)
	}
}

// A main round's counted prompt sets the ratio; the measurement the
// trigger reads stays the server's count (design §30.19).
func TestARoundTakesTheCalibration(t *testing.T) {
	mb := &mockBackend{responses: []*llm.Response{{Content: "hi", PromptTokens: 5000, OutputTokens: 5}}}
	a := compactingAgent(t, mb, 1_000_000, 5, nil)
	a.system = strings.Repeat("s", 300)
	if _, err := a.Run(context.Background(), "hello", nil); err != nil {
		t.Fatal(err)
	}
	if a.calib == 0 || a.calibForeign {
		t.Errorf("no calibration after a counted round: %d", a.calib)
	}
	if a.lastPrompt != 5000 {
		t.Errorf("the trigger's measurement changed: %d", a.lastPrompt)
	}
}

// On a predicting profile, the first round after a switch is judged on
// the calibrated estimate, as lastPrompt is on the others (design §30.19;
// verification of §30.19, finding 2).
func TestAPredictingProfileProjectsTheCalibratedEstimate(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 1_000_000, 5, predicting)
	fill(a, 4, 3000)
	raw := a.estimateRequest()
	a.noteCalibration(700, 1000)
	a.SetModel(ModelSpec{Backend: &mockBackend{}, Model: "m", ContextWindow: 65_536, PredictCompaction: true})
	if got, want := a.projectedPrompt(), raw*800/1000; got != want {
		t.Errorf("projected %d, want the calibrated %d (raw %d)", got, want, raw)
	}
}

// FixedOver is decided in compactionFits's units: an estimated fixed part
// just under the line in estimate units is not reported as over by
// itself (verification of §30.19, finding 3).
func TestFixedOverIsJudgedInEstimateUnits(t *testing.T) {
	a := compactingAgent(t, &mockBackend{}, 1_000_000, 5, nil)
	a.system = strings.Repeat("s", 3*60_300)
	fill(a, 12, 4000)
	a.noteCalibration(740, 1000) // 840 with the margin
	f := a.FitWindow(65_536)
	if f.Verdict != FitCannot || f.FixedOver {
		t.Errorf("%v, fixed over %v (fixed %d)", f.Verdict, f.FixedOver, f.Fixed)
	}
}
