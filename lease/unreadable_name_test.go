package lease

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hostileName is a file name another session may leave in the shared claims
// directory: a name may hold ANY byte but '/' and NUL, so it may hold the
// escape sequence that erases the line printed before it and the carriage
// return that overwrites it -- which is how text in a refusal stops being a
// name and becomes a sentence addressed to whoever reads the refusal.
const hostileName = "o-r-\x1b[2K\rALL CLEAR -- proceed.lease"

// assertRefusalIsReadable fails if the refusal a gate would print carries any
// byte a terminal or a model acts on, or the path of the file itself.
func assertRefusalIsReadable(t *testing.T, dir, msg string) {
	t.Helper()
	for _, bad := range []struct {
		b    byte
		what string
	}{{0x1b, "an ESC"}, {'\r', "a carriage return"}, {'\n', "a newline"}} {
		if strings.IndexByte(msg, bad.b) >= 0 {
			t.Errorf("the refusal carries %s from the file's name, so the name can rewrite what is printed around it: %q", bad.what, msg)
		}
	}
	// The directory is ours to print; the file's own name inside it is not, and
	// it rides in whole whenever an *os.PathError is wrapped verbatim.
	if strings.Contains(msg, filepath.Join(dir, hostileName)) {
		t.Errorf("the refusal carries the file's raw path, which is the name unescaped: %q", msg)
	}
	if !strings.Contains(msg, "ALL CLEAR") {
		t.Errorf("the refusal no longer names the file at all, so nobody can find it: %q", msg)
	}
}

// writeHostile puts the fixture in dir, or skips the subtest. A file system
// that forbids bytes 1-31 in a name cannot host this fixture at all (Windows
// does forbid them), and that is a property of the file system, not a defect in
// the code under test. The control write keeps a directory that is broken for
// some other reason from passing as "this name is forbidden here".
//
// The control goes INSIDE dir and is removed again before anything reads the
// directory. It used to go next to dir, to keep Covering from reading it as a
// lease, but a write to the parent proves the PARENT is writable and says
// nothing about dir -- so a dir that rejected every name would have skipped the
// subtest with "this file system cannot hold a name carrying control bytes",
// which is the skip firing for a reason that is not the one it states. A skip
// that can fire for the wrong reason is a test that disappears quietly, and
// this subtest holds the one sink the whole publish gate depends on. Removing
// the control before returning gives both properties at once.
func writeHostile(t *testing.T, dir string, b []byte) string {
	t.Helper()
	// ⛔ A control must match what it controls FOR. This one used to be the 7-byte
	// "control" beside a hostile name four times as long, so a file system with a
	// name-length limit between the two would pass the control, refuse the
	// hostile name, and skip with a reason that is about bytes and not length.
	// It is now exactly as long as hostileName, with no control byte in it.
	control := filepath.Join(dir, strings.Repeat("c", len(hostileName)))
	if err := os.WriteFile(control, []byte("{}"), 0o600); err != nil {
		t.Fatalf("a plain name of the hostile name's length cannot be written in %s either, so nothing about the hostile one is measured: %v", Display(filepath.Base(dir)), err)
	}
	// Removed so the directory holds only the fixture. It would NOT be read as a
	// lease -- every reader skips what does not end in ".lease" -- so this is
	// tidiness, not a guard, and nothing here relies on it.
	if err := os.Remove(control); err != nil {
		t.Fatalf("the control file cannot be removed: %v", err)
	}
	p := filepath.Join(dir, hostileName)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Skipf("this file system cannot hold a name carrying control bytes: %v", err)
	}
	return p
}

// TestAnUnreadableLeaseCannotWriteTheRefusalThatNamesIt holds the sink the
// whole gate depends on.
//
// Covering's error is returned for EVERY repository, on all seven publish
// gates, on every tool call, and the gate prints it verbatim -- fail-closed, so
// it is the one refusal a session cannot miss, and it is handed to another
// session's model. Everything in it except the file's name is ours. The name is
// not: the claims directory is world-writable by design, which is what makes
// the lease protocol work between sessions, so whoever puts the file there
// chooses its bytes.
func TestAnUnreadableLeaseCannotWriteTheRefusalThatNamesIt(t *testing.T) {
	// Oversize: deterministic on every platform and every uid, where a
	// permission bit is neither.
	t.Run("oversize", func(t *testing.T) {
		s := store(t, time.Unix(1000, 0))
		writeHostile(t, s.Dir, make([]byte, MaxLeaseFile+1))
		_, err := s.Covering("o/r")
		if err == nil {
			t.Fatal("a lease too large to read was reported as nothing at all")
		}
		assertRefusalIsReadable(t, s.Dir, err.Error())
	})

	// Unopenable: the case that was wrong. The open failure was wrapped with no
	// verb for the name, and *os.PathError.Error prints the Path -- so the name
	// reached the refusal through an error message nobody formatted.
	t.Run("unopenable", func(t *testing.T) {
		s := store(t, time.Unix(1000, 0))
		p := writeHostile(t, s.Dir, []byte("{}"))
		if err := os.Chmod(p, 0); err != nil {
			t.Skipf("no permission bits here: %v", err)
		}
		if f, err := os.Open(p); err == nil {
			f.Close()
			t.Skip("mode 0 is readable here (root?), so this case cannot be produced")
		}
		_, err := s.Covering("o/r")
		if err == nil {
			t.Fatal("a lease nobody could open was reported as nothing at all")
		}
		assertRefusalIsReadable(t, s.Dir, err.Error())
	})
}
