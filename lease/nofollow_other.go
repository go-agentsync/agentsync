//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly)

package lease

// openNoFollow: the ports whose syscall package has no O_NOFOLLOW go without
// the flag (Windows opens a link only through a reparse point this tool never
// creates). The complement of nofollow_unix.go, so the two cannot drift apart.
const openNoFollow = 0
