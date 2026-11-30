package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/nlink-jp/nagent/internal/bounded"
	"github.com/nlink-jp/nagent/internal/sandbox"
)

// keyFileCap bounds a key file: a key is short.
const keyFileCap = 64 << 10

// KeysDir is where a key file is meant to live: a credential directory
// the sandbox denies reads of (design §10.6).
const KeysDir = "~/.config/nagent/keys"

// readAPIKeyFile reads [backend.<name>].api_key_file (decision P5). The
// file must be a regular file owned by the user with no group or other
// permission, and sit where the sandbox already denies reads, so the
// read lane cannot reach it.
func readAPIKeyFile(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%q must be an absolute path (or start with ~/)", path)
	}
	if !sandbox.CredentialPath(path) {
		return "", fmt.Errorf("%s is readable by read-lane commands; put the key under %s", path, KeysDir)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("%s is not owned by you", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s is mode %#o; make it 0600 (chmod 600 %s)", path, fi.Mode().Perm(), path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, more, err := bounded.ReadAll(f, keyFileCap)
	if err != nil {
		return "", err
	}
	if more {
		return "", fmt.Errorf("%s is larger than %d bytes", path, keyFileCap)
	}
	k := strings.TrimSpace(string(b))
	if k == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return k, nil
}
