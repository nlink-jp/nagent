package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nlink-jp/nagent/internal/backend"
	"github.com/nlink-jp/nagent/internal/config"
)

// The config the probe starts nagent with is one nagent loads: config.toml
// and the model settings file it names, with the sentinel as the main
// model. A probe whose config nagent refuses shows nothing of a resize.
func TestTheNagentConfigLoads(t *testing.T) {
	for probe, want := range map[string]string{"notty": "plain", "dark": "dark", "light": "light"} {
		t.Run(probe, func(t *testing.T) {
			old := theme
			theme = probe
			t.Cleanup(func() { theme = old })
			cfgText, modelsText, err := appConfig("nagent")
			if err != nil {
				t.Fatal(err)
			}
			path, err := writeConfig(t.TempDir(), cfgText, modelsText)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatalf("nagent does not load the probe's config: %v", err)
			}
			if got := cfg.Uses.Get(backend.Main).Model; got != sentinelModel {
				t.Errorf("main model = %q, want the sentinel %q", got, sentinelModel)
			}
			if cfg.TUI.Theme != want {
				t.Errorf("[tui].theme = %q, want %q", cfg.TUI.Theme, want)
			}
			if cfg.MCP.Enabled || cfg.Telemetry.Local.Enabled {
				t.Errorf("mcp = %v, local telemetry = %v: the probe starts with both off", cfg.MCP.Enabled, cfg.Telemetry.Local.Enabled)
			}
		})
	}
}

// lagent's config is one file: nothing is written beside it.
func TestTheLagentConfigIsOneFile(t *testing.T) {
	cfgText, modelsText, err := appConfig("lagent")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := writeConfig(dir, cfgText, modelsText); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "models")); !os.IsNotExist(err) {
		t.Errorf("models/ beside lagent's config: %v", err)
	}
}
