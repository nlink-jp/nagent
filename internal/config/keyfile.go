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
// path is resolved — every symbolic link and ".." — and the real file
// must lie inside a credential directory under the real home, the same
// places the read lane's profile denies: a path that only looks like
// one (a ".ssh" elsewhere, a "../" escape, a keys directory that is a
// link into a dotfiles tree) is refused (pre-release review). The file
// is then opened without following a link, and its owner and mode are
// checked on what was opened.
func readAPIKeyFile(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%q must be an absolute path (or start with ~/)", path)
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		realHome = home
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	if !sandbox.UnderHomeCredentialDir(realHome, resolved) {
		return "", fmt.Errorf("%s is really %s, which read-lane commands can read; put the key file itself under %s", path, resolved, KeysDir)
	}
	// O_NONBLOCK: a FIFO must not hang the load (second review); the
	// type is checked on what was opened.
	f, err := os.OpenFile(resolved, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Getuid() {
			return "", fmt.Errorf("%s is not owned by you", path)
		}
		// Another name for the same file can sit where the read lane
		// reads (second review: a hard link from ~/notes).
		if st.Nlink != 1 {
			return "", fmt.Errorf("%s has %d names (hard links); keep one copy, under %s", path, st.Nlink, KeysDir)
		}
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s is mode %#o; make it 0600 (chmod 600 %s)", path, fi.Mode().Perm(), path)
	}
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
