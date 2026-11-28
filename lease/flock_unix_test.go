//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package lease

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestPidAliveOnUnix(t *testing.T) {
	if !pidAlive(os.Getpid()) {
		t.Fatal("this process is alive")
	}
	if pidAlive(exitedPid(t)) {
		t.Fatal("an exited, reaped process is not alive")
	}
}

func TestFlockResultReadsItsErrors(t *testing.T) {
	if ok, err := flockResult(nil); !ok || err != nil {
		t.Fatalf("success: %v %v", ok, err)
	}
	if ok, err := flockResult(syscall.EWOULDBLOCK); ok || err != nil {
		t.Fatalf("busy: %v %v", ok, err)
	}
	for _, e := range []error{syscall.ENOTSUP, syscall.EOPNOTSUPP, syscall.ENOLCK} {
		if ok, err := flockResult(e); ok || !errors.Is(err, errNoFlock) {
			t.Fatalf("%v: %v %v", e, ok, err)
		}
	}
	if ok, err := flockResult(syscall.EBADF); ok || !errors.Is(err, syscall.EBADF) {
		t.Fatalf("real error: %v %v", ok, err)
	}
}
