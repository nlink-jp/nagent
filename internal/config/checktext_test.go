package config

import (
	"strings"
	"testing"
)

// CheckText is Load on two strings, without the environment: what loads
// passes, and an unknown key, a bad value and an unresolved main fail
// with Load's own reasons.
func TestCheckText(t *testing.T) {
	config := "[model]\nset = \"g\"\n"
	ok := "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\n"
	if err := CheckText(config, "x.toml", ok, "models/g.toml"); err != nil {
		t.Errorf("a loadable pair: %v", err)
	}
	for text, want := range map[string]string{
		ok + "\n[modle]\nname = \"m\"\n": "unknown key",
		"[backend.g]\nkind = \"vertex\"\nproject = \"p\"\n\n[model.main]\nname = \"m\"\nthinking = \"none\"\n": "none",
		ok + "\n[backend.l]\nkind = \"openai\"\n":                                                              "backend",
		// Nothing stands in for what the file lacks.
		"[model.main]\nname = \"m\"\n": "[backend.<name>]",
	} {
		err := CheckText(config, "x.toml", text, "models/g.toml")
		if err == nil {
			t.Errorf("accepted:\n%s", text)
			continue
		}
		if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "models/g.toml") {
			t.Errorf("err = %v, want it to name %q and the file", err, want)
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
