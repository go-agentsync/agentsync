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
// "a lease I could not read" must not be confused.
//
// ⛔ THIS TEST USED TO ASSERT THE OPPOSITE OF WHAT IT ASSERTS NOW, and that is
// why the defect it covers shipped. Its last lines read:
//
//	// And the claim it would have blocked goes through, rather than the whole
//	// fleet stopping on one unreadable file.
//	if _, err := s.Acquire("o/r", "bob", "", time.Hour); err != nil {
//		t.Errorf("an unreadable lease blocked a claim: %v", err)
//	}
//
// -- a green assertion that alice's live lease is handed to bob the moment her
// file cannot be read. The reasoning behind it is not silly ("one bad file must
// not stop the fleet"), which is exactly how it survived a review and a mutation
// sweep: the sweep asks whether removing a guard breaks a test, and here the
// test WANTED the guard gone. A test is an assertion about what is right, and a
// wrong one makes every tool below it wrong in the same direction.
//
// What is right is the distinction the file now draws: a record we READ and did
// not understand is torn, and torn files are replaced; a file we never read is
// ErrUnread, and its resource is not ours to give away.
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
	if !errors.Is(err, ErrUnread) {
		t.Errorf("a read that failed is not in ErrUnread: %v", err)
	}
	// And alice keeps her lease: bob is refused, and told what to do about it.
	_, aerr := s.Acquire("o/r", "bob", "", time.Hour)
	if aerr == nil {
		t.Fatal("bob took a resource over a file this tool never read")
	}
	if !strings.Contains(aerr.Error(), "remove it by hand") {
		t.Errorf("the refusal was %q; it must say what a human has to do, because nothing else will clear it", aerr)
	}
	// ⛔ And the file is still there. Removing it and THEN refusing would be the
	// same loss with a better error message: the next call finds nothing and
	// takes the resource.
	if _, serr := os.Stat(s.path("o/r")); serr != nil {
		t.Errorf("alice's lease was removed on the way to the refusal: %v", serr)
	}
}

// A lease file is written by another session, so `Acquire` refusing an absurd
// resource proves nothing about what a READER must survive: the file can be
// written straight into the directory. Both bounds are therefore read-side too.
//
// What happens to the file then is the whole question, and the answer is not
// one answer. A record this tool READ and did not understand is torn: nothing
// whole was ever written there, so it holds nothing and the claim it would have
// collided with goes through. That is this test. The file it never read is the
// next one, and it gets the opposite answer.
func TestATornLeaseFileIsNotAHolder(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"nothing at all", ""},
		{"a fragment of JSON", `{"resource":"o/r","own`},
		{"JSON that is not a lease", `[1,2,3]`},
		{"a record with no owner", `{"resource":"o/r","expires":"2099-01-01T00:00:00Z"}`},
	} {
		s := store(t, time.Unix(1000, 0))
		if err := os.WriteFile(filepath.Join(s.Dir, "hostile.lease"), []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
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

// ⛔ AND THE FILE THIS TOOL DECLINED TO READ STOPS THE CLAIM. This test asserted
// the reverse until the fix -- "it blocks nobody", in the same table as the torn
// files above -- and the CHANGELOG and README said so in those words.
//
// The reasoning was that a hostile file must not be able to wedge the fleet.
// Its cost is the other way round: `hostile.lease` here may be a complete, live
// claim on `o` or on `o/r` itself, written by a session whose --note was long,
// and walking past it hands a held resource to the next caller with nothing
// logged and nobody told. A wedge is loud, names the file, and one `rm` ends it.
//
// The cases below are the spellings of "not read": a record whose resource is
// past the bound (it PARSED -- something wrote a whole lease there), a record
// whose note is past the FILE bound, and a record valid in its first bytes and
// padded past that bound. The last one is the only one that measures the bound
// rather than something downstream of it: padding is SPACES, which JSON allows,
// so a record megabytes long on disk is a holder the moment the bound goes.
// ⛔ The note case is NOT that measurement, which is why it is not alone here:
// drop the bound and the parser refuses it anyway, its string cut mid-escape
// (mutsweep, lease.go:599, SURVIVED when this test held that case only).
func TestALeaseFileThisToolDidNotReadStopsTheClaim(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		// The long resource has to be one that WOULD collide, or the test passes
		// for the wrong reason: `o/` + 512 r's is simply a different repository.
		// A deeper path under `o/r` is inside the claim.
		{"a resource no repository has", `{"resource":"o/r/` + strings.Repeat("x", MaxResourceLen) + `","owner":"mallory","expires":"2099-01-01T00:00:00Z"}`},
		{"a note larger than any lease file", `{"resource":"o/r","owner":"mallory","note":"` + strings.Repeat("x", MaxLeaseFile) + `","expires":"2099-01-01T00:00:00Z"}`},
		{"a valid record padded past the limit", `{"resource":"o/r","owner":"mallory","expires":"2099-01-01T00:00:00Z"}` + strings.Repeat(" ", MaxLeaseFile)},
	} {
		s := store(t, time.Unix(1000, 0))
		p := filepath.Join(s.Dir, "hostile.lease")
		if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := s.Acquire("o/r", "alice", "", time.Hour)
		if err == nil {
			t.Fatalf("%s: the claim went through over a file this tool never read", tc.name)
		}
		if !errors.Is(err, ErrUnread) {
			t.Errorf("%s: the refusal is not in ErrUnread: %v", tc.name, err)
		}
		if !strings.Contains(err.Error(), "remove it by hand") {
			t.Errorf("%s: the refusal was %q; nothing clears this but a human, so it has to say so", tc.name, err)
		}
		// It is still not a lease: a gate that lists them sees nothing to decide
		// on, which is why the gate has its own refusal (see cmd/agentsync).
		ls, _ := s.List()
		for _, l := range ls {
			if l.Owner == "mallory" {
				t.Errorf("%s: List returned it: %+v", tc.name, l)
			}
		}
	}
}

// The note is bounded where it is WRITTEN, and that is the whole lesson of the
// first version of this change: it bounded the file on the way in and on the way
// out, bounded only `resource` on the way to disk, and so let `agentsync claim
// o/r --note "<70 KiB>"` write a lease the tool could no longer read back. At
// that point the holder's own file was ErrUnread to every session including its
// own -- and before takeOver learned to refuse those, the next session simply
// took the resource.
func TestANoteTooLongForTheFileIsRefused(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	long := strings.Repeat("x", MaxNoteLen+1)
	if _, err := s.Acquire("o/r", "alice", long, time.Hour); err == nil {
		t.Fatalf("a note of %d bytes was accepted", len(long))
	}
	if _, err := s.AcquireKeep("o/r", "alice", "", long, time.Hour); err == nil {
		t.Fatalf("a keep reason of %d bytes was accepted", len(long))
	}
	// ⛔ Refused BEFORE anything is written: a refusal that leaves a file behind
	// is the defect in another spelling.
	if _, err := os.Stat(s.path("o/r")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused claim left a file behind: %v", err)
	}
	// And the bound is the one the reader uses, not a tidier one: a note AT the
	// limit goes through and reads back whole.
	ok := strings.Repeat("x", MaxNoteLen)
	if _, err := s.Acquire("o/r", "alice", ok, time.Hour); err != nil {
		t.Fatalf("a note of %d bytes was refused: %v", len(ok), err)
	}
	got, err := s.read(s.path("o/r"))
	if err != nil {
		t.Fatalf("this tool wrote a lease it cannot read back: %v", err)
	}
	if got.Note != ok {
		t.Errorf("the note came back as %d bytes, not %d", len(got.Note), len(ok))
	}
}

// Every field bounded one by one still does not bound the RECORD: `owner` has no
// bound of its own -- it is whatever a session calls itself -- so the last gate
// before the disk is the one that asks whether what we are about to write is
// something we could read back. Both paths that write go through it, because a
// renewal marshals the same fields a claim did and a field added later would
// otherwise reach the disk unmeasured.
func TestALeaseTooLargeToReadBackIsNeverWritten(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	huge := strings.Repeat("a", MaxLeaseFile)
	_, err := s.Acquire("o/r", huge, "", time.Hour)
	if err == nil {
		t.Fatalf("an owner of %d bytes was written", len(huge))
	}
	if !errors.Is(err, ErrOversize) {
		t.Errorf("the refusal is not ErrOversize: %v", err)
	}
	if _, serr := os.Stat(s.path("o/r")); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("a record this tool cannot read back reached the disk: %v", serr)
	}
	// The renewal path answers the same way, asked directly: nothing reaches it
	// through Acquire today, which is exactly why it is asserted here rather
	// than trusted.
	if _, werr := s.write(s.path("o/r"), Lease{Resource: "o/r", Owner: huge}); !errors.Is(werr, ErrOversize) {
		t.Errorf("write accepted a record of its own: %v", werr)
	}
}

// ⛔ A lease we are not allowed to OPEN is the same case as one we cannot read
// through: the bytes were never seen, so the holder written in them is unknown,
// and the one answer that must not come out of it is "nobody holds this". The
// sibling case -- a read that fails part way -- is
// TestALeaseThatCannotBeReadIsNotAHolder, which has to stub readAll because no
// input provokes it; this one needs no stub, because a permission bit provokes
// it for real.
func TestALeaseWeAreNotAllowedToOpenIsNotAHolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads anything")
	}
	s := store(t, time.Unix(1000, 0))
	if _, err := s.Acquire("o/r", "alice", "a claim nobody else can read", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.path("o/r"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(s.path("o/r"), 0o600) })

	_, err := s.read(s.path("o/r"))
	if !errors.Is(err, ErrUnread) {
		t.Fatalf("read of an unopenable lease = %v, want ErrUnread", err)
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that is there was reported as absent: %v", err)
	}
	if _, cerr := s.Covering("o/r"); !errors.Is(cerr, ErrUnread) {
		t.Errorf("Covering answered over a file it could not open: %v", cerr)
	}
	if _, aerr := s.Acquire("o/r", "bob", "", time.Hour); !errors.Is(aerr, ErrUnread) {
		t.Errorf("bob took a resource held by a file nobody read: %v", aerr)
	}
	if _, serr := os.Stat(s.path("o/r")); serr != nil {
		t.Errorf("alice's lease was removed under her: %v", serr)
	}
}

// ⛔ A lease that is GONE is not a lease we failed to read, and the difference
// hides where nobody looks for it: wrapping keeps errors.Is(err, os.ErrNotExist)
// true on BOTH sides, so the only thing that changes is whether ErrUnread also
// matches -- which is precisely what every caller branches on. Drop the
// distinction and a session that releases its claim between List's ReadDir and
// the read behind it makes the gate refuse every publish on this machine, over
// a file that is not there to be found.
//
// The mutation sweep found this one by deleting the branch, and nothing was red:
// that is the whole reason this test exists.
func TestALeaseThatIsGoneIsNotALeaseWeFailedToRead(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	_, err := s.read(s.path("o/r"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read of an absent lease = %v, want os.ErrNotExist", err)
	}
	if errors.Is(err, ErrUnread) {
		t.Fatalf("an absent lease was reported as one nobody could read: %v", err)
	}
	// A dangling link is that race made deterministic: ReadDir lists the name,
	// and the open behind it finds nothing -- exactly what a release between the
	// two leaves behind.
	if err := os.Symlink(filepath.Join(s.Dir, "gone"), filepath.Join(s.Dir, "stale.lease")); err != nil {
		t.Skip("no symlinks here")
	}
	if _, cerr := s.Covering("o/r"); cerr != nil {
		t.Errorf("Covering refused over a lease that is simply gone: %v", cerr)
	}
}
