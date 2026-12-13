//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package lease

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A lstat that answers a VALID FileInfo beside an error: dropping the guard after
// it then returns success instead of crashing on a nil, so the assertion fires
// (a nil FileInfo made the mutation sweep call these guards "caught by PANIC").
func TestARefusedLstatIsAnErrorWhateverItAlsoReturns(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "MEMORY.md")
	if err := os.WriteFile(p, []byte("- plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	real, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("lstat refused")
	old := lstat
	lstat = func(string) (os.FileInfo, error) { return real, boom }
	defer func() { lstat = old }()

	if _, err := regularInfo(p); !errors.Is(err, boom) {
		t.Errorf("regularInfo: got %v, want the lstat error", err)
	}
	if b, err := ReadRecordFile(p); err == nil {
		t.Errorf("ReadRecordFile read %q past a refused lstat", b)
	}
	if b, err := ReadIndexFile(p); err == nil {
		t.Errorf("ReadIndexFile read %q past a refused lstat", b)
	}
	if err := WriteIndexFile(p, []byte("- changed\n")); err == nil {
		t.Error("WriteIndexFile wrote past a refused lstat")
	}
	got, _ := os.ReadFile(p)
	if string(got) != "- plain\n" {
		t.Errorf("the file changed under a refusal: %q", got)
	}
}

// A take log whose lock cannot be taken is an error, not a read without the lock.
func TestTakesRefusesWhenItsLockCannotBeTaken(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A directory where the sidecar's file should be: the open of it fails.
	if err := os.Mkdir(s.takesPath()+".lock.flock", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.takesPath(), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Takes()
	if err == nil {
		t.Fatalf("Takes read %d records without the lock", len(got))
	}
}

// A store directory that cannot be listed is an error naming it, not "no queues".
func TestOtherQueuesOfAnUnlistableStoreIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	s := store(t, time.Unix(1000, 0))
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.Dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(s.Dir, 0o755)
	if _, err := os.ReadDir(s.Dir); err == nil {
		t.Skip("this file system lists a mode-0 directory")
	}
	qs, err := s.otherQueues("", "")
	if err == nil || !errors.Is(err, ErrUnread) {
		t.Fatalf("got %v, %v: an unlistable store must be ErrUnread", qs, err)
	}
	// And a store that is not there is no queues, not an error.
	gone := Store{Dir: filepath.Join(t.TempDir(), "absent"), Now: s.Now}
	if _, err := gone.otherQueues("", ""); err != nil {
		t.Errorf("a missing store is no queues, got %v", err)
	}
}
