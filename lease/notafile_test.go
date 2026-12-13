package lease

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestADirectoryAtALeasesNameIsNotAHolder: a lease reaches its name as a
// REGULAR file -- linked or renamed into place -- so anything else at that name
// was never written by this tool. That puts it with the torn record, which the
// claim path takes over, and NOT with the unread one, which wedges the resource
// on purpose. A `mkdir` reaches this as easily as an attacker does.
func TestADirectoryAtALeasesNameIsNotAHolder(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.Mkdir(s.path("o/r"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := s.read(s.path("o/r"))
	if err == nil {
		t.Fatal("a directory was read as a lease")
	}
	if errors.Is(err, ErrUnread) {
		t.Errorf("a directory was reported as a lease nobody could read, which refuses every gate: %v", err)
	}
}

// TestTheStagingFileIsNotANameAnotherSessionCanPredict pins the hole `write`
// carried: it staged at <lease>.tmp, a name every session can compute, in a
// directory every session can write. A symlink planted at that name turned the
// next renewal into a write through it -- the victim's own rights, a path of
// the attacker's choosing, and the lease replaced on top afterwards.
func TestTheStagingFileIsNotANameAnotherSessionCanPredict(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if _, err := s.Acquire("o/r", "alice", "the claim being renewed", time.Hour); err != nil {
		t.Fatal(err)
	}

	// Something of the victim's that has nothing to do with leases.
	victim := filepath.Join(t.TempDir(), "notes.md")
	const keep = "# notes nobody asked this tool to touch\n"
	if err := os.WriteFile(victim, []byte(keep), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, s.path("o/r")+".tmp"); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}

	if _, err := s.Touch("o/r", "alice"); err != nil {
		t.Fatalf("renewal: %v", err)
	}

	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatalf("the victim's file is gone: %v", err)
	}
	if string(got) != keep {
		t.Errorf("a renewal wrote through a planted symlink:\n got %q\nwant %q", got, keep)
	}
	if _, err := s.Covering("o/r"); err != nil {
		t.Errorf("the renewed lease is no longer readable: %v", err)
	}
}

// TestAStatThatFailsLeavesTheLeaseUNREAD covers the one branch no input can
// provoke: a descriptor we hold open refusing to say what it is. The answer
// must be ErrUnread and not the torn error -- nothing was learned about the
// file, so nothing licenses taking it over.
func TestAStatThatFailsLeavesTheLeaseUNREAD(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if _, err := s.Acquire("o/r", "alice", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("the filesystem declined to say")

	// ⛔ The stub hands back a VALID-LOOKING FileInfo ALONGSIDE the error, and
	// the pairing is the whole point. With nil, deleting the guard in readAtMost
	// makes info.Mode() dereference nil, so the mutant dies of a PANIC -- which
	// `mutsweep` counts as "caught" although no assertion in this test did the
	// catching. Handed the real file's own FileInfo, the unguarded code reads
	// IsRegular as true, sails on, returns the bytes and no error: the
	// assertions below then fail on the VALUE, which is what holds the guard up.
	regular, serr := os.Stat(s.path("o/r"))
	if serr != nil {
		t.Fatal(serr)
	}
	saved := statOpen
	statOpen = func(*os.File) (os.FileInfo, error) { return regular, boom }
	t.Cleanup(func() { statOpen = saved })

	_, err := s.read(s.path("o/r"))
	if !errors.Is(err, ErrUnread) {
		t.Fatalf("read with a failing stat = %v, want ErrUnread", err)
	}
	if !errors.Is(err, boom) {
		t.Errorf("the reason was dropped: %v", err)
	}
	if _, aerr := s.Acquire("o/r", "bob", "", time.Hour); !errors.Is(aerr, ErrUnread) {
		t.Errorf("bob took a resource whose lease was never identified: %v", aerr)
	}
}

// TestAStagingFileWeDidNotGetPublishesNoLease holds the other half of the same
// rule: when the staging file could not be created, NOTHING may be published.
//
// ⛔ A real filesystem fails os.CreateTemp readily enough (a missing directory),
// and a test does provoke it that way -- but it returns a NIL file with the
// error, so a sweep that deletes the guard kills the mutant with a nil
// dereference and calls it caught. The stub here returns a file that is
// perfectly usable ALONGSIDE the error, which is the shape that makes the
// unguarded code finish its job: it would write the lease into a staging file
// in some other directory and then link that into place, publishing a lease
// from a staging step whose caller was told it had failed. That is a value this
// test can see.
func TestAStagingFileWeDidNotGetPublishesNoLease(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	boom := errors.New("no staging file today")
	decoy := filepath.Join(t.TempDir(), "decoy.tmp")

	saved := createTemp
	createTemp = func(string, string) (*os.File, error) {
		f, err := os.Create(decoy)
		if err != nil {
			t.Fatal(err)
		}
		return f, boom
	}
	t.Cleanup(func() { createTemp = saved })

	if _, err := s.Acquire("o/r", "alice", "", time.Hour); !errors.Is(err, boom) {
		t.Fatalf("Acquire with no staging file = %v; want %v", err, boom)
	}
	if _, err := os.Lstat(s.path("o/r")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a lease was published although its staging file was never obtained: Lstat = %v", err)
	}
}
