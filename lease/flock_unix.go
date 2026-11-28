//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package lease

import (
	"errors"
	"os"
	"syscall"
)

// flockExcludes: the OS lock really separates holders, so a leftover lp that
// carries our prefix is a dead holder's.
const flockExcludes = true

// flockTryOS takes an exclusive flock(2) without blocking: false, nil when
// another open file description holds it. The lock belongs to the open file, so
// two opens in one process exclude each other, and the kernel drops it when the
// process dies.
func flockTryOS(f *os.File) (bool, error) {
	return flockResult(syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
}

// flockResult reads flock's error: busy, unsupported here (SMB, some FUSE), or real.
func flockResult(err error) (bool, error) {
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOLCK) {
		return false, errNoFlock
	}
	return err == nil, err
}

// pidAlive is false only when no such process exists; a process we may not
// signal (EPERM) is alive.
func pidAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func flockRelease(f *os.File) { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
