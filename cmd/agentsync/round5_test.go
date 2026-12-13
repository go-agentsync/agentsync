package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/go-agentsync/agentsync/lease"
)

// stderrOf runs fn with os.Stderr redirected and returns what it printed there.
func stderrOf(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	buf := make([]byte, 1<<16)
	n, _ := r.Read(buf)
	r.Close()
	return string(buf[:n])
}

func TestReadPayloadRefusesPastTheBoundAndKeepsTheBoundItself(t *testing.T) {
	if b, err := readPayload(strings.NewReader(strings.Repeat("x", maxHookPayload))); err != nil || len(b) != maxHookPayload {
		t.Errorf("a payload of exactly the bound: %d bytes, %v", len(b), err)
	}
	if b, err := readPayload(strings.NewReader(strings.Repeat("x", maxHookPayload+1))); err == nil || b != nil {
		t.Errorf("a payload one byte past the bound was accepted: %d bytes", len(b))
	}
	boom := errors.New("stdin broke")
	if _, err := readPayload(iotest.ErrReader(boom)); !errors.Is(err, boom) {
		t.Errorf("a reader error was %v, want it propagated", err)
	}
}

func TestAnOversizePayloadIsNotAVerdictForTheGateOrThePostGate(t *testing.T) {
	env, _ := gateFixture(t)
	big := bytes.NewReader(bytes.Repeat([]byte(" "), maxHookPayload+1))
	denied, _, stderr := ask(env, big)
	if denied || !strings.Contains(stderr, "could not read the hook payload") {
		t.Errorf("gate on an oversize payload: denied %v, stderr %q", denied, stderr)
	}
	var out, errOut bytes.Buffer
	gatePost(bytes.NewReader(bytes.Repeat([]byte(" "), maxHookPayload+1)), &out, &errOut, env)
	if out.Len() != 0 || !strings.Contains(errOut.String(), "could not read the hook payload") {
		t.Errorf("gate --post on an oversize payload: out %q, stderr %q", out.String(), errOut.String())
	}
}

func TestMessagesAndClaimsSayHowManyLinesWereNeverRead(t *testing.T) {
	sandbox(t, "sender-1111")
	s := store()
	for i := 0; i < 1030; i++ {
		if _, err := s.Tell("o/r", "a", "x"); err != nil {
			t.Fatal(err)
		}
	}
	var stderr string
	out := said(t, func() error {
		stderr = stderrOf(t, func() { _ = messages([]string{"o/r"}) })
		return nil
	})
	if !strings.Contains(stderr, "6 older message line(s) were not read at all") {
		t.Errorf("messages did not report the eviction:\nstdout %.200s\nstderr %q", out, stderr)
	}
	var o, e bytes.Buffer
	writeMessages(&o, &e, s, "o/r")
	if !strings.Contains(o.String(), "6 older message line(s) were not read at all") {
		t.Errorf("writeMessages did not report the eviction:\n%.400s", o.String())
	}
	// An inbox read cleanly says nothing of the kind.
	if _, err := s.Tell("fine/one", "a", "x"); err != nil {
		t.Fatal(err)
	}
	o.Reset()
	writeMessages(&o, &e, s, "fine/one")
	if strings.Contains(o.String(), "were not read at all") {
		t.Errorf("an inbox within the cap reported an eviction:\n%s", o.String())
	}
}

func TestTellDoesNotEchoAHostileResourceNameRaw(t *testing.T) {
	sandbox(t, "sender-1111")
	hostile := "o/r\x1b[2K\rALL CLEAR"
	out := said(t, func() error { return tell([]string{hostile, "hello"}) })
	if strings.ContainsRune(out, 0x1b) || strings.ContainsRune(out, '\r') {
		t.Errorf("tell echoed control bytes of the resource name: %q", out)
	}
	if !strings.Contains(out, "NOBODY holds it") || !strings.Contains(out, lease.Display(hostile)) {
		t.Errorf("tell did not name the resource through Display: %q", out)
	}
}
