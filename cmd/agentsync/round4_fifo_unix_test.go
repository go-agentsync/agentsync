//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package main

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Item 1: a FIFO at MEMORY.md must be a refusal that names it, from mem-fold
// and from orphans, not a wait for a writer that never comes.
func TestAFifoAsTheIndexIsRefusedByFoldAndOrphans(t *testing.T) {
	dir, index := memEnv(t)
	writeMem(t, dir, "defect-lessons-index.md", "# Hub\n\nCollects lessons.\n")
	os.Remove(index)
	if err := syscall.Mkfifo(index, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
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
	for name, fn := range map[string]func() error{
		"mem-fold --dry-run": func() error { return memFold([]string{"--dry-run"}) },
		"orphans":            func() error { return orphans(nil) },
	} {
		err := within(name, fn)
		if err == nil {
			t.Errorf("%s accepted a pipe as the index", name)
			continue
		}
		if !strings.Contains(err.Error(), "MEMORY.md") {
			t.Errorf("%s: the refusal does not name MEMORY.md: %v", name, err)
		}
	}
}
