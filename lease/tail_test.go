package lease

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTailLinesKeepsTheNewestAndCountsTheRest(t *testing.T) {
	in := []byte("a\n\n  \nb\nc\r\nd")
	got, older := tailLines(in, 2)
	if len(got) != 2 || string(got[0]) != "c" || string(got[1]) != "d" || older != 2 {
		t.Fatalf("got %q older %d", got, older)
	}
	all, older := tailLines(in, 10)
	if len(all) != 4 || older != 0 || string(all[0]) != "a" {
		t.Fatalf("got %q older %d", all, older)
	}
	if l, o := tailLines(nil, 3); len(l) != 0 || o != 0 {
		t.Fatalf("empty input gave %q %d", l, o)
	}
}

// Allocation counts are exact under load; times are not. The inputs are the ones
// that cost 699,357 allocations (Takes) and 1,153,533 (Messages) per read.
func TestTakesParsesAtMostTheCapWhateverTheLogHolds(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 1048575 bytes of `{}` lines: under the 1 MiB the reader accepts.
	big := bytes.Repeat([]byte("{}\n"), 349525)
	for _, p := range []string{s.takesPath() + ".1", s.takesPath()} {
		if err := os.WriteFile(p, big, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got []Take
	run := func() {
		var err error
		if got, err = s.Takes(); err != nil {
			t.Fatal(err)
		}
	}
	// BOTH ENDS in this binary, never a threshold calibrated on one machine:
	// the cap lifted (the guard ablated) against the cap in place.
	guarded := testing.AllocsPerRun(2, run)
	if len(got) > maxTakeLines {
		t.Errorf("Takes returned %d records, cap %d", len(got), maxTakeLines)
	}
	saved := maxTakeLines
	maxTakeLines = 1 << 30
	defer func() { maxTakeLines = saved }()
	ablated := testing.AllocsPerRun(2, run)
	if len(got) < 100000 {
		t.Fatalf("control: with the cap lifted Takes returned only %d records", len(got))
	}
	// Measured 2026-12-13 on darwin/arm64: guarded 8343, ablated 699258
	// allocations a read (distance 84x); the bound is a factor, so a slower
	// lane moves both numbers together.
	t.Logf("Takes allocations a read: guarded %.0f, ablated %.0f", guarded, ablated)
	if guarded*20 > ablated {
		t.Errorf("the cap does not bound the parse: %.0f allocations with it, %.0f without", guarded, ablated)
	}
}

func TestMessagesParsesAtMostTheCapAndCountsTheOlderAsDropped(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"text":"` + "\n"
	n := (1 << 20) / len(line)
	if err := os.WriteFile(s.messagesPath("o/r"), []byte(strings.Repeat(line, n)), 0o600); err != nil {
		t.Fatal(err)
	}
	var dropped int
	run := func() {
		var err error
		if _, dropped, err = s.Messages("o/r", 0); err != nil {
			t.Fatal(err)
		}
	}
	guarded := testing.AllocsPerRun(2, run)
	if dropped != n {
		t.Errorf("dropped %d, want every one of the %d unparseable lines counted", dropped, n)
	}
	saved := maxMessageLines
	maxMessageLines = 1 << 30
	defer func() { maxMessageLines = saved }()
	ablated := testing.AllocsPerRun(2, run)
	// Measured 2026-12-13 on darwin/arm64: guarded 11307, ablated 1153502
	// allocations a read (distance 102x). A factor, not an absolute count.
	t.Logf("Messages allocations a read: guarded %.0f, ablated %.0f", guarded, ablated)
	if guarded*20 > ablated {
		t.Errorf("the cap does not bound the parse: %.0f allocations with it, %.0f without", guarded, ablated)
	}
}

func TestMessagesCountsLinesPastTheCapAsDropped(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	for i := 0; i < maxMessageLines+10; i++ {
		if _, err := s.Tell("o/r", "a", "x"); err != nil {
			t.Fatal(err)
		}
	}
	live, dropped, err := s.Messages("o/r", 0)
	if err != nil || len(live) != maxMessageLines || dropped != 10 {
		t.Fatalf("live %d dropped %d err %v, want %d live and 10 dropped", len(live), dropped, err, maxMessageLines)
	}
}

// The two reasons a message is not returned are reported apart: a longer window
// brings back the dropped, nothing brings back the evicted.
func TestMessagesEvictedSeparatesTheEvictedFromTheDropped(t *testing.T) {
	s := store(t, time.Unix(1000, 0))
	for i := 0; i < maxMessageLines+10; i++ {
		if _, err := s.Tell("o/r", "a", "x"); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(s.messagesPath("o/r"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.WriteString("{}\n")
	f.Close()
	if werr != nil {
		t.Fatal(werr)
	}
	live, dropped, evicted, err := s.MessagesEvicted("o/r", 0)
	// 1024 lines are read: the {} and the newest 1023 messages; 11 are evicted.
	if err != nil || len(live) != maxMessageLines-1 || dropped != 1 || evicted != 11 {
		t.Fatalf("live %d dropped %d evicted %d err %v", len(live), dropped, evicted, err)
	}
	if _, d, err := s.Messages("o/r", 0); err != nil || d != 12 {
		t.Errorf("Messages folds both into %d (%v), want 12", d, err)
	}
	if _, _, _, err := s.MessagesEvicted("none/there", 0); err != nil {
		t.Errorf("an inbox never written: %v", err)
	}
	if err := os.WriteFile(s.messagesPath("big/one"), make([]byte, maxMessagesFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.MessagesEvicted("big/one", 0); err == nil {
		t.Error("an oversize inbox was read")
	}
}

func TestTellRefusalsDoNotPrintTheAbsolutePath(t *testing.T) {
	root := t.TempDir()
	blocker := root + "/blocker"
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Store{Dir: blocker + "/sub", Now: at(noon)}.Tell("o/r", "me", "hi")
	if err == nil || strings.Contains(err.Error(), root) {
		t.Fatalf("the refusal prints the absolute path: %v", err)
	}
}
