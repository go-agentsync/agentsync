package lease

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockHelperEnv makes this test binary act as a child process that takes the
// lock on the store directory it names; see TestMain and lockHelper.
const lockHelperEnv = "AGENTSYNC_LOCK_HELPER"

// lockHelper is the child: LOCK_MODE "count" adds 1 to a counter file N times,
// each under the lock; "hold" takes the lock, says so, and sits on it.
func lockHelper() {
	lockWait = time.Minute
	s := Store{Dir: os.Getenv(lockHelperEnv)}
	p := s.path("o/r")
	if os.Getenv("LOCK_MODE") == "hold" {
		if _, err := s.lock(p); err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(3)
		}
		os.Stdout.WriteString("ready\n")
		time.Sleep(time.Minute)
		return
	}
	n, _ := strconv.Atoi(os.Getenv("LOCK_N"))
	for i := 0; i < n; i++ {
		unlock, err := s.lock(p)
		if err != nil {
			os.Stderr.WriteString(err.Error())
			os.Exit(3)
		}
		b, _ := os.ReadFile(p + ".counter")
		c, _ := strconv.Atoi(string(b))
		time.Sleep(50 * time.Microsecond) // widen the read-modify-write window
		_ = os.WriteFile(p+".counter", []byte(strconv.Itoa(c+1)), 0o644)
		unlock()
	}
}

func helper(t *testing.T, dir, mode string, n int) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), lockHelperEnv+"="+dir, "LOCK_MODE="+mode, "LOCK_N="+strconv.Itoa(n))
	return cmd
}

// Exclusion between PROCESSES: with no lock the counter loses updates.
func TestProcessesExcludeEachOther(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	const procs, each = 4, 100
	var wg sync.WaitGroup
	for i := 0; i < procs; i++ {
		cmd := helper(t, dir, "count", each)
		var out strings.Builder
		cmd.Stderr = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := cmd.Wait(); err != nil {
				t.Errorf("child: %v %s", err, out.String())
			}
		}()
	}
	wg.Wait()
	b, _ := os.ReadFile(s.path("o/r") + ".counter")
	if string(b) != strconv.Itoa(procs*each) {
		t.Fatalf("counter = %s, want %d: two processes held the lock at once", b, procs*each)
	}
}

// A holder killed with SIGKILL leaves its lock file behind, younger than
// lockStale; the OS has released the flock, so the next taker does not wait for
// the file to age.
func TestKilledHolderReleasesTheLock(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	p := s.path("o/r")
	cmd := helper(t, dir, "hold", 0)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("holder: %q %v", line, err)
	}
	saved := lockWait
	lockWait = 100 * time.Millisecond
	t.Cleanup(func() { lockWait = saved })
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("a live holder in another process must exclude: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if _, err := os.Stat(p + ".lock"); err != nil {
		t.Fatalf("the killed holder should have left its lock file: %v", err)
	}
	lockWait = 5 * time.Second
	start := time.Now()
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatalf("a killed holder must not keep the lock: %v", err)
	}
	unlock()
	if d := time.Since(start); d >= lockStale {
		t.Fatalf("took %v: waited for the lock file to age", d)
	}
}

// #54 item 2, adapted: an older release took our lock over as stale and made its
// own; our unlock, when we resume, must not remove it.
func TestUnlockAfterTakeoverKeepsTheNewHoldersLock(t *testing.T) {
	shortLocks(t)
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	unlockA, err := s.lock(p)
	if err != nil {
		t.Fatal(err)
	}
	// the old release removes A's file by name and creates its own
	if err := os.Remove(p + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+".lock", []byte("lock"), 0o644); err != nil {
		t.Fatal(err)
	}
	unlockA() // A wakes up
	if b, err := os.ReadFile(p + ".lock"); err != nil || string(b) != "lock" {
		t.Fatalf("A's unlock removed the new holder's lock: %q %v", b, err)
	}
	// and while that old-release lock is live, a new release waits for it
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("a live lock of an older release must exclude: %v", err)
	}
	if _, err := os.Stat(p + ".lock"); err != nil {
		t.Fatalf("a live lock was removed: %v", err)
	}
}

// The wait ends at lockWait by the clock, not only at the poll bound.
func TestLockGivesUpAtLockWait(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	saved := lockWait
	lockWait = 100 * time.Millisecond
	t.Cleanup(func() { lockWait = saved })
	start := time.Now()
	_, err = s.lock(p)
	if err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("want lock held, got %v", err)
	}
	if d := time.Since(start); d < lockWait || d > 10*lockWait {
		t.Fatalf("gave up after %v, want about %v", d, lockWait)
	}
}

// Real errors come back as themselves, release the flock, and are not reported
// as "lock held".
func TestLockReportsRealErrorsAndLetsGo(t *testing.T) {
	shortLocks(t)
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	boom := errors.New("injected: no space left on device")

	savedTry := flockTry
	flockTry = func(*os.File) (bool, error) { return false, boom }
	noop, err := s.lock(p)
	noop() // the unlock of a failed lock is never nil, and does nothing
	flockTry = savedTry
	if !errors.Is(err, boom) {
		t.Fatalf("flock error: %v", err)
	}

	savedW := tmpWrite
	tmpWrite = func(*os.File, []byte) error { return boom }
	_, err = s.lock(p)
	tmpWrite = savedW
	if !errors.Is(err, boom) {
		t.Fatalf("create error: %v", err)
	}
	unlock, err := s.lock(p) // the failed attempt did not keep the flock
	if err != nil {
		t.Fatalf("the failed attempt kept the lock: %v", err)
	}
	unlock()
}
