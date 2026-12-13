package lease

import "bytes"

// Caps on how many lines a reader PARSES, whatever the size of the file: a file
// of a megabyte holds 349,525 lines of `{}`, and parsing each one cost 699,357
// allocations and 582,075,840 bytes per read. The newest lines are the ones kept,
// because both logs are appended to; older ones are counted, never parsed.
//
// They are variables, never assigned outside a test: a test lifts one to measure
// the same input with and without the cap, in the same binary.
var (
	// maxMessageLines is how many of the newest non-blank lines of an inbox
	// Messages parses. Tell refuses past maxMessagesFile (1 MiB) of inbox, and a
	// message is at least ~40 bytes, so a file this tool wrote is far below it.
	maxMessageLines = 1024
	// maxTakeLines is how many of the newest non-blank lines Takes parses, across
	// the rotated log and the current one together.
	maxTakeLines = 4096
)

// tailLines returns the newest n non-blank lines of b, oldest first, and the
// number of older non-blank lines it did not return. It scans backwards and
// allocates one slice of at most n entries, whatever b holds.
func tailLines(b []byte, n int) (lines [][]byte, older int) {
	picked := make([][]byte, 0, min(n, 64))
	end := len(b)
	for end > 0 {
		start := bytes.LastIndexByte(b[:end], '\n') + 1
		line := bytes.TrimSpace(b[start:end])
		end = start - 1
		if len(line) == 0 {
			continue
		}
		if len(picked) == n {
			older++
			continue
		}
		picked = append(picked, line)
	}
	// reverse into file order
	for i, j := 0, len(picked)-1; i < j; i, j = i+1, j-1 {
		picked[i], picked[j] = picked[j], picked[i]
	}
	return picked, older
}
