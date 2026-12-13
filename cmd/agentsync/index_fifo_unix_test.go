//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package main

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// A FIFO as the index -- from AGENTSYNC_MEMORY or from a record -- is a refusal
// inside the command, not a wait for a writer that never comes.
func TestAFifoAsTheIndexIsRefusedNotWaitedOn(t *testing.T) {
	within := func(what string, fn func() error) error {
		t.Helper()
		errc := make(chan error, 1)
		go func() { errc <- fn() }()
		select {
		case err := <-errc:
			return err
		case <-time.After(10 * time.Second):
			t.Fatalf("%s never returned: a FIFO stops the command", what)
			return nil
		}
	}

	dir, index := memEnv(t)
	os.Remove(index)
	if err := syscall.Mkfifo(index, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	if err := within("mem-add", func() error { return memAdd([]string{"m", "- [m](m.md): d"}) }); err == nil {
		t.Error("mem-add accepted a pipe as the index")
	}

	fifo := dir + "/pipe.md"
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveRecords([]record{{Name: "m", Line: "- [m](m.md): d", Index: fifo, Added: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := within("mem-verify", func() error { return memVerify(nil) }); err == nil {
		t.Error("mem-verify accepted a pipe as the index a record names")
	}
}
