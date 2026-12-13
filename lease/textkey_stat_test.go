package lease

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The text filter is on the member's TYPE: a line whose "text" is a number is no
// message, and by the megabyte it cost 44,195,336 bytes and 476,722 allocations
// to parse. Spacing around the colon is JSON's, so it is allowed.
func TestHasTextStringLooksAtTheTypeOfTheMember(t *testing.T) {
	for line, want := range map[string]bool{
		`{"text":"x"}`:                  true,
		`{"text" : "x"}`:                true,
		"{\"text\"\t:\t\"x\"}":          true,
		`{"text":1}`:                    false,
		`{"text":{"text":"x"}}`:         true, // a nested one is parsed, and refused or not by the parser
		`{"text":null}`:                 false,
		`{"text"`:                       false,
		`{"text":`:                      false,
		`{"from":"text","text":2}`:      false,
		`{"from":"text","text" :"ok"}`:  true,
		`"text" not json`:               false,
		`{"a":"\"text\":1","text":"y"}`: true,
	} {
		if got := hasTextString([]byte(line)); got != want {
			t.Errorf("hasTextString(%q) = %v, want %v", line, got, want)
		}
	}
}

func TestMessagesCountsALineWhoseTextIsNotAStringWithoutParsingIt(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	const row = `{"text":1}` + "\n"
	n := (maxMessagesFile - inboxReserve - 1000) / len(row)
	if err := os.WriteFile(s.messagesPath("o/r"), []byte(strings.Repeat(row, n)), 0o600); err != nil {
		t.Fatal(err)
	}
	live, dropped, err := s.Messages("o/r", 0)
	if err != nil || len(live) != 0 || dropped != n {
		t.Fatalf("%d live, %d dropped of %d lines, %v", len(live), dropped, n, err)
	}
	filterSavesAllocations(t, s, n)
}

// filterSavesAllocations measures the pre-parse filter against itself lifted, in
// this binary, with the line cap lifted in BOTH runs so that the cap cannot be
// what keeps the guarded number low. A factor, never a bare absolute count.
func filterSavesAllocations(t *testing.T, s Store, lines int) {
	t.Helper()
	savedCap, savedFilter := maxMessageLines, mayBeMessage
	maxMessageLines = 1 << 30
	defer func() { maxMessageLines, mayBeMessage = savedCap, savedFilter }()
	run := func() { s.Messages("o/r", 0) }
	guarded := testing.AllocsPerRun(2, run)
	mayBeMessage = func([]byte) bool { return true }
	ablated := testing.AllocsPerRun(2, run)
	t.Logf("%d lines: allocations a read: filter %.0f, filter lifted %.0f", lines, guarded, ablated)
	if guarded*20 > ablated {
		t.Errorf("the filter does not spare the parse: %.0f allocations with it, %.0f without", guarded, ablated)
	}
}

// The two stat seams must fail on their VALUE, not on a nil dereference: each
// stub hands back a valid FileInfo ALONGSIDE the error (see
// TestAStatThatFailsLeavesTheLeaseUNREAD), so a mutant that drops the guard
// returns success and the assertion catches it.
func TestAStatThatFailsIsReportedByTheTailAndTheRoomCheck(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(p, []byte("a\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	regular, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	boom := errors.New("the filesystem declined to say")
	saved := statOpen
	statOpen = func(*os.File) (os.FileInfo, error) { return regular, boom }
	t.Cleanup(func() { statOpen = saved })

	if b, err := tailOf(f, p, 1<<20); !errors.Is(err, boom) || b != nil {
		t.Errorf("tailOf with a failing stat = %q, %v, want the failure and no bytes", b, err)
	}
	if err := inboxRoom(f, "o/r", 5, 0); !errors.Is(err, boom) {
		t.Errorf("inboxRoom with a failing stat = %v, want the failure", err)
	}
}
