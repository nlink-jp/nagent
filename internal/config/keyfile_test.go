package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// api_key_file (design §10.6, decision P5): read only from the user's
// 0600 file in a place the sandbox already denies, never together with
// api_key, and only for a kind=openai profile; NAGENT_API_KEY still wins.
func TestAPIKeyFile(t *testing.T) {
	clearEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	keys := filepath.Join(home, ".config", "nagent", "keys")
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(keys, "local.key")
	if err := os.WriteFile(good, []byte("sk-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := func(extra string) string {
		return "[backend.l]\nkind = \"openai\"\n" + extra + "\n[model.main]\nname = \"m\"\n"
	}
	cfg, err := LoadWithOverrides(writeCfg(t, body(`api_key_file = "~/.config/nagent/keys/local.key"`)), Overrides{})
	if err != nil || cfg.Uses.Main.Profile.APIKey != "sk-from-file" {
		t.Fatalf("good file: key %q err %v", cfg.Uses.Main.Profile.APIKey, err)
	}

	t.Setenv("NAGENT_API_KEY", "sk-from-env")
	cfg, err = LoadWithOverrides(writeCfg(t, body(`api_key_file = "~/.config/nagent/keys/local.key"`)), Overrides{})
	if err != nil || cfg.Uses.Main.Profile.APIKey != "sk-from-env" {
		t.Fatalf("env should win: key %q err %v", cfg.Uses.Main.Profile.APIKey, err)
	}
	clearEnv(t)

	loose := filepath.Join(keys, "loose.key")
	_ = os.WriteFile(loose, []byte("sk"), 0o644)
	outside := filepath.Join(home, "notes", "k.txt")
	_ = os.MkdirAll(filepath.Dir(outside), 0o700)
	_ = os.WriteFile(outside, []byte("sk"), 0o600)
	empty := filepath.Join(keys, "empty.key")
	_ = os.WriteFile(empty, nil, 0o600)
	// A link inside the keys directory to a file outside it.
	link := filepath.Join(keys, "link.key")
	_ = os.Symlink(outside, link)
	// The shapes the pre-release review found readable by the read lane.
	sshElsewhere := filepath.Join(home, "work", ".ssh", "k")
	_ = os.MkdirAll(filepath.Dir(sshElsewhere), 0o700)
	_ = os.WriteFile(sshElsewhere, []byte("sk"), 0o600)
	escape := filepath.Join(keys, "..", "..", "..", "notes", "k.txt")
	dotHome := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dotHome, "dotfiles", "keys"), 0o700)
	_ = os.WriteFile(filepath.Join(dotHome, "dotfiles", "keys", "k"), []byte("sk"), 0o600)
	_ = os.MkdirAll(filepath.Join(dotHome, ".config", "nagent"), 0o700)
	_ = os.Symlink(filepath.Join(dotHome, "dotfiles", "keys"), filepath.Join(dotHome, ".config", "nagent", "keys"))
	for _, c := range []struct{ extra, want string }{
		{`api_key_file = "` + sshElsewhere + `"`, "which read-lane commands can read"},
		{`api_key_file = "` + escape + `"`, "which read-lane commands can read"},
		{`api_key_file = "~/.config/nagent/keys/loose.key"`, "chmod 600"},
		{`api_key_file = "~/notes/k.txt"`, "which read-lane commands can read"},
		{`api_key_file = "~/.config/nagent/keys/empty.key"`, "is empty"},
		{`api_key_file = "~/.config/nagent/keys/link.key"`, "which read-lane commands can read"},
		{`api_key_file = "relative.key"`, "absolute path"},
		{"api_key = \"sk\"\napi_key_file = \"~/.config/nagent/keys/local.key\"", "not both"},
	} {
		_, err := LoadWithOverrides(writeCfg(t, body(c.extra)), Overrides{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", c.extra, err, c.want)
		}
	}
	t.Setenv("HOME", dotHome)
	if _, err := LoadWithOverrides(writeCfg(t, body(`api_key_file = "~/.config/nagent/keys/k"`)), Overrides{}); err == nil || !strings.Contains(err.Error(), "which read-lane commands can read") {
		t.Errorf("a keys directory linked into dotfiles was accepted: %v", err)
	}
	t.Setenv("HOME", home)
	// A hard link from a readable place, and a FIFO (second review).
	readable := filepath.Join(home, "notes", "hard.txt")
	_ = os.WriteFile(readable, []byte("sk"), 0o600)
	if err := os.Link(readable, filepath.Join(keys, "hard.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWithOverrides(writeCfg(t, body(`api_key_file = "~/.config/nagent/keys/hard.key"`)), Overrides{}); err == nil || !strings.Contains(err.Error(), "hard links") {
		t.Errorf("a hard link was accepted: %v", err)
	}
	if err := syscall.Mkfifo(filepath.Join(keys, "fifo.key"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := LoadWithOverrides(writeCfg(t, body(`api_key_file = "~/.config/nagent/keys/fifo.key"`)), Overrides{})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("a FIFO: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a FIFO hung the config load")
	}
	vertex := "[backend.g]\nkind = \"vertex\"\nproject = \"p\"\napi_key_file = \"~/.config/nagent/keys/local.key\"\n[model.main]\nname = \"m\"\n"
	if _, err := LoadWithOverrides(writeCfg(t, vertex), Overrides{}); err == nil || !strings.Contains(err.Error(), "api_key_file does not apply") {
		t.Errorf("a vertex profile took api_key_file: %v", err)
	}
}

// A model set on a profile with api_key_file gets the file's key, and
// the shell's NAGENT_API_KEY never reaches it (design §14.2; the first
// pre-release pass of addendum B, H1).
func TestModelSetTakesTheKeyFile(t *testing.T) {
	clearEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	keys := filepath.Join(home, ".config", "nagent", "keys")
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keys, "local.key"), []byte("sk-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := writeCfg(t, "[backend.l]\nkind = \"openai\"\napi_key_file = \"~/.config/nagent/keys/local.key\"\n[model.main]\nname = \"m\"\n[models.s.main]\nname = \"m2\"\n[models.s.risk]\nname = \"judge\"\n")
	for _, env := range []string{"", "sk-shell"} {
		t.Setenv("NAGENT_API_KEY", env)
		for _, load := range []func(string) (*Config, error){Load, LoadAsWorker} {
			cfg, err := load(path)
			if err != nil {
				t.Fatal(err)
			}
			s, _ := cfg.ModelSet("s")
			for _, u := range s.Uses() {
				if u.Profile.APIKey != "sk-from-file" {
					t.Fatalf("env %q: the set's %s has key %q", env, u.Purpose, u.Profile.APIKey)
				}
			}
		}
	}
	// An unreadable key file is an error naming the profile.
	if err := os.Remove(filepath.Join(keys, "local.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAsWorker(path); err == nil || !strings.Contains(err.Error(), "[backend.l].api_key_file") {
		t.Fatalf("%v", err)
	}
	// Also when the shell's key spares [model.*] the file: the set still
	// needs it.
	t.Setenv("NAGENT_API_KEY", "sk-shell")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "[backend.l].api_key_file") {
		t.Fatalf("%v", err)
	}
}
