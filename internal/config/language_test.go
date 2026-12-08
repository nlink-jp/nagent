package config

import (
	"github.com/nlink-jp/nagent/internal/configtest"
	"path/filepath"
	"strings"
	"testing"
)

// TestLanguageValidation pins [tui].language (gem-agent ADR-0029): auto/ja/en
// load, anything else fails at startup with the key named, and the
// default is auto with provenance tracked when the file sets it.
func TestLanguageValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	base := "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"
	configtest.WriteAt(t, path, base+"[tui]\nlanguage = \"fr\"\n")
	if _, err := LoadWithOverrides(path, Overrides{}); err == nil || !strings.Contains(err.Error(), "language") {
		t.Errorf("invalid language loaded without error: %v", err)
	}

	configtest.WriteAt(t, path, base+"[tui]\nlanguage = \"ja\"\n")
	cfg, err := LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.TUI.Language != "ja" {
		t.Errorf("valid language: cfg=%v err=%v", cfg.TUI.Language, err)
	}
	if cfg.Source("tui.language") != FromFile {
		t.Errorf("tui.language source = %q, want %q", cfg.Source("tui.language"), FromFile)
	}

	configtest.WriteAt(t, path, base)
	cfg, err = LoadWithOverrides(path, Overrides{})
	if err != nil || cfg.TUI.Language != "auto" {
		t.Errorf("default language: cfg=%v err=%v", cfg.TUI.Language, err)
	}
}

// [telemetry] validation (design §6.1): the local log is on by default
// within its bounds, OTLP needs a protocol and an endpoint, Cloud Logging
// writes to the project its own table names and to no other (design
// §23.6), and
// gem-agent's flat shape is refused with the way to convert it.
func TestTelemetryValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	vertex := "[backend.gemini]\nkind = \"vertex\"\nproject = \"p\"\n[model.main]\nname = \"m\"\n"
	local := "[backend.local]\nkind = \"openai\"\n[model.main]\nname = \"m\"\n"
	load := func(text string) (*Config, error) {
		configtest.WriteAt(t, path, text)
		return LoadWithOverrides(path, Overrides{})
	}
	cfg, err := load(vertex)
	if err != nil || !cfg.Telemetry.Local.Enabled || cfg.Telemetry.Local.MaxFileBytes != 16<<20 || cfg.Telemetry.Local.RetainDays != 30 ||
		cfg.Telemetry.OTLP.Enabled || cfg.Telemetry.CloudLogging.Enabled {
		t.Errorf("defaults: %+v err=%v", cfg.Telemetry, err)
	}
	for text, want := range map[string]string{
		vertex + "[telemetry.local]\nmax_file_bytes = 10\n":               "max_file_bytes",
		vertex + "[telemetry.local]\nretain_days = 0\n":                   "retain_days",
		vertex + "[telemetry.otlp]\nenabled = true\nprotocol = \"udp\"\n": "protocol",
		vertex + "[telemetry.otlp]\nenabled = true\nendpoint = \"\"\n":    "endpoint",
		local + "[telemetry.cloud_logging]\nenabled = true\n":             "write [telemetry.cloud_logging].project",
		// A vertex main no longer lends its project (design §23.6).
		vertex + "[telemetry.cloud_logging]\nenabled = true\n":      "write [telemetry.cloud_logging].project",
		vertex + "[telemetry]\nenabled = true\nbackend = \"gcp\"\n": "nagent import gem-agent",
	} {
		if _, err := load(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name %q\n%s", err, want, text)
		}
	}
	two := "[backend.local]\nkind = \"openai\"\n[backend.g]\nkind = \"vertex\"\nproject = \"q\"\n" +
		"[model.main]\nbackend = \"local\"\nname = \"m\"\n[model.risk]\nbackend = \"g\"\nname = \"r\"\n"
	if _, err := load(two + "[telemetry.cloud_logging]\nenabled = true\n"); err == nil || !strings.Contains(err.Error(), "write [telemetry.cloud_logging].project") {
		t.Errorf("the one vertex profile lent its project: err = %v", err)
	}
	// The written project is the one used, whatever the profiles hold.
	for _, base := range []string{vertex, local, two} {
		if cfg, err := load(base + "[telemetry.cloud_logging]\nenabled = true\nproject = \"elsewhere\"\n"); err != nil || cfg.Telemetry.CloudLogging.Project != "elsewhere" {
			t.Errorf("a written project: %+v err=%v\n%s", cfg.Telemetry.CloudLogging, err, base)
		}
	}
	// Off, it needs none.
	if _, err := load(vertex + "[telemetry.cloud_logging]\nenabled = false\n"); err != nil {
		t.Errorf("disabled without a project: %v", err)
	}
	if cfg, err := load(vertex + "[telemetry.otlp]\nenabled = true\nprotocol = \"http\"\nendpoint = \"c:4318\"\n[telemetry.cloud_logging]\nenabled = true\nproject = \"elsewhere\"\n"); err != nil ||
		!cfg.Telemetry.OTLP.Enabled || !cfg.Telemetry.CloudLogging.Enabled {
		t.Errorf("both outside destinations: %+v err=%v", cfg.Telemetry, err)
	}
}
