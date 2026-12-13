//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || solaris || illumos || aix || wasip1)

package lease

// openNoFollow is ABSENT here: windows, js/wasm and plan9 have no O_NOFOLLOW in
// their syscall package, and os.OpenFile on Windows FOLLOWS a symbolic link or a
// junction at the final name. So on these ports nothing stops a link planted at
// the inbox, takes.log or a lock sidecar from being written through. What covers
// it instead is the directory's permissions (the store is the user's own, and
// anyone who can plant a link there can already edit every lease) and the regular
// file checks made before the write; the README says so. The complement of
// nofollow_unix.go, so the two cannot drift apart.
const openNoFollow = 0
