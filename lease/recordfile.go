package lease

import (
	"fmt"
	"os"
	"path/filepath"
)

// MaxRecordFile bounds a session's record file (sessions/<owner>.json) for the
// reader and, through WriteRecordFile, for every writer: a record this tool
// could not read back is one mem-verify would refuse.
const MaxRecordFile = 1 << 20

// ReadRecordFile reads a record file opened without blocking, refused by name
// when it is not a regular file, and refused past MaxRecordFile -- never
// os.ReadFile, which waits on a FIFO for ever and holds a file of any size in
// memory. Reading at most MaxRecordFile+1 bytes is what bounds the cost.
//
// A symbolic link is refused too: it names a file this tool did not write, and
// following one returned 33 bytes from outside the store. A path that is not
// there stays os.ErrNotExist, which callers treat as "no record yet".
func ReadRecordFile(p string) ([]byte, error) {
	if err := refuseNotRegular(p); err != nil {
		return nil, err
	}
	return readAtMostWith(p, MaxRecordFile, openNoFollow)
}

// WriteRecordFile replaces the file at p with b, whole or not at all: the bytes
// go to a temporary file of a name nobody can predict (os.CreateTemp, O_EXCL)
// and are renamed into place, so a symlink planted at "<p>.tmp" is neither
// written through nor followed, and a rename onto a link replaces the LINK.
// b larger than MaxRecordFile is refused before anything is written.
func WriteRecordFile(p string, b []byte) error {
	if len(b) > MaxRecordFile {
		return fmt.Errorf("%w: %s would be %d bytes, past the %d every reader accepts", ErrOversize, named(p), len(b), MaxRecordFile)
	}
	tmp, err := stageTemp(filepath.Dir(p), b)
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
