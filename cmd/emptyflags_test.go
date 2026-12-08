package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/nlink-jp/nagent/internal/config"
)

// takesStrings reports whether a flag can be given an empty value.
func takesStrings(f *pflag.Flag) bool {
	switch f.Value.Type() {
	case "string", "stringSlice", "stringArray":
		return true
	}
	return false
}

// giveFlag gives c's flag one value, as a command line would, and puts
// the flag back as it was when the test ends.
func giveFlag(t *testing.T, c *cobra.Command, f *pflag.Flag, value string) {
	t.Helper()
	list, repeated := f.Value.(pflag.SliceValue)
	var before []string
	prev := f.Value.String()
	if repeated {
		before = list.GetSlice()
	}
	t.Cleanup(func() {
		if repeated {
			_ = list.Replace(before)
		} else {
			_ = f.Value.Set(prev)
		}
		f.Changed = false
	})
	if err := c.Flags().Set(f.Name, value); err != nil {
		t.Fatalf("%s --%s: %v", c.CommandPath(), f.Name, err)
	}
}

// Every flag of every command that takes a string is refused at the
// command's entry when it is given an empty value (design §24): `-p
// "$UNSET"` must not become an interactive session, nor `--resume
// "$UNSET"` a new one. The walk finds the flags, so one added later is
// held here without a line; --model alone keeps its own answer.
func TestEveryFlagGivenEmptyIsRefusedAtTheEntry(t *testing.T) {
	for _, name := range config.RemovedEnvNames() {
		t.Setenv(name, "")
	}
	hookOf := func(c *cobra.Command) *cobra.Command {
		for h := c; h != nil; h = h.Parent() {
			if h.PersistentPreRunE != nil {
				return h
			}
		}
		return nil
	}
	seen := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, k := range c.Commands() {
			walk(k)
		}
		if suppliedByCobra(c) {
			return
		}
		h := hookOf(c)
		if h == nil {
			t.Errorf("%s: no hook", c.CommandPath())
			return
		}
		c.Flags().VisitAll(func(f *pflag.Flag) {
			if !takesStrings(f) {
				return
			}
			seen[f.Name] = true
			t.Run(c.CommandPath()+" --"+f.Name, func(t *testing.T) {
				if err := h.PersistentPreRunE(c, nil); err != nil {
					t.Fatalf("not given: %v", err)
				}
				t.Run("a value", func(t *testing.T) {
					giveFlag(t, c, f, "x")
					if err := h.PersistentPreRunE(c, nil); err != nil {
						t.Errorf("given a value: %v", err)
					}
				})
				giveFlag(t, c, f, "")
				err := h.PersistentPreRunE(c, nil)
				if f.Name == "model" {
					if err != nil {
						t.Errorf("--model \"\" is the removed flag's to answer: %v", err)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), " was given an empty ") {
					t.Fatalf("given empty: %v; want it refused", err)
				}
				flag := "--" + f.Name
				if f.Shorthand != "" {
					flag = "-" + f.Shorthand
				}
				if !strings.HasPrefix(err.Error(), flag+" was given") {
					t.Errorf("%q does not open on %s", err, flag)
				}
			})
		})
	}
	walk(rootCmd)
	// The walk is not empty-handed: these are flags that are there today.
	for _, name := range []string{"config", "set", "prompt", "resume", "thinking", "mcp", "add-dir", "read-dir", "allow", "dir", "reason", "spec", "model"} {
		if !seen[name] {
			t.Errorf("the walk did not meet --%s", name)
		}
	}
}

// The two shapes of a flag that can be repeated: one that came out with
// no item (`--allow ""`), and one that holds an empty item beside a
// named one (`--add-dir /x --add-dir ""`).
func TestARepeatedFlagWithAnEmptyItemIsRefused(t *testing.T) {
	allow := rootCmd.Flags().Lookup("allow")
	giveFlag(t, rootCmd, allow, "")
	if got := allow.Value.(pflag.SliceValue).GetSlice(); len(got) != 0 {
		t.Fatalf("--allow \"\" holds %q; the test's ground has moved", got)
	}
	if err := emptyFlag(rootCmd); err == nil || !strings.Contains(err.Error(), "--allow was given an empty tool name") {
		t.Errorf("--allow \"\": %v", err)
	}
	allow.Changed = false

	add := rootCmd.Flags().Lookup("add-dir")
	giveFlag(t, rootCmd, add, "/x")
	if err := emptyFlag(rootCmd); err != nil {
		t.Errorf("--add-dir /x: %v", err)
	}
	if err := rootCmd.Flags().Set("add-dir", ""); err != nil {
		t.Fatal(err)
	}
	if err := emptyFlag(rootCmd); err == nil || !strings.Contains(err.Error(), "--add-dir was given an empty path") {
		t.Errorf("--add-dir /x --add-dir \"\": %v", err)
	}
}

// The words say what leaving the flag out does, and a flag without
// words of its own is still refused.
func TestEmptyFlagWords(t *testing.T) {
	for name, want := range map[string]string{
		"prompt":   "-p was given an empty prompt: give the prompt to run, or leave -p out for an interactive session",
		"resume":   "--resume was given an empty session id: name the session (see: nagent sessions), or leave the flag out for a new session",
		"thinking": "--thinking was given an empty level: name a level, or leave the flag out for the one the model settings file gives",
		"mcp":      "--mcp was given an empty value: say on or off, or leave the flag out for what [mcp].enabled says",
		"read-dir": "--read-dir was given an empty path: name the directory, or leave the flag out",
		"config":   "--config was given an empty path: name the config file, or leave the flag out for the default location",
	} {
		t.Run(name, func(t *testing.T) {
			giveFlag(t, rootCmd, rootCmd.Flags().Lookup(name), "")
			if err := emptyFlag(rootCmd); err == nil || err.Error() != want {
				t.Errorf("got  %v\nwant %s", err, want)
			}
		})
	}
	c := &cobra.Command{Use: "zz"}
	c.Flags().String("zz-new", "", "")
	giveFlag(t, c, c.Flags().Lookup("zz-new"), "")
	if err := emptyFlag(c); err == nil || err.Error() != "--zz-new was given an empty value: give it a value, or leave the flag out" {
		t.Errorf("a flag without words of its own: %v", err)
	}
	// A flag of another type is not this check's.
	c.Flags().Int("zz-n", 0, "")
	c.Flags().Bool("zz-b", false, "")
	_ = c.Flags().Set("zz-new", "x")
	_ = c.Flags().Set("zz-n", "0")
	_ = c.Flags().Set("zz-b", "false")
	if err := emptyFlag(c); err != nil {
		t.Errorf("a number and a boolean: %v", err)
	}
}

// As typed: `nagent -p ""` stops before any configuration is read. The
// home here holds none, so a run that went on could only stop on that,
// with other words.
func TestAnEmptyPromptStopsBeforeTheConfiguration(t *testing.T) {
	for _, name := range config.RemovedEnvNames() {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", t.TempDir())
	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	prompt := rootCmd.Flags().Lookup("prompt")
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
		_ = prompt.Value.Set("")
		prompt.Changed = false
	})
	rootCmd.SetArgs([]string{"-p", ""})
	err := rootCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "-p was given an empty prompt") {
		t.Fatalf("nagent -p \"\": %v\n%s%s", err, out.String(), errOut.String())
	}
	// --model "" is the removed flag's own answer, not this one's.
	model := rootCmd.Flags().Lookup("model")
	giveFlag(t, rootCmd, model, "")
	if err := runREPL(rootCmd, nil); err == nil || !strings.Contains(err.Error(), "--model") {
		t.Errorf("--model \"\": %v", err)
	}
}
