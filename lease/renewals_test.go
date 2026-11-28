package lease

import (
	"os"
	"testing"
	"time"
)

// A holder that renews while someone waits is counted; one that renews with an
// empty line starts again from zero; a new holder starts from zero.
func TestRenewalsCountOnlyRenewalsMadeWhileSomeoneWaits(t *testing.T) {
	t0 := time.Unix(1000, 0)
	s, now := clocked(t, t0)
	l, err := s.Acquire("o/r", "alice", "renew", time.Hour)
	if err != nil || l.Renewals != 0 {
		t.Fatalf("%v %+v", err, l)
	}
	// Renewed with nobody waiting: not counted.
	*now = t0.Add(time.Minute)
	if l, err = s.Acquire("o/r", "alice", "renew", time.Hour); err != nil || l.Renewals != 0 {
		t.Fatalf("an empty line counted a renewal: %v %+v", err, l)
	}
	mustWait(t, s, "o/r", "bob", t0.Add(time.Hour))
	for want := 1; want <= 3; want++ {
		*now = now.Add(time.Minute)
		if l, err = s.Acquire("o/r", "alice", "renew", time.Hour); err != nil || l.Renewals != want {
			t.Fatalf("renewal %d: %v %+v", want, err, l)
		}
	}
	// The count is stored, so a reader (`claims`) sees it.
	ls, err := s.List()
	if err != nil || len(ls) != 1 || ls[0].Renewals != 3 {
		t.Fatalf("%v %+v", err, ls)
	}
	// An activity touch keeps it.
	if ok, err := s.Touch("o/r", "alice"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ls, _ = s.List(); ls[0].Renewals != 3 {
		t.Errorf("a touch erased the count: %+v", ls[0])
	}
	// The holder's own place in the line is nobody waiting for it.
	if err := s.Leave("o/r", "bob"); err != nil {
		t.Fatal(err)
	}
	mustWait(t, s, "o/r", "alice", t0.Add(time.Hour))
	*now = now.Add(time.Minute)
	if l, err = s.Acquire("o/r", "alice", "renew", time.Hour); err != nil || l.Renewals != 0 {
		t.Fatalf("its own place counted: %v %+v", err, l)
	}
	// Another holder after expiry starts from zero.
	*now = now.Add(2 * time.Hour)
	if l, err = s.Acquire("o/r", "carol", "", time.Hour); err != nil || l.Renewals != 0 {
		t.Fatalf("%v %+v", err, l)
	}
}

// A line that cannot be read leaves the count where it was: no guess either way.
func TestRenewalsKeepTheCountWhenTheLineCannotBeRead(t *testing.T) {
	s, _ := clocked(t, time.Unix(1000, 0))
	if err := os.Mkdir(s.queuePath("o/r"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := s.renewalsAfter(Lease{Renewals: 4}, "o/r", "alice"); got != 4 {
		t.Errorf("an unreadable line changed the count to %d", got)
	}
}
