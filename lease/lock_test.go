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

func ageLock(t *testing.T, lp string) {
	t.Helper()
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lp, old, old); err != nil {
		t.Fatal(err)
	}
}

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

// The lock holder is named in the timeout, so a person can act on a holder that
// is stopped but alive (it keeps the lock until it dies, by design).
func TestTimeoutNamesTheHolder(t *testing.T) {
	shortLocks(t)
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	_, err = s.lock(p)
	if err == nil || !strings.Contains(err.Error(), "held by pid="+strconv.Itoa(os.Getpid())) || !strings.Contains(err.Error(), "host=") {
		t.Fatalf("the error must name the holder: %v", err)
	}
}

// A flock taken on a sidecar that was unlinked and recreated while we waited
// excludes nobody: it is let go and the file that is there is locked instead.
func TestLockOnAReplacedSidecarIsLetGo(t *testing.T) {
	shortLocks(t)
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	fp := p + ".lock.flock"
	old, err := os.OpenFile(fp, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := os.Remove(fp); err != nil { // unlinked: old is an orphan inode
		t.Fatal(err)
	}
	if err := tryHold(old, fp, p+".lock", "flock:x"); !errors.Is(err, errReopen) {
		t.Fatalf("a missing sidecar: %v", err)
	}
	if err := os.WriteFile(fp, nil, 0o644); err != nil { // recreated: a different inode
		t.Fatal(err)
	}
	if err := tryHold(old, fp, p+".lock", "flock:x"); !errors.Is(err, errReopen) {
		t.Fatalf("a replaced sidecar: %v", err)
	}
	if _, err := os.Stat(p + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a lock was made on the orphan: %v", err)
	}

	// And through lock(): the first flock lands on an orphan, then it recovers.
	saved := flockTry
	t.Cleanup(func() { flockTry = saved })
	once := true
	flockTry = func(f *os.File) (bool, error) {
		ok, err := saved(f)
		if once {
			once = false
			os.Remove(fp) // replaced after we opened it, before we checked
			os.WriteFile(fp, nil, 0o644)
		}
		return ok, err
	}
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatalf("lock must recover from a replaced sidecar: %v", err)
	}
	unlock()
}

// exitedPid is the pid of a child that has run and been reaped.
func exitedPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func TestHolderDeadReadsTheToken(t *testing.T) {
	host, _ := os.Hostname()
	host = hostLabel(host)
	live := strconv.Itoa(os.Getpid())
	gonePid := exitedPid(t)
	gone := strconv.Itoa(gonePid)
	for tok, want := range map[string]bool{
		"flock:pid=" + gone + " host=" + host + " r": !pidAlive(gonePid),
		"flock:pid=" + live + " host=" + host + " r": false, // alive
		"flock:pid=" + gone + " host=elsewhere r":    false, // another machine
		"flock:pid=x host=" + host + " r":            false,
		"flock:pid=0 host=" + host + " r":            false,
		"flock:pid=" + gone + " r":                   false, // too few fields
		"flock:" + gone + " host=" + host + " r":     false, // no pid=
		"flock:pid=" + gone + " " + host + " r":      false, // no host=
	} {
		if got := holderDead(tok); got != want {
			t.Errorf("holderDead(%q) = %v, want %v", tok, got, want)
		}
	}
	// with every process reported dead, only a well-formed local token is dead
	saved := pidAliveFn
	pidAliveFn = func(int) bool { return false }
	t.Cleanup(func() { pidAliveFn = saved })
	for tok, want := range map[string]bool{
		"flock:pid=7 host=" + host + " r":       true,
		"flock:pid=x host=" + host + " r":       false,
		"flock:pid=0 host=" + host + " r":       false,
		"flock:pid=-3 host=" + host + " r":      false,
		"flock:pid=7 host=elsewhere r":          false,
		"flock:pid=7 host=" + host + " r extra": false,
		"7 host=" + host + " r":                 false, // a bare number is no token
		"flock:pid=7 r":                         false,
		"flock:7 host=" + host + " r":           false,
		"flock:pid=7 " + host + " r":            false,
		"flock:":                                false,
		"":                                      false,
	} {
		if got := holderDead(tok); got != want {
			t.Errorf("(all dead) holderDead(%q) = %v, want %v", tok, got, want)
		}
	}
	if hostLabel("") != "unknown" || hostLabel("h") != "h" {
		t.Fatal("hostLabel")
	}
}

// Proof of death is sometimes impossible (reused pid, renamed host): a lock file
// of ours older than lockAbandon is removed anyway, under the current flock; a
// young one with a live pid is not.
func TestAbandonedLockIsRemovedAndAYoungLiveOneIsNot(t *testing.T) {
	shortLocks(t)
	host, _ := os.Hostname()
	host = hostLabel(host)
	live := "flock:pid=" + strconv.Itoa(os.Getpid()) + " host=" + host + " r"
	day := time.Now().Add(-24 * time.Hour)
	for name, c := range map[string]struct {
		body string
		age  time.Time
		gone bool
	}{
		"a day old, live pid, same host": {live, day, flockExcludes},
		"a day old, another host":        {"flock:pid=1 host=elsewhere r", day, flockExcludes},
		"a day old, unreadable":          {"flock:", day, flockExcludes},
		"fresh, live pid":                {live, time.Now(), false},
		"fresh, another host":            {"flock:pid=1 host=elsewhere r", time.Now(), false},
		"a minute less a bit, live pid":  {live, time.Now().Add(-lockAbandon / 2), false},
	} {
		s := Store{Dir: t.TempDir()}
		p := s.path("o/r")
		if err := os.WriteFile(p+".lock", []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p+".lock", c.age, c.age); err != nil {
			t.Fatal(err)
		}
		waitFor(c.gone)
		unlock, err := s.lock(p)
		if c.gone != (err == nil) {
			t.Errorf("%s: lock error %v, want removed=%v", name, err, c.gone)
		}
		if err == nil {
			unlock()
		}
	}
}

// A holder that fell back holds no OS lock, so its lock file says `noflock:`, and
// nobody breaks it on the one-minute rule: it is judged like any O_EXCL lock, by
// a dead pid on this host or by lockStale, no worse than v0.15.x and no better.
func TestNoflockHolderIsJudgedLikeAnOExclLock(t *testing.T) {
	shortLocks(t)
	host, _ := os.Hostname()
	host = hostLabel(host)
	saved := flockTry
	t.Cleanup(func() { flockTry = saved })

	// a fallback holder writes the marker and its unlock removes the file
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	flockTry = func(*os.File) (bool, error) { return false, errNoFlock }
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p + ".lock"); !strings.HasPrefix(string(b), "noflock:pid="+strconv.Itoa(os.Getpid())) {
		t.Fatalf("a fallback holder's token: %q", b)
	}
	unlock()
	if _, err := os.Stat(p + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unlock left a noflock lock file: %v", err)
	}
	flockTry = saved

	live := "noflock:pid=" + strconv.Itoa(os.Getpid()) + " host=" + host + " r"
	deadPid := exitedPid(t)
	dead := "noflock:pid=" + strconv.Itoa(deadPid) + " host=" + host + " r"
	stale := lockStale
	t.Cleanup(func() { lockStale = stale })
	lockStale = time.Hour // so a minute-old file is removed only by the one-minute rule
	day := time.Now().Add(-24 * time.Hour)
	for name, c := range map[string]struct {
		body string
		age  time.Time
		gone bool
	}{
		"fresh, live pid":                 {live, time.Now(), false},
		"fresh, another host":             {"noflock:pid=1 host=elsewhere r", time.Now(), false},
		"a minute old, live pid":          {live, time.Now().Add(-lockAbandon - time.Second), false},
		"a day old, live pid (lockStale)": {live, day, true},
		"a day old, another host":         {"noflock:pid=1 host=elsewhere r", day, true},
		"fresh, dead pid on this host":    {dead, time.Now(), !pidAlive(deadPid)},
	} {
		s := Store{Dir: t.TempDir()}
		p := s.path("o/r")
		if err := os.WriteFile(p+".lock", []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p+".lock", c.age, c.age); err != nil {
			t.Fatal(err)
		}
		waitFor(c.gone)
		unlock, err := s.lock(p)
		if c.gone != (err == nil) {
			t.Errorf("%s: lock error %v, want removed=%v", name, err, c.gone)
		}
		if err == nil {
			unlock()
		}
	}
}

// While we hold the lock, the OS lock really is held (not only the lock file),
// and a busy flock is busy even before its holder has made the lock file.
func TestHeldLockHoldsTheFlockAndBusyIsBusy(t *testing.T) {
	shortLocks(t)
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatal(err)
	}
	if flockExcludes {
		g, err := os.OpenFile(p+".lock.flock", os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _ := flockTry(g); ok {
			t.Fatal("the flock was not held after lock returned")
		}
		g.Close()
	}
	unlock()

	saved := flockTry
	t.Cleanup(func() { flockTry = saved })
	flockTry = func(*os.File) (bool, error) { return false, nil }
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("a busy flock must wait even with no lock file: %v", err)
	}
	if _, err := os.Stat(p + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a lock file was made without the flock: %v", err)
	}
}

// A holder whose sidecar was unlinked under it still excludes while it lives,
// because its lock file names a live process; after it dies, the next taker gets in.
func TestUnlinkedSidecarDoesNotLetALiveHolderBeBroken(t *testing.T) {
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
	if err := os.Remove(p + ".lock.flock"); err != nil {
		t.Fatal(err)
	}
	saved := lockWait
	lockWait = 100 * time.Millisecond
	t.Cleanup(func() { lockWait = saved })
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("a live holder must exclude though its sidecar was unlinked: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	lockWait = 5 * time.Second
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatalf("a dead holder must not keep the lock: %v", err)
	}
	unlock()
}

// Where flock is not supported the call falls back to the O_EXCL file alone: it
// still excludes, and a leftover of ours is no longer taken to be dead.
func TestLockFallsBackWhereFlockIsUnsupported(t *testing.T) {
	shortLocks(t)
	s := Store{Dir: t.TempDir()}
	p := s.path("o/r")
	saved := flockTry
	t.Cleanup(func() { flockTry = saved })
	flockTry = func(*os.File) (bool, error) { return false, errNoFlock }
	unlock, err := s.lock(p)
	if err != nil {
		t.Fatalf("must fall back, not fail: %v", err)
	}
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("the O_EXCL file must still exclude: %v", err)
	}
	unlock()
	// a fresh leftover with our prefix proves nothing without the flock
	if err := os.WriteFile(p+".lock", []byte("flock:pid=1 host=x y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lock(p); err == nil || !strings.Contains(err.Error(), "lock held") {
		t.Fatalf("a fresh lock must not be removed: %v", err)
	}
	lockStale = time.Second
	ageLock(t, p+".lock")
	waitFor(true)
	unlock, err = s.lock(p)
	if err != nil {
		t.Fatalf("an old one is removed: %v", err)
	}
	unlock()
}
