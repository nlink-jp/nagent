package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSuggestModelSetName(t *testing.T) {
	for in, want := range map[string]string{
		"muse-glimmer-1.5":              "muse-glimmer-1-5",
		"muse-glimmer-1_5":              "muse-glimmer-1-5",
		"Qwen4 35B":                     "qwen4-35b",
		"meta/muse":                     "meta-muse",
		"_a__b_":                        "a-b",
		"モデル":                           "",
		"Default":                       "",
		"":                              "",
		strings.Repeat("a", 40):         strings.Repeat("a", 32),
		strings.Repeat("a", 31) + "-bc": strings.Repeat("a", 31),
	} {
		got := suggestModelSetName(in)
		if got != want {
			t.Errorf("suggestModelSetName(%q) = %q, want %q", in, got, want)
		}
		if got != "" && CheckModelSetName(got) != nil {
			t.Errorf("the suggestion %q for %q is itself refused", got, in)
		}
	}
}

func TestModelSetNameFault(t *testing.T) {
	for in, want := range map[string]string{
		"a.b_c.d":               `".", "_" cannot be used`,
		"":                      "it is empty",
		strings.Repeat("a", 33): "it is 33 characters long",
		"ABCDEFG":               `"E" and 2 more characters cannot be used`,
	} {
		if got := modelSetNameFault(in); !strings.Contains(got, want) {
			t.Errorf("modelSetNameFault(%q) = %q, want %q in it", in, got, want)
		}
	}
	if got := modelSetNameFault("muse-glimmer-1-5"); got != "" {
		t.Errorf("a name that fits has the fault %q", got)
	}
}

// writeSet writes a config.toml naming set, and files in models/.
func writeSet(t *testing.T, set string, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[model]\nset = \""+set+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ModelsDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, ModelsDirName, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// The name as the model's ID has it, in set and in the file's name: each
// error on the way says what to write.
func TestMisnamedModelSettingsFile(t *testing.T) {
	rename := `"muse-glimmer-1.5.toml" is there, but its name cannot be used: rename it to "muse-glimmer-1-5.toml"`
	for _, tc := range []struct {
		name, set string
		files     []string
		want      []string
		not       string
	}{
		{"set refused", "muse-glimmer-1_5", []string{"gemini.toml", "muse-glimmer-1.5.toml"},
			[]string{`"_" cannot be used`, `for example "muse-glimmer-1-5"`, "now: gemini", rename}, ""},
		{"set right, file not", "muse-glimmer-1-5", []string{"gemini.toml", "muse-glimmer-1.5.toml"},
			[]string{"does not exist", "now: gemini", rename}, ""},
		{"only the misnamed file", "muse-glimmer-1-5", []string{"muse-glimmer-1.5.toml"},
			[]string{"has a usable name", rename}, "write one there"},
		{"no set", "", []string{"muse-glimmer-1.5.toml"}, []string{"names no model settings file", rename}, ""},
		{"the new name is taken", "x", []string{"a-b.toml", "a.b.toml"},
			[]string{`"a.b.toml" is there, but its name cannot be used: rename it, with`}, `rename it to`},
		{"two would become one", "x", []string{"a.b.toml", "a_b.toml"},
			[]string{`"a.b.toml" is there, but its name cannot be used: rename it to "a-b.toml"`, `"a_b.toml" is there, but its name cannot be used: rename it, with`}, ""},
		{"hidden and other files", "x", []string{".a.b.toml", "a.b.txt"}, []string{"write one there"}, "rename it"},
		{"many", "x", []string{"a.1.toml", "a.2.toml", "a.3.toml", "a.4.toml", "a.5.toml", "a.6.toml", "a.7.toml"},
			[]string{"2 more files there have such names"}, "a.6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(writeSet(t, tc.set, tc.files...))
			if err == nil {
				t.Fatal("loaded")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error lacks %q:\n%v", w, err)
				}
			}
			if tc.not != "" && strings.Contains(err.Error(), tc.not) {
				t.Errorf("error has %q:\n%v", tc.not, err)
			}
		})
	}
}
