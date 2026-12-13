//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package lease

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Every test here asserts an EFFECT -- bytes on the disk, a message present or
// absent, a file left unwritten -- and not merely the error a call returned: a
// refusal that is reached before the write proves nothing about the write.

// inboxLimit is the size an ordinary Tell may bring an inbox to.
const inboxLimit = maxMessagesFile - inboxReserve

// oneMessageLen is the size of the file one Tell("o/r", "alice", "x") makes.
func oneMessageLen(t *testing.T, at time.Time) int {
	t.Helper()
	probe := store(t, at)
	if _, err := probe.Tell("o/r", "alice", "x"); err != nil {
		t.Fatal(err)
	}
	return int(fileSize(t, probe.messagesPath("o/r")))
}

func TestConcurrentTellsNeverPushTheInboxPastItsCeiling(t *testing.T) {
	at := time.Unix(1000, 0)
	s := store(t, at)
	rec := oneMessageLen(t, at)
	// Room for exactly four messages: thirty-two tellers race for it.
	if err := os.WriteFile(s.messagesPath("o/r"), bytes.Repeat([]byte("\n"), inboxLimit-4*rec), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Tell("o/r", "alice", "x"); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if n := fileSize(t, s.messagesPath("o/r")); n != int64(inboxLimit) {
		t.Errorf("the inbox is %d bytes, want exactly its ceiling %d (4 messages of room, %d told)", n, inboxLimit, ok)
	}
	if ok != 4 {
		t.Errorf("%d messages were accepted into room for 4", ok)
	}
	live, dropped, err := s.Messages("o/r", 0)
	if err != nil || len(live) != 4 || dropped != 0 {
		t.Errorf("the inbox read back as %d messages, %d dropped, %v", len(live), dropped, err)
	}
}

// An inbox filled to the byte is read whole, and nothing more is accepted.
func TestAnInboxAtItsCeilingIsReadWholeAndTakesNoMore(t *testing.T) {
	at := time.Unix(1000, 0)
	s := store(t, at)
	rec := oneMessageLen(t, at)
	if err := os.WriteFile(s.messagesPath("o/r"), bytes.Repeat([]byte("\n"), inboxLimit-rec), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tell("o/r", "alice", "x"); err != nil {
		t.Fatalf("the message that exactly fits was refused: %v", err)
	}
	if n := fileSize(t, s.messagesPath("o/r")); n != int64(inboxLimit) {
		t.Fatalf("the inbox is %d bytes, want %d", n, inboxLimit)
	}
	if live, _, err := s.Messages("o/r", 0); err != nil || len(live) != 1 {
		t.Errorf("an inbox at its ceiling was not read: %d, %v", len(live), err)
	}
	if _, err := s.Tell("o/r", "alice", "x"); err == nil {
		t.Error("a message was accepted past the ceiling")
	}
	if n := fileSize(t, s.messagesPath("o/r")); n != int64(inboxLimit) {
		t.Errorf("a refused message left the inbox at %d bytes", n)
	}
}

func TestTheTakeOverNoticeUsesTheRoomOrdinaryMessagesLeave(t *testing.T) {
	at := time.Unix(1000, 0)
	prev := Lease{Resource: "o/r", Owner: "a"}

	// Ordinary messages stopped at the ceiling; the notice still arrives, and
	// lands in the inbox, under the bound every reader accepts.
	s := store(t, at)
	if err := os.WriteFile(s.messagesPath("o/r"), bytes.Repeat([]byte("\n"), inboxLimit-5), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tell("o/r", "bob", "ordinary"); err == nil {
		t.Fatal("an ordinary message was taken into the reserve")
	}
	s.recordTake(prev, "b", at)
	live, _, err := s.Messages("o/r", 0)
	if err != nil || len(live) != 1 || !strings.Contains(live[0].Text, "was taken by b") {
		t.Fatalf("the notice did not land in a full-for-ordinary inbox: %v, %v", live, err)
	}
	if n := fileSize(t, s.messagesPath("o/r")); n > maxMessagesFile {
		t.Errorf("the notice pushed the inbox to %d bytes, past %d", n, maxMessagesFile)
	}
	if ts, err := s.Takes(); err != nil || len(ts) != 1 || ts[0].Unnotified != "" {
		t.Errorf("a delivered notice is marked unnotified: %v, %v", ts, err)
	}

	// Even the reserve is gone: the failure is WRITTEN into the take record, and
	// the inbox is untouched.
	s2 := store(t, at)
	if err := os.WriteFile(s2.messagesPath("o/r"), bytes.Repeat([]byte("\n"), maxMessagesFile-5), 0o600); err != nil {
		t.Fatal(err)
	}
	s2.recordTake(prev, "b", at)
	if n := fileSize(t, s2.messagesPath("o/r")); n != maxMessagesFile-5 {
		t.Errorf("a notice with no room changed the inbox to %d bytes", n)
	}
	ts, err := s2.Takes()
	if err != nil || len(ts) != 1 || ts[0].Unnotified == "" {
		t.Fatalf("a notice that could not be left was not recorded as such: %v, %v", ts, err)
	}
	if !strings.Contains(ts[0].Unnotified, "forget") {
		t.Errorf("the record does not say how to clear the inbox: %q", ts[0].Unnotified)
	}
}

func TestASymlinkWhereTheInboxOrTheTakeLogGoesIsNotWrittenThrough(t *testing.T) {
	at := time.Unix(1000, 0)
	prev := Lease{Resource: "o/r", Owner: "a"}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	unchanged := func(what string) {
		t.Helper()
		if b, err := os.ReadFile(outside); err != nil || string(b) != "keep" {
			t.Errorf("%s wrote through a link: outside is now %q (%v)", what, b, err)
		}
	}

	s := store(t, at)
	if err := os.Symlink(outside, s.messagesPath("o/r")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if _, err := s.Tell("o/r", "alice", "hi"); err == nil {
		t.Error("a message was appended through a link")
	}
	unchanged("Tell")

	s2 := store(t, at)
	if err := os.Symlink(outside, s2.takesPath()); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	s2.recordTake(prev, "b", at)
	unchanged("recordTake")
}

// The reader agrees with the writers on a link: Takes used to follow the one
// recordTake refuses to write through, and read whatever file it named as the
// take log. The control is the same bytes in a regular file, which are read.
func TestTakesDoesNotFollowALinkTheWriterRefuses(t *testing.T) {
	if openNoFollow == 0 {
		t.Skip("this port has no O_NOFOLLOW")
	}
	at := time.Unix(1000, 0)
	line := `{"resource":"o/r","from":"a","by":"b"}` + "\n"
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	control := store(t, at)
	if err := os.WriteFile(control.takesPath(), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	if ts, err := control.Takes(); err != nil || len(ts) != 1 {
		t.Fatalf("the control (a regular take log) was not read: %v, %v", ts, err)
	}

	s := store(t, at)
	if err := os.Symlink(outside, s.takesPath()); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if ts, err := s.Takes(); err == nil {
		t.Errorf("Takes read %d record(s) through a link", len(ts))
	}
}

func TestALockFileThatThisToolDidNotMakeIsNamedNotWaitedOnNorFollowed(t *testing.T) {
	at := time.Unix(1000, 0)

	// A directory where the sidecar goes.
	s := store(t, at)
	p := filepath.Join(s.Dir, "thing")
	if err := os.Mkdir(p+".lock.flock", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "by hand") || !strings.Contains(err.Error(), "thing.lock.flock") {
		t.Errorf("a directory at the sidecar was not named: %v", err)
	}

	// A dangling link where the sidecar goes: the open must not create its target.
	s2 := store(t, at)
	p2 := filepath.Join(s2.Dir, "thing")
	target := filepath.Join(t.TempDir(), "created-outside")
	if err := os.Symlink(target, p2+".lock.flock"); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if _, err := s2.lock(p2); err == nil {
		t.Error("a lock was taken through a link at its sidecar")
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lock created a file outside the store: %v", err)
	}

	// A non-empty directory where the lock itself goes.
	s3 := store(t, at)
	p3 := filepath.Join(s3.Dir, "thing")
	if err := os.MkdirAll(filepath.Join(p3+".lock", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := s3.lock(p3); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a directory at the lock was not named: %v", err)
	}
	if time.Since(start) >= lockWait {
		t.Error("a lock that is a directory was waited on for the whole lock wait")
	}

	// A dangling link where the lock itself goes.
	s4 := store(t, at)
	p4 := filepath.Join(s4.Dir, "thing")
	target4 := filepath.Join(t.TempDir(), "created-outside")
	if err := os.Symlink(target4, p4+".lock"); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if _, err := s4.lock(p4); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a link at the lock was not named: %v", err)
	}
	if _, err := os.Lstat(target4); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lock created a file outside the store: %v", err)
	}
}

// A lock that cannot be taken stops the write it guards: nothing is appended
// unlocked, because the room check would then be a guess.
func TestNothingIsAppendedWhenTheLockCannotBeTaken(t *testing.T) {
	at := time.Unix(1000, 0)
	s := store(t, at)
	if err := os.Mkdir(s.messagesPath("o/r")+".lock.flock", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tell("o/r", "alice", "hi"); err == nil {
		t.Error("a message was told without the inbox's lock")
	}
	if n := fileSize(t, s.messagesPath("o/r")); n != -1 {
		t.Errorf("an unlocked Tell left %d bytes in the inbox", n)
	}

	s2 := store(t, at)
	if err := os.Mkdir(s2.takesPath()+".lock.flock", 0o755); err != nil {
		t.Fatal(err)
	}
	if end, err := s2.beginTake(); err == nil {
		end()
		t.Error("beginTake went ahead without the log's lock")
	}
	if err := s2.recordTake(Lease{Resource: "o/r", Owner: "alice"}, "bob", at); err == nil {
		t.Error("recordTake wrote without the log's lock")
	}
	if n := fileSize(t, s2.takesPath()); n != -1 {
		t.Errorf("an unlocked recordTake left %d bytes in takes.log", n)
	}
}

func TestARecordFileIsBoundedOnBothSidesAndNeverWrittenThroughALink(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "owner.json")

	// A round trip at exactly the bound.
	body := bytes.Repeat([]byte("a"), MaxRecordFile)
	if err := WriteRecordFile(p, body); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRecordFile(p); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("a record at the bound did not come back whole: %d bytes, %v", len(got), err)
	}

	// One byte more is refused on the way in, with the old file untouched and no
	// temporary left behind...
	if err := WriteRecordFile(p, append(body, 'b')); !errors.Is(err, ErrOversize) {
		t.Errorf("an oversize record was written: %v", err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, body) {
		t.Errorf("a refused write changed the record: %d bytes", len(got))
	}
	// ...and on the way out.
	if err := os.WriteFile(p, append(body, 'b'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRecordFile(p); !errors.Is(err, ErrOversize) {
		t.Errorf("an oversize record was read: %v", err)
	}

	// A link at "<p>.tmp" -- the name the old writer used -- is neither written
	// through nor followed.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, p+".tmp"); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if err := WriteRecordFile(p, []byte("[]")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Errorf("the record was written through a link: outside is %q", b)
	}
	if b, _ := os.ReadFile(p); string(b) != "[]" {
		t.Errorf("the record is %q", b)
	}

	// A name that cannot be replaced leaves no temporary behind; a directory that
	// does not exist is an error, not a panic.
	d := filepath.Join(dir, "adir")
	if err := os.MkdirAll(filepath.Join(d, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteRecordFile(d, []byte("[]")); err == nil {
		t.Error("a record replaced a non-empty directory")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 3 { // owner.json, the planted owner.json.tmp, adir
		for _, e := range ents {
			t.Logf("in the directory: %s", e.Name())
		}
		t.Errorf("%d entries, want 3: a temporary was left behind", len(ents))
	}
	// The error is the staging failure, which names the directory -- not the
	// rename of an empty name that would follow it if the failure were ignored.
	err := WriteRecordFile(filepath.Join(dir, "nodir", "x.json"), []byte("[]"))
	var le *os.LinkError
	if err == nil || !strings.Contains(err.Error(), "nodir") || errors.As(err, &le) {
		t.Errorf("a record into a directory that does not exist: %v (a rename was attempted: %v)", err, errors.As(err, &le))
	}
}

func TestAFifoAsARecordFileIsRefusedNotWaitedOn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "owner.json")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	within(t, "ReadRecordFile", func() {
		if _, err := ReadRecordFile(p); err == nil {
			t.Error("a FIFO was read as a record")
		}
	})
}

// Parsing a line that cannot be a message costs about 400 bytes; a megabyte of
// them cost 201,240,800 bytes and 699,192 allocations on every claim.
func TestMessagesCountsLinesThatAreNoMessageWithoutParsingThem(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	n := (inboxLimit - 1000) / 3 // a megabyte of them, with room left for one real message
	if err := os.WriteFile(s.messagesPath("o/r"), []byte(strings.Repeat("{}\n", n)), 0o600); err != nil {
		t.Fatal(err)
	}
	live, dropped, err := s.Messages("o/r", 0)
	if err != nil || len(live) != 0 || dropped != n {
		t.Fatalf("%d live, %d dropped of %d lines, %v", len(live), dropped, n, err)
	}
	filterSavesAllocations(t, s, n)
	// A real message among them is still found, and one with the key but not JSON
	// is still counted.
	if _, err := s.Tell("o/r", "alice", "hi "+strconv.Itoa(n)); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(s.messagesPath("o/r"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("\"text\" not json\n")
	f.Close()
	live, dropped, err = s.Messages("o/r", 0)
	if err != nil || len(live) != 1 || dropped != n+1 {
		t.Errorf("%d live, %d dropped, %v", len(live), dropped, err)
	}
}
