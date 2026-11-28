package lease

import (
	"os"
	"testing"
	"time"
)

// TestMain shortens the lock wait for the whole package. A lock that is leaked
// (the failure a mutated lock() produces) then costs a second per later call
// instead of three, so the suite goes red at once rather than appearing to hang.
//
// It is also the entry of the child processes the lock tests start: the test
// binary re-executes itself with lockHelperEnv set (see lock_test.go).
func TestMain(m *testing.M) {
	lockWait = time.Second
	if os.Getenv(lockHelperEnv) != "" {
		lockHelper()
		os.Exit(0)
	}
	os.Exit(m.Run())
}
