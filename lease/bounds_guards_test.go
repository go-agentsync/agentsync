package lease

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTailOfRefusesWhatItCannotStatOrRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "takes.log")
	if err := os.WriteFile(p, []byte("a\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A closed descriptor cannot be statted.
	closed, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	if b, err := tailOf(closed, p, 1024); err == nil || b != nil {
		t.Errorf("a closed file was read: %q, %v", b, err)
	}
	// A write-only descriptor stats fine and cannot be read.
	wo, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer wo.Close()
	if b, err := tailOf(wo, p, 1024); err == nil || b != nil {
		t.Errorf("an unreadable descriptor gave bytes: %q, %v", b, err)
	}
	// Not a regular file: refused, named.
	dev, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer dev.Close()
	if _, err := tailOf(dev, os.DevNull, 1024); err == nil {
		t.Error("a device was read as a log")
	}
}

func TestInboxRoomRefusesWhatIsNotARegularFileOrIsFull(t *testing.T) {
	p := filepath.Join(t.TempDir(), "o_r.messages")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := inboxRoom(f, "o/r", 10, 0); err != nil {
		t.Errorf("a roomy inbox was refused: %v", err)
	}
	// The reserve is room an ordinary message may not use: 1 byte on disk, so an
	// 10-byte line fits unless nearly the whole bound is held back.
	if err := inboxRoom(f, "o/r", 10, maxMessagesFile-5); err == nil {
		t.Error("a reserve that leaves no room was ignored")
	}
	if err := inboxRoom(f, "o/r", 10, maxMessagesFile-12); err != nil {
		t.Errorf("a line that exactly fits beside the reserve was refused: %v", err)
	}
	f.Close()
	if err := inboxRoom(f, "o/r", 10, 0); err == nil {
		t.Error("an inbox that could not be statted was accepted")
	}
	dev, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer dev.Close()
	if err := inboxRoom(dev, "o/r", 10, 0); err == nil {
		t.Error("a device was accepted as an inbox")
	}

	// "Is full" is measured through Tell on a real inbox, by what is on the disk:
	// the refused message is absent and the file did not grow by a byte. (A
	// guard asserted only on a hand-built *os.File passes at the lock and never
	// reaches the write.)
	s := store(t, time.Unix(1000, 0))
	if err := os.WriteFile(s.messagesPath("o/r"), bytes.Repeat([]byte("\n"), maxMessagesFile-inboxReserve-3), 0o600); err != nil {
		t.Fatal(err)
	}
	before := fileSize(t, s.messagesPath("o/r"))
	if _, err := s.Tell("o/r", "alice", "refused-marker"); err == nil {
		t.Error("a full inbox took a message")
	}
	if after := fileSize(t, s.messagesPath("o/r")); after != before {
		t.Errorf("a refused message changed the inbox from %d to %d bytes", before, after)
	}
	if b, _ := os.ReadFile(s.messagesPath("o/r")); bytes.Contains(b, []byte("refused-marker")) {
		t.Error("the refused message is on the disk")
	}
}

func TestOverlappingOfAClaimsDirectoryNeverCreatedIsNoConflict(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	s.Dir = filepath.Join(t.TempDir(), "never-created")
	held, err := s.overlapping(s.path("o/r"), "o/r", "alice", time.Unix(1000, 0))
	if held != nil || err != nil {
		t.Errorf("overlapping = %v, %v; want nothing held and no error", held, err)
	}
}

func TestAQueueThatIsADirectoryIsUnreadNotCorrupt(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	qp := s.queuePath("o/r")
	if err := os.Mkdir(qp, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := s.readQueueStrict(qp, 0)
	if !errors.Is(err, ErrUnread) {
		t.Errorf("a directory at a queue name: %v; want ErrUnread (an error, never an empty line)", err)
	}
	if errors.Is(err, errCorruptQueue) {
		t.Errorf("a directory is not a corrupt queue: %v", err)
	}
}
