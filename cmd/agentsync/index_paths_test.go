package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A record names the index it was written for, and the record is a file other
// sessions can write: the name is as untrusted as any input. A record naming a
// file that is not an .md index was WRITTEN (33 to 64 bytes), and one naming a
// FIFO hung mem-verify. Now both are refused by name, and the bytes say so.
func TestMemVerifyRefusesARecordNamingAFileThatIsNotAnIndex(t *testing.T) {
	dir, _ := memEnv(t)
	other := filepath.Join(t.TempDir(), "notes.txt")
	const mine = "not an index, keep\n"
	if err := os.WriteFile(other, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	// The memory file exists beside the named index, so the verdict is "missing"
	// and the repair would write the line into the named file.
	if err := os.WriteFile(filepath.Join(filepath.Dir(other), "m.md"), []byte("---\ndescription: d\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = dir
	if err := saveRecords([]record{{Name: "m", Line: "- [m](m.md): d", Index: other, Added: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	err := memVerify(nil)
	if err == nil || !strings.Contains(err.Error(), "notes.txt") {
		t.Fatalf("got %v, want a refusal naming the file", err)
	}
	if b, _ := os.ReadFile(other); string(b) != mine {
		t.Errorf("a file that is not an index was written: %q", b)
	}
}

// mem-add must fail BEFORE it writes the index when the session's records
// cannot be read: it used to write the index line and then exit 1 (21 to 52
// bytes of partial write behind a failure).
func TestMemAddWritesNothingWhenTheRecordsCannotBeRead(t *testing.T) {
	_, index := memEnv(t)
	if err := os.MkdirAll(recordPath(), 0o755); err != nil { // a directory where the record file belongs
		t.Fatal(err)
	}
	before := indexText(t, index)
	if err := memAdd([]string{"m", "- [m](m.md): d"}); err == nil {
		t.Fatal("an unreadable record was not reported")
	}
	if got := indexText(t, index); got != before {
		t.Errorf("the index was written behind a failure: %d -> %d bytes", len(before), len(got))
	}
}

func TestMemAddRefusesAnIndexThatIsALink(t *testing.T) {
	dir, index := memEnv(t)
	real := filepath.Join(dir, "real.md")
	if err := os.Rename(index, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, index); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	before, _ := os.ReadFile(real)
	if err := memAdd([]string{"m", "- [m](m.md): d"}); err == nil {
		t.Fatal("an index that is a link was written through")
	}
	if after, _ := os.ReadFile(real); string(after) != string(before) {
		t.Error("the file behind the link changed")
	}
}
