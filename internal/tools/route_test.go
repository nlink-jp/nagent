package tools

import (
	"strings"
	"testing"
)

// From lagent 8c9ad65 internal/tools/added_root_test.go (design
// B-tools-11): a refusal names request_directory only where the session
// has it.
func TestOutsideRootsRouteFollowsTheTool(t *testing.T) {
	r, err := New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.OutsideRootsRoute(); got != "" {
		t.Errorf("no tool, route %q", got)
	}
	if _, err := r.resolvePath("/definitely/outside"); err == nil || strings.Contains(err.Error(), "request_directory") {
		t.Errorf("refusal without the tool = %v", err)
	}
	if err := r.Register(&Tool{Name: "request_directory", Parameters: map[string]any{"type": "object"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.OutsideRootsRoute(), "request_directory") {
		t.Error("the route does not name the tool")
	}
	if _, err := r.resolvePath("/definitely/outside"); err == nil || !strings.Contains(err.Error(), "request_directory") {
		t.Errorf("refusal = %v", err)
	}
}

// Design B-tools-10: the descriptions say what the runtime does with a
// credential file — file_info asks first, read_file asks every time.
func TestCredentialSentencesInTheDescriptions(t *testing.T) {
	r, err := New(t.TempDir(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"file_info": "A credential file (.env, a private key, a token store) asks the operator first.",
		"read_file": "is read only with the operator's approval, every time.",
	} {
		tool, ok := r.Get(name)
		if !ok {
			t.Fatalf("no %s", name)
		}
		if !strings.Contains(tool.Description, want) {
			t.Errorf("%s description lacks %q", name, want)
		}
	}
}
