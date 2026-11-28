//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package lease

import (
	"errors"
	"syscall"
	"testing"
)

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
