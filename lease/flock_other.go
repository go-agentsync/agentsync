//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows)

package lease

import "os"

// flockTryOS: this platform has no advisory lock wired in, so the O_EXCL file
// alone excludes, as it did before v0.16.0 (a stale one is then removed by name,
// with the race that implies).
const flockExcludes = false

func flockTryOS(*os.File) (bool, error) { return true, nil }

// pidAlive: unknown here, so a holder is taken to be alive.
func pidAlive(int) bool { return true }

func flockRelease(*os.File) {}
