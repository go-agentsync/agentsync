package lease

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// A Message is something one session needs the holder of a resource to know.
//
// It exists because the refusal was a dead end. `claim` names the holder and
// prints their note, which tells the refused session where to go -- and gives it
// nowhere to answer. On 2026-10-11 a session was refused go-crdt/collab by a
// holder whose note said it was about to measure and fix four reachable x/net
// advisories, work that had landed two days earlier and was already tagged. The
// refused session knew that. It had no way to say so, and the holder had no way
// to be told: agentsync coordinates by locks and nothing else, and the sessions
// it coordinates cannot see each other.
//
// A message is therefore not chat. It is the one thing a lock protocol is
// missing: a channel from whoever was turned away back to whoever is holding.
type Message struct {
	Resource string    `json:"resource"`
	From     string    `json:"from"`
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
}

// messagesPath is the lease's own path with a different suffix, so the resource
// is spelled the same way for both.
//
// That matters more than it looks: Normalize folds "https://github.com/o/r",
// "git@github.com:o/r" and "o/r" onto one name, and a message file that did its
// own sanitising would let two spellings of one repository leave notes in two
// places, each reader seeing half.
func (s Store) messagesPath(resource string) string {
	return strings.TrimSuffix(s.path(resource), ".lease") + ".messages"
}

// Tell leaves a message about a resource, for whoever holds it now or next.
//
// ONE WRITE, APPENDED. Not read-modify-write: that is exactly what dropped
// index lines out of a shared MEMORY.md when several sessions edited it at once,
// and this file has the same several writers. A single Write of a single line to
// a file opened O_APPEND is what the filesystem will not interleave, so two
// sessions telling at the same moment both arrive. (The ROOM check before that
// write is a read, so it is made under the inbox's lock, in the same step.)
//
// A message with no text is refused rather than stored, because an empty note
// read by a holder is indistinguishable from no note at all and costs them the
// time to look.
func (s Store) Tell(resource, from, text string) (Message, error) {
	return s.tell(resource, from, text, inboxReserve)
}

// inboxReserve is the room an ordinary message leaves free in an inbox, so the
// notice that a lease was taken (the one message nobody may be refused) always
// has somewhere to land: a Tell is refused once the file would pass
// maxMessagesFile minus this, and recordTake alone may use the rest.
const inboxReserve = 16 << 10

func (s Store) tell(resource, from, text string, reserve int) (Message, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Message{}, errors.New("a message with nothing in it is worse than none: the holder reads it and learns nothing")
	}
	if strings.TrimSpace(resource) == "" {
		return Message{}, errors.New("a message needs a resource to be about")
	}
	// ⛔ A BOUND ON THE READER IS A BOUND ON ITS WRITER. Messages reads at most
	// maxMessagesFile of a resource's inbox, and Tell used to append without
	// looking: a text of any length, to a file of any size, so one session could
	// make an inbox every other session's reader refuses -- and the messages
	// already in it with it. Refused here, before a byte reaches the disk.
	if len(text) > MaxMessageText {
		return Message{}, fmt.Errorf("a message of %d bytes (limit %d): every holder reads it on every claim -- put the detail in a file and say where it is", len(text), MaxMessageText)
	}
	if len(resource) > MaxResourceLen || len(from) > MaxResourceLen {
		return Message{}, fmt.Errorf("a resource or sender of more than %d bytes names nobody", MaxResourceLen)
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return Message{}, fmt.Errorf("mkdir of the store %s refused: %w", named(s.Dir), reason(err))
	}

	m := Message{Resource: Normalize(resource), From: from, Text: text, At: s.now()}
	// Compact, and on one line: the reader splits by line, so a message
	// containing a newline would arrive as two half-messages. json.Marshal
	// escapes newlines inside the string, which is what keeps that true.
	body, err := json.Marshal(m)
	if err != nil {
		return Message{}, err
	}
	// O_NONBLOCK for the same reason readAtMost has it: a FIFO at this name makes
	// a plain open for writing wait for a reader that never comes, inside every
	// session's `tell` and every gate's recordTake.
	// ⛔ THE ROOM CHECK AND THE APPEND ARE ONE STEP, so they run under the inbox's
	// own lock. The append alone needs none (O_APPEND does not interleave two
	// lines), but "is there room" is a read followed by a write: sixteen tellers
	// at once each saw room for one more and the inbox reached 1,055,740 bytes
	// against a bound of 1,048,576 -- past which Messages refuses the WHOLE file,
	// for every reader, and only `forget` (which deletes the unread) recovers.
	unlock, err := s.lock(s.messagesPath(resource))
	if err != nil {
		return Message{}, fmt.Errorf("the inbox %s cannot be locked: %w", named(s.messagesPath(resource)), reason(err))
	}
	defer unlock()
	// O_NOFOLLOW: a symlink at the inbox's name made this append land in
	// whatever it pointed at, outside the store.
	f, err := os.OpenFile(s.messagesPath(resource), os.O_APPEND|os.O_CREATE|os.O_WRONLY|openNonBlock|openNoFollow, 0o600)
	if err != nil {
		return Message{}, fmt.Errorf("open of the inbox %s refused: %w", named(s.messagesPath(resource)), reason(err))
	}
	defer f.Close()
	if err := inboxRoom(f, resource, len(body), reserve); err != nil {
		return Message{}, err
	}
	if err := appendLine(f, append(body, '\n')); err != nil {
		return Message{}, err
	}
	// Reported, not assumed: a write that returned without error can still have
	// gone nowhere if the file is on something that lies, and this is the last
	// moment anybody could notice.
	return m, f.Sync()
}

// inboxRoom says whether n more bytes (and a newline) may be appended to the
// open inbox f: it must be a regular file and stay within maxMessagesFile less
// reserve. The caller holds the inbox's lock, or the answer is stale on arrival.
func inboxRoom(f *os.File, resource string, n, reserve int) error {
	info, err := statOpen(f)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("lease: the inbox for %s is %s, not a regular file", Display(resource), info.Mode().Type())
	}
	if limit := int64(maxMessagesFile - reserve); info.Size()+int64(n)+1 > limit {
		return fmt.Errorf("the inbox for %s holds %d bytes of the %d it may reach: the holder has not cleared it (agentsync forget %s)", Display(resource), info.Size(), limit, Display(resource))
	}
	return nil
}

// maxMessagesFile bounds one resource's inbox, for the reader and -- through
// Tell -- for every writer.
const maxMessagesFile = 1 << 20

// appendLine is the one Write of a message; a variable so a test can make it
// fail, which a real file cannot be made to do portably.
var appendLine = func(f *os.File, b []byte) error { _, err := f.Write(b); return err }

// textKey is what every line Tell writes contains (Message's Text field, which
// json.Marshal always emits).
var textKey = []byte(`"text"`)

// hasTextString reports whether line spells the "text" member with a STRING
// value: the key, optional blanks, a colon, optional blanks, an opening quote.
// The key alone is not enough -- `{"text":1}` has it, is no message, and cost
// 44,195,336 bytes and 476,722 allocations to parse by the megabyte -- so the
// filter is on the member's type. It allocates nothing.
func hasTextString(line []byte) bool {
	for rest := line; ; {
		i := bytes.Index(rest, textKey)
		if i < 0 {
			return false
		}
		rest = rest[i+len(textKey):]
		// `"text":"` with blanks allowed around the colon; a one-byte-per-step
		// scan, so nothing is allocated.
		v := bytes.TrimLeft(rest, " \t")
		if bytes.HasPrefix(v, []byte(":")) && bytes.HasPrefix(bytes.TrimLeft(v[1:], " \t"), []byte(`"`)) {
			return true
		}
	}
}

// Messages reads what has been left about a resource, dropping anything older
// than maxAge and SAYING HOW MANY it dropped.
//
// The count is not decoration. A lease expires because a dead session must not
// block a resource for ever, and a message has the same problem the other way
// round: one left three days ago, about work since finished, is noise that
// teaches the next reader to skim. But silently discarding it would make a
// channel that quietly loses things, which is the one property a channel must
// not have. So they are dropped and counted, and the reader can ask for a
// longer window.
//
// A maxAge of zero means keep everything.
func (s Store) Messages(resource string, maxAge time.Duration) (live []Message, dropped int, err error) {
	live, dropped, evicted, err := s.MessagesEvicted(resource, maxAge)
	return live, dropped + evicted, err
}

// mayBeMessage is the pre-parse filter, a variable only so that a test can lift
// it and measure what it saves in the same binary.
var mayBeMessage = hasTextString

// MessagesEvicted is Messages that keeps apart the two reasons a message is not
// returned. dropped is what the caller's window or the parser refused (a longer
// --max-age shows the first kind); evicted is how many OLDER lines were never
// looked at because only the newest maxMessageLines of an inbox are parsed, and
// no window brings those back -- they leave with `forget`. Folding the two into
// one count told a reader that a longer window would show a message that nothing
// but forgetting the newer ones can.
func (s Store) MessagesEvicted(resource string, maxAge time.Duration) (live []Message, dropped, evicted int, err error) {
	// Bounded as a whole and opened non-blocking (readAtMost): the inbox is a
	// file every session may append to, and a FIFO or a very large one must be a
	// named refusal, not a hang or an allocation. A file too large is an ERROR,
	// not a prefix -- a truncated read would hand back older messages and hide
	// the newest, which is the reverse of what a holder needs.
	b, err := readAtMost(s.messagesPath(resource), maxMessagesFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, 0, nil // nothing was ever said, which is not a failure
	}
	if err != nil {
		return nil, 0, 0, err
	}

	now := s.now()
	// Only the newest maxMessageLines lines are parsed; the older ones are
	// counted as evicted, so the reader is told and nothing is lost in silence.
	lines, evicted := tailLines(b, maxMessageLines)
	for _, line := range lines {
		// ⛔ A line without a "text" key is no message (Tell refuses an empty one)
		// and is counted dropped WITHOUT being parsed: parsing allocates about 400
		// bytes a line, so 1 MiB of `{}` lines cost 201,240,800 bytes and 699,192
		// allocations on every claim by every session.
		if !mayBeMessage(line) {
			dropped++
			continue
		}
		// (m is declared here, not above the check: &m escapes to the heap, so a
		// declaration before it cost one allocation per line anyway.)
		var m Message
		if err := json.Unmarshal(line, &m); err != nil {
			// A line that does not parse is counted as dropped rather than
			// skipped in silence, for the same reason as a stale one.
			dropped++
			continue
		}
		if maxAge > 0 && now.Sub(m.At) > maxAge {
			dropped++
			continue
		}
		live = append(live, m)
	}
	sort.Slice(live, func(i, j int) bool { return live[i].At.Before(live[j].At) })
	return live, dropped, evicted, nil
}

// Forget removes every message about a resource, which is what a holder does
// once it has acted on them.
//
// Separate from reading on purpose. If reading cleared them, two holders in a
// row would see different halves of the same conversation, and a session that
// read them and then died would have consumed them for everybody.
func (s Store) Forget(resource string) error {
	err := os.Remove(s.messagesPath(resource))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
