// Package lease is an advisory lock that expires.
//
// It exists because 22 Claude sessions were found working the same project at
// once, and two of them collided in ways nothing warned about: a shared
// MEMORY.md was read-modify-written by several writers, silently dropping index
// lines, and a build campaign on go-pkgx/packages was interrupted by a manual
// dispatch from a session that had no way to know.
//
// Three properties matter, and none of them rely on a session remembering to be
// careful:
//
//  1. Acquisition is ATOMIC. The lease is a file created with O_EXCL, so two
//     sessions racing produce one winner and one clean failure, never two
//     winners.
//  2. A lease EXPIRES. A session that dies holding one -- and sessions here run
//     for days -- must not block the resource forever, so a lease past its
//     deadline is takeable by anyone. This is the difference between a lock that
//     helps and a lock that becomes the outage.
//  3. It is HONEST about being advisory. Nothing enforces it at the filesystem
//     level. It coordinates sessions that ask; it cannot stop one that does not.
package lease

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxResourceLen bounds the resource a lease may name, and MaxLeaseFile bounds
// the file it is read from.
//
// ⛔ A LEASE FILE IS UNTRUSTED INPUT. Any of the sessions sharing this machine
// can write one, and every claim and every gate reads them ALL -- so the cost
// of a hostile resource is paid by everybody else's next claim, not by the
// session that wrote it. That is the whole shape of the denial here: no
// privilege is needed, only a file in a directory everyone already writes to.
//
// 512 bytes is far past any repository this fleet names (the longest live row
// is under 60) and still leaves room for a remote URL with a user and a host.
// 64 KiB is the file: a lease is a dozen short fields, so anything larger is
// not a lease that got big, it is something else.
// MaxNoteLen bounds the free text a holder attaches to its own lease.
//
// ⛔ IT EXISTS BECAUSE THE READ BOUND ALONE MADE A LIVE LEASE STEALABLE. The
// first version of this change bounded the file on the way IN and on the way
// out, and bounded only `resource` at the writing end -- so `agentsync claim
// o/r --note "<70 KiB>"` wrote a 71,900-byte lease that the tool could no
// longer read back. `takeOver` maps every read error that is not ErrNotExist
// onto the zero Lease, which has expired, so the next session REMOVED a live
// claim and took the resource, its holder never told (`recordTake` runs only
// for a lease that had not expired). Measured, not inferred: see
// TestANoteTooLongForTheFileIsRefused and TestAnOversizeLeaseIsNotTakeable.
//
// The lesson is the rule now: a bound on a reader is a bound on its writer
// too, or the reader's refusal becomes somebody else's licence.
const (
	MaxResourceLen = 512
	MaxLeaseFile   = 64 << 10
	MaxNoteLen     = 4 << 10
)

// ErrOversize marks a lease file this package refuses by SIZE rather than by
// shape. It is not the same answer as a torn file, and the difference decides
// whether a resource changes hands: a half-written record is replaced, a record
// that is merely too big is left alone and reported, because nothing in it was
// read and "I could not read it" is not "nobody holds it".
var ErrOversize = fmt.Errorf("%w: oversize", ErrUnread)

// ErrUnread is the larger class ErrOversize belongs to: a lease file that
// EXISTS and whose contents this package never saw. A torn record is not in it
// -- a torn record was read, and what came back was not a lease -- and that
// distinction is the whole decision. A file we read and did not understand is
// replaced; a file we never read is left alone and reported, because the bytes
// that would have said "alice holds this until 16:00" are exactly the bytes we
// do not have.
//
// Two things land here: the size refusals above, and an I/O failure part way
// through a file already opened. The second one used to be treated as torn,
// and a test asserted that it was right to take the resource -- which is how
// `the disk went away` and `nobody is here` became the same answer.
var ErrUnread = errors.New("lease: unread")

// Lease is what a holder writes down about itself, so a later reader can decide
// whether to wait, take over, or go elsewhere.
type Lease struct {
	Resource string    `json:"resource"`
	Owner    string    `json:"owner"`
	PID      int       `json:"pid"`
	Note     string    `json:"note,omitempty"`
	Acquired time.Time `json:"acquired"`
	Expires  time.Time `json:"expires"`
	// Active is the last moment the holder DID something with the lease: claimed,
	// renewed it, or published into the resource. Absent in a lease written by an
	// older agentsync, which reads as Acquired.
	Active time.Time `json:"active,omitempty"`
	// Keep is the reason the holder wants the lease to survive a successful
	// publish. Without it a ghmerge/ghrelease that succeeds releases the lease.
	Keep string `json:"keep,omitempty"`
	// Renewals counts how many times in a row the holder renewed its own lease
	// while another session was waiting in line for it. It is what lets `claims`
	// say that a holder keeps renewing past a queue; it restarts at zero when the
	// line is empty at a renewal, and with every new holder. Nothing is ever
	// revoked because of it.
	Renewals int `json:"renewals,omitempty"`
}

// LastActive is when the holder last acted on the lease.
func (l Lease) LastActive() time.Time {
	if l.Active.IsZero() {
		return l.Acquired
	}
	return l.Active
}

// Idle reports whether the holder has done nothing with the lease for at least
// threshold. A zero or negative threshold disables the test.
func (l Lease) Idle(now time.Time, threshold time.Duration) bool {
	return threshold > 0 && now.Sub(l.LastActive()) >= threshold
}

// Takeable reports whether another session may take the lease: its deadline has
// passed, or its holder has been idle for at least idle.
func (l Lease) Takeable(now time.Time, idle time.Duration) bool {
	return l.Expired(now) || l.Idle(now, idle)
}

// Expired reports whether the lease may be taken from its holder.
func (l Lease) Expired(now time.Time) bool { return now.After(l.Expires) }

// Held is returned when the resource belongs to someone else and has not
// expired. It carries the holder so a caller can say who, rather than only that
// it failed.
type Held struct{ By Lease }

func (e *Held) Error() string {
	return fmt.Sprintf("held by %s until %s", Display(e.By.Owner), e.By.Expires.Format(time.RFC3339))
}

// Store is a directory of leases.
type Store struct {
	Dir string
	Now func() time.Time // injectable so the tests do not sleep
	// Idle is how long a holder may do nothing before another session may take
	// the lease. Zero disables it: a lease then lasts to its deadline.
	Idle time.Duration

	remove func(string) error         // nil is os.Remove; a test's way to make removal fail
	rename func(string, string) error // nil is os.Rename; the same, for a queue's write
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// forgeHosts are the hosts a resource may be written with in front of it.
//
// The list is closed on purpose. Guessing at "anything that looks like a host"
// would have to decide what ".github" is -- a real repository name in every
// organisation of this fleet, and one that a dot-means-host rule mistakes for a
// domain. A name this does not recognise is left exactly as written.
var forgeHosts = map[string]bool{
	"github.com": true, "www.github.com": true,
	"gitlab.com": true, "codeberg.org": true, "bitbucket.org": true,
}

// Normalize reduces a resource to the one key two sessions naming the same
// thing differently have to land on.
//
// It exists because they did not. One session claimed "go-ansible/.github" and
// another "github.com/go-ansible/.github"; both were granted, both believed
// they held the repository, and the tool written to stop exactly that collision
// reported no conflict because the two strings differ.
//
// A URL, an SSH remote and a bare owner/repo all come to the same key, and case
// is not part of the identity: GitHub itself treats owner and repository names
// case-insensitively.
//
// ⛔ IT RUNS TO A FIXED POINT. The gate normalizes a repository once (ownerRepo)
// and the store normalizes it again (Covering, path), so a key that one pass
// moved and a second pass moved again named two different resources depending
// on how many callers it went through. FuzzNormalizePath found it on its first
// run: "githuB.Com/ 0" -> " 0" -> "0". Every step only shortens its input or
// leaves it (lower-casing is idempotent), so the loop ends.
//
// ⛔ AND THE BOUND IS WRITTEN DOWN, because that last sentence is an argument
// about normalizeOnce and not a property of this loop. `mutsweep` negated the
// comparison below and the mutation HUNG rather than failing a test: the only
// thing standing between this function and an endless loop was one `==`. Every
// gate runs on every Bash call and normalizes names that come from other
// sessions' lease files and from the hook payload, so an edit to normalizeOnce
// that ever grows a string, or cycles between two, would hang the gate on every
// command this machine runs instead of being caught by a test.
//
// A continuing pass strictly shortens s, so len(s)+1 passes cannot be exceeded
// by any input that converges. Reaching the bound returns the last value: a key
// that is merely imperfect, rather than a command that never returns.
func Normalize(resource string) string {
	s := normalizeStep(resource)
	// ⛔ The limit is taken ONCE. Written as `i <= len(s)` it is re-measured every
	// pass, so a step that grows its input outruns its own bound: measured, the
	// loop was still running after 226,430 passes.
	limit := len(s) + 1
	for i := 0; i < limit; i++ {
		next := normalizeStep(s)
		if next == s {
			return s
		}
		s = next
	}
	return s
}

// normalizeStep is normalizeOnce; a test replaces it, because a step that does
// not converge is the one case this bound exists for and no input can provoke it
// through the real one (the same reason statFile is a var in cmd/agentsync).
var normalizeStep = normalizeOnce

func normalizeOnce(resource string) string {
	s := strings.TrimSpace(resource)
	// ⛔ STRIP EVERY LEADING SCHEME HERE, not one per outer pass. Written as a
	// single TrimPrefix each, `https://https://…/o/r` lost one scheme per call
	// to Normalize's fixpoint loop, and each call copied the whole string: 128
	// KiB of repeated schemes did not finish in 10 s, measured, while a lease
	// file holding it is one write away for any session on this machine and is
	// re-read by every claim and every gate. The loop here ends because each
	// turn removes at least one character.
	for {
		cut := s
		for _, scheme := range []string{"https://", "http://", "ssh://", "git://"} {
			cut = strings.TrimPrefix(cut, scheme)
		}
		if cut == s {
			break
		}
		s = cut
	}
	// An SSH remote carries a user in front of the host, in either of the two
	// shapes git uses: "user@host:owner/repo" and "user@host/owner/repo". The
	// user is dropped in both; the host that may follow is left for the forge
	// list below to decide about. Only what precedes the "@" is examined, and
	// only when it is not itself a path, so a resource that merely contains an
	// "@" is left alone.
	if i := strings.Index(s, "@"); i >= 0 && !strings.Contains(s[:i], "/") {
		rest := s[i+1:]
		if j := strings.Index(rest, ":"); j >= 0 && !strings.Contains(rest[:j], "/") {
			rest = rest[j+1:]
		}
		s = rest
	}
	s = strings.ToLower(strings.Trim(s, "/"))
	parts := strings.Split(s, "/")
	if len(parts) > 1 && forgeHosts[parts[0]] {
		parts = parts[1:]
	}
	if n := len(parts); n > 0 {
		parts[n-1] = strings.TrimSuffix(parts[n-1], ".git")
	}
	return strings.Join(parts, "/")
}

// covers reports whether a names the same resource as b or one enclosing it.
//
// The comparison is by path SEGMENT and not by string prefix: "go-tex" must not
// be read as enclosing "go-texinfo", which a prefix test would say it does.
func covers(a, b string) bool {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	if len(as) > len(bs) {
		return false
	}
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// bareNames reports whether bare is a single-segment name that is the
// repository part of qualified: "optimize" and "go-numerics/optimize".
//
// The shared directory holds claims written both ways, so two sessions could
// each hold "the same repository" with neither acquisition seeing the other --
// and a publish gate that took the bare one for the whole answer would let one
// of them in.
func bareNames(bare, qualified string) bool {
	if strings.Contains(bare, "/") {
		return false
	}
	segs := strings.Split(qualified, "/")
	return len(segs) > 1 && segs[len(segs)-1] == bare
}

// dashNames reports whether dashed is the CLONE DIRECTORY spelling of
// qualified: "go-gitsafe-gitsafe" for "go-gitsafe/gitsafe".
//
// ⛔ MEASURED LIVE, 2026-11-22 ~23:00: `go-gitsafe/gitsafe` held by one session
// and `go-gitsafe-gitsafe` by another, at the same time, on this machine. A
// subagent then waited for the first while the second was the lease that
// mattered, so it queued behind the wrong key. bareNames does not see this pair
// -- the dash form has no slash, and its last segment is the whole string --
// which is why the collision survived the fix that bareNames was written for.
//
// The convention it reads is `~/Documents/VCS/GIT/localhost/<org>-<repo>` (this
// machine's layout), which is the name a session has IN FRONT OF IT while
// working, and therefore the name it reaches for.
//
// ⛔ The comparison is an EXACT equality against a key that already exists, not
// a split of the dash form. "go-tex-engine" could be read as go-tex/engine or
// go/tex-engine, and nothing in the string says which; splitting it would
// invent an owner. Asking instead whether some LIVE lease spells itself o/r
// such that o+"-"+r is this name cannot invent anything, and when two live
// leases both match, refusing against either is still correct -- the point is
// that the session is told to go and look.
//
// A deeper path is not a clone directory: "a/b/c" has no `<org>-<repo>` form,
// so it is left alone. Nor is a worktree TOPIC: `<org>-<repo>-<topic>` is how
// this machine names a second checkout of one repository, and sessions claim
// those separately on purpose, so only the exact two-part name collides.
//
// ⛔ There is deliberately NO `strings.Contains(dashed, "/")` guard, although
// bareNames has one: by the time the comparison runs, owner holds what precedes
// the first slash and repo has been refused if it holds another, so owner+"-"+
// repo contains no slash at all and a dashed form that holds one cannot equal
// it. A mutation sweep said so before this comment did -- the guard SURVIVED,
// because nothing it did could change an answer.
func dashNames(dashed, qualified string) bool {
	owner, repo, ok := strings.Cut(qualified, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return false
	}
	return dashed == owner+"-"+repo
}

// dashedBare reports whether dashed (one segment) is a clone directory of the
// repository whose bare name is bare: dashed ends in "-"+bare, with something
// before it. "go-gitsafe-gitsafe" and "gitsafe" (#56).
//
// ⛔ dashNames cannot decide this pair: the lease on the dashed spelling is the
// ONLY key there is, so there is no qualified `o/r` to match, and a store-backed
// match would have nothing to find. What is left is a suffix test, and it is
// chosen knowing what it costs: it over-blocks when the tail is a worktree
// TOPIC ("go-agentsync-agentsync-fifo" against a bare "fifo", or the org
// "go-tex" against a repository "tex"). That false conflict is accepted. A
// conflict only tells a session to go and read `claims`; the opposite error --
// two sessions in one repository, each sure it coordinated -- is the failure
// this tool exists to prevent, and it cannot be seen afterwards. The dashed
// name is still never SPLIT (no owner is invented): only its tail is compared,
// by whole dash-separated segments, so "go-texinfo" does not end in "info"'s
// segment and a bare "info" does not collide with it.
func dashedBare(dashed, bare string) bool {
	if bare == "" || strings.Contains(dashed, "/") || strings.Contains(bare, "/") {
		return false
	}
	return len(dashed) > len(bare)+1 && strings.HasSuffix(dashed, "-"+bare)
}

// Display makes a string another session wrote safe to put on a terminal and
// into the text a gate hands to a model.
//
// ⛔ WHO WRITES THIS TEXT. `Owner`, `Resource` and `Note` come out of a lease
// file, and a lease file is written by one of the ~25 sessions sharing this
// machine, from its own environment. Printed raw, an escape sequence in a name
// repaints the refusal that quotes it -- a holder can make `claims` show a
// deadline that is not the one in the file -- and a newline forges a whole
// line of a listing whose shape readers trust. The gate's notices are worse
// than cosmetic: they are read by ANOTHER SESSION'S MODEL, so a name is a
// place to write instructions.
//
// What it does NOT do is reject: a refusal that cannot be printed is a session
// unable to learn who holds what, so every rune a terminal would act on is
// made visible instead, and the result is still recognisably the name. The
// bound is on length, because an owner's name is not bounded anywhere else.
//
// ⛔ THE BOUND IS ON THE OUTPUT. It counted INPUT runes, and escaping EXPANDS:
// `‮` is six bytes for one rune, so 200 runes of bidi overrides came out
// at 1203 bytes, measured -- six times what the caller that reserved room for
// "a bounded name" was told to expect. A reader bounded at the input is not
// bounded at all, since the writer picks the expansion factor.
//
// Both bounds are kept, because they answer different questions. maxRunes is
// what makes the result still READ as a name; maxBytes is what every caller
// downstream can budget. They do not fight: a rune UTF-8 encodes in at most
// four bytes, so 200 runes of any name a person would write always fit inside
// 800 and only an escaped rune, which costs up to ten (`\U` and eight digits), is ever cut by the byte rule.
// The ceiling on the whole result is maxBytes plus the three bytes of "…".
func Display(s string) string { return display(s, 200, 4*200) }

// MaxMessageText bounds the text of one message, in bytes, at the WRITER:
// Tell refuses more. DisplayText is sized so that a text Tell accepted is never
// cut when printed (TestDisplayTextNeverCutsWhatTellAccepted): the escaped form
// of one byte costs at most six (`\u0001`), hence maxDisplayText.
const MaxMessageText = 8 << 10

// maxDisplayText is the most bytes DisplayText prints, before its "…": six per
// accepted byte, the worst case of escaping.
const maxDisplayText = 6 * MaxMessageText

// DisplayText is Display for free text a person wrote on purpose -- a message --
// where 200 runes would cut a handover in half. The escaping is the same, and so
// is the guarantee that the result is bounded (maxDisplayText bytes plus the
// three of "…"); only the length differs.
func DisplayText(s string) string { return display(s, MaxMessageText, maxDisplayText) }

func display(s string, maxRunes, maxBytes int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		esc := escapeOf(r)
		cost := len(esc)
		if esc == "" {
			cost = utf8.RuneLen(r)
		}
		if n == maxRunes || b.Len()+cost > maxBytes {
			b.WriteString("…")
			break
		}
		n++
		if esc == "" {
			b.WriteRune(r)
		} else {
			b.WriteString(esc)
		}
	}
	return b.String()
}

// named is how a lease file's own NAME enters an error message, and it is the
// only way it may: the directory is world-writable, so another session chooses
// those bytes, and a file name may hold ANY byte but '/' and NUL. The gate
// prints these errors verbatim in a refusal returned for every repository, on
// all seven publish gates, every tool call -- text handed to another session's
// model. Display escapes what a terminal or a model would act on and bounds
// the length; the rest of the message is ours, so it stays intact.
func named(p string) string { return Display(filepath.Base(p)) }

// reason is WHY an operation on a path failed, with the path taken out.
//
// ⛔ A MESSAGE NOBODY FORMATTED STILL CARRIES THE NAME. os wraps every failed
// file operation in an *os.PathError, whose Error() prints Path -- so
// `fmt.Errorf("%w: %w", ErrUnread, err)` published the full path of a file
// another session named, without a single verb for it in the format string.
// Callers name the file themselves, through named, and pass the cause here.
// Unwrapping keeps the errno, so errors.Is(err, fs.ErrPermission) and friends
// still answer.
func reason(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// escapeOf is the visible spelling of a rune a terminal or a model would act
// on, and "" for a rune that is safe written as itself.
//
// It exists so that Display can MEASURE what a rune costs before committing to
// it: the length of the escape is the cost, and no table has to agree with the
// writing code about what that length is.
//
// ⛔ THE PREDICATE IS strconv.IsPrint, NOT unicode.IsControl, and it is the
// only place in this module that decides. strconv.Quote -- what `%q` prints --
// escapes everything IsPrint refuses; unicode.IsControl is category Cc alone,
// so it passed U+200B and U+2060 (invisible), U+FEFF, the whole tag block
// U+E0000.. (invisible text a model reads and a person cannot), the private
// use area, unassigned code points, and spaces such as U+00A0 and U+3000 that
// make two different names look like one. The earlier list of bidi and line
// separator runes was an attempt to patch that weaker predicate one rune at a
// time; TestEscapeOfRefusesWhatQuoteRefuses sweeps every code point instead.
// A rune above U+FFFF is spelled \UXXXXXXXX, as strconv does, so the escape is
// not read as a four-digit one followed by a digit.
func escapeOf(r rune) string {
	switch {
	case r == '\t':
		return `\t`
	case r == '\n':
		return `\n`
	case r == '\r':
		return `\r`
	case !strconv.IsPrint(r), r == unicode.ReplacementChar:
		if r > 0xffff {
			return fmt.Sprintf(`\U%08x`, r)
		}
		return fmt.Sprintf(`\u%04x`, r)
	}
	return ""
}

// SameRepository reports whether two NORMALISED keys name one repository under
// the spellings this machine produces: the qualified `owner/repo`, the bare
// `repo`, and the clone directory `owner-repo`. It is symmetric, and it is
// deliberately NOT `covers`: an organisation encloses a repository without
// being it, and a caller asking "is this lease about exactly this repository"
// must not be handed the lease on everything around it.
//
// ⛔ It exists because the publish gate had its own copy of the rule, matching
// the qualified and bare forms only, and so never released a lease taken under
// the clone directory name: the spellings were made equal for CLAIMING in one
// place and left unequal for RELEASING in another. One repository's spellings
// are decided here, once, and every caller asks this.
func SameRepository(a, b string) bool {
	return a == b ||
		bareNames(a, b) || bareNames(b, a) ||
		dashNames(a, b) || dashNames(b, a)
}

// overlapping reports a live lease that encloses this resource or sits inside
// it, held by somebody else.
//
// An organisation and one of its repositories are not the same key and never
// will be, so nothing but this makes them collide -- and two sessions working
// the same repository, one having claimed the organisation around it, is the
// collision this tool exists for.
//
// What is skipped is the lease living at the FILE this claim is about to take,
// and nothing else: that one is left to the O_EXCL path below, which is what
// makes taking over an expired lease and extending one's own work.
//
// Skipping by KEY instead was wrong, and wrong exactly where it mattered. A
// lease written before this normalisation existed sits under the old file name
// while its recorded resource still normalises to the new key, so a key test
// skipped it and the O_EXCL path never saw it either -- the claim went through
// against a live holder. Comparing the file is what makes an old lease and a
// new one meet.
func (s Store) overlapping(target, key, owner string, now time.Time) (*Lease, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // never created: nobody has claimed anything
	}
	if err != nil {
		// A path that is not a directory at all holds no lease, and every write
		// into it fails on its own (see TestADirectoryThatCannotBeListed...).
		if fi, serr := os.Stat(s.Dir); serr == nil && !fi.IsDir() {
			return nil, nil
		}
		// ⛔ A DIRECTORY THAT EXISTS AND CANNOT BE LISTED IS NOT A DIRECTORY WITH
		// NOTHING IN IT. This used to answer "no conflict", so a claim on `o/r`
		// went through against a live lease on `o` that nobody could see -- the
		// same unread-as-negative answer every other reader here refuses.
		return nil, fmt.Errorf("%w: the claims directory cannot be listed, so a lease that encloses %s cannot be ruled out: %w", ErrUnread, key, reason(err))
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".lease") {
			continue
		}
		p := filepath.Join(s.Dir, e.Name())
		if p == target {
			continue
		}
		l, err := s.read(p)
		if errors.Is(err, ErrUnread) {
			// Same rule as takeOver: a file we declined to read is not a file
			// nobody holds. Here it is an ENCLOSING spelling -- an unreadable
			// `o.lease` while this call claims `o/r` -- and skipping it is how a
			// session walks past an organisation-wide claim it never read.
			// But a file whose NAME cannot be about key cannot enclose it, and
			// refusing every claim for one stray file is a denial of service
			// (fileMayConcern, as Covering has it).
			if !s.fileMayConcern(e.Name(), key) {
				continue
			}
			return nil, fmt.Errorf("%w: it may enclose %s; remove it by hand once you know what wrote it", err, key)
		}
		if err != nil {
			continue // a torn file is not a holder
		}
		if l.Owner == owner || l.Takeable(now, s.Idle) {
			continue
		}
		if overlaps(Normalize(l.Resource), key) {
			held := l
			return &held, nil
		}
	}
	return nil, nil
}

// overlaps reports whether two normalised keys are one claim: one encloses the
// other, or they are the bare, dashed and slashed names of one repository. The
// lease conflict and the waiting line use this one test, so a spelling that
// would be refused as Held cannot jump the line either.
func overlaps(a, b string) bool {
	return covers(a, b) || covers(b, a) || bareNames(a, b) || bareNames(b, a) ||
		dashNames(a, b) || dashNames(b, a) || dashedBare(a, b) || dashedBare(b, a)
}

// ⛔ Not caught here, as on main: an organisation lease ("go-gitsafe") against a
// claim on its clone directory ("go-gitsafe-gitsafe"). A string test cannot tell
// that from a worktree "o-r-topic" or from an organisation "go" against "go-tex",
// and one repository must not get two answers (a lease on "o/r" does not block
// its worktree on purpose). It is caught at PUBLISH time instead: the gate asks
// with the qualified key, which covers matches.

// fileMayConcern reports whether a store file this package declined to read
// could be about key. The file's name is all that is known of it, and the name
// is lossy (slash, dash and underscore are one, and a long one is cut), so the
// answer is a SUPERSET of the lease rules: the name, with its separators made
// one, is the key's name, or a prefix or suffix of it (or the other way round)
// at a separator -- an enclosing organisation, a bare repository name, a dashed
// one. An empty key concerns every file.
//
// ⛔ This is what scopes a refusal to the resource whose file could not be read.
// One unreadable file used to refuse every claim and, through Covering, every
// publish on the machine, which is a denial of service by one stray file; a name
// that cannot be the resource's does not refuse it. A name that MAY be is still a
// refusal, because unread is not absent.
func (s Store) fileMayConcern(file, key string) bool {
	if key == "" {
		return true
	}
	theirs := strings.TrimSuffix(file, filepath.Ext(file))
	mine := strings.TrimSuffix(filepath.Base(s.path(key)), ".lease")
	if len(theirs) >= 120 || len(mine) >= 120 {
		return true // cut at 120 bytes: nothing about the end of the name is known
	}
	canon := func(n string) string { return strings.ToLower(strings.ReplaceAll(n, "_", "-")) }
	a, b := canon(theirs), canon(mine)
	return a == b ||
		strings.HasPrefix(b, a+"-") || strings.HasSuffix(b, "-"+a) ||
		strings.HasPrefix(a, b+"-") || strings.HasSuffix(a, "-"+b)
}

// path maps a resource to a file name. The resource is normalised first, so two
// spellings of one repository are one file. Slashes and anything else awkward
// become underscores so "owner/repo" is flat, and the original name is kept
// inside the file rather than encoded into it.
func (s Store) path(resource string) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, Normalize(resource))
	if len(safe) > 120 {
		safe = safe[:120]
	}
	return filepath.Join(s.Dir, safe+".lease")
}

// Acquire takes the resource for ttl, or reports who holds it.
//
// A lease whose deadline has passed is taken over rather than respected: the
// alternative is that one dead session blocks a resource until a human notices.
//
// A lease whose holder has been idle for Store.Idle is taken over the same way:
// the deadline says how long the holder MAY hold it, the activity says whether
// anyone is using it, and a holder that is only waiting (on CI, on load, on a
// quota) is not.
func (s Store) Acquire(resource, owner, note string, ttl time.Duration) (Lease, error) {
	return s.AcquireKeep(resource, owner, note, "", ttl)
}

// AcquireKeep is Acquire with a reason the lease should survive a successful
// publish (see ReleaseUnlessKept).
func (s Store) AcquireKeep(resource, owner, note, keep string, ttl time.Duration) (Lease, error) {
	if len(resource) > MaxResourceLen {
		return Lease{}, fmt.Errorf("resource of %d bytes: no repository is named this, and every session reads every lease (limit %d)", len(resource), MaxResourceLen)
	}
	if len(note) > MaxNoteLen {
		return Lease{}, fmt.Errorf("note of %d bytes (limit %d): every session reads this file, and one this tool cannot read back is taken for a dead lease", len(note), MaxNoteLen)
	}
	if len(keep) > MaxNoteLen {
		return Lease{}, fmt.Errorf("keep reason of %d bytes (limit %d)", len(keep), MaxNoteLen)
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return Lease{}, err
	}
	now := s.now()
	l := Lease{
		Resource: resource, Owner: owner, PID: os.Getpid(), Note: note,
		Acquired: now, Expires: now.Add(ttl), Active: now, Keep: keep,
	}
	body, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return Lease{}, err
	}
	if err := fitsOnDisk(body); err != nil {
		return Lease{}, err
	}
	p := s.path(resource)
	held, err := s.overlapping(p, Normalize(resource), owner, now)
	if err != nil {
		return Lease{}, err
	}
	if held != nil {
		return Lease{}, &Held{By: *held}
	}
	// ⛔ FIRST COME, FIRST SERVED (queue.go says why). Sessions waiting longer
	// get a lease that is free or takeable before this one does. A live lease
	// held by someone else is still reported as Held -- who holds it is the more
	// useful answer -- and a holder extending its own lease jumps nobody.
	line, err := s.waitersAhead(resource, owner, now, false)
	if err != nil {
		return Lease{}, err
	}
	if len(line) > 0 {
		cur, rerr := s.read(p)
		switch {
		case rerr == nil && !cur.Takeable(now, s.Idle) && cur.Owner == owner:
			// Extending a LIVE lease of one's own. An expired or idle one is free
			// by this package's rule, and its former holder queues like anyone.
		case rerr == nil && !cur.Takeable(now, s.Idle):
			return Lease{}, &Held{By: cur}
		default:
			return Lease{}, &Queued{Resource: resource, Ahead: line}
		}
	}
	got, err := s.acquire(p, body, l, owner, now, resource)
	if err == nil {
		// Best effort: the lease is ours, and a place left in line lapses on its
		// own at its Until.
		_ = s.Leave(resource, owner)
	}
	return got, err
}

func (s Store) acquire(p string, body []byte, l Lease, owner string, now time.Time, resource string) (Lease, error) {
	for attempt := 0; attempt < 2; attempt++ {
		err := createExclusive(p, body)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return Lease{}, err
		}
		// Someone holds it. Take over only if their deadline has passed or they
		// have gone idle -- decided UNDER THE FILE'S LOCK, because the decision
		// (read, judge, remove, create) is four steps and a holder renewing between
		// the read and the remove would otherwise lose a lease it had just renewed.
		got, done, err := s.takeOver(p, body, l, owner, now)
		if err != nil {
			return Lease{}, err
		}
		if done {
			return got, nil
		}
	}
	return Lease{}, fmt.Errorf("lease: %s: lost the race twice", resource)
}

// createExclusive puts a COMPLETE lease at p, or fails because one is already
// there. Nothing in between is ever visible.
//
// Creating the file with O_EXCL and writing it afterwards is exclusive about
// the NAME and not about the CONTENT: between the create and the write the
// file exists and is empty. A second session arriving in that window reads an
// empty file, cannot parse it, and -- following the rule that an unreadable
// lease is a torn one -- DELETES it and takes the resource. Both sessions then
// believe they hold it.
//
// That is not a hypothesis. The package's own concurrency test finds it: 24
// racing sessions produce two or three winners about once in a hundred runs
// (`go test -count=300 -run Concurrent`), and it had been there since the
// package was written. It matters more than the odds suggest, because the two
// winners never learn of each other -- which is the exact failure this package
// exists to prevent.
//
// Writing the body first and then linking it into place fixes it: link is
// atomic and refuses an existing name, so the lease is whole from the instant
// it is visible.
func createExclusive(p string, body []byte) error {
	tmp, err := stageTemp(filepath.Dir(p), body)
	defer os.Remove(tmp)
	if err != nil {
		return err
	}
	return os.Link(tmp, p)
}

// stageTemp writes body to a file of its own in dir and returns that file's
// path, closed and complete. Both paths that publish a lease go through it, so
// both get the same staging name -- one os.CreateTemp picked.
//
// ⛔ The staging name must NOT be derived from the destination. `write` used to
// stage at p+".tmp" and os.WriteFile it, in a directory every session on this
// machine may write. A session that creates that name first, as a SYMLINK, is
// then handed two things it should never get: the lease's bytes land on
// whatever the symlink points at (os.WriteFile opens O_WRONLY|O_CREATE|O_TRUNC
// and follows it), and the rename that follows moves our file onto the lease
// path -- so a renewal becomes "truncate a file of the victim's choosing". The
// resource at stake is a lock, but the primitive was a write to an arbitrary
// path with the victim's rights. CreateTemp opens O_EXCL on a name nobody can
// predict: the file is ours, or there is no file.
//
// The returned path is valid to os.Remove even when the error is non-nil; it is
// empty only if no file was ever created, and os.Remove("") is a harmless
// error the callers already ignore.
func stageTemp(dir string, body []byte) (string, error) {
	f, err := createTemp(dir, ".lease-*.tmp")
	// No file at all is a different answer from a file we were told we did not
	// get, and the two have to be separated HERE: os.File's Write and Close are
	// nil-safe (they return ErrInvalid), but Name is not -- it reads f.name --
	// so a nil file reaching the lines below panics on the error path, which is
	// how the refusal underneath came to be held up by a crash instead of a
	// test. Nothing was created, so there is nothing to name and nothing to
	// remove.
	if f == nil {
		return "", err
	}
	if err != nil {
		f.Close()
		return f.Name(), err
	}
	if err := tmpWrite(f, body); err != nil {
		f.Close()
		return f.Name(), err
	}
	if err := tmpClose(f); err != nil {
		return f.Name(), err
	}
	return f.Name(), nil
}

// The three file operations a real filesystem cannot be made to fail portably
// (a short write, a failing close, a rename that loses to a permission change
// after the temporary was written). They are variables so a test can make them
// fail; in production they are the plain os calls.
// ⛔ createTemp is a var for a DIFFERENT reason: a real filesystem does make it
// fail (a missing or read-only directory), and a test does provoke it that way.
// os.CreateTemp returns a NIL file with its error, and that used to be the only
// thing holding the refusal below up: deleting it sent a nil file into
// f.Name(), which is the one os.File method that is not nil-safe, so the suite
// died of a crash. `mutsweep` scored that as "caught by PANIC" -- luck, not a
// test, and the next change that hands stageTemp a usable file would have
// turned it into a survivor in silence. The nil case is now answered on its own
// line, so a stub that returns a valid-looking file ALONGSIDE the error makes
// the unguarded code sail past and produce a WRONG ANSWER -- a lease published
// from a staging file the caller was told it never got -- which a test does
// assert (notafile_test.go).
var (
	createTemp = os.CreateTemp
	tmpWrite   = func(f *os.File, b []byte) error { _, err := f.Write(b); return err }
	tmpClose   = func(f *os.File) error { return f.Close() }
	renameFile = os.Rename
)

// fitsOnDisk is the last gate before a lease becomes a file: whatever the
// per-field bounds let through, the RECORD must still be one this package can
// read back. The field bounds above are the useful error message; this one is
// the invariant, and it is checked on every path that writes -- a renewal
// marshals the same fields a claim did, but a field added later would otherwise
// reach the disk unmeasured.
func fitsOnDisk(body []byte) error {
	if int64(len(body)) > MaxLeaseFile {
		return fmt.Errorf("%w: a lease of %d bytes is one this tool could not read back (limit %d), and an unreadable lease is not a lease", ErrOversize, len(body), MaxLeaseFile)
	}
	return nil
}

func (s Store) write(p string, l Lease) (Lease, error) {
	body, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return Lease{}, err
	}
	if err := fitsOnDisk(body); err != nil {
		return Lease{}, err
	}
	// Write-then-rename so a reader never sees a half-written lease, staged
	// under a name of CreateTemp's choosing -- see stageTemp for why the
	// obvious p+".tmp" was a hole.
	tmp, err := stageTemp(filepath.Dir(p), body)
	defer os.Remove(tmp)
	if err != nil {
		return Lease{}, err
	}
	if err := renameFile(tmp, p); err != nil {
		return Lease{}, err
	}
	return l, nil
}

func (s Store) read(p string) (Lease, error) {
	b, err := readAtMost(p, MaxLeaseFile)
	if err != nil {
		return Lease{}, err
	}
	var l Lease
	if err := json.Unmarshal(b, &l); err != nil {
		return Lease{}, err
	}
	if l.Resource == "" || l.Owner == "" {
		return Lease{}, errors.New("lease: incomplete record")
	}
	if len(l.Resource) > MaxResourceLen {
		// ⛔ Not "truncate and carry on": a resource this long names nothing, and
		// the readers of this record are every other session.
		//
		// It is ErrOversize and NOT the torn-file error, which is the whole point:
		// this record parsed. Something wrote a complete lease here, and the one
		// thing we must not do with a complete lease we declined to use is hand
		// its resource to the next caller. See ErrOversize.
		return Lease{}, fmt.Errorf("%w: resource of %d bytes exceeds %d", ErrOversize, len(l.Resource), MaxResourceLen)
	}
	return l, nil
}

// readAtMost reads p and refuses it past limit, rather than letting one file in
// a shared directory decide how much memory every reader of that directory
// spends. The file is opened once and read with one extra byte asked for, so
// "exactly at the limit" is told from "larger than it" without a second stat --
// which a writer could have changed in between anyway.
// readAll is io.ReadAll; a test replaces it, because a read that fails PART
// WAY through an open regular file is the case this error path exists for and
// no input can provoke it here -- the same reason statFile and normalizeStep
// are vars.
var readAll = io.ReadAll

// statOpen is (*os.File).Stat, as a var for the same reason readAll is one: a
// stat of a descriptor we already hold open fails for no reason this package
// can produce, and the branch below still has to be exercised.
var statOpen = (*os.File).Stat

// ReadMessageFile reads the text of a message from the file at p for `tell -f`:
// opened without blocking, refused by name when it is not a regular file, and
// refused when it holds more than twice MaxMessageText (the room a trailing
// newline and surrounding blanks may take). At most that plus ONE byte is ever
// read, however large the file is: the extra byte is how "too large" is told
// from "exactly full".
func ReadMessageFile(p string) ([]byte, error) {
	return readAtMost(p, 2*MaxMessageText)
}

func readAtMost(p string, limit int64) ([]byte, error) {
	return readAtMostWith(p, limit, 0)
}

// readAtMostWith is readAtMost with extra open flags. Index and record files pass
// openNoFollow: the Lstat before the read is a message, not a guard, and a link
// swapped in between that Lstat and this open is refused by the open itself.
func readAtMostWith(p string, limit int64, extra int) ([]byte, error) {
	// ⛔ O_NONBLOCK, because the OPEN is the hazard, not the read. A .lease
	// that is a FIFO -- or a symlink to one -- makes a plain os.Open block
	// until somebody writes to the other end, and the sessions sharing this
	// machine run this read from a gate hook on every tool call. One such file
	// in the claims directory wedges the whole fleet, silently and without a
	// refusal to point at: the opposite of the bounded, named refusal the rest
	// of this file is built on. openNonBlock carries the flag, because js/wasm
	// and wasip1/wasm define no O_NONBLOCK and this line said otherwise until
	// a cross-build refuted it (2026-12-13); on Windows it is inert, and
	// Windows has no mkfifo.
	f, err := os.OpenFile(p, os.O_RDONLY|openNonBlock|extra, 0)
	if err != nil {
		// A file that is not there is not a file we failed to read: the caller
		// tells those apart (takeOver retries the create on ErrNotExist), so the
		// sentinel is added to every OTHER reason an open fails -- a permission
		// bit, a vanished mount -- which leave a lease sitting there unread.
		if errors.Is(err, os.ErrNotExist) {
			// ⛔ "NOT THERE" IS ABOUT THE NAME, and a dangling symlink has one:
			// Open follows it to nothing and says ErrNotExist, so the claim path
			// read "gone since the create failed", tried the create again, hit the
			// same name, and answered "lost the race twice" for ever -- a resource
			// wedged by one `ln -s nowhere o-r.lease`, with a message blaming a
			// race that never happened. The name is occupied by something this
			// tool never wrote (it links regular files), which is the torn-file
			// answer: the claim path replaces it, removing the link and not its
			// target.
			if li, lerr := os.Lstat(p); lerr == nil && li.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("lease: %s is a symbolic link to nothing, so this tool never wrote it", named(p))
			}
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s: %w", ErrUnread, named(p), reason(err))
	}
	defer f.Close()
	// A lease reaches its name one of two ways, and both put a REGULAR file
	// there: createExclusive links one, write renames one. So a FIFO, a
	// device, a socket or a directory at a lease's name was never written by
	// this tool -- which places it with the torn record and NOT with the
	// unread one. The distinction is the whole point of ErrUnread: it means
	// "there may be a live holder behind bytes nobody has seen", and there is
	// no holder behind a pipe. Returning it here would hand any session a way
	// to freeze every gate with one mkfifo; returning the torn-file error
	// instead lets the claim path take the name over, which is exactly what it
	// does to any other file this tool did not write.
	//
	// The question is asked of the DESCRIPTOR, not the path, so nothing can be
	// swapped in between the check and the read.
	info, err := statOpen(f)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnread, named(p), reason(err))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("lease: %s is %s, not a regular file, so this tool never wrote it", named(p), info.Mode().Type())
	}
	b, err := readAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnread, named(p), reason(err))
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrOversize, named(p), limit)
	}
	return b, nil
}

// Release drops the lease if we hold it, and reports whether there was one to
// drop. A lease held by another session is an error worth seeing: it means two
// sessions disagree about who owns what. A lease that is simply gone is not an
// error -- releasing twice is allowed -- but the caller is told, because
// "released" said of something never held carries no information, and a success
// message that cannot fail is indistinguishable from one that did nothing.
func (s Store) Release(resource, owner string) (bool, error) {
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
	if cur.Owner != owner {
		return false, &Held{By: cur}
	}
	if err := s.rm(p); err != nil {
		return false, err
	}
	return true, nil
}

// Covering returns every lease, expired ones included, that is about the same
// resource as the one asked about or encloses it: "go-numerics/optimize" is
// covered by a lease on itself and by one on "go-numerics".
//
// A lease written with the bare repository name ("optimize") also covers an
// owner/repo ending in it: the shared directory holds such leases, and a gate
// that missed them would refuse the one session that did claim.
func (s Store) Covering(resource string) ([]Lease, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	key := Normalize(resource)
	var out []Lease
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".lease") {
			continue
		}
		l, err := s.read(filepath.Join(s.Dir, e.Name()))
		if errors.Is(err, ErrUnread) {
			// ⛔ A file nobody read may be the holder, and answering "nobody holds
			// it" over it is a claim about bytes this tool never saw. The caller
			// decides what to do with that -- the gate refuses rather than wave
			// everyone through -- but it cannot decide what it is not told.
			//
			// Only when its NAME could be about this resource: a file that cannot
			// be, refused every publish on the machine (fileMayConcern).
			if !s.fileMayConcern(e.Name(), key) {
				continue
			}
			return nil, fmt.Errorf("lease %s is unreadable: %w", Display(e.Name()), err)
		}
		if err != nil {
			// A torn file is skipped here exactly as List skips it, and this used
			// to be the one place in the package that called it a holder. Leases
			// are linked into place whole (see createExclusive), so a file that
			// parses as nothing was never one of ours and holds nothing. Once the
			// gate stopped failing open, that lone inconsistency was enough for a
			// single stray non-JSON file in the shared directory to refuse every
			// publish on this machine.
			continue
		}
		k := Normalize(l.Resource)
		// dashNames in this direction only: a lease written as the clone
		// directory ("go-gitsafe-gitsafe") covers a publish into the repository
		// it is a checkout of. The other direction would be a lease on the
		// repository covering a question about a directory, which no gate asks.
		if covers(k, key) || bareNames(k, key) || dashNames(k, key) {
			out = append(out, l)
		}
	}
	return out, nil
}

// List returns every lease, expired ones included, so a caller can show what is
// stale rather than hide it.
//
// List is the LENIENT listing: a lease it could not read is left out without a
// word, which is right for a caller that only needs the holders it can see and
// wrong for any caller that prints "nobody holds it". Those use Inventory.
func (s Store) List() ([]Lease, error) {
	out, _, err := s.Inventory()
	return out, err
}

// Inventory is List that says what it could not read. unread holds one error
// per lease file that EXISTS and whose contents this package never saw (too
// large, not openable, a disk that failed part way); each wraps ErrUnread and
// names the file, already escaped. A torn file -- read, and not a lease -- is
// not in it: nothing holds anything behind it, as Covering also rules.
//
// ⛔ A CALLER THAT SAYS "NOBODY HOLDS IT" MUST ASK THIS, NOT List. The
// unreadable file may be exactly that resource's lease; the answer to "who
// holds it" is then "unknown", and the listing has to carry the difference.
func (s Store) Inventory() (leases []Lease, unread []error, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".lease") {
			continue
		}
		l, rerr := s.read(filepath.Join(s.Dir, e.Name()))
		if errors.Is(rerr, ErrUnread) {
			unread = append(unread, rerr)
			continue
		}
		if rerr != nil {
			continue // a torn file is not worth failing the whole listing
		}
		leases = append(leases, l)
	}
	return leases, unread, nil
}
