package lease

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnIndexIsReadAndReplacedWholeKeepingItsMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "MEMORY.md")
	if err := os.WriteFile(p, []byte("old\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteIndexFile(p, []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadIndexFile(p); err != nil || string(b) != "new\n" {
		t.Fatalf("read back %q, %v", b, err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("the index lost its mode: %v, %v", fi.Mode(), err)
	}
	if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 1 {
		t.Errorf("a temporary file was left beside the index: %d entries", len(es))
	}
}

// What a record or the environment names is refused by name when it is not an
// index this tool may touch -- and the bytes on the disk say nothing was written.
func TestAnIndexThatIsNotAnIndexIsRefusedAndNeverWritten(t *testing.T) {
	dir := t.TempDir()
	keep := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteIndexFile(other, bytes.Repeat([]byte("x"), 64)); !errors.Is(err, ErrUnread) {
		t.Errorf("a file that is not an .md index was written: %v", err)
	}
	if string(keep(other)) != "mine\n" {
		t.Error("the refused write changed the file")
	}

	md := filepath.Join(dir, "x.md")
	if err := os.WriteFile(md, []byte("keep\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := WriteIndexFile(md, []byte("new\n")); !errors.Is(err, ErrUnread) || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("a read-only index was replaced: %v", err)
	}
	if string(keep(md)) != "keep\n" {
		t.Error("the refused write changed the read-only index")
	}

	if err := WriteIndexFile(filepath.Join(dir, "absent.md"), []byte("x")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an index that is not there was created: %v", err)
	}
	if err := WriteIndexFile(md[:len(md)-3]+"d.md", nil); err == nil {
		t.Error("a missing file was written")
	}

	big := filepath.Join(dir, "big.md")
	if err := os.WriteFile(big, []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteIndexFile(big, make([]byte, MaxRecordFile+1)); !errors.Is(err, ErrOversize) {
		t.Errorf("an index past the bound was written: %v", err)
	}
	if string(keep(big)) != "ok\n" {
		t.Error("the oversize write changed the index")
	}
	if err := os.WriteFile(big, make([]byte, MaxRecordFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIndexFile(big); !errors.Is(err, ErrOversize) {
		t.Errorf("an index past the bound was read: %v", err)
	}

	if err := os.Mkdir(filepath.Join(dir, "d.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIndexFile(filepath.Join(dir, "d.md")); !errors.Is(err, ErrUnread) {
		t.Errorf("a directory was read as an index: %v", err)
	}
	if err := WriteIndexFile(filepath.Join(dir, "d.md"), []byte("x")); !errors.Is(err, ErrUnread) {
		t.Errorf("a directory was written as an index: %v", err)
	}
}

// A link is refused, for the index and for the record file alike: following one
// returned 33 bytes from outside the store, and a write through one replaced a
// file the link's owner never meant to hand over.
func TestALinkIsNotFollowedToReadOrReplaceARecordOrAnIndex(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("outside the store, 33 bytes....\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "owner.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if b, err := ReadRecordFile(link); !errors.Is(err, ErrUnread) || b != nil {
		t.Errorf("ReadRecordFile followed a link: %q, %v", b, err)
	}
	if b, err := ReadIndexFile(link); !errors.Is(err, ErrUnread) || b != nil {
		t.Errorf("ReadIndexFile followed a link: %q, %v", b, err)
	}
	if err := WriteIndexFile(link, []byte("x")); !errors.Is(err, ErrUnread) {
		t.Errorf("WriteIndexFile wrote through a link: %v", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "outside the store, 33 bytes....\n" {
		t.Errorf("the file behind the link changed: %q", b)
	}
	if _, err := ReadRecordFile(filepath.Join(dir, "absent.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an absent record is no longer os.ErrNotExist: %v", err)
	}
}
