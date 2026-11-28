//go:build windows

package lease

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

const flockExcludes = true

// flockTryOS takes an exclusive LockFileEx lock on the first byte without
// waiting: false, nil when another handle holds it. The lock belongs to the
// handle and Windows drops it when the process dies.
func flockTryOS(f *os.File) (bool, error) {
	ol := new(windows.Overlapped)
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, ol)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	if errors.Is(err, windows.ERROR_NOT_SUPPORTED) || errors.Is(err, windows.ERROR_INVALID_FUNCTION) {
		return false, errNoFlock
	}
	return err == nil, err
}

func flockRelease(f *os.File) {
	_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}
