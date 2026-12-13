//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package lease

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The Lstat before a read is a message, not a guard: a link put at the name
// after it passed must still be refused by the open.
func TestALinkSwappedInAfterTheLstatIsRefusedByTheOpen(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret.md")
	if err := os.WriteFile(secret, []byte("TOP SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "MEMORY.md")
	if err := os.WriteFile(target, []byte("- plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, read := range map[string]func(string) ([]byte, error){
		"ReadIndexFile":  ReadIndexFile,
		"ReadRecordFile": ReadRecordFile,
	} {
		swapped := false
		old := lstat
		lstat = func(p string) (os.FileInfo, error) {
			fi, err := old(p) // the answer a regular file gives...
			if !swapped {
				swapped = true // ...then the name becomes a link before the open
				if rerr := os.Remove(p); rerr != nil {
					t.Fatal(rerr)
				}
				if lerr := os.Symlink(secret, p); lerr != nil {
					t.Skipf("no symlinks here: %v", lerr)
				}
			}
			return fi, err
		}
		b, err := read(target)
		lstat = old
		if err == nil || bytes.Contains(b, []byte("SECRET")) {
			t.Errorf("%s returned %q (err %v) through a link swapped in after the check", name, b, err)
		}
		if err != nil && !errors.Is(err, ErrUnread) {
			t.Errorf("%s: want ErrUnread, got %v", name, err)
		}
		_ = os.Remove(target)
		if err := os.WriteFile(target, []byte("- plain\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
