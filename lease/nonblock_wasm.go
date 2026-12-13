//go:build js || wasip1

package lease

// openNonBlock: these two ports are the exception, so they are the ones named.
// Their syscall package defines no O_NONBLOCK (measured 2026-12-13 with
// GOOS=js GOARCH=wasm and GOOS=wasip1 GOARCH=wasm: the build refused the
// symbol), and neither has mkfifo, so there is no blocking open to defend
// against here. Zero is the identity for the OR in readAtMost.
const openNonBlock = 0
