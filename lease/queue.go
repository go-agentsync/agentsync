package lease

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The queue exists because waiting was a lottery.
//
// `claim --wait` polled: every waiting session asked again every 15 s, and the
// first Acquire to land after the lease lapsed won it, whoever had been waiting
// longest. On 2026-11-27/28 one session waited for go-fleettools/fleettools for
// over an hour across nine 9-minute waits, a CI-green pull request ready to
// merge, and lost every hand-over -- to 229f8a94, d42196df (three times),
// d09fa1d3, 6899659a, 1dfa8e45, d7c789b4 and fd117ff7 -- while three more
// sessions queued behind it in messages that nothing read in order.
//
// The fix is in the STORE, not in the waiting loop, so that it holds for every
// way of asking: a plain `claim` that arrives while others wait is refused with
// the line it would have jumped, exactly as a waiting one is.

// Waiter is one session waiting its turn for a resource.
type Waiter struct {
	// Resource is the name the waiter asked for, so a line can be matched
	// against every spelling that would conflict with it (see overlaps).
	Resource string    `json:"resource,omitempty"`
	Owner    string    `json:"owner"`
	Since    time.Time `json:"since"`
	// Until is when the place lapses unless the waiter refreshes it. A waiter
	// that died, gave up or whose session ended must not hold the line for
	// ever: that would be the outage this package exists to prevent, moved
	// from the lease to the queue.
	Until time.Time `json:"until"`
}

// Queued is returned when the resource could be had but other sessions have
// been waiting for it longer. Ahead is them, longest-waiting first.
type Queued struct {
	Resource string
	Ahead    []Waiter
}

func (e *Queued) Error() string {
	names := make([]string, len(e.Ahead))
	for i, w := range e.Ahead {
		names[i] = w.Owner
	}
	return fmt.Sprintf("%s is free but %d session(s) waited longer: %s",
		e.Resource, len(e.Ahead), strings.Join(names, ", "))
}

func (s Store) queuePath(resource string) string {
	return strings.TrimSuffix(s.path(resource), ".lease") + ".queue"
}

// readQueue returns every recorded waiter, live or not, oldest first. A missing
// file is an empty queue; so is a corrupt one, because a torn queue must not
// wedge the resource -- the lease file follows the same rule.
func (s Store) readQueue(qp string) ([]Waiter, error) {
	ws, err := s.readQueueStrict(qp, 0)
	if errors.Is(err, errCorruptQueue) {
		return nil, nil
	}
	return ws, err
}

// errCorruptQueue marks a queue file that exists but is torn, not JSON, or
// larger than maxQueueFile.
var errCorruptQueue = errors.New("corrupt queue file")

// maxQueueFile is the size above which ReadLines counts a queue file as
// unread: it is a handful of lines, so more is not a queue.
const maxQueueFile = 64 << 10

// readQueueStrict is readQueue without the leniency: a corrupt file is an
// error, so a caller that REPORTS can tell it from an empty queue.
func (s Store) readQueueStrict(qp string, limit int64) ([]Waiter, error) {
	// ⛔ BOUNDED AND OPENED NON-BLOCKING, whatever the caller's limit. os.ReadFile
	// reads a whole file of any size into memory and blocks on a FIFO, and the
	// claim path (limit 0) read EVERY queue file in a directory every session
	// writes: one big file, or one `mkfifo x.queue`, froze or exhausted each
	// claim on the machine. maxQueueFile is also what writeQueue refuses to
	// exceed, so the reader's bound is the writer's.
	if limit <= 0 || limit > maxQueueFile {
		limit = maxQueueFile
	}
	b, err := readAtMost(qp, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, ErrOversize) {
		// NOT errCorruptQueue: a torn queue is counted empty so it cannot wedge the
		// resource, but a file of this size may be a valid line that an older,
		// unbounded writer produced, and counting it empty hands the next Wait
		// position 0 and then replaces the file with one waiter -- a line destroyed
		// without a word on the first run of this version. Refused by name instead.
		return nil, fmt.Errorf("%w: %s holds more than %d bytes, which no queue written by this version reaches (an older version wrote it?): inspect it, then remove it by hand", ErrOversize, named(qp), limit)
	}
	if err != nil {
		if !errors.Is(err, ErrUnread) {
			// Not a regular file (a directory, a FIFO): refused, never waited on,
			// and an ERROR, not an empty line -- a line that cannot be read must
			// not hand the lease to whoever asks first.
			return nil, fmt.Errorf("%w: %v", ErrUnread, err)
		}
		return nil, err
	}
	var ws []Waiter
	if err := json.Unmarshal(b, &ws); err != nil {
		return nil, fmt.Errorf("%w: %v", errCorruptQueue, err)
	}
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].Since.Before(ws[j].Since) })
	return ws, nil
}

func (s Store) writeQueue(qp string, ws []Waiter) error {
	if len(ws) == 0 {
		if err := s.rm(qp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	body, _ := json.MarshalIndent(ws, "", "  ") // strings and times cannot fail to marshal
	// The reader's bound is the writer's: a queue this tool could not read back
	// is one every claim then counts as empty (readQueue), so the line it was
	// holding would silently vanish.
	if int64(len(body)) > maxQueueFile {
		return fmt.Errorf("the line for %s would be %d bytes, past the %d every reader accepts", Display(filepath.Base(qp)), len(body), maxQueueFile)
	}
	// ⛔ A PRIVATE temporary name. A fixed one is shared by any two writers the
	// lock fails to separate (a lock taken as stale from a stalled holder), and
	// the second rename then finds nothing: review of #53 lost 24 of 24
	// concurrent places that way.
	f, err := os.CreateTemp(filepath.Dir(qp), ".queue-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	rename := os.Rename
	if s.rename != nil {
		rename = s.rename
	}
	_, werr := f.Write(body)
	cerr := f.Close()
	// Renamed into place only when it is whole: a short write must not become
	// the line.
	if werr == nil && cerr == nil {
		werr = rename(tmp, qp)
	}
	return errors.Join(werr, cerr)
}

func live(ws []Waiter, now time.Time) []Waiter {
	var out []Waiter
	for _, w := range ws {
		if !now.After(w.Until) {
			out = append(out, w)
		}
	}
	return out
}

// Wait puts owner in line for resource, or refreshes its place, and keeps it
// until `until`. A waiter keeps its original Since however often it refreshes:
// that is what makes the line first come, first served. It returns how many
// live waiters are ahead.
func (s Store) Wait(resource, owner string, until time.Time) (int, error) {
	now := s.now()
	if err := s.place(resource, owner, until, now); err != nil {
		return 0, err
	}
	// Counted after the lock is released: the line spans other queue files,
	// which have their own locks, and a count is advice, not a grant.
	line, err := s.waitersAhead(resource, owner, now, true)
	return len(line), err
}

// place writes or refreshes owner's place in resource's own queue, under its lock.
func (s Store) place(resource, owner string, until, now time.Time) error {
	// A directory that cannot be made is reported by the lock, which is made in it.
	_ = os.MkdirAll(s.Dir, 0o755)
	qp := s.queuePath(resource)
	unlock, err := s.lock(qp)
	if err != nil {
		return err
	}
	defer unlock()
	ws, err := s.readQueue(qp)
	if err != nil {
		return err
	}
	ws = live(ws, now)
	found := false
	for i := range ws {
		if ws[i].Owner == owner {
			ws[i].Until = until
			if ws[i].Resource == "" {
				// A place without its name is invisible to every other spelling's
				// line; a refresh gives it back.
				ws[i].Resource = resource
			}
			found = true
		}
	}
	if !found {
		ws = append(ws, Waiter{Resource: resource, Owner: owner, Since: now, Until: until})
	}
	return s.writeQueue(qp, ws)
}

// Leave takes owner out of the line for resource, under every spelling of it
// and for everything it encloses. Leaving a line one is not in is not an error.
//
// ⛔ Every spelling (review of #53): a session that waited as
// go-gitsafe/gitsafe and won as gitsafe left only the second line, and its old
// place then held the next waiter back after it had released.
//
// ⛔ But NOT what encloses it (review of #53, round 3): a session waiting for
// the organisation go-x that claimed go-x/a lost its place for go-x, which
// getting go-x/a did not give it.
//
// ⛔ dashedBare is deliberately NOT part of SameRepository (review of #57): it
// is a suffix test that also matches an organisation ("go-tex" vs "tex"), and
// Leave deletes state. The accepted consequence: a session that waits as `o-r`
// and wins as the bare `r` leaves its `o-r` place to lapse at its Until (at
// most 10 minutes). waitAcquire waits and claims under one spelling, so this
// is rare.
func (s Store) Leave(resource, owner string) error {
	own := s.queuePath(resource)
	// Asked first, before anything is changed: a queue file that was refused may
	// be this owner's place under another spelling, and Leave must not report
	// success having left only part of it.
	others, err := s.otherQueues(own, Normalize(resource))
	if err != nil {
		return err
	}
	if err := s.leaveIn(own, owner); err != nil {
		return err
	}
	key := Normalize(resource)
	for qp, ws := range others {
		for _, w := range ws {
			if w.Owner != owner || w.Resource == "" {
				continue
			}
			if wk := Normalize(w.Resource); covers(key, wk) || SameRepository(key, wk) {
				// Best effort, as the own line's is not: that one is the line
				// the caller named.
				_ = s.leaveIn(qp, owner)
				break
			}
		}
	}
	return nil
}

func (s Store) leaveIn(qp, owner string) error {
	unlock, err := s.lock(qp)
	if err != nil {
		return err
	}
	defer unlock()
	ws, err := s.readQueue(qp)
	if err != nil {
		return err
	}
	now := s.now()
	var keep []Waiter
	for _, w := range live(ws, now) {
		if w.Owner != owner {
			keep = append(keep, w)
		}
	}
	return s.writeQueue(qp, keep)
}

// Queue returns the live waiters for resource's own line, longest-waiting first.
func (s Store) Queue(resource string) ([]Waiter, error) {
	ws, err := s.readQueue(s.queuePath(resource))
	if err != nil {
		return nil, err
	}
	return live(ws, s.now()), nil
}

// Line is everyone waiting for resource under any spelling that is one claim
// with it, longest-waiting first, each session once. It is what `claims` shows.
func (s Store) Line(resource string) ([]Waiter, error) {
	merged, err := s.merged(resource)
	if err != nil {
		return nil, err
	}
	return earliestPerOwner(live(merged, s.now())), nil
}

// Overlaps reports whether two resources are one claim under the lease rules:
// one encloses the other, or they name one repository differently.
func Overlaps(a, b string) bool { return overlaps(Normalize(a), Normalize(b)) }

// ahead is the waiters in ws that come before owner: all of them when owner is
// not in line, since a session that has not waited has not earned a place.
func ahead(ws []Waiter, owner string) []Waiter {
	for i, w := range ws {
		if w.Owner == owner {
			return ws[:i]
		}
	}
	return ws
}

// waitersAhead is the live line in front of owner for resource: its own queue
// and every other queue whose resource overlaps it (an enclosing organisation,
// the bare or dashed name of the same repository), merged by arrival. Without
// the merge, `claim gitsafe` walked past a line kept under go-gitsafe/gitsafe
// (review of #53) -- the spelling collision of 2026-11-22, back through the
// queue.
//
// The resource's OWN queue must be readable; another one that is torn is
// skipped, as overlapping skips a torn lease, but one REFUSED (oversize, not a
// regular file) fails the call: skipping it would read "nobody waits".
//
// ⛔ A waiter for ANOTHER resource counts only while it could be granted that
// resource now (review of #53, found by both reviewers): a session waiting for
// the organisation go-x, blocked by a live lease on go-x/b, otherwise froze
// every FREE repository of go-x for as long as go-x/b was held -- a waiter that
// cannot take what it waits for must not stop others taking what nobody holds.
//
// ⛔ That holds for a waiter for the SAME key too (review of #53, round 3): a
// lease of someone else's that blocks it would have refused this caller as Held
// before the line was read, so what still blocks it is the caller's own lease
// -- carol holding `gitsafe` was QUEUED, asking for go-gitsafe/gitsafe, behind
// bob, who waited only because of her.
//
// The price is that a waiter for an organisation is served best effort for its
// first OrgWaitGrace: claims on its free repositories keep being granted while
// one of them is held. After that, orgWaiterBlocks counts it, up to OrgWaitCap.
//
// position is for Wait's count, read while the resource is still held: nobody
// ahead can be granted it then, yet a waiter for the same key is still ahead.
func (s Store) waitersAhead(resource, owner string, now time.Time, position bool) ([]Waiter, error) {
	merged, err := s.merged(resource)
	if err != nil {
		return nil, err
	}
	key := Normalize(resource)
	var line []Waiter
	for _, w := range live(merged, now) {
		if w.Resource == "" || (position && Normalize(w.Resource) == key) || s.grantable(w, now) ||
			orgWaiterBlocks(w, key, now) {
			line = append(line, w)
		}
	}
	return ahead(earliestPerOwner(line), owner), nil
}

// OrgWaitGrace is how long a waiter for an ORGANISATION may be overtaken by
// claims on that organisation's free repositories; OrgWaitCap is how long, after
// that, it may hold them back (issue #55). A busy organisation otherwise starved
// the waiter for ever: some repository of it was always leased.
//
// Past the grace, a new claim on a repository of the organisation is QUEUED
// behind the waiter although a lease still blocks the waiter itself. Existing
// leases are untouched: they drain or expire, and then the waiter acquires. The
// block ends at the cap (one lease lifetime, 45 minutes) so a waiter that cannot
// get in -- a lease renewed again and again -- never freezes the organisation;
// a waiter that died stops blocking at its Until, as every place does.
const (
	OrgWaitGrace = 2 * time.Minute
	OrgWaitCap   = 45 * time.Minute
)

// orgWaiterBlocks reports whether w, a waiter for an organisation enclosing key
// (a strictly narrower resource), has waited past the grace and not past the
// cap. Its place is live: the caller has filtered by Until.
func orgWaiterBlocks(w Waiter, key string, now time.Time) bool {
	wk := Normalize(w.Resource)
	if wk == key || !covers(wk, key) {
		return false
	}
	age := now.Sub(w.Since)
	return age > OrgWaitGrace && age <= OrgWaitGrace+OrgWaitCap
}

// merged is resource's own queue, which must be readable, plus the waiters of
// every other queue whose resource overlaps it; another queue that is torn is
// skipped, one that is refused fails the call.
func (s Store) merged(resource string) ([]Waiter, error) {
	own := s.queuePath(resource)
	merged, err := s.readQueue(own)
	if err != nil {
		return nil, err
	}
	key := Normalize(resource)
	others, err := s.otherQueues(own, key)
	if err != nil {
		return nil, err
	}
	for _, ws := range others {
		for _, w := range ws {
			if w.Resource != "" && overlaps(Normalize(w.Resource), key) {
				merged = append(merged, w)
			}
		}
	}
	return merged, nil
}

// grantable reports whether w could be given its own resource now: no live
// lease of another session holds it, under its name or an overlapping one.
func (s Store) grantable(w Waiter, now time.Time) bool {
	p := s.path(w.Resource)
	cur, rerr := s.read(p)
	if rerr == nil && cur.Owner != w.Owner && !cur.Takeable(now, s.Idle) {
		return false
	}
	// ⛔ overlapping skips the file at p itself, so it cannot be the one to say
	// that file is unread: without this line a waiter's own lease file that
	// nobody could read counted as free, and the waiter was granted over it.
	if errors.Is(rerr, ErrUnread) {
		return false
	}
	// A file this tool declined to read is NOT a resource nobody holds, so it is
	// not grantable either: overlapping reports that as an error, and granting
	// over it is the same theft takeOver now refuses.
	held, err := s.overlapping(p, Normalize(w.Resource), w.Owner, now)
	return err == nil && held == nil
}

// otherQueues reads every queue file in the store except skip. A directory that
// cannot be listed yields none: it is not a line.
//
// This is the lenient reader the claim path uses: it must never wedge a
// resource, so a directory or file it cannot read counts as no line. Anything
// that REPORTS lines must use ReadLines instead.
//
// ⛔ BUT A QUEUE FILE IT WAS REFUSED (oversize, a FIFO, unreadable) IS AN ERROR,
// not "no line". Its resource cannot be read, and the file name is lossy
// (slash and underscore are one), so nobody can say it does NOT overlap the
// caller's: skipping it let 601 waiters under go-x/tool read as "nobody waits"
// for tool, and the next claim was granted over them. A torn file is still no
// line (it was READ, and held no queue); a refused one stops the claim, by name.
//
// key is the normalised resource the caller asks about: a refused file whose
// name cannot be about it is not an error for THIS resource (fileMayConcern).
func (s Store) otherQueues(skip, key string) (map[string][]Waiter, error) {
	out, _, refused, derr := s.scanQueues(skip, key, 0)
	if refused != nil {
		return out, refused
	}
	// ⛔ A directory that could not be LISTED is not "no queues": a waiter in it
	// would be invisible. A directory that is not there at all is no queues.
	if derr != nil && !errors.Is(derr, os.ErrNotExist) {
		return out, fmt.Errorf("%w: the store %s cannot be listed: %w", ErrUnread, named(s.Dir), reason(derr))
	}
	return out, nil
}

// scanQueues reads every queue file except skip. It returns the directory read
// error and the number of queue files it could not read or parse, rather than
// dropping them; the files it could read are returned either way. limit > 0
// counts a larger file as unread.
//
// refused is the first file this tool declined to read (ErrUnread, which
// includes ErrOversize), as opposed to one it read and found torn.
//
// key scopes refused: a file whose NAME cannot be about key (fileMayConcern) is
// counted in unread but does not make the call refuse, so one stray unreadable
// queue no longer stops every claim on the machine. An empty key concerns all.
func (s Store) scanQueues(skip, key string, limit int64) (out map[string][]Waiter, unread int, refused, err error) {
	out = map[string][]Waiter{}
	entries, err := os.ReadDir(s.Dir)
	for _, e := range entries {
		qp := filepath.Join(s.Dir, e.Name())
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".queue") || qp == skip {
			continue
		}
		ws, rerr := s.readQueueStrict(qp, limit)
		if rerr != nil {
			unread++
			if refused == nil && errors.Is(rerr, ErrUnread) && s.fileMayConcern(e.Name(), key) {
				refused = rerr
			}
			continue
		}
		if len(ws) > 0 {
			out[qp] = ws
		}
	}
	return out, unread, refused, err
}

// earliestPerOwner sorts by arrival and keeps each owner once, at its earliest
// place: a session waiting under two spellings is one session in line.
func earliestPerOwner(ws []Waiter) []Waiter {
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].Since.Before(ws[j].Since) })
	seen := map[string]bool{}
	var out []Waiter
	for _, w := range ws {
		if !seen[w.Owner] {
			seen[w.Owner] = true
			out = append(out, w)
		}
	}
	return out
}

// Lines returns every live line in the store, keyed by the resource its
// earliest waiter asked for. `claims` prints them, including the line for a
// resource nobody holds -- the one case where "why was I QUEUED" has no lease
// row to hang from.
//
// Lines is lenient: an unreadable directory or file yields no line. A caller
// that must not read "unreadable" as "empty" uses ReadLines.
func (s Store) Lines() map[string][]Waiter {
	out, _, _ := s.ReadLines()
	return out
}

// ReadLines is Lines that says what it could not read. err is the error of
// listing the store directory (errors.Is(err, fs.ErrNotExist) when it was never
// created); unread counts queue files that exist but could not be read, are not
// valid, or exceed 64 KiB. The lines found are returned whatever err and unread
// are, but a caller must report a non-nil err or unread > 0 -- never as "no
// one waits".
func (s Store) ReadLines() (lines map[string][]Waiter, unread int, err error) {
	lines = map[string][]Waiter{}
	now := s.now()
	qs, unread, _, err := s.scanQueues("", "", maxQueueFile)
	for _, ws := range qs {
		if l := live(ws, now); len(l) > 0 && l[0].Resource != "" {
			lines[l[0].Resource] = l
		}
	}
	return lines, unread, err
}
