package config

import (
	"fmt"
	"os"
	"strings"
)

// removedEnv are the environment variables nagent took model settings
// from and no longer reads (design §23.5, RFP addendum F), each with the
// key of the model settings file that holds the value now.
//
// nagent keeps the names for one purpose: a start that has one of them
// set stops. Running on would mean running on other settings than the
// ones the variable names — another model, another server — with nothing
// to show for it.
var removedEnv = []struct{ name, instead string }{
	{"NAGENT_MODEL", "[model.main].name"},
	{"NAGENT_PROJECT", "[backend.<name>].project"},
	{"NAGENT_LOCATION", "[backend.<name>].location"},
	{"NAGENT_PROVIDER", "[backend.<name>].provider"},
	{"NAGENT_BASE_URL", "[backend.<name>].base_url"},
	{"NAGENT_API_KEY", "[backend.<name>].api_key_file, naming a file of mode 0600 that holds the key"},
	{"NAGENT_LLM_TRACE", "[backend.<name>].trace"},
	{"NAGENT_REASONING_EFFORT", "[model.main].thinking"},
}

// RemovedEnvNames returns the names CheckRemovedEnv refuses.
func RemovedEnvNames() []string {
	out := make([]string, len(removedEnv))
	for i, v := range removedEnv {
		out[i] = v.name
	}
	return out
}

// CheckRemovedEnv is the one check of the removed variables: an error
// when getenv gives any of them a value, naming every one that is set
// and the key that takes its place — never a value, since one of them
// held an API key. It runs at every command's entry and in the load of
// config.toml, so a tool that reads the configuration without a command
// gets the same answer.
func CheckRemovedEnv(getenv func(string) string) error {
	var set []string
	for _, v := range removedEnv {
		if getenv(v.name) != "" {
			set = append(set, fmt.Sprintf("%s (write %s)", v.name, v.instead))
		}
	}
	if len(set) == 0 {
		return nil
	}
	return fmt.Errorf("nagent no longer reads model settings from the environment, and does not start while one of the removed variables is set — it would run on other settings than the variable names: %s. The keys go in the model settings file that [model] set of config.toml names; unset the variable(s) to start", strings.Join(set, "; "))
}

func checkRemovedEnv() error { return CheckRemovedEnv(os.Getenv) }
