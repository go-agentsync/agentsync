package lease

import (
	"testing"
	"time"
)

// ⛔ Issue #55: a waiter for an organisation was overtaken for ever by claims on
// its free repositories, because some repository of a busy organisation was
// always leased. After OrgWaitGrace it stops being overtaken.

func orgWaitSetup(t *testing.T) (Store, *time.Time, time.Time) {
	t.Helper()
	t0 := time.Unix(1_000_000, 0)
	s, now := clocked(t, t0)
	if _, err := s.Acquire("go-x/b", "holder-b", "", 45*time.Minute); err != nil {
		t.Fatal(err)
	}
	mustWait(t, s, "go-x", "orgwaiter", t0.Add(24*time.Hour))
	return s, now, t0
}

// (a) A stream of overlapping repository claims, each starting before the
// previous one ends, starves the waiter before the fix. Past the grace the
// stream is refused, the leases drain, and the waiter gets the organisation.
func TestAnOrganisationWaiterGetsInOnceTheGraceIsPast(t *testing.T) {
	s, now, t0 := orgWaitSetup(t)
	// Overlapping short claims on free repositories, before the grace.
	if _, err := s.Acquire("go-x/a", "c1", "", 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(OrgWaitGrace + time.Second)
	// The stream continues: c2 asks while c1 still holds go-x/a.
	_, err := s.Acquire("go-x/c", "c2", "", 5*time.Minute)
	wantQueued(t, err, "orgwaiter")
	// Existing leases are untouched and drain.
	if _, err := s.Acquire("go-x/a", "c1", "", 5*time.Minute); err != nil {
		t.Fatalf("c1 extending its own live lease: %v", err)
	}
	if _, err := s.Release("go-x/a", "c1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Release("go-x/b", "holder-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire("go-x", "orgwaiter", "", time.Minute); err != nil {
		t.Fatalf("the organisation waiter did not get in: %v", err)
	}
}

// (b) Before the grace, repository claims still interleave.
func TestRepositoryClaimsBeforeTheGraceStillSucceed(t *testing.T) {
	s, now, t0 := orgWaitSetup(t)
	*now = t0.Add(OrgWaitGrace)
	if _, err := s.Acquire("go-x/a", "c1", "", time.Minute); err != nil {
		t.Fatalf("at exactly the grace: %v", err)
	}
}

// (c) A waiter that died (its place lapsed) stops blocking.
func TestADeadOrganisationWaiterStopsBlocking(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	s, now := clocked(t, t0)
	if _, err := s.Acquire("go-x/b", "holder-b", "", 45*time.Minute); err != nil {
		t.Fatal(err)
	}
	mustWait(t, s, "go-x", "orgwaiter", t0.Add(10*time.Minute))
	*now = t0.Add(5 * time.Minute)
	_, err := s.Acquire("go-x/a", "c1", "", time.Minute)
	wantQueued(t, err, "orgwaiter")
	*now = t0.Add(10*time.Minute + time.Second) // no heartbeat since: lapsed
	if _, err := s.Acquire("go-x/a", "c1", "", time.Minute); err != nil {
		t.Fatalf("a lapsed waiter still blocks: %v", err)
	}
}

// (d) The block ends at the cap: a waiter that cannot get in does not freeze
// the organisation for ever.
func TestTheCapEndsTheBlock(t *testing.T) {
	s, now, t0 := orgWaitSetup(t)
	// Keep the holder's lease alive past the cap by renewing it while live.
	*now = t0.Add(30 * time.Minute)
	if _, err := s.Acquire("go-x/b", "holder-b", "", 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(OrgWaitGrace + OrgWaitCap)
	_, err := s.Acquire("go-x/a", "c1", "", time.Minute)
	wantQueued(t, err, "orgwaiter") // still inside the window
	*now = t0.Add(OrgWaitGrace + OrgWaitCap + time.Second)
	if _, err := s.Acquire("go-x/a", "c1", "", time.Minute); err != nil {
		t.Fatalf("past the cap the organisation is still frozen: %v", err)
	}
}

// Only a waiter for what ENCLOSES the claim can hold it back: one waiting for the
// very same repository, blocked by the caller's own lease under another spelling,
// is not an organisation waiter however old its place is (review of #53, round 3).
func TestOnlyAnEnclosingWaiterBlocksAfterTheGrace(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	s, now := clocked(t, t0)
	if _, err := s.Acquire("gitsafe", "carol", "", 45*time.Minute); err != nil {
		t.Fatal(err)
	}
	mustWait(t, s, "go-gitsafe/gitsafe", "bob", t0.Add(24*time.Hour))
	*now = t0.Add(10 * time.Minute)
	if _, err := s.Acquire("go-gitsafe/gitsafe", "carol", "", time.Minute); err != nil {
		t.Fatalf("a same-repository waiter held back its blocker: %v", err)
	}
}
