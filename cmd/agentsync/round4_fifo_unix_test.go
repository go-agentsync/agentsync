//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Item 1: a FIFO at MEMORY.md must be a refusal that names it, from mem-fold
// and from orphans, not a wait for a writer that never comes.
// A reachable memory that cannot be read must stop mem-fold before it moves
// anything: the "was reachable" set it compares against would be short, and a
// fold that drops a memory is the failure it must never have.
func TestFoldRefusesWhenAReachableMemoryCannotBeRead(t *testing.T) {
	dir, index := memEnv(t)
	writeMem(t, dir, "hub.md", "# Hub\n\nCollects.\n")
	body := "# Memory index\n\n## Lessons\n- [a](a.md): one\n- [b](b.md): two\n"
	writeMem(t, dir, "MEMORY.md", body)
	if err := syscall.Mkfifo(filepath.Join(dir, "a.md"), 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	writeMem(t, dir, "b.md", "# b\n")
	indexInfo, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	hubInfo, err := os.Stat(filepath.Join(dir, "hub.md"))
	if err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() { errc <- memFold([]string{"--hub", "hub"}) }()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("mem-fold went on past a memory it could not read")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mem-fold never returned on a FIFO memory")
	}
	if got := indexText(t, index); got != body {
		t.Errorf("the index changed although the fold was refused:\n%s", got)
	}
	// Refused BEFORE any write: a later recount that fails and puts the files
	// back leaves the same bytes, but on new files (rename replaces the inode).
	for name, before := range map[string]os.FileInfo{"MEMORY.md": indexInfo, "hub.md": hubInfo} {
		now, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !os.SameFile(before, now) {
			t.Errorf("%s was rewritten although the fold was refused before writing", name)
		}
	}
}

// The re-count after the write reads the hub too, which the count before did
// not (nothing linked it). A memory only the hub reaches, and that cannot be
// read, must put both files back and say so, not leave the fold half done.
func TestFoldPutsBothFilesBackWhenTheRecountCannotRead(t *testing.T) {
	dir, index := memEnv(t)
	hub := "# Hub\n\nCollects.\n\n- [x](x.md)\n"
	writeMem(t, dir, "hub.md", hub)
	body := "# Memory index\n\n## Lessons\n- [b](b.md): one\n- [c](c.md): two\n"
	writeMem(t, dir, "MEMORY.md", body)
	writeMem(t, dir, "b.md", "# b\n")
	writeMem(t, dir, "c.md", "# c\n")
	if err := syscall.Mkfifo(filepath.Join(dir, "x.md"), 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	errc := make(chan error, 1)
	go func() { errc <- memFold([]string{"--hub", "hub"}) }()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("mem-fold reported success although its recount could not read")
		}
		// The unreadable memory is what is said, not a count of "lost" memories
		// computed from a recount that never happened.
		if !strings.Contains(err.Error(), "x.md") || strings.Contains(err.Error(), "stop being reachable") {
			t.Errorf("the refusal does not name the unreadable memory: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mem-fold never returned on a FIFO memory")
	}
	if got := indexText(t, index); got != body {
		t.Errorf("the index was not put back:\n%s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "hub.md")); string(got) != hub {
		t.Errorf("the hub was not put back:\n%s", got)
	}
}

// The size report after a successful fold re-reads the index; when that read
// fails the command must say so, not print a size computed from nothing.
func TestFoldReportsAFailedReReadOfTheFoldedIndex(t *testing.T) {
	dir, _ := memEnv(t)
	writeMem(t, dir, "hub.md", "# Hub\n\nCollects.\n")
	writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n- [b](b.md): one\n- [c](c.md): two\n")
	writeMem(t, dir, "b.md", "# b\n")
	writeMem(t, dir, "c.md", "# c\n")
	old := readFoldedIndex
	t.Cleanup(func() { readFoldedIndex = old })
	readFoldedIndex = func(string) ([]byte, error) { return nil, errors.New("seam: re-read refused") }
	err := memFold([]string{"--hub", "hub"})
	if err == nil || !strings.Contains(err.Error(), "seam: re-read refused") {
		t.Fatalf("a failed re-read of the folded index was not returned: %v", err)
	}
}

// The directory lists, but the walk cannot read the index: not reached, and
// not cached either (a cached nil would answer for every later record).
func TestReachedViaDoesNotCacheAWalkThatFailedAfterListing(t *testing.T) {
	dir, index := memEnv(t)
	writeMem(t, dir, "a.md", "# a\n")
	os.Remove(index)
	if err := syscall.Mkfifo(index, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	cache := map[string]map[string]bool{}
	if got, err := reachedVia(record{Index: index, Name: "a"}, cache); got || err == nil {
		t.Errorf("an unreadable index answered %v, %v; want an error", got, err)
	}
	if len(cache) != 0 {
		t.Errorf("a failed walk was cached: %v", cache)
	}
}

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

// A record that names the REAL index passes checkRecord, so the read of that
// index is the next thing that can refuse: a FIFO there must come back as the
// read's error, not hang and not be taken for "no line present".
func TestMemVerifyReturnsTheReadErrorOfTheIndexARecordNames(t *testing.T) {
	_, index := memEnv(t)
	os.Remove(index)
	if err := syscall.Mkfifo(index, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	if err := saveRecords([]record{{Name: "m", Line: "- [m](m.md): d", Index: index, Added: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	errc := make(chan error, 1)
	go func() { errc <- memVerify(nil) }()
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "MEMORY.md") {
			t.Fatalf("mem-verify did not return the read error naming the index: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mem-verify never returned on a FIFO index")
	}
}

// ⛔ A refusal folded into a boolean destroyed the index: reachedVia answered
// "not reached" for a walk that could not read, and --repair (the default)
// rewrote MEMORY.md. The assertion is on the BYTES, with the readable control in
// the same test; the unreadable run must also name what it could not read.
func TestMemVerifyDoesNotRewriteTheIndexWhenAWalkCannotRead(t *testing.T) {
	const body = "# Memory index\n\n- [hub](hub.md)\n"
	run := func(t *testing.T, unreadable bool) (string, error) {
		dir, index := memEnv(t)
		writeMem(t, dir, "MEMORY.md", body)
		hub := "# Hub\n\n- [m](m.md)\n"
		if unreadable {
			hub += "- [x](x.md)\n"
			if err := syscall.Mkfifo(filepath.Join(dir, "x.md"), 0o600); err != nil {
				t.Skipf("no FIFOs here: %v", err)
			}
		}
		writeMem(t, dir, "hub.md", hub)
		writeMem(t, dir, "m.md", "# m\n")
		if err := saveRecords([]record{{Name: "m", Line: "- [m](m.md): d", Index: index, Added: time.Now()}}); err != nil {
			t.Fatal(err)
		}
		errc := make(chan error, 1)
		go func() { errc <- memVerify(nil) }()
		var err error
		select {
		case err = <-errc:
		case <-time.After(10 * time.Second):
			t.Fatal("mem-verify never returned on a FIFO memory")
		}
		return indexText(t, index), err
	}
	got, err := run(t, false)
	if err != nil || got != body {
		t.Fatalf("control: the readable walk changed the index or failed: %v\n%q", err, got)
	}
	got, err = run(t, true)
	if got != body {
		t.Errorf("an unreadable link source rewrote the index (%d bytes, was %d):\n%q", len(got), len(body), got)
	}
	if err == nil || !strings.Contains(err.Error(), "x.md") {
		t.Errorf("mem-verify did not refuse by naming the unreadable memory: %v", err)
	}
}

// A hub that cannot be read stops mem-fold before it writes anything.
func TestFoldRefusesAHubItCannotRead(t *testing.T) {
	dir, index := memEnv(t)
	body := "# Memory index\n\n## Lessons\n- [b](b.md): one\n- [c](c.md): two\n"
	writeMem(t, dir, "MEMORY.md", body)
	writeMem(t, dir, "b.md", "# b\n")
	writeMem(t, dir, "c.md", "# c\n")
	if err := syscall.Mkfifo(filepath.Join(dir, "hub.md"), 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	errc := make(chan error, 1)
	go func() { errc <- memFold([]string{"--hub", "hub"}) }()
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "hub.md") {
			t.Fatalf("mem-fold did not refuse the unreadable hub by name: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mem-fold never returned on a FIFO hub")
	}
	if got := indexText(t, index); got != body {
		t.Errorf("the index changed although the hub could not be read:\n%s", got)
	}
}
