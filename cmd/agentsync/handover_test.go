package main

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/go-agentsync/agentscope/names"
	"github.com/go-agentsync/agentsync/lease"
)

// fakeReach replaces the registry lookup for one test.
func fakeReach(t *testing.T, r names.Reach, err error) {
	t.Helper()
	old := lookupReach
	lookupReach = func(string) (names.Reach, error) { return r, err }
	t.Cleanup(func() { lookupReach = old })
}

func TestHandoverHintNamesTheHolderExactly(t *testing.T) {
	fakeReach(t, names.Reach{Resolved: true, Name: "worker", Ref: "3fa9c1", Reachable: "worker [3fa9c1]"}, nil)
	h := handoverHint("alice-1111")
	for _, want := range []string{"hand the work to worker [3fa9c1]:", "SendMessage with worktree path + full SHA + steps",
		"hand-blocked-work-to-the-lease-holder"} {
		if !strings.Contains(h, want) {
			t.Errorf("hint lacks %q:\n%s", want, h)
		}
	}
}

func TestHandoverHintNeverGuessesAName(t *testing.T) {
	// No registry at all: unresolved, and no complaint about a missing file.
	fakeReach(t, names.Reach{}, fs.ErrNotExist)
	h := handoverHint("alice-1111")
	if !strings.Contains(h, "hand the work to (unresolved):") || strings.Contains(h, "could not be read") {
		t.Errorf("missing registry:\n%s", h)
	}
	// An unreadable registry is said, not turned into "nobody".
	fakeReach(t, names.Reach{}, errors.New("permission denied"))
	h = handoverHint("alice-1111")
	if !strings.Contains(h, "(unresolved)") || !strings.Contains(h, "registry could not be read: permission denied") {
		t.Errorf("unreadable registry:\n%s", h)
	}
}

func TestARefusedClaimPrintsTheHandoverHint(t *testing.T) {
	sandbox(t, "alice-1111")
	fakeReach(t, names.Reach{Resolved: true, Name: "localhost-d4", Reachable: "localhost-d4"}, nil)
	if err := claim([]string{"o/r"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTSYNC_OWNER", "bob-2222")
	var err error
	out := capture(t, func() { err = claim([]string{"o/r"}) })
	if err == nil {
		t.Fatal("bob was granted a held resource")
	}
	if !strings.Contains(out, "hand the work to localhost-d4:") {
		t.Errorf("the refusal carries no hand-over hint:\n%s", out)
	}
}

func TestAWaitingClaimHintsOnceAfterTheDelay(t *testing.T) {
	t.Setenv("AGENTSYNC_HINT_AFTER", "3m")
	fakeReach(t, names.Reach{Resolved: true, Name: "localhost-d4", Reachable: "localhost-d4"}, nil)
	s, c := waiting(t, time.Unix(1000, 0))
	if _, err := s.Acquire("o/r", "alice", "busy", time.Hour); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err := waitAcquireFor(s, "o/r", "bob", "", "", time.Hour, 10*time.Minute, time.Minute,
		c.now, c.sleep, &out, nil)
	if err == nil {
		t.Fatal("the wait ended in a grant while alice holds for an hour")
	}
	said := out.String()
	if n := strings.Count(said, "hand the work to localhost-d4:"); n != 1 {
		t.Errorf("hint printed %d times, want once:\n%s", n, said)
	}
	if !strings.Contains(said, "still in line after 3m0s") {
		t.Errorf("hint not worded as a delayed one:\n%s", said)
	}

	// Under the delay nothing is printed.
	t.Setenv("AGENTSYNC_HINT_AFTER", "1h")
	out.Reset()
	s2, c2 := waiting(t, time.Unix(1000, 0))
	if _, err := s2.Acquire("o/r", "alice", "busy", time.Hour); err != nil {
		t.Fatal(err)
	}
	_, _ = waitAcquireFor(s2, "o/r", "bob", "", "", time.Hour, 5*time.Minute, time.Minute,
		c2.now, c2.sleep, &out, nil)
	if strings.Contains(out.String(), "hand the work to") {
		t.Errorf("hint printed before the delay:\n%s", out.String())
	}
}

func TestRenewalWarningNeedsAWaiterAndMoreThanK(t *testing.T) {
	l := lease.Lease{Owner: "alice", Renewals: 4}
	other := []lease.Waiter{{Owner: "bob"}}
	self := []lease.Waiter{{Owner: "alice"}}
	for _, c := range []struct {
		name string
		l    lease.Lease
		q    []lease.Waiter
		k    int
		want bool
	}{
		{"above k with a waiter", l, other, 3, true},
		{"equal to k", l, other, 4, false},
		{"below k", l, other, 9, false},
		{"nobody waits", l, nil, 3, false},
		{"only the holder waits", l, self, 3, false},
		{"holder and another", l, append(self, other...), 3, true},
	} {
		if got := renewalWarning(c.l, c.q, c.k); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestClaimsWarnsOfRenewalsPastAQueueAndRevokesNothing(t *testing.T) {
	sandbox(t, "alice-1111")
	fakeReach(t, names.Reach{Resolved: true, Name: "localhost-d4", Reachable: "localhost-d4"}, nil)
	if err := claim([]string{"o/r"}); err != nil {
		t.Fatal(err)
	}
	// Bob queues; alice keeps renewing.
	if _, err := store().Wait("o/r", "bob-2222", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var out string
	out = capture(t, func() { _ = claims(nil) })
	if strings.Contains(out, "WARNING") {
		t.Errorf("warned before any renewal:\n%s", out)
	}
	for i := 0; i < 5; i++ {
		if err := claim([]string{"o/r"}); err != nil {
			t.Fatalf("renewal %d: %v", i, err)
		}
	}
	out = capture(t, func() { _ = claims(nil) })
	for _, want := range []string{"WARNING", "renewed 5 times", "1 session(s) wait", "nothing is revoked", "hand the work to localhost-d4:"} {
		if !strings.Contains(out, want) {
			t.Errorf("claims lacks %q:\n%s", want, out)
		}
	}
	// The limit is a flag, and raising it silences the warning.
	out = capture(t, func() { _ = claims([]string{"--renewals", "9"}) })
	if strings.Contains(out, "WARNING") {
		t.Errorf("warned under the raised limit:\n%s", out)
	}
	// Never revoked: alice still holds it.
	ls, err := store().List()
	if err != nil || len(ls) != 1 || ls[0].Owner != "alice-1111" {
		t.Fatalf("%v %+v", err, ls)
	}
}
