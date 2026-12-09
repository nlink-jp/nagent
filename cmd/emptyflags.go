package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// emptyFlag refuses a flag that takes a string and was given an empty
// one (design §24), which is what `-p "$UNSET"` passes. Inside the
// runtime an empty string means "nothing given" — that is how a
// worker's spec says "the default configuration" — so the flag would be
// read as left out, without a word: an empty -p started an interactive
// session, which reads piped input as the operator's own lines and lets
// [agent].auto_approve apply; an empty --resume started a new session;
// an empty --add-dir added the current directory.
//
// It is called from every command's entry and looks at every flag that
// was given, so a flag added later is covered without a line here; the
// words below only make the message say what leaving the flag out does.
// A flag that can be repeated is refused when it came out with no item
// (`--allow ""`) or holds an empty one (`--add-dir ""`).
//
// The removed flag is left to its own answer: it is refused whatever it
// is given (design §23.5).
func emptyFlag(cmd *cobra.Command) error {
	var err error
	cmd.Flags().Visit(func(f *pflag.Flag) {
		// Changed is asked too: a test that takes a flag back clears it,
		// and the set of flags Visit walks keeps the flag.
		if err != nil || !f.Changed || f.Name == removedFlag || !givenEmpty(f) {
			return
		}
		name := "--" + f.Name
		if f.Shorthand != "" {
			name = "-" + f.Shorthand
		}
		w, ok := emptyFlagWords[f.Name]
		if !ok {
			w = emptyFlagWord{"value", "give it a value, or leave the flag out"}
		}
		err = fmt.Errorf("%s was given an empty %s: %s", name, w.what, w.instead)
	})
	return err
}

// givenEmpty reports whether f, a flag that was given, holds no string:
// an empty value, or for a flag that can be repeated, no item or an
// empty item. A flag of another type cannot be given an empty value.
func givenEmpty(f *pflag.Flag) bool {
	switch f.Value.Type() {
	case "string":
		return f.Value.String() == ""
	case "stringSlice", "stringArray":
		list, ok := f.Value.(pflag.SliceValue)
		if !ok {
			return false
		}
		items := list.GetSlice()
		for _, item := range items {
			if item == "" {
				return true
			}
		}
		return len(items) == 0
	}
	return false
}

// emptyFlagWord is what a flag was given empty, and what to do.
type emptyFlagWord struct{ what, instead string }

// emptyFlagWords are the words for the flags whose absence means
// something worth saying, by flag name: the same name on two commands
// (--config) means the same thing on both.
var emptyFlagWords = map[string]emptyFlagWord{
	"config":   {"path", "name the config file, or leave the flag out for the default location"},
	"set":      {"name", "name the model settings file, or leave the flag out to name it after main's profile"},
	"prompt":   {"prompt", "give the prompt to run, or leave -p out for an interactive session"},
	"resume":   {"session id", "name the session (see: nagent sessions), or leave the flag out for a new session"},
	"title":    {"title", "give the title, or leave the flag out"},
	"thinking": {"level", "name a level, or leave the flag out for the one the model settings file gives"},
	"mcp":      {"value", "say on or off, or leave the flag out for what [mcp].enabled says"},
	"add-dir":  {"path", "name the directory, or leave the flag out"},
	"read-dir": {"path", "name the directory, or leave the flag out"},
	"dir":      {"path", "name the directory, or leave the flag out"},
	"allow":    {"tool name", "name the tools, or leave the flag out"},
}
