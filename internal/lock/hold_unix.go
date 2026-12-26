//go:build unix

package lock

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// Hold creates path and keeps it locked until release is called or the process
// ends. The file appears under its name only once it is locked.
func Hold(path string) (release func(), err error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// ProbeHold reports whether the file Hold made at path is still held. Anything
// that cannot be told apart from a held lock counts as held.
func ProbeHold(path string) HoldState {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return HoldUnknown
	}
	if err != nil {
		return HoldTaken
	}
	defer f.Close() // closing also releases a lock taken here
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return HoldTaken
	}
	return HoldFree
}
