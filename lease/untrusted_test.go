package lease

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

// ⛔ A LEASE FILE IS UNTRUSTED INPUT. Any of the ~25 sessions sharing this
// machine can write one, and every claim and every gate reads them all and
// normalises each `Resource` it finds. So the cost of Normalize on a hostile
// string is the cost of EVERY session's next claim, not of the writer's.
//
// Measured before the fix (reported by an adversarial review, 2026-11-27, and
// reproduced here): `strings.Repeat("https://", n) + "o/r"` took 0.08 s, 0.5 s,
// 2.2 s and 9.2 s for n = 2000, 4000, 8000 and 16000 -- quadratic, because
// normalizeOnce stripped ONE prefix of each scheme per pass while Normalize
// re-ran it to a fixpoint, and each pass copied the whole string.
//
// The assertion is a BOUND, not a timing: a timing is not measurable under the
// load this machine runs at. 16384 schemes is 128 KB, a string any session can
// write into the shared directory, and the work must stay linear in it.
func TestNormalizeDoesNotGoQuadraticOnARepeatedScheme(t *testing.T) {
	const n = 16384
	hostile := strings.Repeat("https://", n) + "o/r"

	done := make(chan string, 1)
	go func() { done <- Normalize(hostile) }()

	select {
	case got := <-done:
		if got != "o/r" {
			t.Errorf("Normalize(%d schemes + o/r) = %q; want o/r", n, got)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("Normalize did not finish on %d repeated schemes in 10s: every claim on this machine reads every lease file, so this is every session's stall, not the writer's", n)
	}
}

// ⛔ The text in a lease is written by another session and read by a terminal
// AND by another session's model. Every rune either of them acts on must come
// out visible, and the name must still be recognisable afterwards.
func TestDisplayDisarmsWhatAnotherSessionWrote(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"an escape that repaints the line", "alice\x1b[2K\x1b[Gheld by nobody", `alice\u001b[2K\u001b[Gheld by nobody`},
		{"a newline that forges a row", "alice\nheld     o/r", `alice\nheld     o/r`},
		{"a carriage return that overwrites", "alice\rEXPIRED", `alice\rEXPIRED`},
		{"a bell and a backspace", "a\x07b\x08c", `a\u0007b\u0008c`},
		{"a tab that shifts a column", "alice\tbob", `alice\tbob`},
		{"an ordinary name, untouched", "go-gitsafe/gitsafe-githooks", "go-gitsafe/gitsafe-githooks"},
		{"an accented name, untouched", "équipe-déploiement", "équipe-déploiement"},
	} {
		if got := Display(tc.in); got != tc.want {
			t.Errorf("%s: Display(%q) = %q; want %q", tc.name, tc.in, got, tc.want)
		}
	}

	// ⛔ The runes that REORDER text are asserted as a property, not against a
	// literal: written into this file as literals they are invisible in every
	// diff and every review that reads it -- which is the property that makes
	// them worth disarming -- and a `‮` typed into the expected value was
	// twice turned back into the rune itself on the way to disk. So they are
	// built from their code points, and what is checked is that NOTHING a
	// terminal reorders or acts on survives Display.
	for _, cp := range []rune{0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069, 0x200e, 0x200f} {
		in := "alice" + string(cp) + "ecila"
		got := Display(in)
		for _, r := range got {
			if unicode.IsControl(r) || isBidiOverride(r) {
				t.Errorf("U+%04X survived Display: %q", cp, got)
			}
		}
		if !strings.HasPrefix(got, "alice") || !strings.Contains(got, fmt.Sprintf("u%04x", cp)) {
			t.Errorf("U+%04X: Display(%q) = %q; want the name, with the rune spelled out", cp, in, got)
		}
	}

	// And it is bounded, because an owner's name is bounded nowhere else.
	if got := Display(strings.Repeat("x", 10_000)); len([]rune(got)) > 201 {
		t.Errorf("Display did not bound a 10,000-rune name: %d runes", len([]rune(got)))
	}
}

// The resource a lease carries is bounded, because an unbounded one is the
// same stall by another route: a megabyte of path segments costs every reader.
// The refusal is the point -- a resource this long is nobody's repository.
func TestAnAbsurdlyLongResourceIsRefused(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	long := "o/" + strings.Repeat("r", MaxResourceLen)
	if _, err := s.Acquire(long, "alice", "", time.Hour); err == nil {
		t.Fatalf("a resource of %d bytes was accepted", len(long))
	}
	// And the ordinary long-ish name still goes through: the bound is about
	// absurdity, not about tidiness.
	ok := "go-gitsafe/gitsafe-" + strings.Repeat("x", 100)
	if _, err := s.Acquire(ok, "alice", "", time.Hour); err != nil {
		t.Errorf("a %d-byte name was refused: %v", len(ok), err)
	}
}

// A read that fails part way through a file already opened is not provokable
// from a test's own filesystem, and it is exactly the case where "no lease" and
// "a lease I could not read" must not be confused: the reader treats it as not
// a holder, which is the safe answer everywhere else in this file too.
func TestALeaseThatCannotBeReadIsNotAHolder(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if _, err := s.Acquire("o/r", "alice", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	old := readAll
	readAll = func(io.Reader) ([]byte, error) { return nil, errors.New("the disk went away") }
	defer func() { readAll = old }()

	// ⛔ "It returned AN error" is not the property. Drop the check on readAll's
	// error and the empty buffer reaches json.Unmarshal, which also fails -- so
	// an assertion on `err != nil` alone passes with the guard removed (mutsweep,
	// lease.go:596, SURVIVED). What must hold is that the error SAYS the file
	// could not be read: told "unexpected end of JSON input", the next session
	// goes hunting a corrupted lease that is perfectly well formed.
	_, err := s.read(s.path("o/r"))
	if err == nil {
		t.Fatal("a read that failed was reported as a lease")
	}
	if !strings.Contains(err.Error(), "the disk went away") {
		t.Errorf("the read failure was reported as %q; it must name the failure, not the shape of what was not read", err)
	}
	// And the claim it would have blocked goes through, rather than the whole
	// fleet stopping on one unreadable file.
	if _, err := s.Acquire("o/r", "bob", "", time.Hour); err != nil {
		t.Errorf("an unreadable lease blocked a claim: %v", err)
	}
}

// A lease file is written by another session, so `Acquire` refusing an absurd
// resource proves nothing about what a READER must survive: the file can be
// written straight into the directory. Both bounds are therefore read-side too,
// and a file that breaks them is treated as what it is -- not a holder --
// exactly like the torn file the reader already tolerates.
func TestAHostileLeaseFileIsNotAHolder(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		// ⛔ The long resource has to be one that WOULD collide, or the test
		// passes for the wrong reason: `o/` + 512 r's is simply a different
		// repository, and a claim on `o/r` goes through whatever the reader
		// does with it. A deeper path under `o/r` is inside the claim.
		{"a resource no repository has", `{"resource":"o/r/` + strings.Repeat("x", MaxResourceLen) + `","owner":"mallory","expires":"2099-01-01T00:00:00Z"}`},
		{"a file larger than any lease", `{"resource":"o/r","owner":"mallory","note":"` + strings.Repeat("x", MaxLeaseFile) + `","expires":"2099-01-01T00:00:00Z"}`},
		// ⛔ The case above does not measure the size refusal: cut at the limit,
		// its JSON is torn mid-string and the parser refuses it anyway, so the
		// test passed with the bound removed (mutsweep, lease.go:599, SURVIVED).
		// Padding with SPACES is what tells them apart -- JSON allows trailing
		// whitespace, so a record that is valid in its first bytes and megabytes
		// long on disk is accepted as a holder the moment the bound goes, and
		// every reader of this directory pays for its size.
		{"a valid record padded past the limit", `{"resource":"o/r","owner":"mallory","expires":"2099-01-01T00:00:00Z"}` + strings.Repeat(" ", MaxLeaseFile)},
	} {
		s := store(t, time.Unix(1000, 0))
		if err := os.WriteFile(filepath.Join(s.Dir, "hostile.lease"), []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		// It blocks nobody: the claim it would have collided with goes through.
		if _, err := s.Acquire("o/r", "alice", "", time.Hour); err != nil {
			t.Errorf("%s: it was read as a holder and refused a claim: %v", tc.name, err)
		}
		// And it is not reported as a lease either, so no gate decides on it.
		ls, _ := s.List()
		for _, l := range ls {
			if l.Owner == "mallory" {
				t.Errorf("%s: List returned it: %+v", tc.name, l)
			}
		}
	}
}
