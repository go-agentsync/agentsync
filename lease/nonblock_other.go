//go:build !js && !wasip1

package lease

import "syscall"

// openNonBlock: every other port defines the flag, so the constraint above is
// the complement of the short list in nonblock_wasm.go rather than a second
// enumeration that could drift away from it.
const openNonBlock = syscall.O_NONBLOCK
