package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/runbook"
)

func discoveryDraft(proj string) runbook.Draft {
	return runbook.Draft{Name: "find", Kind: runbook.KindDiscovery, Description: "find issues", Project: proj, ModelSet: "default",
		Can: []string{"read_project"}, Feeds: []string{"label"}, Trigger: runbook.Trigger{Every: "30m"},
		Limits: runbook.Limits{MaxAwake: "5m"}, Budget: runbook.Budget{TokensPerRun: 100}, Body: "Find issues."}
}

// setFiles are the files in the set's directory.
func setFiles(t *testing.T, d *runbookDesk) []string {
	t.Helper()
	tg, _ := d.target()
	es, err := os.ReadDir(tg.Dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// A discovery may name a task drafted earlier in the session; the save
// order is the task first, said before a new set's missing limits
// (design §28.8).
func TestDiscoveryNamesATaskDraft(t *testing.T) {
	d, _, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	out, err := d.propose(discoveryDraft(proj), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"draft #2 (a new runbook)", "Draft #2 names #1 (label) in feeds: save #1 first.",
		"the first draft saved writes it with its daily limits (these are draft #1's, 1000 tokens and 5 runs)"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in %q", w, out)
		}
	}
	if got := d.save(context.Background(), 2, false); got != "could not save (save #1 (label) first: label is a draft of this session)" {
		t.Fatalf("discovery saved first: %q", got)
	}
	if f := setFiles(t, d); len(f) != 0 {
		t.Fatalf("a refused save wrote %v", f)
	}
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	if got := d.save(context.Background(), 2, false); !strings.HasPrefix(got, "saved") {
		t.Fatalf("the discovery after its task: %q", got)
	}
}

// The newest draft of a name is the one named; one on disk holds; the
// proposed draft's own limits are used when it gives them (§28.8).
func TestDiscoveryOverlayRules(t *testing.T) {
	d, _, proj := deskFor(t)
	for i := 0; i < 2; i++ {
		if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
			t.Fatal(err)
		}
	}
	out, err := d.propose(discoveryDraft(proj), 2000, 7)
	if err != nil || !strings.Contains(out, "names #2 (label)") || strings.Contains(out, "these are draft") {
		t.Fatalf("%v %q", err, out)
	}
	if got := d.save(context.Background(), 3, false); !strings.Contains(got, "save #2 (label) first") {
		t.Fatalf("%q", got)
	}
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	// label is on disk now: no draft is laid over it, nothing to save first.
	out, err = d.propose(discoveryDraft(proj), 0, 0)
	if err != nil || strings.Contains(out, "first") {
		t.Fatalf("%v %q", err, out)
	}
	if got := d.save(context.Background(), 4, false); !strings.HasPrefix(got, "saved") {
		t.Fatalf("%q", got)
	}
}

// A task draft that no longer passes is said as such, not as the
// discovery's errors (§28.8).
func TestDiscoveryNamesADraftThatNoLongerPasses(t *testing.T) {
	d, _, proj := deskFor(t)
	other := filepath.Join(filepath.Dir(proj), "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := d.propose(taskDraft(other, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	_, err := d.propose(discoveryDraft(proj), 1000, 5)
	if err == nil || !strings.HasPrefix(err.Error(), "draft #1 (label) no longer passes: ") || !strings.HasSuffix(err.Error(), "; draft it again") {
		t.Fatalf("%v", err)
	}
}

// A built-in tool the named model set cannot offer refuses the draft,
// in the draft's words (design §28.9).
func TestProposeRefusesAToolTheSetCannotOffer(t *testing.T) {
	d, _, proj := deskForWith(t, modelSetsConfig)
	dr := taskDraft(proj, "Search it.")
	dr.Can = []string{"read_project", "search_web"}
	if _, err := d.propose(dr, 1000, 5); err != nil {
		t.Fatalf("on a Vertex set: %v", err)
	}
	dr.ModelSet = "local"
	_, err := d.propose(dr, 1000, 5)
	if err == nil || !strings.Contains(err.Error(), "can search_web is not available on model_set local: it needs main on Vertex AI") ||
		!strings.Contains(err.Error(), "name an MCP function that stands in") {
		t.Fatalf("%v", err)
	}
	dr.Can = []string{"read_project"}
	dr.Tools = []string{"web_fetch"}
	if _, err = d.propose(dr, 1000, 5); err == nil || !strings.Contains(err.Error(), "tools web_fetch is not available on model_set local: it needs summary on Vertex AI") {
		t.Fatalf("%v", err)
	}
	// A change of a saved runbook to a set that cannot offer its tool.
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	dr.Tools = nil
	dr.Can = []string{"read_project", "search_web"}
	if _, err = d.propose(dr, 0, 0); err == nil || !strings.Contains(err.Error(), "can search_web is not available") {
		t.Fatalf("a change kept an unusable tool: %v", err)
	}
}

// Saving a discovery that changes a confirmed task's fingerprint says
// so with the task's item 4c, and the task is then unconfirmed until
// confirmed again (design §28.8).
func TestDiscoverySaveSaysTheTaskLosesItsConfirmation(t *testing.T) {
	d, rec, proj := deskForWith(t, modelSetsConfig)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	tg, _ := d.target()
	setPath := filepath.Join(tg.Dir, runbook.SetFile)
	cur, err := os.ReadFile(setPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setPath, append(cur, []byte("\n[intake]\noperator_review = true\n\n[[intake.perspective]]\nname = \"no-billing\"\nprompt = \"Reject billing.\"\nmodel_set = \"local\"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.propose(discoveryDraft(proj), 0, 0); err != nil {
		t.Fatal(err)
	}
	rec.emitted = nil
	if got := d.save(context.Background(), 2, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	screen := strings.Join(rec.emitted, "\n")
	if !strings.Contains(screen, "saving this changes label's fingerprint") || !strings.Contains(screen, "/runbook confirm label") {
		t.Fatalf("the screen does not say the task loses its confirmation:\n%s", screen)
	}
	set, err := runbook.Load(tg.Dir, tg.Env)
	if err != nil {
		t.Fatal(err)
	}
	if rb, _ := set.Find("label"); set.IsConfirmed(rb) {
		t.Fatal("the task is still confirmed")
	}
	if _, err := tg.planConfirm("label"); err != nil {
		t.Fatalf("it cannot be confirmed again: %v", err)
	}
}

// Without a perspective naming a model set the task keeps its
// fingerprint, and nothing is said.
func TestDiscoverySaveWithoutNamedPerspective(t *testing.T) {
	d, rec, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 1, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	if _, err := d.propose(discoveryDraft(proj), 0, 0); err != nil {
		t.Fatal(err)
	}
	rec.emitted = nil
	if got := d.save(context.Background(), 2, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	if screen := strings.Join(rec.emitted, "\n"); strings.Contains(screen, "changes label's fingerprint") {
		t.Fatalf("said a change that is not there:\n%s", screen)
	}
}

// The model's save refused before anyone is asked does not use up the
// message's one question: in the order the refusal tells it, the model's
// next save asks (design §28.17).
func TestModelSaveRefusedFirstStillAsks(t *testing.T) {
	d, rec, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := d.propose(discoveryDraft(proj), 0, 0); err != nil {
		t.Fatal(err)
	}
	rec.answer = 1
	if got := d.save(context.Background(), 9, true); !strings.Contains(got, "no draft #9") {
		t.Fatal(got)
	}
	if got := d.save(context.Background(), 2, true); !strings.Contains(got, "save #1 (label) first") || len(rec.asked) != 0 {
		t.Fatalf("%q, asked %d times", got, len(rec.asked))
	}
	if got := d.save(context.Background(), 1, true); !strings.HasPrefix(got, "saved (") || len(rec.asked) != 1 {
		t.Fatalf("the task after the refusal: %q, asked %d times", got, len(rec.asked))
	}
	// That one did ask: the discovery waits for the operator's next message.
	if got := d.save(context.Background(), 2, true); !strings.Contains(got, "already asked in this message") || len(rec.asked) != 1 {
		t.Fatalf("%q, asked %d times", got, len(rec.asked))
	}
	rec.message++
	if got := d.save(context.Background(), 2, true); !strings.HasPrefix(got, "saved (") {
		t.Fatal(got)
	}
}
