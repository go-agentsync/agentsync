package lease

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A tail of a log that holds no line break at all is a piece of ONE line whose
// start was cut off: no record in it can be told apart, so the answer is an
// unread error naming the file -- never an empty one, which would read as a log
// with no takes in it.
func TestATailWithNoLineBreakIsUnreadNotEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "takes.log")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := readTail(p, 8)
	if !errors.Is(err, ErrUnread) || b != nil || !strings.Contains(err.Error(), "takes.log") {
		t.Errorf("readTail = %q, %v; want no bytes and an unread error naming the file", b, err)
	}
	// And through Takes, as a caller sees it: not (nil, nil), the answer for a
	// missing log.
	s := store(t, time.Unix(1000, 0))
	if err := os.WriteFile(s.takesPath(), []byte(strings.Repeat("x", 2*maxTakesRead)), 0o600); err != nil {
		t.Fatal(err)
	}
	if ts, err := s.Takes(); !errors.Is(err, ErrUnread) || ts != nil {
		t.Errorf("Takes of a log with an unreadable tail = %v, %v; want an unread error", ts, err)
	}
	// Control: the same file read whole is returned whole.
	b, err = readTail(p, 1000)
	if err != nil || len(b) != 100 {
		t.Errorf("readTail of the whole file = %d bytes, %v; want 100", len(b), err)
	}
}

// Two creates that each find the name taken and then find it gone are a real
// race lost twice, and Acquire says so instead of looping for ever. The race is
// staged deterministically: the name appears just before each link and vanishes
// just before each read.
func TestAClaimThatLosesTheRaceTwiceSaysSoAndWritesNothing(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	p := s.path("o/r")

	oldW, oldF := tmpWrite, flockTry
	t.Cleanup(func() { tmpWrite, flockTry = oldW, oldF })
	var appeared, vanished int
	tmpWrite = func(f *os.File, b []byte) error {
		// Only the lease body staged for a create races; the lock token that
		// takeOver stages is not JSON and must not bring the name back.
		if len(b) > 0 && b[0] == '{' {
			if err := os.WriteFile(p, []byte("not a lease"), 0o600); err != nil {
				return err
			}
			appeared++
		}
		return oldW(f, b)
	}
	flockTry = func(f *os.File) (bool, error) {
		if err := os.Remove(p); err == nil {
			vanished++
		}
		return oldF(f)
	}

	_, err := s.Acquire("o/r", "alice", "", time.Hour)
	if err == nil || !strings.Contains(err.Error(), "lost the race twice") {
		t.Fatalf("got %v (staged %d/%d), want the lost-the-race refusal", err, appeared, vanished)
	}
	if appeared != 2 || vanished != 2 {
		t.Errorf("the race was staged %d/%d times, want 2/2", appeared, vanished)
	}
	if _, err := os.Lstat(p); err == nil {
		t.Error("a lease file exists after a claim that reported failure")
	}
}
