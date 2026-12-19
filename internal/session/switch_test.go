package session

import (
	"bufio"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

func vertexDest(project, location, bucket string) *Dest {
	return &Dest{Kind: "vertex", Project: project, Location: location, Bucket: bucket}
}

func openaiDest(origin string) *Dest { return &Dest{Kind: "openai", Origin: origin} }

func geminiUses(project, location, bucket string) []UseRef {
	return []UseRef{
		{Purpose: "main", Backend: "gemini", BackendKind: "vertex", Model: "neon", Dest: vertexDest(project, location, bucket)},
		{Purpose: "risk", Backend: "gemini", BackendKind: "vertex", Model: "helium", Dest: vertexDest(project, location, "")},
	}
}

func localUses(origin string) []UseRef {
	return []UseRef{
		{Purpose: "main", Backend: "local", BackendKind: "openai", Model: "inkling", Dest: openaiDest(origin)},
		{Purpose: "risk", Backend: "local", BackendKind: "openai", Model: "inkling", Dest: openaiDest(origin)},
	}
}

// Main's bucket is a unit of its own, so main and risk on one Vertex
// project are one endpoint unit (design §30.3).
func TestDestUnitsSplitTheBucketFromTheEndpoint(t *testing.T) {
	got := DestUnits(geminiUses("p", "global", "b"))
	want := []string{"bucket project=p bucket=b", "vertex project=p location=global"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("units = %q, want %q", got, want)
	}
	if got := DestUnits(localUses("http://localhost:1234")); !reflect.DeepEqual(got, []string{"openai origin=http://localhost:1234"}) {
		t.Fatalf("openai units = %q", got)
	}
}

func TestAssignmentDiffers(t *testing.T) {
	a := geminiUses("p", "global", "")
	if AssignmentDiffers(a, geminiUses("p", "global", "")) {
		t.Error("the same assignment counts as a change")
	}
	if !AssignmentDiffers(a, geminiUses("q", "global", "")) {
		t.Error("a new project with the same model is not a change (design §30.14 point 7)")
	}
	b := geminiUses("p", "global", "")
	b[0].Model = "helium"
	if !AssignmentDiffers(a, b) {
		t.Error("another main model is not a change")
	}
	if !AssignmentDiffers(a, localUses("http://localhost:1234")) {
		t.Error("another profile is not a change")
	}
	// Before records no destinations (an old header): only profile, kind
	// and model are compared.
	if AssignmentDiffers(stripDests(a), geminiUses("q", "us-central1", "")) {
		t.Error("an old header's uses were compared on destinations it does not record")
	}
}

func TestSentToReadsTheHeaderAndTheSwitches(t *testing.T) {
	tr := Trail{HasHeader: true, Header: Header{Uses: geminiUses("p", "global", "")},
		Switches: []ModelSwitch{{Cause: SwitchCause, Uses: localUses("http://localhost:1234")}}}
	if got := tr.NotSentTo(geminiUses("p", "global", "")); len(got) != 0 {
		t.Errorf("the header's destination counts as new: %q", got)
	}
	if got := tr.NotSentTo(localUses("http://localhost:1234")); len(got) != 0 {
		t.Errorf("a switch's destination counts as new: %q", got)
	}
	if got := tr.NotSentTo(geminiUses("p", "global", "b")); !reflect.DeepEqual(got, []string{"bucket project=p bucket=b"}) {
		t.Errorf("a new bucket = %q", got)
	}
	if got := tr.NotSentTo(geminiUses("q", "global", "")); !reflect.DeepEqual(got, []string{"vertex project=q location=global"}) {
		t.Errorf("a new project = %q", got)
	}
}

// An unreadable line may have been a switch record: the switches then
// count for nothing (design §30.3).
func TestAnUnreadableLineLeavesOnlyTheHeader(t *testing.T) {
	tr := Trail{HasHeader: true, Header: Header{Uses: geminiUses("p", "global", "")}, Unreadable: 1,
		Switches: []ModelSwitch{{Cause: SwitchCause, Uses: localUses("http://localhost:1234")}}}
	if got := tr.NotSentTo(localUses("http://localhost:1234")); len(got) != 1 {
		t.Errorf("a switch counted despite an unreadable line: %q", got)
	}
	if got := tr.NotSentTo(geminiUses("p", "global", "")); len(got) != 0 {
		t.Errorf("the header's destination stopped counting: %q", got)
	}
}

// A header written by v0.18.1 or earlier has no destinations (design
// §30.3, §30.14 point 6).
func TestAnOldHeaderCountsTheCurrentDestinationsOnlyForTheSameUses(t *testing.T) {
	old := Trail{HasHeader: true, Header: Header{Location: "global", Uses: stripDests(geminiUses("p", "global", ""))}}
	if got := old.NotSentTo(geminiUses("p", "global", "")); len(got) != 0 {
		t.Errorf("the same uses asked: %q", got)
	}
	if got := old.NotSentTo(geminiUses("p", "us-central1", "")); len(got) != 1 {
		t.Errorf("another location did not ask: %q", got)
	}
	other := geminiUses("p", "global", "")
	other[0].Model = "helium"
	if got := old.NotSentTo(other); len(got) != 1 {
		t.Errorf("another model did not ask: %q", got)
	}
	if got := old.NotSentTo(localUses("http://localhost:1234")); len(got) != 1 {
		t.Errorf("another profile did not ask: %q", got)
	}
	noHeader := Trail{}
	if got := noHeader.NotSentTo(geminiUses("p", "global", "")); len(got) != 1 {
		t.Errorf("no header at all did not ask: %q", got)
	}
}

func TestReadTrailThroughTheLogger(t *testing.T) {
	lg, err := Open(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	uses := geminiUses("p", "global", "")
	mustLog(t, lg, KindHeader, Header{Schema: SchemaVersion, Model: "neon", Location: "global", Uses: uses, Set: "gemini"})
	mustLog(t, lg, KindMessage, llm.Message{Role: llm.RoleUser, Content: "hello"})
	mustLog(t, lg, KindTitle, TitleRecord{Title: "first", Source: TitleManual})
	mustLog(t, lg, KindModelSwitch, ModelSwitch{Cause: SwitchCause, Set: "local", Uses: localUses("http://localhost:1234"), Version: "v"})
	mustLog(t, lg, KindMessage, llm.Message{Role: llm.RoleAssistant, Content: "hi"})
	path := lg.Path()
	_ = lg.Close()

	tr, err := ReadTrail(path)
	if err != nil {
		t.Fatal(err)
	}
	if !tr.HasHeader || tr.Header.Set != "gemini" || tr.Title != "first" || len(tr.Switches) != 1 || tr.Unreadable != 0 {
		t.Fatalf("trail = %+v", tr)
	}
	if tr.LatestModel() != "inkling" {
		t.Errorf("latest model = %q", tr.LatestModel())
	}
	if title, err := LastTitle(path); err != nil || title != "first" {
		t.Errorf("LastTitle = %q, %v", title, err)
	}
	// The old reader skips both additions and returns the same history.
	history, header, skipped, err := Load(path)
	if err != nil || skipped != 0 || len(history) != 2 || header.Set != "gemini" || header.Uses[0].Dest == nil {
		t.Fatalf("Load = %d messages, header %+v, skipped %d, %v", len(history), header, skipped, err)
	}
}

func TestReadTrailCountsATornLine(t *testing.T) {
	text := `{"ts":"2026-12-19T00:00:00Z","kind":"session","data":{"schema":2,"model":"neon"}}` + "\n" +
		`{"ts":"2026-12-19T00:00:01Z","kind":"model_switch","data":{"cause":"sw` + "\n" +
		`{"ts":"2026-12-19T00:00:02Z","kind":"message","data":{"role":"user","content":"x"}}` + "\n" +
		`{"ts":"2026-12-19T00:00:03Z","kind":"mess` + "\n"
	tr, err := readTrail(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	if tr.Unreadable != 2 || len(tr.Switches) != 0 || !tr.HasHeader {
		t.Fatalf("trail = %+v", tr)
	}
}

// A usage record gets the location of its use's Vertex destination
// (design §30.9).
func TestTheLoggerAddsTheLocationToAVertexUsageRecord(t *testing.T) {
	lg, err := Open(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lg.SetUses([]UseRef{geminiUses("p", "us-central1", "")[0], {Purpose: "risk", Backend: "local", BackendKind: "openai", Dest: openaiDest("http://h:1")}})
	mustLog(t, lg, KindUsage, UsageRecord{Source: UsageMain, Purpose: "main", Model: "neon", Total: 1})
	mustLog(t, lg, KindUsage, UsageRecord{Source: UsageRisk, Purpose: "risk", Model: "inkling", Total: 1})
	path := lg.Path()
	_ = lg.Close()
	got := readUsage(t, path)
	if len(got) != 2 || got[0].Location != "us-central1" || got[1].Location != "" {
		t.Fatalf("usage records = %+v", got)
	}
}

func mustLog(t *testing.T, lg *Logger, kind string, data any) {
	t.Helper()
	if err := lg.Log(kind, data); err != nil {
		t.Fatal(err)
	}
}

func readUsage(t *testing.T, path string) []UsageRecord {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []UsageRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec struct {
			Kind string      `json:"kind"`
			Data UsageRecord `json:"data"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) == nil && rec.Kind == KindUsage {
			out = append(out, rec.Data)
		}
	}
	return out
}

// A header from before design §6.3 records no uses: main's model is the
// record (design §30.3).
func TestAHeaderWithNoUsesIsJudgedByMainsModel(t *testing.T) {
	old := Trail{HasHeader: true, Header: Header{Model: "neon", Location: "global"}}
	if got := old.NotSentTo(geminiUses("p", "global", "")); len(got) != 0 {
		t.Errorf("the same model asked: %q", got)
	}
	if old.Changed(geminiUses("p", "global", "")) {
		t.Error("the same model counts as a change")
	}
	other := geminiUses("p", "global", "")
	other[0].Model = "helium"
	if got := old.NotSentTo(other); len(got) == 0 || !old.Changed(other) {
		t.Errorf("another model: not sent %q, changed %v", got, old.Changed(other))
	}
}
