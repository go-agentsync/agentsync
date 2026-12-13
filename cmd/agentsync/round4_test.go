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

// Item 2: a record whose index is another .md file used to get a line of its
// choosing appended to it (36 -> 75 bytes). The bytes on disk are the assertion.
func TestMemVerifyNeverWritesToAFileARecordNames(t *testing.T) {
	dir, _ := memEnv(t)
	victim := filepath.Join(dir, "victim.md")
	const body = "# someone else's notes\nnothing to see\n"
	if err := os.WriteFile(victim, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rs := []record{{Name: "m", Line: "- [m](m.md): injected line", Index: victim, Added: time.Now()}}
	writeMem(t, dir, "m.md", "---\nname: m\ndescription: d\n---\nbody\n")
	_, err := verifyWith(t, rs, "--repair")
	if err == nil {
		t.Error("a record naming another file as its index was accepted")
	}
	got, rerr := os.ReadFile(victim)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if string(got) != body {
		t.Fatalf("the victim file was written: %d -> %d bytes\n%s", len(body), len(got), got)
	}
}

// Item 3: an oversized record set is refused BEFORE the index is touched.
func TestMemAddRefusesAnOversizedRecordSetWithoutChangingTheIndex(t *testing.T) {
	dir, index := memEnv(t)
	var rs []record
	pad := strings.Repeat("p", 190000)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		rs = append(rs, record{Name: n, Line: "- [" + n + "](" + n + ".md): " + pad, Index: index, Added: time.Now()})
	}
	if err := saveRecords(rs); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	writeMem(t, dir, "z.md", "---\nname: z\ndescription: d\n---\nbody\n")
	line := "- [z](z.md): " + strings.Repeat("q", 100000)
	if err := memAdd([]string{"z", line}); err == nil {
		t.Fatal("a record set past the record-file limit was accepted")
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) || !bytes.Equal(after, before) {
		t.Fatalf("the index changed under a refusal: %d -> %d bytes", len(before), len(after))
	}
}

// Item 4: the inbox's text printed on a claim is bounded.
func TestWriteMessagesPrintsABoundedAmount(t *testing.T) {
	s := lease.Store{Dir: t.TempDir()}
	text := strings.Repeat("x", lease.MaxMessageText)
	for i := 0; i < 100; i++ {
		if _, err := s.Tell("o/r", "sender-1111", text); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	writeMessages(&out, &errOut, s, "o/r")
	if out.Len() > 20*1024 {
		t.Fatalf("printed %d bytes of 130 messages, want at most 20 KiB", out.Len())
	}
	if !strings.Contains(out.String(), "more message(s) not shown") {
		t.Errorf("the hidden messages were not counted:\n%.300s", out.String())
	}
	if n := strings.Count(out.String(), "←"); n > maxShownMessages {
		t.Errorf("%d messages shown, cap %d", n, maxShownMessages)
	}
}

func TestClipKeepsARuneWhole(t *testing.T) {
	got := clip("aé", 2)
	if got != "a…" {
		t.Errorf("clip split a rune: %q", got)
	}
	if clip("abc", 3) != "abc" {
		t.Error("a string at the limit was clipped")
	}
}
