package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nlink-jp/nagent/internal/llm"
	"github.com/nlink-jp/nagent/internal/session"
	"github.com/nlink-jp/nagent/internal/tools"
)

// summarize_file's record carries the call's times (design §19.5) and
// what the answer said it wrote to the prompt cache (design §21.4): the
// side calls' copy, from an answer to the record.
func TestSummarizeFileRecordCarriesItsTimes(t *testing.T) {
	reg, err := tools.New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reg.ProjectDir(), "doc.md"), []byte("# Title\n\nheron\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	log := &capturingLog{}
	fb := &fakeBackend{resp: &llm.Response{Content: "herons", PromptTokens: 50, OutputTokens: 5, TotalTokens: 55, CacheWriteTokens: 44,
		Timing: llm.Timing{Call: 9 * time.Millisecond, Attempt: 8 * time.Millisecond, FirstChunk: 2 * time.Millisecond}}}
	if err := registerSummarizeTool(reg, fb, "light-model", log, newUsageTally()); err != nil {
		t.Fatal(err)
	}
	tool, _ := reg.Get("summarize_file")
	if _, err := tool.Run(context.Background(), map[string]any{"path": "doc.md"}); err != nil {
		t.Fatal(err)
	}
	recs := log.usage(t)
	if len(recs) != 1 || recs[0].Source != session.UsageSummarizeFile ||
		recs[0].CallMS != 9 || recs[0].AttemptMS != 8 || recs[0].FirstChunkMS != 2 {
		t.Fatalf("records = %+v, want one summarize_file record with 9/8/2", recs)
	}
	if recs[0].CacheWrite != 44 || recs[0].Prompt != 50 {
		t.Errorf("record = %+v, want prompt 50 and cache_write 44", recs[0])
	}
}

// An answer the librarian cannot read was still a call that spent: its
// record carries the call's times like any other (design §19.5).
func TestAnUnreadableLibrarianAnswerKeepsItsTimes(t *testing.T) {
	reg, adv := librarianRegistry(t)
	be := &scriptedBackend{content: "not json at all"}
	log := &recordingLog{}
	if err := registerFindToolsTool(reg, adv, be, "judge-model", log, newUsageTally(), "English"); err != nil {
		t.Fatal(err)
	}
	ft, _ := reg.Get(FindToolsName)
	if _, err := ft.Run(context.Background(), map[string]any{"task": "x"}); err == nil {
		t.Fatal("an unreadable answer was accepted")
	}
	var recs []session.UsageRecord
	for i, k := range log.kinds {
		if k == session.KindUsage {
			recs = append(recs, log.data[i].(session.UsageRecord))
		}
	}
	if len(recs) != 1 || recs[0].CallMS != 9 || recs[0].AttemptMS != 8 || recs[0].FirstChunkMS != 2 {
		t.Fatalf("records = %+v, want one with 9/8/2", recs)
	}
}
