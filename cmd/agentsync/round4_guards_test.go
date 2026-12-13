package main

import (
	"errors"
	"strings"
	"testing"
)

// An encoding failure is returned by both the size check and the write.
func TestAnEncodingFailureIsReturnedByTheSizeCheckAndTheWrite(t *testing.T) {
	memEnv(t)
	old := marshalRecords
	t.Cleanup(func() { marshalRecords = old })
	marshalRecords = func([]record) ([]byte, error) { return nil, errors.New("seam: cannot encode") }
	if err := recordsFit([]record{{Name: "m"}}); err == nil || !strings.Contains(err.Error(), "seam: cannot encode") {
		t.Errorf("recordsFit swallowed an encoding failure: %v", err)
	}
	if err := saveRecords([]record{{Name: "m"}}); err == nil || !strings.Contains(err.Error(), "seam: cannot encode") {
		t.Errorf("saveRecords swallowed an encoding failure: %v", err)
	}
}

// checkRecord holds two separate rules; each is asserted on its own, with the
// other satisfied, so deleting either one fails an assertion.
func TestCheckRecordRefusesABadNameUnderTheRightIndex(t *testing.T) {
	dir, index := memEnv(t)
	_ = dir
	if err := checkRecord(record{Index: index, Name: "fine"}, index); err != nil {
		t.Fatalf("a record this tool could have written was refused: %v", err)
	}
	for _, name := range []string{"", "../escape", "a/b", `a\b`, "f(x)"} {
		if err := checkRecord(record{Index: index, Name: name}, index); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	if err := checkRecord(record{Index: index + ".other.md", Name: "fine"}, index); err == nil {
		t.Error("a record naming another index was accepted")
	}
}

// reachedVia must not CACHE an answer it could not take: a walk that failed is
// not "nothing reachable", and caching it would repeat the wrong answer for
// every later record of the same index.
func TestReachedViaDoesNotCacheAWalkThatCouldNotRead(t *testing.T) {
	dir, index := memEnv(t)
	writeMem(t, dir, "MEMORY.md", "# Memory index\n\n- [a](a.md)\n")
	writeMem(t, dir, "a.md", "# a\n")
	cache := map[string]map[string]bool{}
	if got, err := reachedVia(record{Index: index, Name: "a"}, cache); !got || err != nil {
		t.Fatalf("a linked memory was not reached: %v, %v", got, err)
	}
	// A fresh cache and a walk that fails (the index is gone).
	writeMem(t, dir, "MEMORY.md", "# Memory index\n")
	cache = map[string]map[string]bool{}
	missing := record{Index: dir + "/nowhere/MEMORY.md", Name: "a"}
	if got, err := reachedVia(missing, cache); got || err == nil {
		t.Errorf("an unreadable walk answered %v, %v; want an error", got, err)
	}
	if len(cache) != 0 {
		t.Errorf("an unreadable walk was cached: %v", cache)
	}
}

// clip: both sides of its bound, and the cut lands on a rune boundary.
func TestClipBothSidesOfItsBound(t *testing.T) {
	if got := clip("abcd", 4); got != "abcd" {
		t.Errorf("a string exactly at the bound was changed: %q", got)
	}
	if got := clip("abcde", 4); got != "abcd…" {
		t.Errorf("a string past the bound: %q", got)
	}
	// "é" is two bytes: cutting at 1 would split it.
	got := clip("éé", 3)
	if strings.ContainsRune(got, '�') || got != "é…" {
		t.Errorf("the cut split a rune: %q", got)
	}
}
