//go:build live

package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/tools"
)

// Measurement for design §25.7 (RFP addendum G, G-Q3): does a local
// OpenAI-compatible server answer the risk review's two judgments
// faster when they are sent at once than in order, and what does a
// cut-off cost the request after it? The decision rule was fixed before
// measuring (design §25.7, approved 2026-12-10): run at once only when,
// on every measured server, the median time until both are in is at
// least 15% shorter, the median time until the first's answer is in
// grows by no more than 1.5 times, and the median for the request after
// a cut-off grows by no more than 1.5 times.
//
// Pairs are interleaved (in order, at once, in order, …) so that a
// server warming up or slowing down hits both modes alike, and the two
// kinds of call alternate. A first pair, not counted, loads the model.
//
//	OPENAI_TEST_BASE_URL=http://localhost:1234/v1 OPENAI_TEST_MODEL=<model> \
//	  go test -tags live -run RiskPairLocal -v -timeout 60m ./internal/agent/
//
// OPENAI_TEST_PROVIDER names another server kind (default lmstudio);
// OPENAI_TEST_THINKING a level; RISKPAIR_REPS the pairs per mode
// (default 10); RISKPAIR_CUT_AFTER how long the second runs before it
// is cut off (default 500ms).
func TestRiskPairLocal(t *testing.T) {
	base := os.Getenv("OPENAI_TEST_BASE_URL")
	model := os.Getenv("OPENAI_TEST_MODEL")
	if base == "" || model == "" {
		t.Skip("OPENAI_TEST_BASE_URL / OPENAI_TEST_MODEL unset")
	}
	provider := os.Getenv("OPENAI_TEST_PROVIDER")
	if provider == "" {
		provider = llm.ProviderLMStudio
	}
	reps := 10
	if v, err := strconv.Atoi(os.Getenv("RISKPAIR_REPS")); err == nil && v > 0 {
		reps = v
	}
	cutAfter := 500 * time.Millisecond
	if v, err := time.ParseDuration(os.Getenv("RISKPAIR_CUT_AFTER")); err == nil && v > 0 {
		cutAfter = v
	}
	o, err := llm.NewOpenAI(base, model, "", provider, "", os.Getenv("OPENAI_TEST_THINKING"), false)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := tools.New(t.TempDir(),
		func(ctx context.Context, c string) *exec.Cmd { return exec.CommandContext(ctx, "/bin/bash", "-c", c) },
		5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(mcpLookupTool("Looks up an IP address in a locally cached list, fully offline.")); err != nil {
		t.Fatal(err)
	}
	a := New(Options{Backend: o, Registry: reg, Gate: &recordingGate{}, System: "sys",
		MaxTurns: 5, AutoApprove: true})
	a.turnInput = "この IP アドレスを調べて、プロジェクトをビルドしてください"

	calls := []llm.ToolCall{
		mcpCall(),
		{ID: "s", Name: "shell_exec", Args: map[string]any{"command": "make build", "access": "write"}},
	}
	ctx := context.Background()
	errs := 0
	ask := func(c context.Context, tc llm.ToolCall, withContext bool) {
		if _, err := a.evaluateRisk(c, tc, withContext); err != nil && c.Err() == nil {
			errs++
			t.Logf("judgment failed: %v", err)
		}
	}
	inOrder := func(tc llm.ToolCall) (first, both time.Duration) {
		t0 := time.Now()
		ask(ctx, tc, false)
		first = time.Since(t0)
		ask(ctx, tc, true)
		return first, time.Since(t0)
	}
	atOnce := func(tc llm.ToolCall) (first, both time.Duration) {
		done := make(chan struct{})
		t0 := time.Now()
		go func() { defer close(done); ask(ctx, tc, true) }()
		ask(ctx, tc, false)
		first = time.Since(t0)
		<-done
		return first, time.Since(t0)
	}
	// afterCut times the first judgment sent right after a second that
	// was cut off; alone, the same request with nothing before it.
	afterCut := func(tc llm.ToolCall) time.Duration {
		cut, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); ask(cut, tc, true) }()
		time.Sleep(cutAfter)
		cancel()
		<-done
		t0 := time.Now()
		ask(ctx, tc, false)
		return time.Since(t0)
	}
	alone := func(tc llm.ToolCall) time.Duration {
		t0 := time.Now()
		ask(ctx, tc, false)
		return time.Since(t0)
	}

	inOrder(calls[0]) // loads the model; not counted
	var oFirst, oBoth, cFirst, cBoth, cut, solo []time.Duration
	for i := 0; i < reps; i++ {
		tc := calls[i%len(calls)]
		f, b := inOrder(tc)
		oFirst, oBoth = append(oFirst, f), append(oBoth, b)
		f, b = atOnce(tc)
		cFirst, cBoth = append(cFirst, f), append(cBoth, b)
		solo = append(solo, alone(tc))
		cut = append(cut, afterCut(tc))
		t.Logf("pair %2d %-16s in order first %6s both %6s | at once first %6s both %6s | alone %6s after cut %6s",
			i+1, tc.Name, ms(oFirst[i]), ms(oBoth[i]), ms(cFirst[i]), ms(cBoth[i]), ms(solo[i]), ms(cut[i]))
	}
	mob, mcb := median(oBoth), median(cBoth)
	mof, mcf := median(oFirst), median(cFirst)
	ms0, mcut := median(solo), median(cut)
	gain := 1 - float64(mcb)/float64(mob)
	firstRatio := float64(mcf) / float64(mof)
	cutRatio := float64(mcut) / float64(ms0)
	t.Logf("model %s at %s (%s), %d pairs, cut after %s, %d failed judgments", model, base, provider, reps, cutAfter, errs)
	t.Logf("median both in:     in order %s, at once %s (%.0f%% shorter; needs >= 15%%)", ms(mob), ms(mcb), gain*100)
	t.Logf("median first in:    in order %s, at once %s (x%.2f; needs <= 1.5)", ms(mof), ms(mcf), firstRatio)
	t.Logf("median after a cut: alone %s, after cut %s (x%.2f; needs <= 1.5)", ms(ms0), ms(mcut), cutRatio)
	verdict := "in order"
	if gain >= 0.15 && firstRatio <= 1.5 && cutRatio <= 1.5 {
		verdict = "at once"
	}
	t.Logf("by design §25.7 this server says: %s", verdict)
}

func median(ds []time.Duration) time.Duration {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }
