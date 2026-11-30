package config

import (
	"strings"
	"testing"
)

// CheckText is Load on a string, without the environment: what loads
// passes, and an unknown key, a bad value and an unresolved main fail
// with Load's own reasons.
func TestCheckText(t *testing.T) {
	t.Setenv("NAGENT_PROJECT", "from-the-environment")
	ok := "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n"
	if err := CheckText(ok, "x.toml"); err != nil {
		t.Errorf("a loadable file: %v", err)
	}
	for text, want := range map[string]string{
		ok + "\n[modle]\nname = \"m\"\n": "unknown key",
		"[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\nthinking = \"none\"\n": "none",
		ok + "\n[backend.l]\nkind = \"openai\"\n":                                                              "backend",
		// The environment does not stand in for what the file lacks.
		"[model.main]\nname = \"m\"\n": "",
	} {
		err := CheckText(text, "x.toml")
		if err == nil {
			t.Errorf("accepted:\n%s", text)
			continue
		}
		if want != "" && !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name %q", err, want)
		}
	}
}

func TestCheckProjectText(t *testing.T) {
	if err := CheckProjectText("[approval.tools]\nshell_exec = \"never\"\n"); err != nil {
		t.Error(err)
	}
	if err := CheckProjectText("[model]\nname = \"x\"\n"); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Errorf("err = %v", err)
	}
}
