package lease

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
)

// TestEscapeOfRefusesWhatQuoteRefuses settles IsControl against IsPrint by
// MEASUREMENT, over every code point.
//
// strconv.Quote escapes whatever strconv.IsPrint refuses; unicode.IsControl is
// only categories Cc, which is a strictly smaller set. The difference is not
// academic: U+200B ZERO WIDTH SPACE, U+2060 WORD JOINER, U+FEFF and the tag
// block at U+E0000 render as NOTHING, so a lease note or a message could say
// one thing to a person and carry another to a model. IsPrint is the predicate.
func TestEscapeOfRefusesWhatQuoteRefuses(t *testing.T) {
	escapedByControlOnly := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue // not code points; a string cannot hold them
		}
		if r == '\t' || r == '\n' || r == '\r' {
			continue // kept on purpose, see escapeOf
		}
		if strconv.IsPrint(r) {
			continue
		}
		if escapeOf(r) == "" {
			t.Fatalf("U+%04X is refused by strconv.IsPrint and passes escapeOf", r)
		}
		if !unicode.IsControl(r) {
			escapedByControlOnly++
		}
	}
	// The proof that the choice matters: a predicate of unicode.IsControl would
	// have let this many code points through.
	if escapedByControlOnly < 1000 {
		t.Fatalf("only %d code points separate IsPrint from IsControl; the measurement is wrong", escapedByControlOnly)
	}
	for _, r := range []rune{0x200B, 0x2060, 0xFEFF, 0xE0041, 0x00A0, 0x3000, 0xE000, 0x202E, 0x2028} {
		if unicode.IsControl(r) {
			t.Errorf("U+%04X is a control after all; pick a better witness", r)
		}
		if escapeOf(r) == "" {
			t.Errorf("U+%04X passes escapeOf: IsControl would have missed it and so did the code", r)
		}
	}
	if got := escapeOf(0xE0041); got != `\U000e0041` {
		t.Errorf("a code point above U+FFFF is escaped as %q, want the 8-digit form", got)
	}
	if got := escapeOf(0x200B); got != "\\u200"+"b" {
		t.Errorf("U+200B is escaped as %q", got)
	}
	// What a person reads must survive.
	if got := Display("héllo wörld — 日本語"); got != "héllo wörld — 日本語" {
		t.Errorf("printable text was changed: %q", got)
	}
}

func TestDisplayTextKeepsAHandoverDisplayDoesNot(t *testing.T) {
	long := strings.Repeat("a", 3000)
	if got := Display(long); len(got) >= len(long) {
		t.Errorf("Display did not bound a %d-byte string (%d)", len(long), len(got))
	}
	if got := DisplayText(long); got != long {
		t.Errorf("DisplayText cut a 3000-byte message to %d bytes", len(got))
	}
	if got := DisplayText(strings.Repeat("a", 2*MaxMessageText)); len(got) != MaxMessageText+len("…") {
		t.Errorf("DisplayText of twice the bound printed %d bytes, want %d", len(got), MaxMessageText+len("…"))
	}
	if got := DisplayText(strings.Repeat("\x01", 2*MaxMessageText)); len(got) > maxDisplayText+len("…") {
		t.Errorf("DisplayText is unbounded: %d bytes", len(got))
	}
	if got := DisplayText("x\x1b[2Ky​\U000E0041"); strings.ContainsAny(got, "\x1b​\U000E0041") {
		t.Errorf("DisplayText let a control through: %q", got)
	}
}

// The reader and the writer agree about how long a message is: whatever Tell
// accepts, in the worst escaping (a control byte costs six), DisplayText prints
// whole. This is the test that names the promise on MaxMessageText.
func TestDisplayTextNeverCutsWhatTellAccepted(t *testing.T) {
	for _, text := range []string{
		strings.Repeat("\x01", MaxMessageText),
		strings.Repeat("a\t", MaxMessageText/2),
		strings.Repeat("​", MaxMessageText/3),
		strings.Repeat("\U000E0041", MaxMessageText/4),
		strings.Repeat("a", MaxMessageText),
	} {
		s := store(t, time.Unix(1000, 0))
		if _, err := s.Tell("o/r", "alice", text); err != nil {
			t.Fatalf("Tell refused %d bytes: %v", len(text), err)
		}
		live, _, err := s.Messages("o/r", 0)
		if err != nil || len(live) != 1 {
			t.Fatalf("Messages = %d, %v", len(live), err)
		}
		if got := DisplayText(live[0].Text); strings.HasSuffix(got, "…") {
			t.Errorf("a %d-byte message Tell accepted was cut when printed (%d bytes)", len(text), len(got))
		}
	}
}

// tell -f reads through ReadMessageFile: bounded before it is held in memory.
func TestReadMessageFileRefusesWhatTellCouldNotAccept(t *testing.T) {
	p := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", MaxMessageText)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadMessageFile(p); err != nil || len(b) != MaxMessageText+1 {
		t.Errorf("a message at the bound with its newline: %d bytes, %v", len(b), err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 2*MaxMessageText+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadMessageFile(p); !errors.Is(err, ErrOversize) || b != nil {
		t.Errorf("a file past the bound was read: %d bytes, %v", len(b), err)
	}
}

func fileSize(t *testing.T, p string) int64 {
	t.Helper()
	fi, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return -1
	}
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// The refusal is measured by its EFFECT: the bytes on the disk, not the error.
func TestTellRefusesWhatNoReaderWouldAccept(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	mp := s.messagesPath("o/r")

	if _, err := s.Tell("o/r", "alice", strings.Repeat("x", MaxMessageText+1)); err == nil {
		t.Error("an over-long message was accepted")
	}
	if _, err := s.Tell(strings.Repeat("r", MaxResourceLen+1), "alice", "hi"); err == nil {
		t.Error("an over-long resource was accepted")
	}
	if _, err := s.Tell("o/r", strings.Repeat("f", MaxResourceLen+1), "hi"); err == nil {
		t.Error("an over-long sender was accepted")
	}
	if n := fileSize(t, mp); n != -1 {
		t.Fatalf("a refused message left %d bytes on disk", n)
	}

	// Fill the inbox to the ceiling, then show that nothing more arrives.
	if err := os.WriteFile(mp, bytes.Repeat([]byte("\n"), maxMessagesFile-10), 0o600); err != nil {
		t.Fatal(err)
	}
	before := fileSize(t, mp)
	if _, err := s.Tell("o/r", "alice", "one more"); err == nil || !strings.Contains(err.Error(), "forget") {
		t.Errorf("a full inbox took another message, or did not say how to clear it: %v", err)
	}
	if after := fileSize(t, mp); after != before {
		t.Errorf("the inbox grew from %d to %d bytes past its ceiling", before, after)
	}
}

func TestMessagesRefusesAnInboxPastTheBound(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.WriteFile(s.messagesPath("o/r"), bytes.Repeat([]byte("x"), maxMessagesFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Messages("o/r", 0); !errors.Is(err, ErrOversize) {
		t.Errorf("an inbox past the bound was read: %v", err)
	}
	// And it is clearable: Forget must work on exactly the file nobody can read.
	if err := s.Forget("o/r"); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if n := fileSize(t, s.messagesPath("o/r")); n != -1 {
		t.Errorf("Forget left %d bytes", n)
	}
}

func TestAMessageRoundTripsAtItsBound(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	text := strings.Repeat("é", MaxMessageText/2) // exactly MaxMessageText bytes
	if _, err := s.Tell("o/r", "alice", text); err != nil {
		t.Fatal(err)
	}
	live, _, err := s.Messages("o/r", 0)
	if err != nil || len(live) != 1 || live[0].Text != text {
		t.Errorf("a message at the bound did not come back whole: %d, %v", len(live), err)
	}
}

func TestAnOversizeOrDirectoryQueueIsRefusedWithoutBeingRead(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	qp := s.queuePath("o/r")
	if err := os.WriteFile(qp, bytes.Repeat([]byte(" "), maxQueueFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	// Whatever limit the caller asked for, including none.
	for _, limit := range []int64{0, -1, maxQueueFile, 1 << 40} {
		_, err := s.readQueueStrict(qp, limit)
		if !errors.Is(err, ErrOversize) || errors.Is(err, errCorruptQueue) {
			t.Errorf("limit %d: an oversize queue was read: %v", limit, err)
		}
		// The refusal names the file and says what to do, not only that it is big.
		if err == nil || !strings.Contains(err.Error(), "remove it by hand") || !strings.Contains(err.Error(), "o_r.queue") {
			t.Errorf("limit %d: the refusal does not name the file or the remedy: %v", limit, err)
		}
	}
	// And the lenient reader the claim path uses does NOT count it as no line:
	// "oversize" is not "torn" (see TestAnOversizeQueueThatParsesIsNeverReplaced).
	if ws, err := s.readQueue(qp); !errors.Is(err, ErrOversize) || len(ws) != 0 {
		t.Errorf("readQueue = %v, %v", ws, err)
	}
}

// A queue written by the unbounded writer of the versions before this one can be
// valid JSON and larger than maxQueueFile. Counting it empty made the next Wait
// position 0 and then replace the file with ONE waiter: a line destroyed without
// a word. The effect is asserted on the disk, not in the error: the bytes must be
// there after, and the waiter must not have been added.
func TestAnOversizeQueueThatParsesIsNeverReplaced(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	qp := s.queuePath("o/r")
	var ws []Waiter
	for i := 0; i < 601; i++ {
		ws = append(ws, Waiter{Resource: "o/r", Owner: "w" + strconv.Itoa(i), Since: time.Unix(1000, 0), Until: time.Unix(5000, 0)})
	}
	body, err := json.MarshalIndent(ws, "", "  ")
	if err != nil || int64(len(body)) <= maxQueueFile {
		t.Fatalf("setup: %d bytes, %v", len(body), err)
	}
	if err := os.WriteFile(qp, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Wait("o/r", "newcomer", time.Unix(5000, 0)); !errors.Is(err, ErrOversize) {
		t.Errorf("Wait over an oversize queue: %v, want ErrOversize", err)
	}
	if err := s.Leave("o/r", "w0"); !errors.Is(err, ErrOversize) {
		t.Errorf("Leave over an oversize queue: %v, want ErrOversize", err)
	}
	after, err := os.ReadFile(qp)
	if err != nil || !bytes.Equal(after, body) {
		t.Errorf("the queue was changed: %d bytes before, %d after, %v", len(body), len(after), err)
	}
}

func TestWriteQueueRefusesABodyNoReaderAccepts(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	qp := s.queuePath("o/r")
	var ws []Waiter
	for i := 0; i < 2000; i++ {
		ws = append(ws, Waiter{Resource: "o/r", Owner: strings.Repeat("w", 100) + strconv.Itoa(i), Since: time.Unix(1000, 0), Until: time.Unix(5000, 0)})
	}
	if err := s.writeQueue(qp, ws); err == nil {
		t.Error("a queue past what every reader accepts was written")
	}
	if n := fileSize(t, qp); n != -1 {
		t.Errorf("the refused queue left %d bytes on disk", n)
	}
}

func TestAWaitersOwnUnreadableLeaseIsNotGrantable(t *testing.T) {
	now := time.Unix(1000, 0)
	s := store(t, now)
	if err := os.WriteFile(s.path("o/r"), bytes.Repeat([]byte("x"), MaxLeaseFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if s.grantable(Waiter{Resource: "o/r", Owner: "bob"}, now) {
		t.Error("a waiter was granted over a lease file nobody could read")
	}
}

func TestOverlappingRefusesADirectoryItCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists anything")
	}
	s := store(t, time.Unix(1000, 0))
	if err := os.Chmod(s.Dir, 0o300); err != nil { // writable, not listable
		t.Skipf("no permission bits here: %v", err)
	}
	t.Cleanup(func() { os.Chmod(s.Dir, 0o755) })
	if _, err := os.ReadDir(s.Dir); err == nil {
		t.Skip("the directory is listable here")
	}
	held, err := s.overlapping(s.path("o/r"), "o/r", "alice", time.Unix(1000, 0))
	if held != nil || !errors.Is(err, ErrUnread) {
		t.Errorf("overlapping = %v, %v; want an unread error, not a clean bill", held, err)
	}
}

func TestInventoryNamesWhatItCouldNotRead(t *testing.T) {
	now := time.Unix(1000, 0)
	s := store(t, now)
	if _, err := s.Acquire("a/b", "alice", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	big := s.path("o/r")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), MaxLeaseFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	ls, unread, err := s.Inventory()
	if err != nil || len(ls) != 1 || len(unread) != 1 {
		t.Fatalf("Inventory = %d leases, %d unread, %v", len(ls), len(unread), err)
	}
	if !errors.Is(unread[0], ErrUnread) || !strings.Contains(unread[0].Error(), filepath.Base(big)) {
		t.Errorf("the unread file is not named: %v", unread[0])
	}
	if ls2, err := s.List(); err != nil || len(ls2) != 1 {
		t.Errorf("List stopped being lenient: %v, %v", ls2, err)
	}
}

func TestTakesReadsOnlyTheTail(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	line := []byte(`{"resource":"o/r","from":"a","to":"b","at":"2026-01-01T00:00:00Z","idle_for":"1m"}` + "\n")
	var b bytes.Buffer
	for b.Len() < 3*maxTakesRead {
		b.Write(line)
	}
	b.WriteString(`{"resource":"LAST","from":"a","to":"b"}` + "\n")
	if err := os.WriteFile(s.takesPath(), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, err := s.Takes()
	if err != nil || len(ts) == 0 {
		t.Fatalf("Takes = %d, %v", len(ts), err)
	}
	if ts[len(ts)-1].Resource != "LAST" {
		t.Errorf("the newest take is not last: %q", ts[len(ts)-1].Resource)
	}
	if max := maxTakesRead/len(line) + 2; len(ts) > max {
		t.Errorf("%d takes read from a file of %d bytes: the bound did not hold (max %d)", len(ts), b.Len(), max)
	}
	for _, x := range ts[:len(ts)-1] {
		if x.Resource != "o/r" {
			t.Fatalf("a partial first line was parsed: %+v", x)
		}
	}
}

// A bound on the reader is a bound on its writer: the log's ceiling is what
// Takes reads, to the byte. A record that fits exactly is written and read
// back; one more byte of room missing and nothing is written.
func TestATakeAtTheBoundIsReadBack(t *testing.T) {
	if maxTakesFile != maxTakesRead {
		t.Fatalf("the writer's ceiling (%d) is not the reader's bound (%d)", int64(maxTakesFile), int64(maxTakesRead))
	}
	prev := Lease{Resource: "o/r", Owner: "a"}
	at := time.Unix(1000, 0)

	// The length of one record, measured from a log that holds only it.
	probe := store(t, at)
	probe.recordTake(prev, "b", at)
	rec := fileSize(t, probe.takesPath())
	if rec <= 0 {
		t.Fatalf("recordTake wrote %d bytes", rec)
	}

	// Exactly one record of room: it is written, the log is exactly at the bound,
	// and Takes returns it.
	s := store(t, at)
	if err := os.WriteFile(s.takesPath(), bytes.Repeat([]byte("\n"), int(maxTakesFile-rec)), 0o600); err != nil {
		t.Fatal(err)
	}
	s.recordTake(prev, "b", at)
	if n := fileSize(t, s.takesPath()); n != maxTakesFile {
		t.Fatalf("takes.log is %d bytes, want exactly the bound %d", n, int64(maxTakesFile))
	}
	ts, err := s.Takes()
	if err != nil || len(ts) != 1 || ts[0].To != "b" {
		t.Errorf("a take at the bound did not come back: %v, %v", ts, err)
	}

	// One byte short of room: the full log is moved aside whole (takes.log.1) and
	// the record goes to a fresh one -- it is neither dropped nor does any file
	// pass the ceiling. The bytes on the disk say so.
	s2 := store(t, at)
	if err := os.WriteFile(s2.takesPath(), bytes.Repeat([]byte("\n"), int(maxTakesFile-rec+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	s2.recordTake(prev, "b", at)
	if n := fileSize(t, s2.takesPath()); n != rec {
		t.Errorf("the record did not land in a fresh log: takes.log is %d bytes, want %d", n, rec)
	}
	if n := fileSize(t, s2.takesPath()+".1"); n != maxTakesFile-rec+1 {
		t.Errorf("the full log was not kept whole beside it: takes.log.1 is %d bytes", n)
	}
	if ts, err := s2.Takes(); err != nil || len(ts) != 1 {
		t.Errorf("the record written after the rotation was not read back: %v, %v", ts, err)
	}
}

func TestALockFileThatIsNotATokenIsNotReadAsOne(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	if err := os.WriteFile(p, bytes.Repeat([]byte("a"), 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if b := readSmall(p); b != nil {
		t.Errorf("a %d-byte file was read as a lock token", len(b))
	}
	if err := os.WriteFile(p, []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b := readSmall(p); string(b) != "tok" {
		t.Errorf("a real token was not read: %q", b)
	}
	if b := readSmall(t.TempDir()); b != nil {
		t.Error("a directory was read as a lock token")
	}
}
