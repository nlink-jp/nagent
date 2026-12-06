package bounded

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// OpenRootNoFollow opens name inside root for reading without following
// a link, and refuses anything but a regular file. os.Root follows a link
// that stays inside the root even when O_NOFOLLOW is passed (measured:
// the flag reaches only the last openat, which os.Root retries through
// the link), so the name is looked at with Lstat first, and the file
// opened must be the file looked at — a link swapped in between is
// refused, not followed.
func OpenRootNoFollow(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	lst, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !lst.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a regular file", name)
	}
	if afterLstat != nil {
		afterLstat()
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !os.SameFile(lst, st) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s changed while it was being opened", name)
	}
	return f, st, nil
}

// afterLstat, when set (tests), runs between the look and the open.
var afterLstat func()

// ReadRootFile reads name inside root as OpenRootNoFollow opens it, at
// most limit bytes; a larger file is an error.
func ReadRootFile(root *os.Root, name string, limit int) ([]byte, os.FileInfo, error) {
	f, st, err := OpenRootNoFollow(root, name)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	raw, more, err := ReadAll(io.Reader(f), limit)
	if err != nil {
		return nil, nil, err
	}
	if more {
		return nil, nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return raw, st, nil
}
