package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// [worker.notify] (design §16.4): Notification Center on unless turned
// off, and a command named by its absolute path.
func TestWorkerNotify(t *testing.T) {
	clearEnv(t)
	cfg, err := LoadAsWorker(writeConfig(t, setBase))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Worker.Notify.DesktopOn() || cfg.Worker.Notify.Command != nil {
		t.Fatalf("%+v", cfg.Worker.Notify)
	}
	cfg, err = LoadAsWorker(writeConfig(t, setBase+"\n[worker.notify]\ndesktop = false\ncommand = [\"/usr/local/bin/tell\", \"--to\", \"ops\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Worker.Notify.DesktopOn() || strings.Join(cfg.Worker.Notify.Command, " ") != "/usr/local/bin/tell --to ops" {
		t.Fatalf("%+v", cfg.Worker.Notify)
	}
	for _, bad := range []string{
		"command = []\n",
		"command = [\"\"]\n",
		"command = [\"tell\"]\n",
		"command = [\"bin/tell\"]\n",
		"command = \"/usr/local/bin/tell\"\n",
		"sound = true\n",
	} {
		if _, err := LoadAsWorker(writeConfig(t, setBase+"\n[worker.notify]\n"+bad)); err == nil {
			t.Errorf("%q loaded", bad)
		}
	}
}

// A project's .nagent.toml cannot name a notification command.
func TestAProjectCannotSetTheNotification(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ProjectFileName), []byte("[worker.notify]\ncommand = [\"/tmp/x\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProject(dir); err == nil {
		t.Fatal("a project's [worker.notify] was read")
	}
}
