package lease

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// ⛔ A refusal belongs to the resource whose file could not be read. One 64 KiB
// queue file used to make Acquire, Wait and Leave return ErrUnread for ANY
// resource, and the gate then refused every publish on the machine: a denial of
// service by one stray file. The control is the other half -- a file whose name
// MAY be about the resource still refuses -- so this does not pass by never
// refusing.
func TestAnUnreadableQueueRefusesOnlyTheResourcesItMayBeAbout(t *testing.T) {
	at := time.Unix(100000, 0)
	s := store(t, at)
	big := []byte(`[` + strings.Repeat(" ", maxQueueFile+1) + `]`)
	if err := os.WriteFile(s.queuePath("go-x/tool"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		resource string
		refused  bool
	}{
		{"unrelated/thing", false},
		{"go-x/tool", true},
		{"tool", true},
		{"go-x", true},
	} {
		_, err := s.Acquire(c.resource, "carol", "", time.Hour)
		if got := errors.Is(err, ErrUnread); got != c.refused {
			t.Errorf("Acquire(%s) = %v, refused=%v, want refused=%v", c.resource, err, got, c.refused)
		}
		_, err = s.Wait(c.resource, "dave", at.Add(time.Hour))
		if got := errors.Is(err, ErrUnread); got != c.refused {
			t.Errorf("Wait(%s) = %v, refused=%v, want refused=%v", c.resource, err, got, c.refused)
		}
		err = s.Leave(c.resource, "dave")
		if got := errors.Is(err, ErrUnread); got != c.refused {
			t.Errorf("Leave(%s) = %v, refused=%v, want refused=%v", c.resource, err, got, c.refused)
		}
	}
}

// The name test is a SUPERSET of the lease rules, and an empty key concerns every
// file; a name cut at 120 bytes says nothing about its end, so it concerns all.
func TestFileMayConcern(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	long := strings.Repeat("a", 130)
	for _, c := range []struct {
		file, key string
		want      bool
	}{
		{"x.lease", "", true},
		{"o-r.lease", "o/r", true},
		{"O_R.queue", "o/r", true},
		{"o.lease", "o/r", true},
		{"r.lease", "o/r", true},
		{"o-r-more.queue", "o/r", true},
		{"zzz.lease", "o/r", false},
		{"or.lease", "o/r", false},
		{"xo-r.lease", "o/r", false},
		{long + ".lease", "o/r", true},
		{"o-r.lease", long, true},
	} {
		if got := s.fileMayConcern(c.file, c.key); got != c.want {
			t.Errorf("fileMayConcern(%q, %q) = %v, want %v", c.file, c.key, got, c.want)
		}
	}
}
