package cmd

import (
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
)

// The header and the logger record each use's destination (design
// §30.3): main's with its bucket, the others without, an OpenAI-compatible
// one as its origin with no user name or path.
func TestSessionUsesRecordTheDestinations(t *testing.T) {
	vertex := backend.Profile{Name: "gemini", Kind: backend.Vertex, Project: "p", Location: "global", Bucket: "b"}
	local := backend.Profile{Name: "local", Kind: backend.OpenAI, BaseURL: "http://user:pw@localhost:1234/v1?k=x"}
	a := backend.Assignment{
		Main:      backend.Use{Purpose: backend.Main, Profile: vertex, Model: "neon"},
		Risk:      backend.Use{Purpose: backend.Risk, Profile: vertex, Model: "helium"},
		Summary:   backend.Use{Purpose: backend.Summary, Profile: local, Model: "inkling"},
		Librarian: backend.Use{Purpose: backend.Librarian, Profile: vertex, Model: "helium"},
	}
	refs := sessionUses(a)
	if len(refs) != 4 {
		t.Fatalf("refs = %+v", refs)
	}
	if d := refs[0].Dest; d == nil || d.Kind != "vertex" || d.Project != "p" || d.Location != "global" || d.Bucket != "b" {
		t.Errorf("main's dest = %+v", d)
	}
	if d := refs[1].Dest; d == nil || d.Bucket != "" {
		t.Errorf("risk's dest = %+v", d)
	}
	if d := refs[2].Dest; d == nil || d.Kind != "openai" || d.Origin != "http://localhost:1234" {
		t.Errorf("summary's dest = %+v", d)
	}
}
