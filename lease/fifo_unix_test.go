// The platforms whose syscall package HAS Mkfifo, named positively rather than
// as "!windows": that negative read as "every Unix", and solaris -- which this
// repository's CI compiles -- has no syscall.Mkfifo, so a vet that was green on
// darwin and windows said nothing about the configuration that broke. A
// positive list also cannot rot the day a GOOS without the call is added.
//
// This list is MEASURED, not recalled: the first version of it said "aix" too,
// and aix has no syscall.Mkfifo either, so the sentence above was false about
// its own list until GOOS=aix go vet refuted it (2026-12-13). The six names
// below are the GOOS of every file declaring "func Mkfifo" in go1.27.5's
// syscall package; ios and the other darwin variants satisfy "darwin".
//
//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package lease

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

// TestALeaseThatIsAPipeDoesNotHangTheFleet is the test for the worst thing a
// session sharing this machine could leave in the claims directory: not a bad
// lease, but a file whose OPEN never returns.
//
// Every tool call in every session runs the gate hook, and the gate reads every
// file in this directory. A plain os.Open on a FIFO blocks until somebody
// writes to the other end, so one `mkfifo locks/x.lease` used to stop the whole
// fleet -- no refusal, no message, no file named, which is the opposite of the
// bounded refusal the rest of this package is built on.
//
// The deadline is part of the test and not belt-and-braces: the symptom of the
// defect is a test that never finishes, and a suite that hangs reports nothing
// at all.
func TestALeaseThatIsAPipeDoesNotHangTheFleet(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	p := s.path("o/r")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}

	done := make(chan error, 1)
	go func() { _, err := s.read(p); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a pipe was read as a lease")
		}
		if errors.Is(err, ErrUnread) {
			t.Errorf("a pipe was reported as a lease nobody could read, which refuses every gate: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("reading a FIFO never returned: one such file in the claims directory stops every session on this machine")
	}

	// And the consequence that matters: the resource is takeable, exactly as
	// it is over any other file this tool did not write.
	if _, err := s.Acquire("o/r", "alice", "", time.Hour); err != nil {
		t.Errorf("a pipe at a lease's name blocked the claim: %v", err)
	}
}
