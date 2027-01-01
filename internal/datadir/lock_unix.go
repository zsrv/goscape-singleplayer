//go:build !windows

package datadir

import (
	"errors"
	"os"
	"syscall"
)

// lock takes the whole file without waiting. flock and not fcntl: an fcntl lock
// belongs to the process and goes as soon as any descriptor of the file is
// closed.
func lock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrInUse
	}
	return err
}
