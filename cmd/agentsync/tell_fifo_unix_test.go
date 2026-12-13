//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package main

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// `tell -f <FIFO>` is a refusal inside the command, not a wait for a writer that
// never comes. A hang is the symptom, so the call runs behind a watchdog.
func TestTellFromAFifoIsRefusedNotWaitedOn(t *testing.T) {
	sandbox(t, "alice-1111")
	p := filepath.Join(t.TempDir(), "note")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	errc := make(chan error, 1)
	go func() { errc <- tell([]string{"-f", p, "o/r"}) }()
	select {
	case err := <-errc:
		if err == nil {
			t.Error("a message was read out of a pipe")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("tell -f never returned: a FIFO stops the command")
	}
}
