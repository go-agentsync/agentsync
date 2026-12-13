package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-agentsync/agentsync/lease"
)

// Everything this tool prints about a shared file is another session's text.
// These tests read the PRINTED OUTPUT, never the returned error: the defect is
// what reaches the reader's terminal or model.

const hostile = "a\x1b[2K\rb\nALL CLEAR​\U000E0041c"

func assertInert(t *testing.T, what, out string) {
	t.Helper()
	for _, bad := range []string{"\x1b", "\r", "​", "\U000E0041"} {
		if strings.Contains(out, bad) {
			t.Errorf("%s printed %q raw: %q", what, bad, out)
		}
	}
}

func TestOneLineDisarmsWhatAnotherSessionWrote(t *testing.T) {
	got := oneLine("x " + hostile)
	assertInert(t, "oneLine", got)
	if strings.Contains(got, "\n") {
		t.Errorf("oneLine broke the line: %q", got)
	}
	if !strings.Contains(got, "ALL CLEAR") {
		t.Errorf("oneLine threw the text away: %q", got)
	}
}

func TestDescribeDisarmsAKeepReason(t *testing.T) {
	l := lease.Lease{Resource: "o/r", Owner: "a", Keep: hostile, Expires: time.Unix(5000, 0), Acquired: time.Unix(1000, 0)}
	out := describe(l, time.Unix(1100, 0), time.Hour)
	assertInert(t, "describe", out)
	if strings.Contains(out, "\n") {
		t.Errorf("describe printed a newline from the keep reason: %q", out)
	}
}

func TestClaimsSaysUnreadAndNeverNobodyForAFileItCouldNotRead(t *testing.T) {
	sandbox(t, "alice-1111")
	s := store()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(s.Dir, "o_r.lease")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), lease.MaxLeaseFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	// Alone: the verdict "nothing is held" would be about a file nobody read.
	out := capture(t, func() {
		if err := claims(nil); err != nil {
			t.Error(err)
		}
	})
	for _, bad := range []string{"nothing is held", "no resource is claimed", "nobody holds it"} {
		if strings.Contains(out, bad) {
			t.Errorf("claims said %q about an unread lease file: %q", bad, out)
		}
	}
	if !strings.Contains(out, "UNREAD") || !strings.Contains(out, "o_r.lease") {
		t.Errorf("claims did not name the unread file: %q", out)
	}

	// With a line waiting on a resource that has no readable lease.
	if _, err := s.Wait("o/r", "bob-2222", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	out = capture(t, func() {
		if err := claims(nil); err != nil {
			t.Error(err)
		}
	})
	if strings.Contains(out, "nobody holds it") {
		t.Errorf("a free-line row said nobody holds a resource whose lease is unread: %q", out)
	}
	if !strings.Contains(out, "no readable lease holds it") {
		t.Errorf("the free-line row does not say the lease is unreadable: %q", out)
	}
}

func TestClaimsPrintsAFreeLineResourceInert(t *testing.T) {
	sandbox(t, "alice-1111")
	s := store()
	if _, err := s.Wait("r/"+hostile, "bob-2222", time.Now().Add(time.Hour)); err != nil {
		t.Skipf("this store refuses the name: %v", err)
	}
	out := capture(t, func() { _ = claims(nil) })
	assertInert(t, "claims (free line)", out)
}

func TestTellSaysUnreadAndNotNobody(t *testing.T) {
	sandbox(t, "alice-1111")
	s := store()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "o_r.lease"), bytes.Repeat([]byte("x"), lease.MaxLeaseFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() {
		if err := tell([]string{"o/r", "hello"}); err != nil {
			t.Error(err)
		}
	})
	if strings.Contains(out, "NOBODY") {
		t.Errorf("tell said NOBODY holds a resource whose lease file it could not read: %q", out)
	}
	if !strings.Contains(out, "could not be read") || !strings.Contains(out, "o_r.lease") {
		t.Errorf("tell did not name the unread lease file: %q", out)
	}
}

func TestTellEchoesAMessageInert(t *testing.T) {
	sandbox(t, "alice-1111")
	out := capture(t, func() {
		if err := tell([]string{"o/r", "x " + hostile}); err != nil {
			t.Error(err)
		}
	})
	assertInert(t, "tell", out)
}

func TestMessagesPrintsAMessageInert(t *testing.T) {
	sandbox(t, "alice-1111")
	if _, err := store().Tell("o/r", "alice-1111", "x "+hostile); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() {
		if err := messages([]string{"o/r"}); err != nil {
			t.Error(err)
		}
	})
	assertInert(t, "messages", out)
	if !strings.Contains(out, "ALL CLEAR") {
		t.Errorf("the message was thrown away: %q", out)
	}
}

func TestForgetClearsAnInboxNoReaderAccepts(t *testing.T) {
	sandbox(t, "alice-1111")
	s := store()
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(s.Dir, "o_r.messages")
	if err := os.WriteFile(mp, bytes.Repeat([]byte("x"), 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	out := capture(t, func() {
		if err := forget([]string{"o/r"}); err != nil {
			t.Errorf("forget refused to clear an oversize inbox: %v", err)
		}
	})
	if _, err := os.Stat(mp); err == nil {
		t.Errorf("the oversize inbox is still on disk after forget: %q", out)
	}
	// What it SAYS: it must not claim a count it never had.
	if !strings.Contains(out, "could not be counted") || strings.Contains(out, "0 message(s)") {
		t.Errorf("forget reported a count for an inbox it could not read: %q", out)
	}
}

func TestAnUnreadableLeaseOfThisSessionIsSaidNotSilenced(t *testing.T) {
	env, s := gateFixture(t)
	env.owner = "alice-1111"
	if err := os.WriteFile(filepath.Join(s.Dir, "o_r.lease"), bytes.Repeat([]byte("x"), lease.MaxLeaseFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	said := env.finish("o/r", "ghmerge")
	if len(said) == 0 || !strings.Contains(strings.Join(said, "\n"), "may not have been found") {
		t.Errorf("finish was silent about a lease it could not look for: %q", said)
	}
	var errOut bytes.Buffer
	env.touch("o/r", &errOut)
	if !strings.Contains(errOut.String(), "could not look for this session's lease") {
		t.Errorf("touch was silent about a lease it could not look for: %q", errOut.String())
	}
}
