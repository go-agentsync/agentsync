package lease

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// lockStale is how old a per-lease lock file may get before it is taken to be
// the debris of a process that died inside the critical section, which is a few
// file operations long (it matters only for a holder running a release older than
// v0.16.0; see lock). lockWait is how long a caller polls for a live lock before
// giving up. Variables so a test does not wait three seconds to see the timeout.
var (
	lockStale = 2 * time.Second
	lockWait  = 3 * time.Second
)

// rm removes a file; Store.remove replaces it in a test, because the failure it
// guards against cannot be provoked portably with a real filesystem.
func (s Store) rm(p string) error {
	if s.remove != nil {
		return s.remove(p)
	}
	return os.Remove(p)
}

// lock serialises every read-judge-write on ONE lease file. It is a file made
// with O_EXCL, so it needs nothing from the platform; a lock older than
// lockStale is removed rather than waited on, because a lock that can wedge is
// the outage this package exists to prevent.
//
// The unlock it returns is never nil, so a caller that forgets to look at the
// error still cannot crash on it -- and the tests, which look, can tell.
//
// Exclusion (#54). Between releases >= v0.16.0 it comes from an OS advisory lock
// (flock; LockFileEx on Windows) on a sidecar file, lp+".flock", that is never
// removed. The OS drops it when the holder dies, so these releases need no
// staleness judgement among themselves, and nothing is ever removed by name on
// somebody else's behalf. For releases before v0.16.0, which know only the
// O_EXCL file, the holder ALSO creates that file (lp), holding a token; and while
// it holds the flock it may remove an lp it finds, because
//   - an lp that carries our prefix is the leftover of a holder that died (a live
//     one would still hold the flock), and
//   - any other lp is an old release's, taken once older than lockStale.
//
// Old releases still race EACH OTHER, and can remove a new holder's lp after
// lockStale, exactly as before; the exclusion is complete once every session runs
// >= v0.16.0. unlock removes lp only while it still holds our token, so a lock an
// old release took over is not removed by us.
//
// A real error (no space, too many files, permission) is returned as itself; only
// contention for longer than lockWait is reported as "lock held".
func (s Store) lock(p string) (unlock func(), err error) {
	lp := p + ".lock"
	fp := lp + ".flock"
	host, _ := os.Hostname()
	tok := fmt.Sprintf("%spid=%d host=%s %s", lockPrefix, os.Getpid(), hostLabel(host), newToken())
	deadline := time.Now().Add(lockWait)
	var f *os.File
	// Bounded by the clock AND by a count of polls, so that neither can be
	// mutated into waiting for ever; the count is generous because a poll
	// takes at least a millisecond.
	for poll := 0; poll < 20*int(lockWait/time.Millisecond)+20; poll++ {
		if f == nil {
			var oerr error
			// O_NOFOLLOW: a dangling symlink at the sidecar's name made this
			// O_CREATE create its TARGET, outside the store. And an open that fails
			// names the file and says what to do: a directory here (EISDIR) used to
			// surface as a bare error from every claim and every release.
			if f, oerr = os.OpenFile(fp, os.O_CREATE|os.O_RDWR|openNoFollow, 0o644); oerr != nil {
				return func() {}, fmt.Errorf("lease: the lock file %s cannot be opened (%w): this tool makes it as a regular file, so remove whatever is there by hand", named(fp), reason(oerr))
			}
		}
		err := tryHold(f, fp, lp, tok)
		if errors.Is(err, errReopen) {
			f.Close() // the sidecar was replaced under us: lock the one that is there
			f = nil
			continue
		}
		if err == nil {
			return func() {
				unlockIfMine(lp, tok)
				flockRelease(f)
				f.Close()
			}, nil
		}
		if !errors.Is(err, errBusy) {
			f.Close()
			return func() {}, err
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	f.Close()
	// Name the holder, so a person can act: a holder that is stopped but alive
	// (SIGSTOP, a debugger, a hung disk) keeps its lock until it dies, by design.
	who := ""
	b := readSmall(lp)
	if pid, h, ok := parseToken(string(b)); ok {
		who = fmt.Sprintf(" by pid=%d host=%s", pid, h)
	}
	return func() {}, fmt.Errorf("lease: %s: lock held%s for over %s", filepath.Base(p), who, lockWait)
}

// lockPrefix marks an lp made by a release that also takes the flock; the rest
// of the token is "pid=<n> host=<name> <random>".
const lockPrefix = "flock:"

// noflockPrefix marks the same token written by a holder that fell back to the
// O_EXCL file alone (no flock on this file system, or no lock wired in here).
const noflockPrefix = "noflock:"

var (
	errBusy = errors.New("lease: lock busy")
	// errReopen: the flock was taken on a sidecar that is no longer the file at
	// that name (unlinked and recreated while we waited), so it excludes nobody.
	errReopen = errors.New("lease: lock file replaced")
	// errNoFlock: this file system cannot flock (SMB, some FUSE): the call falls
	// back to the O_EXCL file alone.
	errNoFlock = errors.New("lease: no advisory locks here")
)

// flockTry is the platform's non-blocking exclusive lock; a variable so a test
// can make it fail, which a real filesystem cannot be made to do portably.
var flockTry = flockTryOS

// tryHold takes the flock and then lp. It returns nil holding both, errBusy
// holding neither, or the real error holding neither.
func tryHold(f *os.File, fp, lp, tok string) error {
	ok, err := flockTry(f)
	excludes := flockExcludes
	if errors.Is(err, errNoFlock) {
		ok, err, excludes = true, nil, false // O_EXCL alone, and a leftover of ours proves nothing
	}
	if err != nil {
		return err
	}
	if !ok {
		return errBusy
	}
	if excludes && !sameFile(f, fp) {
		flockRelease(f)
		return errReopen
	}
	// Without an OS lock the file is all there is, and it says so: a `noflock:`
	// holder is not excluded by anybody's flock, so nobody may break it on age
	// alone as a flock holder's (see lockAbandon).
	body := tok
	if !excludes {
		body = noflockOf(tok)
	}
	err = createExclusive(lp, []byte(body))
	if err == nil {
		return nil
	}
	defer flockRelease(f)
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	// Whatever holds the name must be a file this tool could have made. A
	// directory (os.Remove below fails on a non-empty one) or a symlink was put
	// there by someone else, and waiting lockWait for it to go away reported
	// "lock held" for ever, with no holder to name.
	if li, lerr := os.Lstat(lp); lerr == nil && !li.Mode().IsRegular() {
		return fmt.Errorf("lease: the lock %s is %s, not a regular file this tool made: remove it by hand", named(lp), li.Mode().Type())
	}
	// lp exists and we hold the flock: only an old release can be inside.
	// A lock of ours is removed when its holder is provably gone (this host, no
	// such process), or, holding the flock of the CURRENT sidecar, when it is
	// older than lockAbandon. A young one with a live pid stays: the flock alone
	// cannot say the holder is dead, because a sidecar that was unlinked and
	// recreated lets us take it while the holder lives.
	b := readSmall(lp)
	//
	// A `noflock:` lock file (its holder fell back, so it holds no OS lock) is
	// judged as the fallback judges any O_EXCL lock: its pid dead on this host, or
	// older than lockStale like an old-format lock. That is no worse than v0.15.x
	// for such a holder, and no better.
	if holderDead(string(b)) ||
		(strings.HasPrefix(string(b), lockPrefix) && excludes && olderThan(lp, lockAbandon)) ||
		isStale(lp) && !(strings.HasPrefix(string(b), lockPrefix) && excludes) {
		os.Remove(lp)
	}
	return errBusy
}

// noflockOf is the token of a holder that fell back, from its flock token.
func noflockOf(tok string) string { return noflockPrefix + strings.TrimPrefix(tok, lockPrefix) }

// pidAliveFn is the platform's process probe; a variable so a test can say
// "dead" for any pid and see which tokens still read as held.
var pidAliveFn = pidAlive

// parseToken reads "flock:pid=<n> host=<name> <random>". It never panics and says
// ok=false for anything else: too few or too many fields, a missing key, a pid
// that is not a positive number.
func parseToken(tok string) (pid int, host string, ok bool) {
	f := strings.Fields(tok)
	if len(f) != 3 || !strings.HasPrefix(f[1], "host=") {
		return 0, "", false
	}
	num, found := strings.CutPrefix(f[0], lockPrefix+"pid=")
	if !found {
		num, found = strings.CutPrefix(f[0], noflockPrefix+"pid=")
	}
	pid, err := strconv.Atoi(num)
	if !found {
		return 0, "", false
	}
	if err != nil || pid <= 0 {
		return 0, "", false
	}
	return pid, f[1][len("host="):], true
}

// lockAbandon is the age at which a lock file of ours is taken to be abandoned
// whatever its token says. The critical sections take milliseconds, so this
// breaks a live holder only if someone deleted its sidecar AND it then stalled
// for over a minute; it exists because proof of death is sometimes impossible (a
// reused pid, a host renamed by DHCP, a zombie, EPERM) and a lock that waited
// for proof would wedge the resource for ever.
const lockAbandon = time.Minute

// holderDead is true when the token names this host and a process that is gone.
// Unreadable, another host or a live (or reused) pid is not dead: a wrong answer
// here only makes a taker wait, and lockAbandon ends that wait.
func holderDead(tok string) bool {
	pid, h, ok := parseToken(tok)
	host, _ := os.Hostname()
	return ok && h == hostLabel(host) && !pidAliveFn(pid)
}

// hostLabel keeps the token's three fields apart when the name is empty.
func hostLabel(h string) string {
	if h == "" {
		return "unknown"
	}
	return h
}

// sameFile is true when the open file f is the one now at path p. A flock taken
// on an inode that has since been unlinked excludes nobody.
func sameFile(f *os.File, p string) bool {
	a, aerr := f.Stat()
	b, berr := os.Stat(p)
	return aerr == nil && berr == nil && os.SameFile(a, b)
}

// isStale is true when the file at p exists and is older than lockStale.
func isStale(p string) bool { return olderThan(p, lockStale) }

// olderThan is true when the file at p exists and was last written over d ago.
func olderThan(p string, d time.Duration) bool {
	info, err := os.Stat(p)
	return err == nil && time.Since(info.ModTime()) > d
}

// newToken is a random identity for one lock acquisition.
func newToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails since Go 1.24
	return hex.EncodeToString(b[:])
}

// unlockIfMine removes the lock file only while it still holds tok.
func unlockIfMine(lp, tok string) {
	if got := readSmall(lp); string(got) == tok || string(got) == noflockOf(tok) {
		os.Remove(lp)
	}
}

// takeOver is the part of Acquire that runs when the lease file exists: extend
// our own, refuse a live other, or replace a takeable one. body is l, already
// marshalled. done is false when the file vanished or was torn and the caller
// should try the create again.
func (s Store) takeOver(p string, body []byte, l Lease, owner string, now time.Time) (got Lease, done bool, err error) {
	unlock, err := s.lock(p)
	if err != nil {
		return Lease{}, false, err
	}
	defer unlock()
	cur, rerr := s.read(p)
	if errors.Is(rerr, os.ErrNotExist) {
		return Lease{}, false, nil // gone since the create failed: try the create again
	}
	if errors.Is(rerr, ErrUnread) {
		// ⛔ A FILE WE DECLINED TO READ IS NOT A FILE NOBODY HOLDS. Below, any
		// other read error leaves cur the zero Lease -- which has expired, so the
		// file is removed and the resource taken. That is right for a torn record
		// -- it was READ, and what came back was not a lease -- and WRONG for every
		// file in ErrUnread, whose contents nobody here has seen: it may be a
		// complete, live claim that merely broke a bound or sat on a disk that
		// answered EIO. The size refusal was added to this package before this
		// branch was, and for one commit it did exactly that: a holder with a long
		// --note lost its lease silently, and not even takes.log recorded it.
		//
		// Refusing wedges the resource until a human removes the file. That is the
		// lesser failure by a wide margin, and unlike the theft it is visible: the
		// error names the file. agentsync itself can no longer write one (see
		// fitsOnDisk), so reaching this means another program put it there.
		return Lease{}, false, fmt.Errorf("%w: remove it by hand once you know what wrote it -- this tool will not take a resource over a file it did not read", rerr)
	}
	// Any other read error leaves cur the zero Lease, which has expired: a
	// half-written file is taken like a stale one rather than wedging the
	// resource for ever.
	if cur.Owner == owner {
		// Re-entrant: extend our own rather than fail.
		l.Renewals = s.renewalsAfter(cur, l.Resource, owner)
		w, err := s.write(p, l)
		return w, err == nil, err
	}
	if !cur.Takeable(now, s.Idle) {
		return Lease{}, false, &Held{By: cur}
	}
	// Taken while its deadline had NOT passed: only its inactivity justified it,
	// so say so -- to the holder, who finds out on its next agentsync call instead
	// of at a refused push, and in a log anyone can read.
	//
	// ⛔ A TAKE-OVER THAT CANNOT BE RECORDED IS REFUSED, BEFORE THE LEASE MOVES. The
	// record used to be best effort with no error to return, so a directory at
	// takes.log.lock.flock, a directory at takes.log.1 or a lock held by someone
	// else made the take-over succeed and leave no trace anywhere: the holder was
	// never told and nobody could read that it happened. The log's lock is taken
	// and its two files checked here, under the lease's lock, and held until the
	// record is written.
	var endLog func()
	if !cur.Expired(now) {
		if endLog, err = s.beginTake(); err != nil {
			return Lease{}, false, err
		}
		defer endLog()
	}
	if err := s.rm(p); err != nil {
		return Lease{}, false, err
	}
	if err := createExclusive(p, body); err != nil {
		return Lease{}, false, err
	}
	if endLog != nil {
		if err := s.appendTake(cur, owner, now); err != nil {
			return Lease{}, false, fmt.Errorf("the lease on %s was taken from %s, but the take could not be recorded (%w): claim it again, which is re-entrant", cur.Resource, cur.Owner, err)
		}
	}
	return l, true, nil
}

// renewalsAfter is the Renewals count of cur once owner renews it now: one more
// when someone else is waiting in line for the resource, none when nobody is. A
// line that cannot be read leaves the count where it was -- neither growing it
// on a guess nor erasing what was known.
func (s Store) renewalsAfter(cur Lease, resource, owner string) int {
	line, err := s.Line(resource)
	if err != nil {
		return cur.Renewals
	}
	for _, w := range line {
		if w.Owner != owner {
			return cur.Renewals + 1
		}
	}
	return 0
}

// Take is one recorded take-over of an idle lease.
type Take struct {
	Resource string    `json:"resource"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	At       time.Time `json:"at"`
	IdleFor  string    `json:"idle_for"`
	// Unnotified is why the former holder was NOT told its lease was taken, when
	// that notice could not be left in its inbox. Empty when it was.
	Unnotified string `json:"unnotified,omitempty"`
}

func (s Store) takesPath() string { return filepath.Join(s.Dir, "takes.log") }

// noUnlock is what beginTake hands back beside an error.
func noUnlock() {}

// beginTake takes the take log's lock and checks what recordTake will write, so
// that a take-over which could not be recorded is refused before the lease
// moves. The caller releases the lock when the record is written.
func (s Store) beginTake() (unlock func(), err error) {
	unlock, err = s.lock(s.takesPath())
	if err != nil {
		// (Never a nil unlock beside an error: a caller that dropped its error check
		// would die on the deferred call instead of failing an assertion.)
		return noUnlock, fmt.Errorf("the take-over is refused because it could not be recorded: the lock on %s: %w", named(s.takesPath()), reason(err))
	}
	for _, p := range []string{s.takesPath(), s.takesPath() + ".1"} {
		if li, lerr := os.Lstat(p); lerr == nil && !li.Mode().IsRegular() {
			unlock()
			return noUnlock, fmt.Errorf("%w: the take-over is refused because it could not be recorded: %s is not a regular file this tool made; remove it by hand", ErrUnread, named(p))
		}
	}
	return unlock, nil
}

// recordTake is beginTake, appendTake and the unlock as one step, for a caller
// that holds no lock of the log yet.
func (s Store) recordTake(prev Lease, to string, now time.Time) error {
	end, err := s.beginTake()
	if err != nil {
		return err
	}
	defer end()
	return s.appendTake(prev, to, now)
}

// appendTake writes the notice and the record of a take-over, under the lock
// beginTake took. Whatever it cannot do is returned: the notice failing is
// written INTO the record (Unnotified), the record failing is the error.
func (s Store) appendTake(prev Lease, to string, now time.Time) error {
	idle := now.Sub(prev.LastActive()).Round(time.Second)
	t := Take{Resource: prev.Resource, From: prev.Owner, To: to, At: now, IdleFor: idle.String()}
	// ⛔ THE NOTICE IS NOT AN ORDINARY MESSAGE. It is the only way the former
	// holder learns it no longer holds the lease, so it may use the room that
	// ordinary messages leave in the inbox (inboxReserve), and when even that is
	// gone the failure is written into the take record -- it used to be dropped
	// with `_, _ =`, and a holder with a full inbox kept publishing on a lease it
	// had lost.
	if _, err := s.tell(prev.Resource, "agentsync", fmt.Sprintf(
		"your lease on %s was taken by %s at %s after %s with no activity from you (idle limit %s). "+
			"Claim it again before you publish: agentsync claim %s",
		prev.Resource, to, now.Format("15:04:05"), idle, s.Idle, prev.Resource), 0); err != nil {
		t.Unnotified = err.Error()
	}
	body, _ := json.Marshal(t) // a struct of strings and a time cannot fail to marshal
	// Under the log's own lock (beginTake), like the inbox: the size is read and
	// the line is appended as one step, or sixteen takers all see room for one more.
	// O_NONBLOCK: a FIFO at takes.log must not stop the take-over that is
	// recording itself; O_NOFOLLOW: nor may a symlink there append outside the
	// store. And the log has a ceiling equal to what Takes reads, so nothing this
	// program writes is ever unreadable. A log that has reached the ceiling is
	// MOVED ASIDE to takes.log.1 (replacing the one before it: the last TWO logs
	// are kept, older records are discarded at the rotation that replaces them),
	// not refused.
	if li, lerr := os.Lstat(s.takesPath()); lerr == nil && li.Size()+int64(len(body))+1 > maxTakesFile {
		rename := os.Rename
		if s.rename != nil {
			rename = s.rename
		}
		if err := rename(s.takesPath(), s.takesPath()+".1"); err != nil {
			return fmt.Errorf("the log %s is full and could not be moved aside: %w", named(s.takesPath()), reason(err))
		}
	}
	f, err := os.OpenFile(s.takesPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY|openNonBlock|openNoFollow, 0o600)
	if err != nil {
		return fmt.Errorf("the record cannot be written to %s: %w", named(s.takesPath()), reason(err))
	}
	_, werr := f.Write(append(body, '\n'))
	return errors.Join(werr, f.Close())
}

// Takes reads the take-over log, oldest first. A missing log is no takes.
//
// ⛔ ONLY THE LAST maxTakesRead BYTES ARE READ. The log is appended to by every
// take-over and never truncated, in a directory every session writes, so
// os.ReadFile read whatever size it had grown to -- or whatever anybody had made
// it. recordTake never grows the log past that bound, so a log this program
// wrote is read whole. A longer one was made by someone else: its oldest lines
// are cut, and if what remains holds no line break at all the answer is an
// ErrUnread naming the file -- never an empty list.
//
// The log rotated aside (takes.log.1) is read first, so a record is not hidden by
// the rotation that moved it; only the last TWO logs exist.
func (s Store) Takes() ([]Take, error) {
	out, _, err := s.TakesEvicted()
	return out, err
}

// TakesEvicted is Takes that also says how many OLDER non-blank lines were never
// parsed because of the line cap (maxTakeLines), as MessagesEvicted does for an
// inbox: a log read whole in bytes is not read whole in records.
func (s Store) TakesEvicted() (takes []Take, evicted int, err error) {
	// Under the log's lock when the store exists (the lock makes a sidecar, so a
	// missing directory is no takes, not something to create): a rotation between
	// the two reads moved takes.log to takes.log.1 after .1 had been read, and one
	// read then lacked a whole log.
	if fi, serr := os.Stat(s.Dir); serr == nil && fi.IsDir() {
		unlock, err := s.lock(s.takesPath())
		defer unlock()
		if err != nil {
			return nil, 0, fmt.Errorf("the take log %s cannot be read: %w", named(s.takesPath()), reason(err))
		}
	}
	var out []Take
	for _, p := range []string{s.takesPath() + ".1", s.takesPath()} {
		b, err := readTail(p, maxTakesRead)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		// At most maxTakeLines lines of each log are parsed, the newest: `{}`
		// lines unmarshal fine, so a log of them cost 699,357 allocations a read.
		lines, older := tailLines(b, maxTakeLines)
		evicted += older
		for _, line := range lines {
			var t Take
			if json.Unmarshal(line, &t) == nil {
				out = append(out, t)
			}
		}
	}
	if len(out) > maxTakeLines {
		evicted += len(out) - maxTakeLines
		out = out[len(out)-maxTakeLines:]
	}
	return out, evicted, nil
}

// maxTakesRead bounds what Takes reads from takes.log.
const maxTakesRead = 1 << 20

// maxTakesFile is the size recordTake never lets the log pass. It IS the
// reader's bound: a bound on the reader is a bound on its writer too, so a log
// this program wrote is always read whole IN BYTES (TestATakeAtTheBoundIsReadBack).
// It is not read whole in RECORDS: a megabyte holds more lines than maxTakeLines,
// and the older ones are counted, not parsed (TakesEvicted says how many).
const maxTakesFile = maxTakesRead

// readTail reads the last limit bytes of the regular file at p, without ever
// blocking on it. When it had to cut, the first line is dropped: it begins
// part way through a record and would parse as nothing (or as the wrong thing).
func readTail(p string, limit int64) ([]byte, error) {
	// ⛔ openNoFollow, as the writers of these files have it (recordTake, the
	// message log): a reader that follows a link the writer refuses reads
	// whatever the link names -- another file's bytes -- as this log.
	f, err := os.OpenFile(p, os.O_RDONLY|openNonBlock|openNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return tailOf(f, p, limit)
}

// tailOf is readTail on a file already open: the stat and the read are the
// package's seams (statOpen, readAll), and a section reader needs no Seek.
func tailOf(f *os.File, p string, limit int64) ([]byte, error) {
	info, err := statOpen(f)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("lease: %s is %s, not a regular file", named(p), info.Mode().Type())
	}
	cut := info.Size() > limit
	start := int64(0)
	if cut {
		start = info.Size() - limit
	}
	b, err := readAll(io.NewSectionReader(f, start, limit))
	if err != nil {
		return nil, err
	}
	if cut {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		} else {
			// ⛔ AN UNREAD ANSWER IS NOT AN EMPTY ONE. Returning nothing here made
			// a log whose last limit bytes hold no line break read exactly as a
			// missing log, "no take-over was ever recorded".
			return nil, fmt.Errorf("%w: the last %d bytes of %s hold no line break, so no record in them can be told apart", ErrUnread, limit, named(p))
		}
	}
	return b, nil
}

// readSmall is a lock file's content, or nil when there is none to give: the
// file is absent, unreadable, past 512 bytes (a token is a few dozen), or not a
// regular file. It does NOT say which of those it was, and the callers treat
// them alike on purpose -- as "not provably ours": unlockIfMine then leaves the
// lock where it is, which is a lock somebody may still hold, not one this tool
// may remove.
func readSmall(p string) []byte {
	// readAtMost returns no bytes with an error, so the error needs no branch.
	b, _ := readAtMost(p, 512)
	return b
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, c := range b {
		if c == '\n' {
			if i > start {
				out = append(out, b[start:i])
			}
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

// Touch records that owner just acted on resource, so an active holder is never
// mistaken for an idle one. It reports whether owner holds the lease; a lease
// that is someone else's, gone, or already past its deadline is not touched.
func (s Store) Touch(resource, owner string) (bool, error) {
	p := s.path(resource)
	unlock, err := s.lock(p)
	if err != nil {
		return false, err
	}
	defer unlock()
	cur, err := s.read(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := s.now()
	if cur.Owner != owner || cur.Expired(now) {
		return false, nil
	}
	cur.Active = now
	if _, err := s.write(p, cur); err != nil {
		return false, err
	}
	return true, nil
}

// ReleaseUnlessKept drops owner's own lease on exactly this resource, unless
// it carries a Keep reason, in which case it is left and the reason returned.
// It is what a successful publish calls: the work the lease was for is done.
//
// "Exactly": a claim on the organisation around a repository is not that
// repository's lease, and one merge says nothing about the rest of it.
func (s Store) ReleaseUnlessKept(resource, owner string) (released bool, kept string, err error) {
	p := s.path(resource)
	unlock, err := s.lock(p)
	if err != nil {
		return false, "", err
	}
	defer unlock()
	cur, err := s.read(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if cur.Owner != owner {
		return false, "", nil
	}
	if cur.Keep != "" {
		return false, cur.Keep, nil
	}
	if err := s.rm(p); err != nil {
		return false, "", err
	}
	return true, "", nil
}
