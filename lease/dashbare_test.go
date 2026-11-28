package lease

import (
	"errors"
	"testing"
	"time"
)

// ⛔⛔ The pair the clone-directory rule could not see (#56): a lease on
// `go-gitsafe-gitsafe` and a claim on the bare `gitsafe`, in both orders. No
// qualified key exists to match against -- the lease IS the dashed spelling --
// so only the suffix test of dashedBare can catch it.
func TestTheCloneDirectoryAndTheBareNameAreOneRepository(t *testing.T) {
	for _, order := range [][2]string{
		{"go-gitsafe-gitsafe", "gitsafe"},
		{"gitsafe", "go-gitsafe-gitsafe"},
	} {
		s := store(t, time.Unix(1000, 0))
		if _, err := s.Acquire(order[0], "alice", "", time.Hour); err != nil {
			t.Fatalf("%s: %v", order[0], err)
		}
		_, err := s.Acquire(order[1], "bob", "", time.Hour)
		var held *Held
		if !errors.As(err, &held) || held.By.Owner != "alice" {
			t.Errorf("alice holds %s, bob claiming %s got %v; want a refusal naming alice",
				order[0], order[1], err)
		}
	}
}

// What the suffix rule must keep apart: names that merely share letters.
func TestTheBareSuffixRuleKeepsUnrelatedNamesApart(t *testing.T) {
	for _, tc := range []struct{ held, wanted string }{
		{"go-tex", "go-texinfo"},                 // the segment rule, unchanged
		{"go-texinfo", "info"},                   // letters, not a segment after a dash
		{"go-tex-engine", "gine"},                // the same, inside a word
		{"gitsafe", "go-gitsafe-githooks"},       // a bare name is not a worktree prefix
		{"go-gitsafe-gitsafe", "go-gitsafe-git"}, // a prefix of the tail
	} {
		s := store(t, time.Unix(1000, 0))
		if _, err := s.Acquire(tc.held, "alice", "", time.Hour); err != nil {
			t.Fatalf("%s: %v", tc.held, err)
		}
		if _, err := s.Acquire(tc.wanted, "bob", "", time.Hour); err != nil {
			t.Errorf("alice holds %s; bob claiming %s was refused: %v", tc.held, tc.wanted, err)
		}
	}
}

// The accepted over-block, pinned so nobody mistakes it for an accident: a
// worktree topic and a bare name equal to the topic cannot be told from a
// clone directory and a bare repository by string alone, and a conflict only
// sends a session to read `claims`.
func TestAWorktreeTopicEqualToABareNameIsAnAcceptedFalseConflict(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if _, err := s.Acquire("go-agentsync-agentsync-fifo", "alice", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	var held *Held
	if _, err := s.Acquire("fifo", "bob", "", time.Hour); !errors.As(err, &held) {
		t.Errorf("got %v; want the documented refusal", err)
	}
}

func TestDashedBare(t *testing.T) {
	for _, tc := range []struct {
		dashed, bare string
		want         bool
	}{
		{"go-gitsafe-gitsafe", "gitsafe", true},
		{"go-tex-engine", "engine", true},
		{"go-tex-engine", "tex-engine", true},
		{"gitsafe", "gitsafe", false},        // equal is a == b, not a spelling
		{"-gitsafe", "gitsafe", false},       // nothing before the dash
		{"go-gitsafe", "", false},            // no bare name
		{"go-texinfo", "info", false},        // letters, not a segment
		{"go/tex-engine", "engine", false},   // a path is not a clone directory
		{"go-tex-engine", "a/engine", false}, // a path is not a bare name
	} {
		if got := dashedBare(tc.dashed, tc.bare); got != tc.want {
			t.Errorf("dashedBare(%q, %q) = %v, want %v", tc.dashed, tc.bare, got, tc.want)
		}
	}
	if SameRepository("go-gitsafe-gitsafe", "gitsafe") || SameRepository("tex", "go-tex") {
		t.Error("SameRepository must not use the suffix test: it deletes state")
	}
}

// Review of #57: winning the bare name must not delete a place held for the
// organisation whose name merely ends in it.
func TestLeavingTheBareNameKeepsAPlaceForAnOrganisationEndingInIt(t *testing.T) {
	t0 := time.Unix(1000, 0)
	s, _ := clocked(t, t0)
	if _, err := s.Acquire("go-tex/other", "h", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	mustWait(t, s, "go-tex", "bob", t0.Add(time.Hour))
	mustWait(t, s, "go-agentsync-agentsync-fifo", "bob", t0.Add(time.Hour))
	if err := s.Leave("tex", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave("fifo", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Release("go-tex/other", "h"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Acquire("go-tex", "carol", "", time.Minute)
	wantQueued(t, err, "bob")
	_, err = s.Acquire("go-agentsync-agentsync-fifo", "carol", "", time.Minute)
	wantQueued(t, err, "bob")
}

// The organisation holds, its clone directory is claimed (and the other way
// round); go-tex and go-texinfo stay apart.
func TestAnOrganisationBlocksItsCloneDirectory(t *testing.T) {
	for _, order := range [][2]string{
		{"go-gitsafe", "go-gitsafe-gitsafe"},
		{"go-gitsafe-gitsafe", "go-gitsafe"},
	} {
		s := store(t, time.Unix(1000, 0))
		if _, err := s.Acquire(order[0], "alice", "", time.Hour); err != nil {
			t.Fatal(err)
		}
		var held *Held
		if _, err := s.Acquire(order[1], "bob", "", time.Hour); !errors.As(err, &held) {
			t.Errorf("alice holds %s, bob claiming %s got %v; want a refusal", order[0], order[1], err)
		}
	}
	for _, tc := range []struct {
		org, dashed string
		want        bool
	}{
		{"go-tex", "go-texinfo", false},
		{"", "-x", false},
		{"go-tex", "go-tex-", false},
		{"go/tex", "go/tex-engine", false},
		{"go-tex", "go/tex-engine", false},
	} {
		if dashedOrg(tc.org, tc.dashed) != tc.want {
			t.Errorf("dashedOrg(%q, %q) = %v, want %v", tc.org, tc.dashed, !tc.want, tc.want)
		}
	}
}

// #56: a line kept under the clone-directory spelling binds the bare name, and
// the other way round -- a bare claim cannot jump a line it does not spell.
func TestABareClaimDoesNotJumpALineKeptUnderTheDashedSpelling(t *testing.T) {
	t0 := time.Unix(1000, 0)
	s, _ := clocked(t, t0)
	mustWait(t, s, "go-gitsafe-gitsafe", "bob", t0.Add(time.Hour))
	_, err := s.Acquire("gitsafe", "carol", "", time.Minute)
	wantQueued(t, err, "bob")
	s2, _ := clocked(t, t0)
	mustWait(t, s2, "gitsafe", "bob", t0.Add(time.Hour))
	_, err = s2.Acquire("go-gitsafe-gitsafe", "carol", "", time.Minute)
	wantQueued(t, err, "bob")
}
