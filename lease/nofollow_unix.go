//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly || solaris || illumos || aix || wasip1

package lease

import "syscall"

// openNoFollow makes an open refuse a symbolic link at the final name (ELOOP).
// Files this tool OPENS FOR WRITING in the shared store -- the inbox, the take
// log, a lock's sidecar -- are regular files it made, so a link at one of those
// names was put there by someone else, and following it writes outside the store.
const openNoFollow = syscall.O_NOFOLLOW
