package lease

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// lstat is os.Lstat as a seam: a test swaps the path for a link between this
// check and the open that follows it.
var lstat = os.Lstat

// refuseNotRegular refuses, by name, a path that is anything but a regular
// file: a FIFO, a device, a directory, or a symbolic link (whose target this
// tool did not choose). A path that is not there is left to the caller.
func refuseNotRegular(p string) error {
	_, err := regularInfo(p)
	return err
}

// regularInfo is the Lstat of a path that must be a regular file.
func regularInfo(p string) (os.FileInfo, error) {
	fi, err := lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file (%s), which this tool will not follow", ErrUnread, named(p), fi.Mode().Type())
	}
	return fi, nil
}

// The two steps after staging, as seams: neither can be made to fail on a real
// filesystem the owner of the file controls.
var (
	indexChmod  = os.Chmod
	indexRename = os.Rename
)

// ReadIndexFile reads a memory index (MEMORY.md): bounded by MaxRecordFile,
// opened without blocking, and refused by name when it is not a regular file --
// the path comes from a record or from the environment, so it is as untrusted
// as the record file itself. os.ReadFile on a FIFO there never returned.
func ReadIndexFile(p string) ([]byte, error) {
	if err := refuseNotRegular(p); err != nil {
		return nil, err
	}
	return readAtMostWith(p, MaxRecordFile, openNoFollow)
}

// WriteIndexFile replaces an index that already exists, whole or not at all.
// It refuses a name that does not end in ".md" (a record could otherwise point
// the write at any file the user owns) and anything that is not a regular file
// there already, and it keeps the file's permission bits.
func WriteIndexFile(p string, b []byte) error {
	if !strings.HasSuffix(p, ".md") {
		return fmt.Errorf("%w: %s is not a markdown index (.md), so this tool will not write it", ErrUnread, named(p))
	}
	fi, err := regularInfo(p)
	if err != nil {
		return err
	}
	if len(b) > MaxRecordFile {
		return fmt.Errorf("%w: %s would be %d bytes, past the %d every reader accepts", ErrOversize, named(p), len(b), MaxRecordFile)
	}
	// A read-only index is the owner saying "do not write here"; renaming over
	// it would go around that, because rename needs the directory, not the file.
	if fi.Mode().Perm()&0o200 == 0 {
		return fmt.Errorf("%w: %s is read-only (%s), so this tool will not replace it", ErrUnread, named(p), fi.Mode().Perm())
	}
	tmp, err := stageTemp(filepath.Dir(p), b)
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := indexChmod(tmp, fi.Mode().Perm()); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := indexRename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
