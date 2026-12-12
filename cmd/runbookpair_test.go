package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// The newest draft of a name is the one named; one on disk holds; on a
// fresh set the limits of the draft saved first are the ones checked, the
// proposed draft's own said not to be used (§28.8, §28.17).
func TestDiscoveryOverlayRules(t *testing.T) {
	d, _, proj := deskFor(t)
	for i := 0; i < 2; i++ {
		if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
			t.Fatal(err)
		}
	}
	out, err := d.propose(discoveryDraft(proj), 2000, 7)
	for _, w := range []string{"names #2 (label)", "these are draft #2's, 1000 tokens and 5 runs",
		"This draft's own daily limits (2000 tokens, 7 runs) will not be used: #2 is saved first."} {
		if err != nil || !strings.Contains(out, w) {
			t.Fatalf("missing %q: %v %q", w, err, out)
		}
	}
	// Giving only one of the two: still the task's, and said.
	out, err = d.propose(discoveryDraft(proj), 2000, 0)
	if err != nil || !strings.Contains(out, "own daily limits (2000 tokens, 0 runs) will not be used") {
		t.Fatalf("%v %q", err, out)
	}
	d.drafts = d.drafts[:3]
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
// Every change to the set lists the confirmed tasks whose fingerprint it
// alters — newly fed, dropped from feeds, of a discovery removed — and
// no task that was not confirmed, which a task turned off never is
// (design §28.8, §28.17).
func TestChangesSayTheTasksTheyUnconfirm(t *testing.T) {
	d, rec, proj := deskForWith(t, modelSetsConfig)
	tg, _ := d.target()
	saveDraft := func(dr runbook.Draft) string {
		t.Helper()
		if _, err := d.propose(dr, 1000, 5); err != nil {
			t.Fatal(err)
		}
		rec.emitted = nil
		if got := d.save(context.Background(), len(d.Drafts()), false); !strings.HasPrefix(got, "saved") {
			t.Fatal(got)
		}
		return strings.Join(rec.emitted, "\n")
	}
	confirmed := func(name string) bool {
		t.Helper()
		set, err := runbook.Load(tg.Dir, tg.Env)
		if err != nil {
			t.Fatal(err)
		}
		rb, _ := set.Find(name)
		return set.IsConfirmed(rb)
	}
	confirm := func(name string) {
		t.Helper()
		if confirmed(name) {
			// Back to the fingerprint last confirmed: confirmed again.
			return
		}
		p, err := tg.planConfirm(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runbookApply(p, d.target, time.Now()); err != nil {
			t.Fatal(err)
		}
		if !confirmed(name) {
			t.Fatalf("/runbook confirm %s did not confirm it", name)
		}
	}
	lists := func(screen string, want ...string) {
		t.Helper()
		for _, n := range []string{"label", "label2"} {
			says := strings.Contains(screen, "this changes "+n+"'s fingerprint")
			if says != slices.Contains(want, n) {
				t.Errorf("listed %s: %v, want %v\n%s", n, says, want, screen)
			}
		}
		if (len(want) > 0) != strings.Contains(screen, d.msgs.RbOthersChanged) {
			t.Errorf("the heading, with %v:\n%s", want, screen)
		}
	}
	saveDraft(taskDraft(proj, "Label it."))
	second := taskDraft(proj, "Label it too.")
	second.Name = "label2"
	saveDraft(second)
	setPath := filepath.Join(tg.Dir, runbook.SetFile)
	cur, err := os.ReadFile(setPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setPath, append(cur, []byte("\n[intake]\noperator_review = true\n\n[[intake.perspective]]\nname = \"no-billing\"\nprompt = \"Reject billing.\"\nmodel_set = \"local\"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	find := discoveryDraft(proj)
	find.Feeds = []string{"label", "label2"}
	// Newly fed: both, each with its item 4c and the way back.
	screen := saveDraft(find)
	lists(screen, "label", "label2")
	for _, w := range []string{"/runbook confirm label", "/runbook confirm label2", "no-billing"} {
		if !strings.Contains(screen, w) {
			t.Errorf("missing %q:\n%s", w, screen)
		}
	}
	if confirmed("label") || confirmed("label2") {
		t.Fatal("a fed task is still confirmed")
	}
	// label2 was not confirmed: dropping it says nothing.
	confirm("label")
	find.Feeds = []string{"label"}
	lists(saveDraft(find))
	// Fed again after being confirmed: listed.
	confirm("label2")
	find.Feeds = []string{"label", "label2"}
	lists(saveDraft(find), "label2")
	// Dropped from feeds after being confirmed: listed.
	confirm("label2")
	find.Feeds = []string{"label"}
	lists(saveDraft(find), "label2")
	// The discovery removed: its confirmed task is listed.
	if !confirmed("label") {
		t.Fatal("label lost its confirmation, though no change altered it")
	}
	p, err := tg.planRemove("find")
	if err != nil {
		t.Fatal(err)
	}
	lists(d.render.render(p), "label")
	// A task turned off is not confirmed (turning it off changes its
	// fingerprint): removing the discovery then lists nothing.
	off, err := tg.planEnabled("label", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runbookApply(off, d.target, time.Now()); err != nil {
		t.Fatal(err)
	}
	if confirmed("label") {
		t.Fatal("a task turned off is still confirmed")
	}
	if p, err = tg.planRemove("find"); err != nil {
		t.Fatal(err)
	}
	lists(d.render.render(p))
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

// /runbook show #N prints a discovery with the drafts it was proposed
// with, before its task is saved (design §28.17).
func TestShowDraftUsesTheOverlay(t *testing.T) {
	d, rec, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := d.propose(discoveryDraft(proj), 0, 0); err != nil {
		t.Fatal(err)
	}
	tg, _ := d.target()
	s := runbookSlash{desk: d, msgs: d.msgs, render: d.render, emit: func(l []string) { rec.emitted = append(rec.emitted, l...) }}
	rec.emitted = nil
	s.show(tg, "#2")
	screen := strings.Join(rec.emitted, "\n")
	if strings.Contains(screen, d.msgs.ErrorPrefix) || !strings.Contains(screen, "find") || !strings.Contains(screen, "1000") {
		t.Fatalf("the discovery was not shown:\n%s", screen)
	}
	if f := setFiles(t, d); len(f) != 0 {
		t.Fatalf("showing wrote %v", f)
	}
}

// A draft named in feeds that is a discovery is not laid over: the load
// says feeds names a discovery, not that the draft no longer passes
// (design §28.17).
func TestFeedsNamingADiscoveryDraft(t *testing.T) {
	d, _, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := d.propose(discoveryDraft(proj), 0, 0); err != nil {
		t.Fatal(err)
	}
	other := discoveryDraft(proj)
	other.Name, other.Feeds = "find2", []string{"find"}
	_, err := d.propose(other, 1000, 5)
	if err == nil || strings.Contains(err.Error(), "no longer passes") || !strings.Contains(err.Error(), "find") {
		t.Fatalf("%v", err)
	}
}

// A newer draft of the task named after the discovery was proposed is
// the one its save names: one rule, the highest number (design §28.8).
func TestSaveNamesTheNewestTaskDraft(t *testing.T) {
	d, _, proj := deskFor(t)
	if _, err := d.propose(taskDraft(proj, "Label it."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if out, err := d.propose(discoveryDraft(proj), 0, 0); err != nil || !strings.Contains(out, "save #1 first") {
		t.Fatalf("%v %q", err, out)
	}
	if _, err := d.propose(taskDraft(proj, "Label it better."), 1000, 5); err != nil {
		t.Fatal(err)
	}
	if got := d.save(context.Background(), 2, false); !strings.Contains(got, "save #3 (label) first") {
		t.Fatalf("%q", got)
	}
	if got := d.save(context.Background(), 3, false); !strings.HasPrefix(got, "saved") {
		t.Fatal(got)
	}
	if got := d.save(context.Background(), 2, false); !strings.HasPrefix(got, "saved") {
		t.Fatalf("the discovery checked against #1, saved after #3: %q", got)
	}
}

// main alone on Vertex: search_web is offered, fetch_web (summary) is
// not (design §28.9, §28.11).
func TestProposeMainAloneOnVertex(t *testing.T) {
	d, _, proj := deskForWith(t, modelSetsConfig+"\n[models.half.main]\nbackend = \"store\"\nname = \"cloud-model\"\n[models.half.summary]\nbackend = \"local\"\nname = \"small\"\n")
	dr := taskDraft(proj, "Search it.")
	dr.ModelSet = "half"
	dr.Can = []string{"read_project", "search_web"}
	if _, err := d.propose(dr, 1000, 5); err != nil {
		t.Fatalf("search_web with main on Vertex: %v", err)
	}
	dr.Can = []string{"read_project", "fetch_web"}
	if _, err := d.propose(dr, 1000, 5); err == nil || !strings.Contains(err.Error(), "can fetch_web is not available on model_set half: it needs summary on Vertex AI") {
		t.Fatalf("fetch_web with summary elsewhere: %v", err)
	}
	// One judgment for the save's screen and the refusal.
	_, src := cmdSources(t)
	for _, f := range []string{"runbookrender.go", "runbookdesk.go"} {
		if !strings.Contains(src[f], "runbook.UnusableTools(") {
			t.Errorf("%s does not judge with runbook.UnusableTools", f)
		}
	}
}
