package lease

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// A queue of ANOTHER spelling that is too big to read is refused by name: the
// file name is lossy (slash and underscore are one), so skipping it read
// "nobody waits" and a claimant was granted a resource somebody stood in line
// for -- measured with 601 waiters (132,823 bytes) under go-x/tool, carol
// granted. Each call must refuse, and the file must be byte-identical after.
func TestAnOversizeQueueOfAnotherSpellingIsRefusedNotSkipped(t *testing.T) {
	for _, c := range []struct{ name, theirs, mine string }{
		{"a line of the same repository", "go-x/tool", "tool"},
		{"an org line against a repository", "go-x", "go-x/tool"},
	} {
		t.Run(c.name, func(t *testing.T) {
			at := time.Unix(100000, 0)
			s := store(t, at)
			var ws []Waiter
			for i := 0; i < 601; i++ {
				ws = append(ws, Waiter{Owner: fmt.Sprintf("session-%04d", i), Since: at, Until: at.Add(time.Hour)})
			}
			body, err := json.MarshalIndent(ws, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if len(body) <= maxQueueFile {
				t.Fatalf("the fixture is %d bytes, not past the %d bound", len(body), maxQueueFile)
			}
			qp := s.queuePath(c.theirs)
			if err := os.WriteFile(qp, body, 0o600); err != nil {
				t.Fatal(err)
			}
			refused := func(op string, err error) {
				t.Helper()
				if !errors.Is(err, ErrOversize) && !errors.Is(err, ErrUnread) {
					t.Errorf("%s: got %v, want a refusal naming the oversize queue", op, err)
				}
			}
			_, err = s.Wait(c.mine, "carol", at.Add(time.Hour))
			refused("Wait", err)
			_, err = s.Acquire(c.mine, "carol", "", time.Hour)
			refused("Acquire", err)
			refused("Leave", s.Leave(c.mine, "carol"))
			_, err = s.Line(c.mine)
			refused("Line", err)

			// The refusal must REACH the caller of the listing: a bound that
			// drops what it refused is a short list that looks complete.
			if _, unread, _ := s.ReadLines(); unread != 1 {
				t.Errorf("ReadLines reported %d unread queue file(s) for one oversize file; want 1", unread)
			}

			got, err := os.ReadFile(qp)
			if err != nil || !bytes.Equal(got, body) {
				t.Errorf("the oversize queue was changed by a refused call: %d -> %d bytes, %v", len(body), len(got), err)
			}
			if l, err := s.read(s.path(c.mine)); err == nil && l.Owner == "carol" {
				t.Errorf("carol was granted %s over %d waiters", c.mine, len(ws))
			}
		})
	}
}
