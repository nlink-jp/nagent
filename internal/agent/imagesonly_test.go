package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nlink-jp/nagent/internal/llm"
)

// Design J-tools-2: on a model that takes text and images only (main on
// a kind=openai profile), read_document's PDF is refused with the reason
// rather than attached — the OpenAI-compatible wire has no document part,
// so an attached PDF would be dropped and the model would answer about a
// file it never saw. On Vertex the PDF still rides as a document part.
func TestImagesOnlyRefusesReadDocumentPDF(t *testing.T) {
	for _, imagesOnly := range []bool{false, true} {
		mb := &mockBackend{responses: []*llm.Response{
			{ToolCalls: []llm.ToolCall{{ID: "c", Name: "read_document", Args: map[string]any{"path": "spec.pdf"}}}},
			{Content: "done"},
		}}
		a, reg := newAgent(t, mb, &approveAll{}, 5)
		a.imagesOnly = imagesOnly
		if err := os.WriteFile(filepath.Join(reg.ProjectDir(), "spec.pdf"), []byte("%PDF-1.4\nfake"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Run(context.Background(), "read it", nil); err != nil {
			t.Fatal(err)
		}
		tool := mb.calls[1][len(mb.calls[1])-1]
		if tool.Role != llm.RoleTool {
			t.Fatalf("last message = %+v", tool)
		}
		if imagesOnly {
			if len(tool.Attachments) != 0 || !strings.Contains(tool.Content, "error: spec.pdf is a PDF") || !strings.Contains(tool.Content, "text and images only") {
				t.Errorf("images only: %d attachment(s), content %q", len(tool.Attachments), tool.Content)
			}
		} else if len(tool.Attachments) != 1 || tool.Attachments[0].MIME != "application/pdf" {
			t.Errorf("vertex: attachments %+v", tool.Attachments)
		}
	}
}
