//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package lease

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

// within fails the test if fn does not return: the symptom of the defects these
// tests hold is a call that never does, which a suite reports as nothing.
func within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never returned: a FIFO in the shared directory stops every session", what)
	}
}

func TestAFifoWhereAFileIsExpectedIsRefusedNotWaitedOn(t *testing.T) {
	s := store(t, time.Unix(1000, 0))

	fifo := func(p string) {
		t.Helper()
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Skipf("no FIFOs here: %v", err)
		}
	}

	fifo(s.messagesPath("o/r"))
	within(t, "Tell", func() {
		if _, err := s.Tell("o/r", "alice", "hi"); err == nil {
			t.Error("a message was written into a pipe")
		}
	})
	within(t, "Messages", func() {
		if _, _, err := s.Messages("o/r", 0); err == nil {
			t.Error("a pipe was read as an inbox")
		}
	})

	fifo(s.queuePath("a/b"))
	within(t, "readQueueStrict", func() {
		if _, err := s.readQueueStrict(s.queuePath("a/b"), 0); err == nil || errors.Is(err, errCorruptQueue) {
			t.Errorf("a pipe was read as a queue, or as an empty one: %v", err)
		}
	})

	fifo(s.takesPath())
	within(t, "Takes", func() {
		if _, err := s.Takes(); err == nil {
			t.Error("a pipe was read as the take log")
		}
	})
	within(t, "recordTake", func() {
		s.recordTake(Lease{Resource: "o/r", Owner: "a"}, "b", time.Unix(1000, 0))
	})

	fifo(s.Dir + "/note.txt")
	within(t, "ReadMessageFile", func() {
		if b, err := ReadMessageFile(s.Dir + "/note.txt"); err == nil || b != nil {
			t.Errorf("a pipe was read as a message file: %q, %v", b, err)
		}
	})

	fifo(s.Dir + "/x.lock")
	within(t, "readSmall", func() {
		if b := readSmall(s.Dir + "/x.lock"); b != nil {
			t.Errorf("a pipe was read as a lock token: %q", b)
		}
	})
}
