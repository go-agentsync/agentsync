//go:build js || wasip1

package lease

// openNonBlock: these two ports are the exception, so they are the ones named.
// Their syscall package defines no O_NONBLOCK (measured 2026-12-13 with
// GOOS=js GOARCH=wasm and GOOS=wasip1 GOARCH=wasm: the build refused the
// symbol), and neither offers an open-time substitute. What each has instead,
// read in go1.27.5's own sources: wasip1 implements SetNonblock through
// fd_fdstat_set_flags (syscall_wasip1.go:470), and js declares SetNonblock as a
// bare `return nil` that sets nothing at all (net_js.go:69-71). Both run AFTER
// the open, so neither can defend an open that never returns, and on js the
// call would not defend anything whenever it ran. Zero is the identity for the
// OR in readAtMost, so these two ports go without this guard.
//
// ⛔ This paragraph used to end "and neither has mkfifo, so there is no
// blocking open to defend against here". That was an unverified platform
// claim of exactly the kind this file exists to correct: no syscall.Mkfifo
// means the GUEST cannot create a FIFO, not that a wasip1 preopened HOST
// directory cannot already contain one. The descriptor-kind check after the
// open (the !IsRegular refusal at lease.go:883) still rejects a FIFO; what is
// missing on these two ports is only the defence against the open itself
// blocking before that check is ever reached.
const openNonBlock = 0
