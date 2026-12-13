// agentsync coordinates the Claude sessions that share this machine.
//
// It exists because 22 sessions were found working the same project at once,
// and nothing told any of them. Two failures followed, and both were silent:
//
//   - MEMORY.md is read-modify-written by every session. Index lines vanished
//     three times in one evening -- always the same two, because they sat in a
//     block some other writer re-emitted from a stale copy. Nothing broke: the
//     memory files stayed on disk, no link dangled, the file stayed valid. The
//     entries simply became unreachable, which is indistinguishable from never
//     having written them.
//   - A build campaign on go-pkgx/packages was interrupted by a manual dispatch
//     from a session with no way to know it was running.
//
// So: `claim` says out loud what you are working on, and `mem-add` makes the
// index edit atomic AND checks afterwards that it survived. The checking is the
// point. A write that reports success and is gone ten minutes later is the
// failure mode here, so `mem-verify` re-reads and repairs.
//
// It is advisory. It coordinates sessions that ask; it cannot stop one that
// does not -- which is why mem-verify repairs rather than trusts.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-agentsync/agentscope/names"
	"github.com/go-agentsync/agentsync/lease"
)

// The calls below are variables only so a test can make them answer what the
// machine will not: no home directory, a working directory that is gone, a
// binary that is not under `go test`, an index that changes between two reads.
// In production each is the plain call.
var (
	currentUser = user.Current
	getwd       = os.Getwd
	underTest   = testing.Testing
	readIndex   = lease.ReadIndexFile
)

func home() string {
	if u, err := currentUser(); err == nil && u.HomeDir != "" {
		return u.HomeDir
	}
	return os.Getenv("HOME")
}

func root() string {
	if v := os.Getenv("AGENTSYNC_DIR"); v != "" {
		return v
	}
	// ⛔⛔ A TEST MUST NOT REACH THE DIRECTORY 25 SESSIONS COORDINATE THROUGH.
	//
	// Every test here sets AGENTSYNC_DIR -- sandbox() in tell_test.go exists for
	// it, and its comment says why -- but nothing MADE them. One that forgot
	// wrote real leases into the real store, under the fixture owner
	// 11111111-aaaa-..., and the listing every session reads before choosing
	// where to work then named a holder that was a test constant.
	//
	// Measured 2026-11-22 at 19:03: `o/r`, held by `11111111`, keep-lease
	// "release follows the merge" -- the literal arguments of
	// TestClaimKeepLeaseAndClaimsShowIt, live in ~/.claude/agentsync, nine
	// minutes old. That test is sandboxed on this branch (it has been since
	// #33/#34, 2db6442), so the writer was a clone older than that commit still
	// being tested on this machine. The fix landing here did not stop it, and
	// could not: a helper that must be CALLED protects only the tests that
	// remember to call it.
	//
	// So the default path is refused under `go test` instead. A panic rather
	// than a quiet fallback, because a test that silently coordinates with two
	// dozen live sessions is the failure, and the stack trace names the test
	// that did it. `go build` keeps the default: testing.Testing() is false
	// there.
	if underTest() {
		panic("agentsync: a test reached the shared claims directory. " +
			"Set AGENTSYNC_DIR to a t.TempDir() -- see sandbox() in tell_test.go -- " +
			"because the default path is where every live session's leases are.")
	}
	return filepath.Join(home(), ".claude", "agentsync")
}

// owner identifies this session as durably as it can. The session id is
// preferred because it survives the whole conversation and differs between
// sessions on one machine; the fallbacks only keep the tool usable elsewhere.
func owner() string {
	// CLAUDE_CODE_SESSION_ID is the session's UUID and is present in the
	// environment of every command it runs. The PID is deliberately NOT part of
	// this: each command is a new process, and an owner that changes between
	// two calls can neither extend nor release its own lease.
	for _, k := range []string{"AGENTSYNC_OWNER", "CLAUDE_CODE_SESSION_ID"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	h, _ := os.Hostname()
	return "unidentified-" + h
}

// lookupReach resolves the name SendMessage reaches a session by. It is
// agentscope's resolver, imported as a library -- not a shelled-out
// `agentscope` -- and replaceable so a test can answer what this machine's
// registry will not.
var lookupReach = func(session string) (names.Reach, error) {
	return names.Lookup(filepath.Join(home(), ".claude"), session)
}

// handoverHint is what a refused or long-queued session should read next: the
// holder is who the blocked work goes to (memory
// hand-blocked-work-to-the-lease-holder), and the name is the exact `to` of
// SendMessage. A name that cannot be resolved is printed as unresolved, never
// guessed from the lease note or the session id.
func handoverHint(holder string) string {
	r, err := lookupReach(holder)
	hint := fmt.Sprintf("hand the work to %s: SendMessage with worktree path + full SHA + steps "+
		"(memory hand-blocked-work-to-the-lease-holder)", r)
	if err != nil && !names.IsMissing(err) {
		hint += fmt.Sprintf("\n         (the session registry could not be read: %v)", err)
	}
	return hint
}

// defaultHintAfter is how long a `claim --wait` queues behind a live holder before it
// prints the hand-over hint; AGENTSYNC_HINT_AFTER overrides it.
const defaultHintAfter = 5 * time.Minute

// memoryIndex locates the MEMORY.md of the session running this command.
//
// # IT FOLLOWS THE SESSION, NOT THE WORKING DIRECTORY
//
// Deriving the path from os.Getwd was wrong in a way that only shows up
// when it matters. A session's project directory is fixed when it starts;
// cd into a checkout two levels down and the derived slug names a
// DIFFERENT project directory -- and Claude creates one per directory it
// has been started in, so that other directory frequently EXISTS, with its
// own MEMORY.md. mem-add then writes to a real file that nobody reads, and
// reports success, which is the exact silent split this tool was written to
// prevent.
//
// Observed 2026-10-07: `agentsync mem-add` run from $HOME aimed at
// ~/.claude/projects/-Users-david-delavennat/memory/MEMORY.md. That one did
// not exist, so it failed loudly. From a repository subdirectory it would
// have succeeded, into the wrong index.
//
// The session's transcript is the authority: it is written at
// <projects>/<slug>/<session id>.jsonl, so the directory HOLDING IT is this
// session's project directory, whatever the working directory is now. No
// slug arithmetic, no guess.
func memoryIndex() string {
	if v := os.Getenv("AGENTSYNC_MEMORY"); v != "" {
		return v
	}
	projects := filepath.Join(home(), ".claude", "projects")
	if dir, err := sessionProjectDir(projects, os.Getenv("CLAUDE_CODE_SESSION_ID")); err == nil {
		return filepath.Join(dir, "memory", "MEMORY.md")
	}
	// Outside a Claude session -- a person at a shell, a test -- there is no
	// transcript to follow and the working directory is the best there is.
	dir, err := getwd()
	if err != nil {
		return ""
	}
	return filepath.Join(projects, projectSlug(dir), "memory", "MEMORY.md")
}

// sessionProjectDir finds the project directory holding this session's
// transcript.
//
// Ambiguity is REFUSED rather than resolved: a session id is unique, so two
// matches mean the assumption behind this whole lookup is false, and
// picking one would write to an index chosen by directory ordering.
func sessionProjectDir(projects, sessionID string) (string, error) {
	if sessionID == "" {
		return "", errors.New("no session id in the environment")
	}
	if strings.ContainsAny(sessionID, `/\*?[`) {
		// A session id is a UUID. Anything else would be a glob pattern
		// reaching wherever it liked.
		return "", fmt.Errorf("%q is not a session id", sessionID)
	}
	matches, err := filepath.Glob(filepath.Join(projects, "*", sessionID+".jsonl"))
	if err != nil {
		return "", err
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no transcript for session %s under %s", short(sessionID), projects)
	case 1:
		return filepath.Dir(matches[0]), nil
	default:
		return "", fmt.Errorf("session %s has %d transcripts; refusing to guess", short(sessionID), len(matches))
	}
}

// projectSlug is how Claude names a project's directory: the absolute path with
// both separators and underscores flattened to dashes. Underscores matter --
// /Users/david_delavennat becomes -Users-david-delavennat, and getting that
// wrong points the tool at a directory that does not exist.
func projectSlug(dir string) string {
	return strings.NewReplacer("/", "-", "_", "-").Replace(dir)
}

// short trims a session UUID for display. The full value stays in the lease.
//
// ⛔ It is also where an owner's name is made SAFE to print, because it is the
// one path every owner takes on its way to a terminal -- a refusal, a listing,
// and the notices a gate hands to another session's model. The name comes out
// of a file some other session wrote, so it carries whatever that session's
// environment held. Sanitising at each print site instead would be a rule to
// remember at every new one; this is the funnel.
// Two rules met in this function and neither one stayed readable: trimming is
// about SHAPE (is this a UUID?) and Display is about PROVENANCE (who wrote it?).
// They are separated so that each has one home -- and so the trimming rule still
// returns what it always returned, with Display wrapped around it once.
func short(o string) string { return lease.Display(trimSessionID(o)) }

func trimSessionID(o string) string {
	if len(o) == 36 && strings.Count(o, "-") == 4 {
		return o[:8]
	}
	return o
}

func store() lease.Store {
	return lease.Store{Dir: filepath.Join(root(), "locks"), Idle: idleLimit()}
}

func idleLimit() time.Duration { return envDuration("AGENTSYNC_IDLE", defaultIdle) }

// record is what this session claims to have put in the index, so mem-verify
// can check it later without being told again.
type record struct {
	Name    string    `json:"name"`
	Line    string    `json:"line"`
	Section string    `json:"section,omitempty"`
	Index   string    `json:"index"`
	Added   time.Time `json:"added"`
}

func recordPath() string {
	return filepath.Join(root(), "sessions", owner()+".json")
}

func loadRecords() ([]record, error) {
	// Bounded, non-blocking, refused by name: a FIFO at this path hung mem-verify
	// and mem-add until killed, and a 64 MiB record cost 67 MB to read.
	b, err := lease.ReadRecordFile(recordPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rs []record
	return rs, json.Unmarshal(b, &rs)
}

// marshalRecords is the one encoding of the record file, shared by the write and
// by the size check that runs before it. A variable so a test can make it fail:
// a []record of strings cannot, which left both error returns unreachable.
var marshalRecords = func(rs []record) ([]byte, error) { return json.MarshalIndent(rs, "", "  ") }

func saveRecords(rs []record) error {
	if err := os.MkdirAll(filepath.Dir(recordPath()), 0o755); err != nil {
		return err
	}
	b, err := marshalRecords(rs)
	if err != nil {
		return err
	}
	// Not recordPath()+".tmp": a symlink planted at that name sent the write to
	// a file outside the store. WriteRecordFile stages under a name nobody can
	// predict and refuses a record the reader would refuse.
	return lease.WriteRecordFile(recordPath(), b)
}

// insert puts line into the index, once. It returns false when the line is
// already there, so calling twice is harmless -- a repair must never duplicate.
func insert(body, line, section string) (string, bool) {
	if strings.Contains(body, line) {
		return body, false
	}
	lines := strings.Split(body, "\n")
	if section != "" {
		for i, l := range lines {
			if strings.TrimSpace(l) != strings.TrimSpace(section) {
				continue
			}
			// Append at the END of that section: the last position before the
			// next heading. Inserting at the top puts it inside whatever block
			// a neighbouring writer is most likely to re-emit.
			j := i + 1
			last := i
			for ; j < len(lines); j++ {
				if strings.HasPrefix(lines[j], "#") {
					break
				}
				if strings.TrimSpace(lines[j]) != "" {
					last = j
				}
			}
			out := append([]string{}, lines[:last+1]...)
			out = append(out, line)
			out = append(out, lines[last+1:]...)
			return strings.Join(out, "\n"), true
		}
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body + line + "\n", true
}

// enclosingSection reports the heading a line currently sits under. It is what
// makes a repair put the entry BACK where it was: registering a line that is
// already in the index without naming its section made the repair append at the
// end of the file, and a few of those would scramble the index's organisation.
func enclosingSection(body, line string) string {
	section := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "#") {
			section = l
			continue
		}
		if strings.TrimSpace(l) != "" && strings.Contains(l, line) {
			return section
		}
	}
	return ""
}

func withIndexLease(fn func() error) error {
	s := store()
	const resource = "MEMORY.md"
	if _, err := s.Acquire(resource, owner(), "index edit", 2*time.Minute); err != nil {
		return fmt.Errorf("MEMORY.md is being edited: %w", err)
	}
	defer func() { _, _ = s.Release(resource, owner()) }()
	return fn()
}

// usageError is a refusal for bad arguments; main exits 2 for it, not 1.
type usageError struct{ error }

func (u usageError) Unwrap() error { return u.error }

// lineFromFrontmatter builds "- [title](name.md): description" from the
// memory's own frontmatter, and refuses naming what is missing.
func lineFromFrontmatter(path, name string) (string, error) {
	b, err := lease.ReadIndexFile(path)
	if err != nil {
		return "", usageError{fmt.Errorf("cannot build an index line: %s.md is not readable (%v); give the line as a second argument", name, err)}
	}
	fm := map[string]string{}
	lines := strings.Split(string(b), "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for _, l := range lines[1:] {
			if strings.TrimSpace(l) == "---" {
				break
			}
			if k, v, ok := strings.Cut(l, ":"); ok {
				fm[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
	}
	if fm["description"] == "" {
		return "", usageError{fmt.Errorf("cannot build an index line: %s.md has no frontmatter `description`; add one or give the line as a second argument", name)}
	}
	title := fm["name"]
	if title == "" {
		title = name
	}
	return fmt.Sprintf("- [%s](%s.md): %s", title, name, fm["description"]), nil
}

func memAdd(args []string) error {
	fs := newFlags("mem-add")
	section := fs.String("section", "", "append at the end of this heading's section")
	idx := fs.String("index", memoryIndex(), "path to MEMORY.md")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	const usage = "usage: agentsync mem-add [--section H] <memory-name> [<index-line>]"
	if fs.NArg() != 1 && fs.NArg() != 2 {
		return usageError{errors.New(usage)}
	}
	// ⛔ The name is the file's stem; "x.md" is accepted and means "x". Passing
	// the file name verbatim used to be recorded as "x.md" and match nothing.
	name := strings.TrimSuffix(fs.Arg(0), ".md")
	if !validMemoryName(name) {
		return usageError{fmt.Errorf("%s: %q is not a memory name (the file's name beside the index, without .md)", usage, fs.Arg(0))}
	}
	// ⛔ THE WRITER IS BOUNDED BY THE SAME RULE AS THE READER. mem-verify refuses a
	// record whose index is not this directory's (checkRecord), and mem-add used to
	// write one anyway with --index, so the next mem-verify refused to read the
	// store at all. Refuse here, before anything is read or written.
	if err := checkRecord(record{Name: name, Index: *idx}, memoryIndex()); err != nil {
		return err
	}
	var line string
	if fs.NArg() == 2 {
		line = fs.Arg(1)
	} else {
		built, err := lineFromFrontmatter(filepath.Join(filepath.Dir(*idx), name+".md"), name)
		if err != nil {
			return err
		}
		line = built
	}
	// ⛔ agentsync#27: an index line that does not link the file is not an
	// index line. mem-add reported "indexed" for text alone, and nothing
	// pointed at the memory. Refuse BEFORE touching the index.
	if !strings.Contains(line, "("+name+".md)") {
		return usageError{fmt.Errorf("the index line must link the memory as [title](%s.md); %q does not (nothing would point at the file)", name, line)}
	}

	// Read the session's records BEFORE the index is touched: an unreadable
	// record used to be found after the index line was written, leaving a
	// partial write behind a failure.
	rs, err := loadRecords()
	if err != nil {
		return err
	}
	// The record this call will add, if the name is new -- and, built BEFORE the
	// index is written, whether the record file would still hold it.
	known := false
	for _, r := range rs {
		if r.Name == name {
			known = true
		}
	}
	var next []record
	err = withIndexLease(func() error {
		b, err := readIndex(*idx)
		if err != nil {
			return err
		}
		out, changed := insert(string(b), line, *section)
		if !known {
			// Remember where the line actually lives, so a later repair restores it
			// there rather than at the bottom of the file.
			sec := *section
			if sec == "" {
				sec = enclosingSection(out, line)
			}
			next = append(append([]record(nil), rs...), record{Name: name, Line: line, Section: sec, Index: *idx, Added: time.Now()})
			// ⛔ THE RECORD IS CHECKED BEFORE THE INDEX IS WRITTEN. An oversized
			// record used to be found by saveRecords AFTER the index line was on
			// disk: the command failed and left the index changed with nothing
			// recorded, so mem-verify could never repair it.
			if err := recordsFit(next); err != nil {
				return err
			}
		}
		if changed {
			if err := lease.WriteIndexFile(*idx, []byte(out)); err != nil {
				return err
			}
		}
		// Read it BACK. The whole reason this tool exists is that a write can
		// report success and be gone; trusting the write would reproduce the bug.
		after, err := readIndex(*idx)
		if err != nil {
			return err
		}
		if !strings.Contains(string(after), line) {
			return errors.New("the line was not there when re-read; another writer overwrote it")
		}
		fmt.Printf("indexed %s%s\n", name, map[bool]string{true: "", false: " (already present)"}[changed])
		return nil
	})
	if err != nil {
		return err
	}

	if known {
		return nil
	}
	return saveRecords(next)
}

// recordsFit refuses a record set the record file could not hold, with the same
// encoding saveRecords writes, so the answer is the one WriteRecordFile gives.
func recordsFit(rs []record) error {
	b, err := marshalRecords(rs)
	if err != nil {
		return err
	}
	if len(b) > lease.MaxRecordFile {
		return fmt.Errorf("%w: the session's records would be %d bytes, past the %d every reader accepts; the index was not changed", lease.ErrOversize, len(b), lease.MaxRecordFile)
	}
	return nil
}

// rowLinking returns the index row that links to name's memory file, or "" if
// none does. It is the reachability test: a memory is present when something
// points at it, whatever the pointing text happens to say today.
func rowLinking(index, name string) string {
	target := "(" + name + ".md)"
	for _, ln := range strings.Split(index, "\n") {
		if strings.Contains(ln, target) {
			return ln
		}
	}
	return ""
}

// memoryFile is the memory a record points at: a sibling of the index, named
// after the record.
func memoryFile(r record) string {
	return filepath.Join(filepath.Dir(r.Index), r.Name+".md")
}

// dropRows removes every index row linking to name's memory file, and reports
// whether it removed any. The counterpart of rowLinking, for the case where
// the memory is the thing that went away.
func dropRows(index, name string) (string, bool) {
	target := "(" + name + ".md)"
	lines := strings.Split(index, "\n")
	out := make([]string, 0, len(lines))
	cut := false
	for _, ln := range lines {
		if strings.Contains(ln, target) {
			cut = true
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n"), cut
}

// reachedVia reports whether the index still reaches a record's memory at all,
// however many hops it takes. The walk reads every memory beside the index, so
// it is cached per index: one session's records all name the same one, and
// re-walking 743 files for each of them turned a check into a chore.
//
// ⚠ The cache is the CALLER's, not a package variable: one mem-verify run is
// one snapshot of the index, but two runs in one process (the tests) must not
// share an answer taken before the index was rewritten.
func reachedVia(r record, cache map[string]map[string]bool) (bool, error) {
	got, ok := cache[r.Index]
	if !ok {
		dir := filepath.Dir(r.Index)
		all, err := memoriesIn(dir)
		if err != nil {
			// ⛔ A WALK THAT COULD NOT READ MUST NOT REPORT "NOT REACHED". That
			// answer is indistinguishable from a real loss, and mem-verify
			// --repair answered it by rewriting the index (measured: 95 -> 134
			// bytes from one unreadable link source). It is an ERROR, which the
			// caller must refuse on, and it is not cached.
			return false, err
		}
		var werr error
		if got, werr = reachableFrom(r.Index, dir, all); werr != nil {
			return false, werr // unread: not cached, and not an answer
		}
		cache[r.Index] = got
	}
	return got[r.Name+".md"], nil
}

// lineReached reports whether the record's own line links a memory that the
// walk from the index reaches. An error means the walk could not read.
func lineReached(r record, cache map[string]map[string]bool) (bool, error) {
	if _, err := reachedVia(r, cache); err != nil { // fills the cache for this index
		return false, err
	}
	got := cache[r.Index]
	for _, m := range linkRE.FindAllStringSubmatch(r.Line, -1) {
		if m[1] != "" && got[m[1]] {
			return true, nil
		}
	}
	return false, nil
}

// validMemoryName is the rule for a memory's name, in mem-add and again when a
// record is read back: the file's stem beside the index, without a separator or a
// parenthesis.
func validMemoryName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/\\()")
}

// checkRecord refuses a record this session's mem-add could not have written.
//
// ⛔ THE RECORD FILE IS INPUT, NOT STATE WE OWN. It lives in a directory every
// session writes, and mem-verify --repair WRITES to the path it names: a record
// whose index was another .md file got a line of its choosing appended to it
// (36 -> 75 bytes, measured). So before anything is read or written, the index
// must be exactly the one this directory's mem-add uses, and the name one it
// would accept.
func checkRecord(r record, index string) error {
	if filepath.Clean(r.Index) != filepath.Clean(index) {
		return fmt.Errorf("a record names %s as its index, which is not this directory's memory index (%s): refusing to read or write it", displayPath(r.Index), displayPath(index))
	}
	if !validMemoryName(r.Name) {
		return fmt.Errorf("a record names %q, which is not a memory name: refusing it", lease.Display(r.Name))
	}
	return nil
}

// displayPath is a path made safe to print: escaped and bounded.
func displayPath(p string) string { return lease.Display(p) }

func memVerify(args []string) error {
	reach := map[string]map[string]bool{}
	fs := newFlags("mem-verify")
	repair := fs.Bool("repair", true, "re-insert entries that have gone missing")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	rs, err := loadRecords()
	if err != nil {
		return err
	}
	if len(rs) == 0 {
		fmt.Println("nothing recorded for this session")
		return nil
	}
	missing, changed, gone, hubbed := 0, 0, 0, 0
	goneAt := map[int]bool{}
	// Every record is checked BEFORE any is acted on, so a bad one cannot be
	// reached after an earlier one has already written.
	//
	// ⛔ A BAD RECORD IS SKIPPED AND REPORTED, NOT FATAL. Returning at the first
	// one hid every good record behind it and made the self-repairing
	// saveRecords below unreachable, so one poisoned record wedged the store.
	index := memoryIndex()
	refused := map[int]bool{}
	var refusals []error
	for i, r := range rs {
		if err := checkRecord(r, index); err != nil {
			refused[i] = true
			refusals = append(refusals, err)
			fmt.Printf("REFUSED  %s (%v)\n", lease.Display(r.Name), err)
		}
	}
	for i, r := range rs {
		if refused[i] {
			continue
		}
		nm := lease.Display(r.Name)
		b, err := lease.ReadIndexFile(r.Index)
		if err != nil {
			return err
		}

		// ⛔ agentsync#27: the recorded text being in the index is NOT
		// reachability -- a line with no link names a memory nothing points at,
		// and this used to answer "ok" for it. "ok" now needs the line to be
		// present AND to link a memory the walk from the index reaches (the one
		// definition orphans uses). A walk that could not read says nothing
		// either way: it REFUSES, naming what it could not read, because falling
		// through to the repair below rewrote the index on an unread input.
		reached, rerr := lineReached(r, reach)
		if rerr != nil {
			return fmt.Errorf("mem-verify: cannot tell whether %s is reached, so nothing was changed: %w", lease.Display(r.Name), rerr)
		}
		if strings.Contains(string(b), r.Line) && reached {
			fmt.Printf("ok       %s\n", nm)
			continue
		}
		// The recorded text is gone, but the entry may simply have been
		// rewritten -- a line that has become false is meant to be corrected.
		// What matters is whether the index still reaches the memory file, so
		// that is what is checked. Re-inserting the old text here would restore
		// a stale claim and leave two rows for one memory, which is worse than
		// the loss it thinks it is repairing.
		if row := rowLinking(string(b), r.Name); row != "" {
			// ⛔ A ROW POINTING AT A FILE THAT IS NOT THERE IS NOT REACHABILITY.
			// This is exact and cannot misfire: the row's target IS <name>.md,
			// and <name>.md does not exist. Anything else is left alone.
			if _, err := os.Stat(memoryFile(r)); errors.Is(err, os.ErrNotExist) {
				if err := withIndexLease(func() error {
					b, err := readIndex(r.Index)
					if err != nil {
						return err
					}
					out, cut := dropRows(string(b), r.Name)
					if !cut {
						return nil
					}
					return lease.WriteIndexFile(r.Index, []byte(out))
				}); err != nil {
					return err
				}
				fmt.Printf("gone     %s (dangling index row removed)\n", nm)
				goneAt[i] = true
				gone++
				continue
			}
			fmt.Printf("changed  %s\n", nm)
			rs[i].Line = row
			changed++
			continue
		}

		// ⛔⛔ UNREACHABLE IS NOT ALWAYS LOST, AND REPAIR MUST NOT FIGHT A
		// DELETION. Putting the row back for a memory whose file was removed on
		// purpose leaves the index pointing at nothing -- the same broken index
		// this command exists to prevent, only from the other side.
		//
		// Measured 2026-09-07: a handover note was deleted once its work was
		// done, its row taken out by hand, and the next mem-verify put the row
		// straight back.
		//
		// ⚠ AND THE CHECK BELONGS HERE, NOT BEFORE THE TWO ABOVE. Tried first
		// at the top of the loop, it declared three live entries deleted --
		// their record name is not their file name (mem-add was called with a
		// name of its own while the row links elsewhere), so <name>.md was
		// absent although the memory and its row were both fine. Nothing was
		// lost, because no row linked to those names either, but three entries
		// silently stopped being verified. Asking only once an entry is already
		// unreachable cannot make that mistake.
		if _, err := os.Stat(memoryFile(r)); errors.Is(err, os.ErrNotExist) {
			fmt.Printf("gone     %s (deleted, not put back)\n", nm)
			goneAt[i] = true
			gone++
			continue
		}

		// ⛔⛔ REACHABILITY IS TRANSITIVE, AND A MEMORY MOVED INTO A HUB HAS NOT
		// GONE MISSING. The index reaches it in two hops instead of one, which
		// is exactly what a hub file is for.
		//
		// Measured 2026-09-23: MEMORY.md had grown to 214 lines / 27 KB and the
		// reader truncated the last 19, hiding real memories at startup. The
		// only remedy is to fold rows into hub files -- and repairing on a
		// one-hop test put every folded row straight back, so the index could
		// never shrink. The command meant to protect the index was holding it
		// above its own read limit.
		// The walk was taken (or refused, above) for this index already, so this
		// reads its cache and cannot meet an unread input.
		if reach[r.Index][r.Name+".md"] {
			fmt.Printf("hubbed   %s\n", nm)
			hubbed++
			continue
		}
		missing++
		if !*repair {
			fmt.Printf("MISSING  %s\n", nm)
			continue
		}
		// A record from before mem-add refused linkless lines: re-inserting its
		// text would repeat the bug, so say what is needed instead.
		if !strings.Contains(r.Line, "("+r.Name+".md)") {
			fmt.Printf("MISSING  %s (the recorded line has no link; add one with: agentsync mem-add %s)\n", nm, nm)
			continue
		}
		if err := withIndexLease(func() error {
			b, err := readIndex(r.Index)
			if err != nil {
				return err
			}
			out, _ := insert(string(b), r.Line, r.Section)
			return lease.WriteIndexFile(r.Index, []byte(out))
		}); err != nil {
			return err
		}
		fmt.Printf("REPAIRED %s\n", nm)
	}
	if gone > 0 {
		// Forget the records whose memory is gone, so a later run neither
		// checks them nor puts their rows back.
		keep := make([]record, 0, len(rs)-gone)
		for i, r := range rs {
			if !goneAt[i] {
				keep = append(keep, r)
			}
		}
		rs = keep
	}
	if changed > 0 || gone > 0 {
		// Persist the rewritten text, so the next run says "ok" rather than
		// reporting the same edit for ever.
		if err := saveRecords(rs); err != nil {
			return err
		}
	}
	if changed > 0 {
		fmt.Printf("\n%d index entr%s been reworded since being added, and still reach the memory.\n", changed, map[bool]string{true: "y has", false: "ies have"}[changed == 1])
	}
	if gone > 0 {
		fmt.Printf("\n%d memor%s been deleted; nothing was put back for %s.\n",
			gone, map[bool]string{true: "y has", false: "ies have"}[gone == 1],
			map[bool]string{true: "it", false: "them"}[gone == 1])

	}
	if missing > 0 {
		fmt.Printf("\n%d entr%s had been dropped from the index.\n", missing, map[bool]string{true: "y", false: "ies"}[missing == 1])
	}
	// ⛔⛔ SAY WHAT "hubbed" MEANS, BECAUSE THE WORD ALONE READS AS A LOSS.
	//
	// A run whose entries have all been folded ends on a wall of "hubbed" and
	// nothing else, and the reader supplies the meaning. On 2026-09-26 the
	// reader was me: I took six of them for entries a concurrent session had
	// destroyed, "repaired" them by re-inserting their rows five times over --
	// which is precisely the re-inflation reachableFrom's comment warns about,
	// and my index was 20.6 KB by morning because of it -- and wrote a memory
	// telling the next session never to trust this command. Every one of those
	// was wrong; orphans said 1039 of 1039 reachable the whole time.
	//
	// The verdict was right and unreadable, which costs the same as being
	// wrong. One line is the whole fix.
	if hubbed > 0 {
		fmt.Printf("\n%d entr%s reached through a hub file rather than a row of its own.\n",
			hubbed, map[bool]string{true: "y is", false: "ies are"}[hubbed == 1])
		fmt.Println("That is the index being compacted, not a loss: nothing to do, and")
		fmt.Println("re-adding the rows would undo the only thing that keeps it readable.")
	}
	if len(refusals) > 0 {
		fmt.Printf("\n%d record(s) were refused and not checked; every other record above was.\n", len(refusals))
		return fmt.Errorf("mem-verify: %d record(s) refused: %w", len(refusals), errors.Join(refusals...))
	}
	if missing == 0 && gone == 0 {
		fmt.Println("\nEvery memory this session registered is still reachable.")
	}
	return nil
}

// waitAcquire keeps asking for a lease until it is ours or the deadline passes.
//
// Why it exists: `agentsync claim X && work` is the whole protocol, and it has
// no patience. A session that wants a resource another is five minutes from
// finishing with has to come back and ask by hand -- and the gap between "their
// lease lapsed" and "somebody noticed" is where two sessions pick up the same
// item, or where the waiting one decides to act anyway. Measured on 2026-10-25:
// a session waited out a 32-bit-targets lease in 11 attempts and then found the
// holder had already done the release it was waiting to make, which is the good
// outcome and needed no hand-holding.
//
// ⛔ now and sleep are injected for the same reason Store.Now is: a test for
// the waiting must not wait. With a fake clock whose sleep advances it, every
// branch here is reachable in microseconds.
//
// It returns the last *lease.Held when the deadline passes, so the caller
// prints the same REFUSED block it prints without --wait. A session that waited
// and still did not get it is in exactly the state it would have been in
// immediately, and should read the same.
func waitAcquire(s lease.Store, resource, owner, note string, ttl, wait, every time.Duration,
	now func() time.Time, sleep func(time.Duration), out io.Writer) (lease.Lease, error) {
	return waitAcquireFor(s, resource, owner, note, "", ttl, wait, every, now, sleep, out, nil)
}

// waitAcquireFor is waitAcquire for a requester that can stop wanting the
// lease. wanted, when not nil, is asked before EVERY attempt, the first one
// included, and its error ends the wait: a session whose turn is over has no use
// for a lease, and granting it one parks the resource for the queue behind it
// (agentsync#33, variant c: a background `claim --wait` outliving its run).
func waitAcquireFor(s lease.Store, resource, owner, note, keep string, ttl, wait, every time.Duration,
	now func() time.Time, sleep func(time.Duration), out io.Writer, wanted func() error) (lease.Lease, error) {
	start := now()
	stop := start.Add(wait)
	hintAfter := envDuration("AGENTSYNC_HINT_AFTER", defaultHintAfter)
	announced, hinted := false, false
	for attempts := 1; ; attempts++ {
		if wanted != nil {
			if err := wanted(); err != nil {
				// Out of the line too: a session that no longer wants the lease
				// must not make the next one wait for its place to lapse.
				_ = s.Leave(resource, owner)
				return lease.Lease{}, err
			}
		}
		l, err := s.AcquireKeep(resource, owner, note, keep, ttl)
		if err == nil {
			if announced {
				fmt.Fprintf(out, "         got it on attempt %d\n", attempts)
			}
			return l, nil
		}
		var held *lease.Held
		var queued *lease.Queued
		if !errors.As(err, &held) && !errors.As(err, &queued) {
			// Not "somebody holds it" but "the store would not answer". Waiting
			// on that would spend the whole deadline reporting nothing.
			_ = s.Leave(resource, owner)
			return lease.Lease{}, err
		}
		// Take, or keep, this session's place in line. ⛔ It outlives the wait
		// by placeLife on purpose: `claim --wait 9m` run again straight after a
		// deadline must find its place, not the back of the line -- the
		// polling this replaces lost exactly that way, nine times running.
		before, werr := waitPlace(s, resource, owner, placeUntil(now(), stop, every))
		if werr != nil {
			return lease.Lease{}, werr
		}
		if !announced {
			// Said ONCE. Repeating the holder and their note on every retry
			// teaches the reader to skim the line that matters.
			if held != nil {
				fmt.Fprintf(out, "WAITING  %s\n         held by %s until %s\n",
					resource, short(held.By.Owner), held.By.Expires.Format("15:04:05"))
				if held.By.Note != "" {
					fmt.Fprintf(out, "         %q\n", held.By.Note)
				}
			} else {
				fmt.Fprintf(out, "WAITING  %s\n         free, but it is not your turn\n", resource)
			}
			fmt.Fprintf(out, "         in line: %d session(s) ahead of you, first come first served\n", before)
			fmt.Fprintf(out, "         retrying every %s until %s\n", every, stop.Format("15:04:05"))
			announced = true
		}
		// Said ONCE, after hintAfter: still in line behind a live holder is when
		// waiting stops being the better move than asking the holder.
		if !hinted && held != nil && now().Sub(start) >= hintAfter {
			fmt.Fprintf(out, "         still in line after %s; %s\n", hintAfter, handoverHint(held.By.Owner))
			hinted = true
		}
		if now().Add(every).After(stop) {
			return lease.Lease{}, err
		}
		sleep(every)
	}
}

// placeGrace is how long a place survives its wait's deadline, and placeMax
// the longest it ever survives its last refresh.
//
// Three minutes of grace because a session re-running `claim --wait` reads the
// refusal and often does something first (review of #53: one minute was lost
// by a turn that ran prwait in between); ten minutes at most because a waiter
// that died blocks a FREE resource for as long as its place lives, and with
// `--every 1h` three retries was three hours.
const (
	placeGrace = 3 * time.Minute
	placeMax   = 10 * time.Minute
)

// placeUntil is when a place refreshed at now lapses: three retries ahead, so
// one slow attempt does not lose it, at least placeGrace, and never past the
// wait's deadline plus placeGrace nor more than placeMax from now.
func placeUntil(now, stop time.Time, every time.Duration) time.Time {
	life := 3 * every
	if life < placeGrace {
		life = placeGrace
	}
	if life > placeMax {
		life = placeMax
	}
	until := now.Add(life)
	if stop.Before(now) {
		stop = now
	}
	if limit := stop.Add(placeGrace); until.After(limit) {
		return limit
	}
	return until
}

// waitPlace is lease.Store.Wait, replaceable so a test can make it fail while
// the lease itself still answers.
var waitPlace = func(s lease.Store, resource, owner string, until time.Time) (int, error) {
	return s.Wait(resource, owner, until)
}

func claim(args []string) error {
	fs := newFlags("claim")
	ttl := fs.Duration("ttl", 45*time.Minute, "how long before anyone may take it")
	note := fs.String("note", "", "what you are doing, for the next session to read")
	wait := fs.Duration("wait", 0, "keep asking until the holder's lease lapses, up to this long, first come first served; "+
		"a wait for an organisation overtaken for 2m by claims on its repositories then holds them back (at most 45m more) until its turn")
	every := fs.Duration("every", 15*time.Second, "how often to ask again while --wait is set")
	keep := fs.String("keep-lease", "", "why the lease must survive a successful ghmerge/ghrelease (otherwise it is released by them)")
	// Flags anywhere, because `claim o/r --note "..."` is what a hand reaches
	// for and a resource name cannot look like a flag. parseAnywhere says why
	// tell and mem-add must NOT do the same.
	rest, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return errors.New("usage: agentsync claim [--ttl d] [--note s] [--wait d [--every d]] <resource>...")
	}
	resources, rejected := sift(rest)
	for _, r := range rejected {
		fmt.Fprintf(os.Stderr, "ignored  %q -- %s\n", r.arg, r.why)
	}
	if len(resources) == 0 {
		return errors.New("nothing to claim: every argument was an option or a note")
	}
	// ⛔ --wait takes ONE resource. Waiting for several would acquire them as
	// they free and block on the rest, leaving the session holding some of what
	// it asked for while still unable to start -- which is the half-held state
	// `claim X && work` exists to prevent. A refusal is better than semantics
	// nobody chose.
	if *wait > 0 && len(resources) != 1 {
		return fmt.Errorf("--wait takes exactly one resource, got %d: waiting for several would leave you "+
			"holding the ones that freed while still blocked on the rest", len(resources))
	}
	if *every <= 0 {
		return errors.New("--every must be positive: a zero interval is a busy loop, not a wait")
	}
	s := store()
	failed := false
	for _, r := range resources {
		var l lease.Lease
		var err error
		if *wait > 0 {
			// The wait carries this session's id and is dropped once the session
			// has gone quiet: a background wait outlives its turn otherwise.
			me := owner()
			projects := filepath.Join(home(), ".claude", "projects")
			grace := envDuration("AGENTSYNC_WAIT_GRACE", defaultWaitGrace)
			l, err = waitAcquireFor(s, r, me, *note, *keep, *ttl, *wait, *every, time.Now, time.Sleep, os.Stdout,
				func() error { return sessionGone(projects, me, time.Now, grace) })
		} else {
			l, err = s.AcquireKeep(r, owner(), *note, *keep, *ttl)
		}
		var held *lease.Held
		var queued *lease.Queued
		switch {
		case errors.Is(err, errRequesterGone):
			failed = true
			fmt.Printf("DROPPED  %s\n         %v\n", r, err)
		case errors.As(err, &queued):
			failed = true
			fmt.Printf("QUEUED   %s\n         free, but %d session(s) waited longer; your turn comes after:\n", r, len(queued.Ahead))
			for _, w := range queued.Ahead {
				fmt.Printf("         %s, waiting since %s\n", short(w.Owner), w.Since.Format("15:04:05"))
			}
			fmt.Printf("         wait your turn: agentsync claim --wait <d> %s\n", r)
		case errors.As(err, &held):
			failed = true
			fmt.Printf("REFUSED  %s\n         held by %s until %s\n", r, short(held.By.Owner), held.By.Expires.Format("15:04:05"))
			// ⛔ SAY WHICH SPELLING THE HOLDER USED when it is not the one
			// asked for. The lease may be on the clone directory
			// ("go-gitsafe-gitsafe"), the bare name ("gitsafe") or the
			// organisation around it, and a refusal that names only the owner
			// leaves the refused session unable to find the row in `claims` --
			// which is how a subagent came to wait on a key nobody was using
			// (2026-11-22). The holder's own words are the address.
			//
			// ⛔ The comparison is RAW, not normalised. `claims` prints the
			// resource as the holder wrote it, so the question here is "will
			// the refused session recognise that row", and the answer is about
			// the TEXT. A normalised comparison stays silent for exactly the
			// pairs Normalize unifies -- `github.com/o/r` against `o/r`,
			// `o/r.git`, `git@github.com:o/r`, a different case -- which are
			// the rows hardest to recognise, and the ones this line exists for.
			if held.By.Resource != r {
				fmt.Printf("         as %q -- the same resource under another spelling; that is the name in `claims`\n",
					held.By.Resource)
			}
			fmt.Printf("         %s\n", describe(held.By, time.Now(), s.Idle))
			if held.By.Note != "" {
				fmt.Printf("         %q\n", held.By.Note)
			}
			fmt.Printf("         %s\n", handoverHint(held.By.Owner))
		case err != nil:
			return err
		default:
			fmt.Printf("claimed  %s until %s\n", r, l.Expires.Format("15:04:05"))
			if s.Idle > 0 {
				fmt.Printf("         another session may take it after %s without a publish or a renewal\n", s.Idle)
			}
		}
		// Printed on BOTH outcomes. The holder needs them because that is who
		// they were left for; the refused session needs them because what it
		// was about to say may already be there, and because a note left for
		// the previous holder is usually still true.
		showMessages(s, r)
	}
	if failed {
		return errUnavailable
	}
	return nil
}

// messageWindow is how far back a reader is shown.
//
// A day, because the leases these accompany last 45 minutes and the sessions
// holding them run for days: anything older than a day is about work that has
// since moved, and showing it teaches the reader to skim the ones that matter.
// What is older is COUNTED rather than hidden -- see Store.Messages.
const messageWindow = 24 * time.Hour

// showMessages prints what has been left about a resource, and says so when it
// is hiding something.
func showMessages(s lease.Store, resource string) {
	writeMessages(os.Stdout, os.Stderr, s, resource)
}

// What one claim prints of an inbox, at most. A bound on what is READ is not a
// bound on what is PRINTED: 130 messages of 127 bytes each, all inside the 1 MiB
// inbox limit, printed 6,240,000 bytes on one claim, into a session's context.
const (
	maxShownMessages = 20        // the newest this many
	maxShownText     = 400       // bytes of one message's text
	maxShownBytes    = 16 * 1024 // bytes of text over all of them
)

// writeMessages is showMessages with its streams, so a test can count what is
// printed. The newest messages are the ones shown; the count of the rest is said.
func writeMessages(out, errOut io.Writer, s lease.Store, resource string) {
	live, dropped, evicted, err := s.MessagesEvicted(resource, messageWindow)
	if err != nil {
		// Not fatal: a claim that succeeded has succeeded, and saying nothing
		// about an unreadable inbox is the only outcome worse than saying this.
		fmt.Fprintf(errOut, "         (its messages could not be read: %v)\n", err)
		return
	}
	shown, budget := 0, maxShownBytes
	// Walk newest first to decide what fits, then print oldest first.
	first := len(live)
	for first > 0 && shown < maxShownMessages && budget > 0 {
		first--
		shown++
		budget -= min(len(live[first].Text), maxShownText)
	}
	hidden := first
	for _, m := range live[first:] {
		fmt.Fprintf(out, "         ← %s, %s: %s\n", short(m.From), m.At.Format("15:04:05"), clip(oneLine(m.Text), maxShownText))
	}
	if hidden > 0 {
		fmt.Fprintf(out, "         (%d more message(s) not shown; agentsync messages %s for all)\n", hidden, lease.Display(resource))
	}
	if dropped > 0 {
		fmt.Fprintf(out, "         (%d older or unreadable message(s) not shown; agentsync messages %s --max-age 0 for all)\n",
			dropped, lease.Display(resource))
	}
	if evicted > 0 {
		fmt.Fprintf(out, "         (%d older message line(s) were not read at all: only the newest are; no --max-age brings them back, agentsync forget %s clears the inbox)\n",
			evicted, lease.Display(resource))
	}
	if len(live) > 0 {
		fmt.Fprintf(out, "         (agentsync forget %s once you have acted on them)\n", resource)
	}
}

// clip shortens s to at most n bytes, on a rune boundary, and says it did.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// oneLine keeps a multi-line message from breaking the column this prints in,
// without throwing any of it away.
func oneLine(s string) string {
	return lease.DisplayText(strings.Join(strings.Fields(s), " "))
}

var errUnavailable = errors.New("at least one resource is held by another session")

// A rejection is an argument that is not a resource, and why.
type rejection struct{ arg, why string }

// sift separates the resources from what only reached the list because Go's
// flag package stops parsing at the first non-flag argument.
//
// "agentsync claim go-widgets/toolkit --note 'adding X'" therefore claims
// THREE things: the repository, the literal "--note", and the sentence. 25 of
// the 158 leases in the shared directory were like that -- 24 sentences and one
// "--note" -- written by two sessions that each believed they had said one
// thing.
//
// The repository itself does get claimed, so nothing was left unprotected. What
// it costs is the listing every session reads before deciding where to work,
// where a sixth of the entries were prose. So these are dropped and named
// rather than refused: the real resource beside them is still claimed, and
// "claim X && work" still proceeds.
// An option written without "=" takes the NEXT argument as its value, which is
// what the flag package would have done had it still been parsing. Dropping the
// option without its value would leave a one-word note -- "why", "urgent" --
// standing as a resource, indistinguishable from a repository by any test on
// the string itself.
func sift(args []string) (resources []string, rejected []rejection) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "-"):
			rejected = append(rejected, rejection{a, "that is an option, not a resource"})
			if !strings.Contains(a, "=") && i+1 < len(args) {
				i++
				rejected = append(rejected, rejection{args[i], "that is " + a + "'s value"})
			}
		case strings.TrimSpace(a) == "":
			rejected = append(rejected, rejection{a, "that is empty"})
		case strings.ContainsAny(a, " \t"):
			rejected = append(rejected, rejection{a, "that reads as a note, not a resource"})
		// ⛔⛔ "." IS THE SAME STRING IN EVERY WORKING DIRECTORY, which is what
		// makes it the worst possible resource name: it looks like "here" and
		// behaves like a single global lock. Two sessions in two unrelated
		// checkouts both hold "." and believe they have coordinated; a third
		// reads `claims`, sees a holder on ".", and learns nothing about which
		// repository is taken.
		//
		// Measured 2026-11-22, both live, both today: `.` held by 84a9d912 until
		// 20:02 (seen at 19:18), and `..lease` in the shared directory, written
		// at 14:54. A path is the same mistake spelled longer.
		//
		// Dropped and named rather than refused, like the cases above: the real
		// resource beside it is still claimed, and `claim X && work` proceeds.
		// The reason says what to write instead, because the session that typed
		// this was trying to name where it was standing.
		case a == "." || a == ".." || filepath.IsAbs(a) || strings.HasPrefix(a, "~"):
			rejected = append(rejected, rejection{a, "that is a directory, not a resource: " +
				"every session's \".\" is a different place and they would all hold the same lease -- " +
				"name the repository, as `git remote -v` spells it"})
		default:
			resources = append(resources, a)
		}
	}
	return resources, rejected
}

func release(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agentsync release <resource>...")
	}
	resources, rejected := sift(args)
	for _, r := range rejected {
		fmt.Fprintf(os.Stderr, "ignored  %q -- %s\n", r.arg, r.why)
	}
	s := store()
	for _, r := range resources {
		dropped, err := s.Release(r, owner())
		if err != nil {
			return err
		}
		if !dropped {
			fmt.Printf("not held  %s\n", r)
			continue
		}
		fmt.Printf("released %s\n", r)
		// The last moment this session will look at this resource, and
		// therefore the last chance it has to read what somebody left for it.
		// A message that arrives while the work is already done is still worth
		// seeing: it is usually "that is already fixed", and the next session
		// inherits it either way.
		showMessages(s, r)
	}
	return nil
}

// claims answers one question — what is taken RIGHT NOW — and for a long time it
// answered it badly: of 546 leases on this machine, 527 were expired and 19 were live,
// so a session scanning the list to avoid a collision had to read 97% noise to find the
// 3% that could stop it. Expired leases are history; they are shown on request.
//
// ⛔ Hiding is announced, never silent. A tool that drops rows without saying so lies by
// omission, and the next reader counts what is printed.
func claims(args []string) error {
	fs := newFlags("claims")
	all := fs.Bool("all", false, "show expired leases too — they are history, not holds")
	renewals := fs.Int("renewals", defaultRenewalWarn, "warn when a holder has renewed more than this many times in a row while a queue waits")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ls, unread, err := store().Inventory()
	if err != nil {
		return err
	}
	// ⛔ A lease file that could not be read is NOT a free resource: List skips it,
	// so without this the listing below would say "nobody holds it" about a
	// resource somebody may hold. Each one is named, escaped.
	for _, u := range unread {
		fmt.Printf("UNREAD   %s\n", lease.Display(u.Error()))
	}
	// ⛔ A queue file that could not be read is a line that may exist: the count
	// reaches the reader on a line of its own and the exit status is non-zero, so a
	// short list never looks complete. The listing error is not read here: it is the
	// error of the very ReadDir Inventory made above and returned if it failed.
	lines, qunread, _ := store().ReadLines()
	done := func() error {
		if qunread == 0 {
			return nil
		}
		fmt.Printf("UNREAD   %d queue file(s) could not be read; the lines listed may be incomplete\n", qunread)
		return exitError(1)
	}
	if len(ls) == 0 && len(lines) == 0 {
		if len(unread) > 0 {
			fmt.Printf("no readable lease; %d lease file(s) could not be read, so nothing can be said to be free\n", len(unread))
			return done()
		}
		if qunread > 0 {
			return done()
		}
		fmt.Println("no resource is claimed")
		return nil
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].Resource < ls[j].Resource })
	now := time.Now()
	me := owner()
	shown, hidden := visible(ls, now, *all)
	for _, l := range shown {
		state := "held"
		if l.Expired(now) {
			state = "EXPIRED"
		}
		mine := ""
		if l.Owner == me {
			mine = "  (this session)"
		}
		fmt.Printf("%-8s %-42s %s until %s%s\n", state, lease.Display(l.Resource), short(l.Owner), l.Expires.Format("15:04:05"), mine)
		if state == "held" {
			fmt.Printf("         %s\n", describe(l, now, idleLimit()))
		}
		if l.Note != "" {
			fmt.Printf("         %q\n", l.Note)
		}
		// The line behind the holder (agentsync#42): who gets it next is what a
		// session reading this list is deciding about.
		if q, qerr := store().Line(l.Resource); qerr != nil {
			fmt.Printf("         in line: unreadable (%v)\n", qerr)
		} else if len(q) > 0 {
			fmt.Printf("         in line: %s\n", lineText(q))
			// ⛔ A WARNING, never a revocation: a holder that renews past a queue
			// may be mid-merge. It is the reader's cue to ask the holder.
			if state == "held" && renewalWarning(l, q, *renewals) {
				fmt.Printf("         WARNING  renewed %d times in a row while %d session(s) wait (limit %d); "+
					"nothing is revoked -- %s\n", l.Renewals, len(q), *renewals, handoverHint(l.Owner))
			}
		}
	}
	// ⛔ A line with no lease row above it is printed too: a FREE resource that
	// refuses a claim as QUEUED is exactly what a session runs `claims` to
	// understand (review of #53), and it has no row to hang from.
	var free []string
	for r := range lines {
		if !shownFor(shown, r) {
			free = append(free, r)
		}
	}
	sort.Strings(free)
	for _, r := range free {
		holds := "nobody holds it"
		if len(unread) > 0 {
			holds = fmt.Sprintf("no readable lease holds it (%d unread)", len(unread))
		}
		fmt.Printf("%-8s %-42s %s\n         in line: %s\n", "free", lease.Display(r), holds, lineText(lines[r]))
	}
	if hidden > 0 {
		fmt.Printf("\n%d expired lease(s) not shown; --all to see them.\n", hidden)
	}
	if len(shown) == 0 && len(free) == 0 && len(unread) == 0 && qunread == 0 {
		fmt.Println("nothing is held right now.")
	}
	return done()
}

// defaultRenewalWarn is K: the number of renewals past a waiting queue after
// which `claims` says so.
const defaultRenewalWarn = 3

// renewalWarning reports whether holder l has renewed more than k times in a row
// while somebody else waits in line q.
func renewalWarning(l lease.Lease, q []lease.Waiter, k int) bool {
	for _, w := range q {
		if w.Owner != l.Owner {
			return l.Renewals > k
		}
	}
	return false
}

func lineText(q []lease.Waiter) string {
	names := make([]string, len(q))
	for i, w := range q {
		names[i] = fmt.Sprintf("%s since %s", short(w.Owner), w.Since.Format("15:04:05"))
	}
	return strings.Join(names, ", ")
}

// shownFor reports whether a lease row that is one claim with resource is
// already printed, with the merged line under it. ⛔ One CLAIM, not one file
// (review of #53): a line under `gitsafe` was printed as "free, nobody holds
// it" while go-gitsafe/gitsafe was held.
func shownFor(shown []lease.Lease, resource string) bool {
	for _, l := range shown {
		if lease.Overlaps(l.Resource, resource) {
			return true
		}
	}
	return false
}

// visible is the decision claims makes, kept separate from the printing so it can be
// tested without a store or a captured stdout: which leases to show, and how many were
// left out. Nothing is ever dropped without being counted — the caller announces the
// number, because a listing that quietly omits rows is read as a listing of everything.
func visible(ls []lease.Lease, now time.Time, all bool) (shown []lease.Lease, hidden int) {
	for _, l := range ls {
		if l.Expired(now) && !all {
			hidden++
			continue
		}
		shown = append(shown, l)
	}
	return shown, hidden
}

func whoami([]string) error {
	fmt.Printf("owner   %s\nlocks   %s\nindex   %s\n", owner(), filepath.Join(root(), "locks"), memoryIndex())
	return nil
}

// exitError is a command that has already said what it had to say and only
// wants the process to end with this status.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// newFlags is a flag set that reports a bad flag to the caller instead of
// exiting on the spot, so the failure can be tested. parseFlags gives back what
// flag.ExitOnError did: the flag package has already printed the message and
// the usage, a request for help ends with status 0, anything else with 2.
func newFlags(name string) *flag.FlagSet { return flag.NewFlagSet(name, flag.ContinueOnError) }

func parseFlags(fs *flag.FlagSet, args []string) error {
	err := fs.Parse(args)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, flag.ErrHelp):
		return exitError(0)
	default:
		return exitError(2)
	}
}

// osExit is replaceable so a test can run main.
var osExit = os.Exit

func main() { osExit(run(os.Args)) }

// run is main without the exit: it returns the process status.
func run(argv []string) int {
	cmds := map[string]func([]string) error{
		"claim": claim, "release": release, "claims": claims,
		"mem-add": memAdd, "mem-verify": memVerify, "whoami": whoami,
		"orphans": orphans, "mem-fold": memFold,
		"tell": tell, "messages": messages, "forget": forget, "gate": gate,
	}
	if len(argv) < 2 {
		fmt.Fprintln(os.Stderr, "usage: agentsync {claim|release|claims|gate|tell|messages|forget|mem-add|mem-verify|mem-fold|orphans|whoami} ...")
		return 2
	}
	fn, ok := cmds[argv[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "agentsync: unknown command %q\n", argv[1])
		return 2
	}
	err := fn(argv[2:])
	if err == nil {
		return 0
	}
	var ex exitError
	if errors.As(err, &ex) {
		return int(ex)
	}
	var ue usageError
	if errors.As(err, &ue) {
		fmt.Fprintln(os.Stderr, "agentsync:", err)
		return 2
	}
	if errors.Is(err, errUnavailable) {
		return 1 // a refusal is a result, not a crash
	}
	fmt.Fprintln(os.Stderr, "agentsync:", err)
	return 1
}
