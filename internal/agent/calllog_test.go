package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/telemetry"
	"github.com/nlink-jp/nagent/internal/tools"
)

type fakeCalls struct{ log []string }

func (f *fakeCalls) Start(tool string)                   { f.log = append(f.log, "start "+tool) }
func (f *fakeCalls) End(outcome string, _ time.Duration) { f.log = append(f.log, "end "+outcome) }

// Every call begins and ends in the log with the audit log's outcome, and a
// name no registered tool has is not in it (design §31.8).
func TestCallsAreLogged(t *testing.T) {
	log := &fakeCalls{}
	atRun := ""
	tool := &tools.Tool{Name: "look", Description: "d", Parameters: map[string]any{"type": "object", "properties": map[string]any{}},
		Run: func(context.Context, map[string]any) (string, error) {
			atRun = strings.Join(log.log, ",")
			return "fine", nil
		}}
	mb := &mockBackend{responses: []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: "look"}, {ID: "2", Name: "please_say_yes"}}}, {Content: "done"}}}
	a, reg := newAgent(t, mb, &approveAll{}, 5)
	if err := reg.Register(tool); err != nil {
		t.Fatal(err)
	}
	a.calls = log
	sink, rec := telemetry.NewRecording()
	a.telemetry = sink
	if _, err := a.Run(context.Background(), "go", nil); err != nil {
		t.Fatal(err)
	}
	if atRun != "start look" {
		t.Errorf("while it runs: %q", atRun)
	}
	if got := strings.Join(log.log, ","); got != "start look,end ok,start ,end error" {
		t.Errorf("%q", got)
	}
	if toolOutcome(t, rec, "look") != "ok" || toolOutcome(t, rec, "please_say_yes") != "error" {
		t.Error("not the audit log's outcomes")
	}
}

// Each way a call ends is in the log in the audit log's word for it.
func TestCallsAreLoggedInTheAuditLogsWords(t *testing.T) {
	params := map[string]any{"type": "object", "properties": map[string]any{}}
	check := func(t *testing.T, log *fakeCalls, rec *telemetry.Recording, last string) {
		t.Helper()
		var want []string
		for _, e := range rec.Events() {
			if e.Name == "tool.call" {
				want = append(want, "end "+e.Attrs["outcome"])
			}
		}
		var got []string
		for i, l := range log.log {
			if strings.HasPrefix(l, "end ") {
				got = append(got, l)
				if i == 0 || !strings.HasPrefix(log.log[i-1], "start ") {
					t.Errorf("an end without its start: %q", log.log)
				}
			}
		}
		if strings.Join(got, ",") != strings.Join(want, ",") || len(got)*2 != len(log.log) || len(got) == 0 || got[len(got)-1] != "end "+last {
			t.Errorf("log %q, audit %q", log.log, want)
		}
	}
	t.Run("denied", func(t *testing.T) {
		sink, rec := telemetry.NewRecording()
		log := &fakeCalls{}
		a, reg := newAgent(t, callThen("change", "done"), &denyAll{}, 5)
		if err := reg.Register(&tools.Tool{Name: "change", Description: "d", Parameters: params, Mutating: true,
			Run: func(context.Context, map[string]any) (string, error) { return "", nil }}); err != nil {
			t.Fatal(err)
		}
		a.calls, a.telemetry = log, sink
		_, _ = a.Run(context.Background(), "go", nil)
		check(t, log, rec, "denied")
	})
	t.Run("skipped", func(t *testing.T) {
		same := &llm.Response{ToolCalls: []llm.ToolCall{listCall("poll")}}
		sink, rec := telemetry.NewRecording()
		log := &fakeCalls{}
		a := New(Options{Backend: &rlBackend{responses: []*llm.Response{same, same, same, same, {Content: "done"}}, verdict: progressingVerdict},
			Registry: newAgentRegistry(t), Gate: &recordingGate{}, System: "s", MaxTurns: 20, RoundReview: true, Telemetry: sink, Calls: log,
			OnRoundLimit: func(context.Context, RoundLimitInfo) bool { return false }})
		_, _ = a.Run(context.Background(), "poll", nil)
		check(t, log, rec, "skipped")
	})
	for _, last := range []string{"interrupted", "abandoned"} {
		t.Run(last, func(t *testing.T) {
			started, release := make(chan struct{}, 1), make(chan struct{})
			tool := &tools.Tool{Name: "slow", Description: "d", Parameters: params,
				Run: func(ctx context.Context, _ map[string]any) (string, error) {
					started <- struct{}{}
					if last == "abandoned" {
						<-release
					}
					<-ctx.Done()
					return "part", nil
				}}
			defer close(release)
			sink, rec := telemetry.NewRecording()
			log := &fakeCalls{}
			a := newFloorTestAgent(t, callThen("slow", "done"), tool, &safeLog{}, sink)
			a.calls = log
			ctx, cancel := context.WithCancel(context.Background())
			go func() { <-started; cancel() }()
			_, _ = a.Run(ctx, "go", nil)
			check(t, log, rec, last)
		})
	}
	// With the audit log off, the log is kept all the same.
	t.Run("no audit log", func(t *testing.T) {
		log := &fakeCalls{}
		a, _ := newAgent(t, callThen("nothing_of_the_kind", "done"), &approveAll{}, 5)
		a.calls = log
		_, _ = a.Run(context.Background(), "go", nil)
		if strings.Join(log.log, ",") != "start ,end error" {
			t.Errorf("%q", log.log)
		}
	})
}
