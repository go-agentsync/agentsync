package lease

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// idleTake sets the scene of a take-over: alice holds o/r and has been idle
// for longer than the limit, so bob's claim is a take.
func idleTake(t *testing.T) (Store, *time.Time) {
	t.Helper()
	now := time.Unix(100000, 0)
	s := idleStore(t, &now)
	if _, err := s.Acquire("o/r", "alice", "waiting", 45*time.Minute); err != nil {
		t.Fatal(err)
	}
	now = now.Add(idleAfter + time.Minute)
	return s, &now
}

func fullLog(marker string) []byte {
	b := append([]byte(`{"resource":"`+marker+`"}`), '\n')
	return append(b, bytes.Repeat([]byte("\n"), maxTakesFile-len(b))...)
}

// A take-over the log cannot record is REFUSED, before the lease moves: it used
// to succeed and leave no trace -- the holder never told, nobody able to read
// that it happened. Each case below was measured as Takes() = 0 / an unchanged
// log with the lease gone to bob.
func TestATakeOverThatCannotBeRecordedIsRefusedAndTheLeaseStaysPut(t *testing.T) {
	refusedWith := func(t *testing.T, s Store, now *time.Time, want string) {
		t.Helper()
		_, err := s.Acquire("o/r", "bob", "", 45*time.Minute)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want a refusal naming %q", err, want)
		}
		if isHeld(err) {
			t.Fatalf("the refusal is reported as an ordinary held lease: %v", err)
		}
		l, rerr := s.read(s.path("o/r"))
		if rerr != nil || l.Owner != "alice" {
			t.Errorf("the lease moved although the take was refused: %+v, %v", l, rerr)
		}
		if ts, terr := s.Takes(); terr == nil && len(ts) != 0 {
			t.Errorf("a take was recorded for a refused take-over: %v, %v", ts, terr)
		}
	}

	t.Run("a directory at the log's lock", func(t *testing.T) {
		s, now := idleTake(t)
		if err := os.Mkdir(s.takesPath()+".lock.flock", 0o755); err != nil {
			t.Fatal(err)
		}
		refusedWith(t, s, now, "could not be recorded")
	})
	t.Run("a lock held by someone else", func(t *testing.T) {
		s, now := idleTake(t)
		shortLocks(t)
		unlock, err := s.lock(s.takesPath())
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		refusedWith(t, s, now, "could not be recorded")
		if n := fileSize(t, s.takesPath()); n != -1 {
			t.Errorf("takes.log has %d bytes behind a held lock", n)
		}
	})
	t.Run("a directory at takes.log.1 under a full log", func(t *testing.T) {
		s, now := idleTake(t)
		full := fullLog("MARKER-FULL")
		if err := os.WriteFile(s.takesPath(), full, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(s.takesPath()+".1", 0o755); err != nil {
			t.Fatal(err)
		}
		refusedWith(t, s, now, "takes.log.1")
		if got, err := os.ReadFile(s.takesPath()); err != nil || !bytes.Equal(got, full) {
			t.Errorf("the full log changed: %d bytes, %v", len(got), err)
		}
	})
	t.Run("a log that cannot be moved aside", func(t *testing.T) {
		s, now := idleTake(t)
		full := fullLog("MARKER-FULL")
		if err := os.WriteFile(s.takesPath(), full, 0o600); err != nil {
			t.Fatal(err)
		}
		s.rename = func(string, string) error { return errors.New("rename refused") }
		_, err := s.Acquire("o/r", "bob", "", 45*time.Minute)
		if err == nil || !strings.Contains(err.Error(), "could not be moved aside") {
			t.Fatalf("got %v, want the rotation failure", err)
		}
		if got, rerr := os.ReadFile(s.takesPath()); rerr != nil || !bytes.Equal(got, full) {
			t.Errorf("the log changed although the rotation failed: %d bytes, %v", len(got), rerr)
		}
		_ = now
	})
	t.Run("a log that cannot be opened", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root opens anything")
		}
		s, _ := idleTake(t)
		if err := os.WriteFile(s.takesPath(), nil, 0o000); err != nil {
			t.Fatal(err)
		}
		_, err := s.Acquire("o/r", "bob", "", 45*time.Minute)
		if err == nil || !strings.Contains(err.Error(), "cannot be written") {
			t.Fatalf("got %v, want the open failure named", err)
		}
		// The lease did move (the log failed after it); the claim is re-entrant, so
		// the message says what to do, and the take is recorded once the log is back.
		if err := os.Chmod(s.takesPath(), 0o600); err != nil {
			t.Fatal(err)
		}
		if l, rerr := s.read(s.path("o/r")); rerr != nil || l.Owner != "bob" {
			t.Errorf("the lease is not bob's after the post-take failure: %+v, %v", l, rerr)
		}
	})
}

// An inbox that cannot be locked loses the NOTICE, not the take: the record is
// written and says so (Unnotified) -- it used to vanish with the notice.
func TestATakeWhoseNoticeCannotBeLeftIsRecordedAsUnnotified(t *testing.T) {
	s, _ := idleTake(t)
	if err := os.Mkdir(s.messagesPath("o/r")+".lock.flock", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire("o/r", "bob", "", 45*time.Minute); err != nil {
		t.Fatalf("a notice that cannot be left must not refuse the take: %v", err)
	}
	ts, err := s.Takes()
	if err != nil || len(ts) != 1 || ts[0].Unnotified == "" {
		t.Fatalf("the take must be recorded with the reason it was not announced: %+v, %v", ts, err)
	}
	if n := fileSize(t, s.messagesPath("o/r")); n != -1 {
		t.Errorf("the inbox has %d bytes behind a lock it could not take", n)
	}
}

// Only the last TWO logs exist: the second rotation replaces takes.log.1, so
// the oldest records are gone. The README says so; this holds it.
func TestTheSecondRotationDiscardsTheOldestLog(t *testing.T) {
	at := time.Unix(1000, 0)
	s := store(t, at)
	prev := Lease{Resource: "o/r", Owner: "a"}

	if err := os.WriteFile(s.takesPath(), fullLog("MARKER-ONE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.recordTake(prev, "b", at); err != nil { // first rotation: ONE moves to .1
		t.Fatal(err)
	}
	if !has(t, s, "MARKER-ONE") {
		t.Fatal("after the first rotation MARKER-ONE must still be readable")
	}

	f, err := os.OpenFile(s.takesPath(), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	cur := fileSize(t, s.takesPath())
	line := []byte(`{"resource":"MARKER-TWO"}` + "\n")
	pad := append(line, bytes.Repeat([]byte("\n"), int(maxTakesFile-cur)-len(line))...)
	if _, err := f.Write(pad); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := s.recordTake(prev, "c", at); err != nil { // second rotation: TWO moves to .1, ONE is replaced
		t.Fatal(err)
	}
	if has(t, s, "MARKER-ONE") {
		t.Error("MARKER-ONE survived the second rotation: the log is not bounded to two files")
	}
	if !has(t, s, "MARKER-TWO") {
		t.Error("MARKER-TWO, in the log the second rotation moved aside, was lost")
	}
	ts, _ := s.Takes()
	if last := ts[len(ts)-1]; last.To != "c" {
		t.Errorf("the newest record is not last: %+v", last)
	}
}

func has(t *testing.T, s Store, resource string) bool {
	t.Helper()
	ts, err := s.Takes()
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range ts {
		if x.Resource == resource {
			return true
		}
	}
	return false
}
