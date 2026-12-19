package cmd

import (
	"github.com/nlink-jp/nagent/internal/backend"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/config"
	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/statedir"
	"github.com/nlink-jp/nagent/internal/uitext"
)

// seed writes a complete session transcript and returns its id.
func seed(t *testing.T, dir, project, model string, msgs ...llm.Message) string {
	t.Helper()
	lg, err := openSessionLog(dir, "", project, model, "global", "v0.0.0-test", "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lg.Close() }()
	for _, m := range msgs {
		if err := lg.Log(session.KindMessage, m); err != nil {
			t.Fatal(err)
		}
	}
	return lg.ID()
}

func TestResolveResumeLoadsTheMostRecentSessionOfThisProject(t *testing.T) {
	dir := sessionsDir(t)
	id := seed(t, dir, "/proj", "gemini-x",
		llm.Message{Role: llm.RoleUser, Content: "where were we"},
		llm.Message{Role: llm.RoleAssistant, Content: "here"})

	meta, history, _, err := resolveAndLoad(t, dir, "/proj", "gemini-x", "")
	if err != nil {
		t.Fatal(err)
	}
	if meta.ID != id {
		t.Errorf("resumed %s, want %s", meta.ID, id)
	}
	if len(history) != 2 || history[0].Content != "where were we" {
		t.Errorf("history = %+v", history)
	}
}

// A transcript replayed in the wrong tree describes files that are not
// there, and carries one project's contents into another's context.
func TestResolveResumeRefusesAnotherProject(t *testing.T) {
	dir := sessionsDir(t)
	id := seed(t, dir, "/elsewhere", "gemini-x", llm.Message{Role: llm.RoleUser, Content: "hi"})

	_, _, _, err := resolveAndLoad(t, dir, "/proj", "gemini-x", id)
	if err == nil {
		t.Fatal("resumed a session recorded in a different project")
	}
	if !strings.Contains(err.Error(), "/elsewhere") {
		t.Errorf("error does not name the recorded project: %v", err)
	}

	// --continue must not even see it.
	if _, _, _, err := resolveAndLoad(t, dir, "/proj", "gemini-x", ""); err == nil ||
		!strings.Contains(err.Error(), "no previous session") {
		t.Errorf("--continue error = %v", err)
	}
}

// A session recorded on another model is no longer refused (nagent
// ADR-0009): its new destinations are confirmed at the terminal, and a run
// nobody can be asked in refuses with nothing appended (design §30.4).
func TestResumeOnAnotherModelRefusesWhereNobodyCanBeAsked(t *testing.T) {
	dir := sessionsDir(t)
	id := seed(t, dir, "/proj", "gemini-recorded", llm.Message{Role: llm.RoleUser, Content: "hi"})
	path := sessionPath(t, dir, id)
	before := fileBytes(t, path)

	_, _, _, err := resolveAndLoad(t, dir, "/proj", "gemini-other", id)
	if err == nil {
		t.Fatal("resumed on another model without confirming its destinations")
	}
	for _, want := range []string{"refusing to resume session", "not been sent to", "interactively"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q: %s", want, err)
		}
	}
	if after := fileBytes(t, path); after != before {
		t.Errorf("a refused resume wrote to the transcript:\n%s", strings.TrimPrefix(after, before))
	}
}

// At the terminal the operator is asked; "y" resumes and records the
// switch, anything else stops with nothing appended (design §30.4).
func TestResumeOnAnotherModelAsksAtTheTerminal(t *testing.T) {
	dir := sessionsDir(t)
	id := seed(t, dir, "/proj", "gemini-recorded", llm.Message{Role: llm.RoleUser, Content: "hi"})
	path := sessionPath(t, dir, id)
	before := fileBytes(t, path)

	var out strings.Builder
	_, _, _, err := resolveAndLoadAsking(t, dir, "/proj", "gemini-other", id, startPrompt{interactive: true, in: strings.NewReader("\n"), out: &out})
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") {
		t.Fatalf("declined resume: %v", err)
	}
	if !strings.Contains(out.String(), "[y/N]") || !strings.Contains(out.String(), "Vertex AI (project") {
		t.Errorf("the question:\n%s", out.String())
	}
	if after := fileBytes(t, path); after != before {
		t.Errorf("a declined resume wrote to the transcript")
	}

	out.Reset()
	_, history, _, err := resolveAndLoadAsking(t, dir, "/proj", "gemini-other", id, startPrompt{interactive: true, in: strings.NewReader("y\n"), out: &out})
	if err != nil || len(history) != 1 {
		t.Fatalf("confirmed resume: %d messages, %v", len(history), err)
	}
	tr, err := session.ReadTrail(path)
	if err != nil || len(tr.Switches) != 1 || tr.Switches[0].Cause != session.ResumeCause || tr.LatestModel() != "gemini-other" {
		t.Fatalf("switch record: %+v, %v", tr.Switches, err)
	}
	// Now sent there: the next resume on the same model asks nothing.
	_, _, _, err = resolveAndLoadAsking(t, dir, "/proj", "gemini-other", id, startPrompt{})
	if err != nil {
		t.Fatalf("second resume on the confirmed destination: %v", err)
	}
	if tr, _ := session.ReadTrail(path); len(tr.Switches) != 1 {
		t.Errorf("a resume with the same assignment wrote another switch record: %d", len(tr.Switches))
	}
}

// A header from before dest was recorded, resumed at another location:
// the destination is asked about, and once confirmed it is recorded, so
// the next resume — even one nobody can be asked in — goes on. The switch
// record follows the resume marker (design §30.3, §30.4 step 6).
func TestAConfirmedDestinationOfAnOldHeaderIsRecorded(t *testing.T) {
	dir := sessionsDir(t)
	id := seed(t, dir, "/proj", "gemini-recorded", llm.Message{Role: llm.RoleUser, Content: "hi"})
	path := sessionPath(t, dir, id)

	var out strings.Builder
	if _, _, _, err := resolveAndLoadAt(t, dir, "/proj", "gemini-recorded", "europe-west4", id, startPrompt{interactive: true, in: strings.NewReader("y\n"), out: &out}); err != nil {
		t.Fatalf("confirmed resume: %v", err)
	}
	if !strings.Contains(out.String(), "location europe-west4") {
		t.Errorf("the question:\n%s", out.String())
	}
	if _, _, _, err := resolveAndLoadAt(t, dir, "/proj", "gemini-recorded", "europe-west4", id, startPrompt{}); err != nil {
		t.Fatalf("the confirmed destination asked again: %v", err)
	}
	raw := fileBytes(t, path)
	resumed, switched := strings.Index(raw, `"kind":"resumed"`), strings.Index(raw, `"kind":"model_switch"`)
	if resumed < 0 || switched < 0 || switched < resumed {
		t.Errorf("want the resume marker, then the switch record:\n%s", raw)
	}
	if strings.Count(raw, `"kind":"model_switch"`) != 1 {
		t.Errorf("the second resume wrote another switch record:\n%s", raw)
	}
}

func sessionPath(t *testing.T, dir, id string) string {
	t.Helper()
	metas, _, err := session.List(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range metas {
		if m.ID == id {
			return m.Path
		}
	}
	t.Fatalf("no session %s", id)
	return ""
}

func fileBytes(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestResolveResumeRejectsPathsAndUnknownIDs(t *testing.T) {
	dir := sessionsDir(t)
	seed(t, dir, "/proj", "m", llm.Message{Role: llm.RoleUser, Content: "hi"})

	for _, id := range []string{"../../../etc/passwd", "/etc/passwd", "notanid"} {
		if _, _, _, err := resolveAndLoad(t, dir, "/proj", "m", id); err == nil {
			t.Errorf("resolveResume accepted %q as a session id", id)
		}
	}
	if _, _, _, err := resolveAndLoad(t, dir, "/proj", "m", "20200101-000000"); err == nil {
		t.Error("resolveResume accepted an id with no session behind it")
	}
}

func TestResolveResumeRejectsAnEmptyTranscript(t *testing.T) {
	dir := sessionsDir(t)
	id := seed(t, dir, "/proj", "m")
	if _, _, _, err := resolveAndLoad(t, dir, "/proj", "m", id); err == nil {
		t.Error("resumed a session with no conversation in it")
	}
}

func TestOpenSessionLogWritesAHeaderAndResumeAppends(t *testing.T) {
	dir := t.TempDir()
	id := seed(t, dir, "/proj", "gemini-x", llm.Message{Role: llm.RoleUser, Content: "one"})

	lg, err := openSessionLog(dir, id, "/proj", "gemini-x", "global", "v0.0.0-test", "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := lg.Log(session.KindMessage, llm.Message{Role: llm.RoleUser, Content: "two"}); err != nil {
		t.Fatal(err)
	}
	path := lg.Path()
	_ = lg.Close()

	history, header, _, err := session.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// One file is one conversation: the resumed process appended rather
	// than starting a second transcript, and the header still describes
	// the session that began it.
	if len(history) != 2 || history[1].Content != "two" {
		t.Errorf("history = %+v", history)
	}
	if header.Model != "gemini-x" || header.Project != "/proj" || header.Schema != session.SchemaVersion {
		t.Errorf("header = %+v", header)
	}
	metas, _, err := session.List(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 1 {
		t.Errorf("%d sessions after a resume, want 1", len(metas))
	}
}

func TestWriteSessionsShowsIDAndPreview(t *testing.T) {
	dir := t.TempDir()
	id := seed(t, dir, "/proj", "gemini-x", llm.Message{Role: llm.RoleUser, Content: "fix the parser"})
	metas, _, err := session.List(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeSessions(&b, metas, nil, false)
	out := b.String()
	// The listing shows the id shortened to what resume accepts (gem-agent ADR-0071).
	for _, want := range []string{session.Short(id), "fix the parser", "gemini-x", "--resume"} {
		if !strings.Contains(out, want) {
			t.Errorf("listing is missing %q:\n%s", want, out)
		}
	}
}

// --continue must land on the last session that has something in it.
func TestContinueSkipsConversationlessSessions(t *testing.T) {
	dir := sessionsDir(t)
	want := seed(t, dir, "/proj", "m", llm.Message{Role: llm.RoleUser, Content: "real work"})
	// A later run that only used slash commands: header, no conversation.
	empty := seed(t, dir, "/proj", "m")

	meta, history, _, err := resolveAndLoad(t, dir, "/proj", "m", "")
	if err != nil {
		t.Fatalf("--continue failed with an empty session present: %v", err)
	}
	if meta.ID != want {
		t.Errorf("resumed %s, want %s", meta.ID, want)
	}
	if len(history) != 1 {
		t.Errorf("history = %+v", history)
	}
	// Named explicitly, the empty one still reports what is actually wrong.
	if _, _, _, err := resolveAndLoad(t, dir, "/proj", "m", empty); err == nil ||
		!strings.Contains(err.Error(), "no conversation") {
		t.Errorf("explicit --resume of an empty session: %v", err)
	}
}

// resolveAndLoad runs the startup's own resume path, openTranscript —
// resolve the id, take the flock via Reopen, THEN load under it (review
// round 2: loading before the lock raced another process's final
// appends). A copy of that flow stood here until gem-agent ADR-0124 made the phase
// callable; a copy can agree with itself while the original changes.
// dir must be the sessions directory of the state root sessionsDir set.
func resolveAndLoad(t *testing.T, dir, projectDir, model, id string) (session.Meta, []llm.Message, []string, error) {
	t.Helper()
	return resolveAndLoadAsking(t, dir, projectDir, model, id, startPrompt{})
}

// resolveAndLoadAsking is resolveAndLoad with the start stage's terminal.
func resolveAndLoadAsking(t *testing.T, dir, projectDir, model, id string, sp startPrompt) (session.Meta, []llm.Message, []string, error) {
	t.Helper()
	return resolveAndLoadAt(t, dir, projectDir, model, "global", id, sp)
}

// resolveAndLoadAt is resolveAndLoadAsking with main on Vertex at loc.
func resolveAndLoadAt(t *testing.T, dir, projectDir, model, loc, id string, sp startPrompt) (session.Meta, []llm.Message, []string, error) {
	t.Helper()
	if want, err := session.DefaultDir(); err != nil || want != dir {
		t.Fatalf("sessions directory %q is not the state root's %q (%v): seed under sessionsDir", dir, want, err)
	}
	// openTranscript exports the session id, as a start does.
	t.Setenv(session.EnvVar, "")
	sess := newLiveSession()
	var stderr strings.Builder
	sess.stderr = &stderr
	sess.version = "v0.0.0-test"
	sess.projectDir = projectDir
	sess.cfg = &config.Config{}
	sess.cfg.Uses.Main = backend.Use{Purpose: backend.Main, Model: model, Own: true,
		Profile: backend.Profile{Name: "gemini", Kind: backend.Vertex, Location: loc}}
	sess.startPrompt = sp
	sess.msgs = uitext.For(uitext.EN)
	cl := &cleanups{}
	defer cl.run()
	op, err := openTranscript(sess, cl, runFlags{continueLast: id == "", resume: id})
	var notes []string
	for _, l := range strings.Split(stderr.String(), "\n") {
		if n, ok := strings.CutPrefix(l, "warning: "); ok {
			notes = append(notes, n)
		}
	}
	return session.Meta{ID: op.resumedID, Started: op.resumedFrom}, op.restored, notes, err
}

// sessionsDir points the state root at a temporary directory for this
// test and returns its sessions directory, where openTranscript looks.
func sessionsDir(t *testing.T) string {
	t.Helper()
	t.Setenv(statedir.EnvRoot, t.TempDir())
	dir, err := session.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// gem-agent ADR-0101: --resume in the directory a session was recorded in works
// however the path was spelled this time.
func TestResumeAcceptsTheProjectUnderAnotherSpelling(t *testing.T) {
	const nfc, nfd = "ドライブ", "ドライブ"
	base := t.TempDir()
	project := filepath.Join(base, nfd)
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	typed := filepath.Join(base, nfc)
	if _, err := os.Stat(typed); err != nil {
		t.Skipf("this volume does not treat the two spellings as one name: %v", err)
	}
	dir := sessionsDir(t)
	lg, err := session.Open(dir, project)
	if err != nil {
		t.Fatal(err)
	}
	_ = lg.Log(session.KindHeader, session.Header{Schema: session.SchemaVersion, Model: "m", Location: "global", Project: project})
	_ = lg.Log(session.KindMessage, llm.Message{Role: llm.RoleUser, Content: "hello"})
	id := lg.ID()
	_ = lg.Close()
	if _, history, _, err := resolveAndLoad(t, dir, typed, "m", id); err != nil || len(history) != 1 {
		t.Errorf("resume under the other spelling: history %d, err %v", len(history), err)
	}
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveResume(dir, other, id); err == nil {
		t.Error("a session resumed in a different directory")
	}
}

// The model column is the latest assignment's main model, marked when
// the session switched (design §30.9).
func TestWriteSessionsShowsTheLatestModel(t *testing.T) {
	dir := t.TempDir()
	plain := seed(t, dir, "/proj", "gemini-x", llm.Message{Role: llm.RoleUser, Content: "stayed"})
	switched := seed(t, dir, "/proj", "gemini-x", llm.Message{Role: llm.RoleUser, Content: "moved"})
	lg, err := session.Reopen(dir, "/proj", switched)
	if err != nil {
		t.Fatal(err)
	}
	_ = lg.Log(session.KindModelSwitch, session.ModelSwitch{Cause: session.SwitchCause, Set: "local",
		Uses: []session.UseRef{{Purpose: "main", Backend: "local", BackendKind: "openai", Model: "inkling"}}})
	_ = lg.Close()
	metas, _, err := session.List(dir, "/proj")
	if err != nil {
		t.Fatal(err)
	}
	var errOut, b strings.Builder
	writeSessions(&b, metas, sessionTrails(metas, &errOut), false)
	for _, line := range strings.Split(b.String(), "\n") {
		switch {
		case strings.Contains(line, session.Short(plain)):
			if !strings.Contains(line, "gemini-x") || strings.Contains(line, "*") {
				t.Errorf("unswitched row: %q", line)
			}
		case strings.Contains(line, session.Short(switched)):
			if !strings.Contains(line, "inkling*") || strings.Contains(line, "gemini-x") {
				t.Errorf("switched row: %q", line)
			}
		}
	}
	if errOut.Len() != 0 {
		t.Errorf("warnings: %s", errOut.String())
	}
}
