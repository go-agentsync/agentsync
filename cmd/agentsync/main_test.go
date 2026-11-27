package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const index = `# Memory index

- [a](a.md) — first
- [b](b.md) — second

## HARD RULES (feedback)

- [c](c.md) — third
- [d](d.md) — fourth

## Other

- [e](e.md) — fifth
`

func TestInsertAppendsAtTheEndOfTheSection(t *testing.T) {
	out, changed := insert(index, "- [new](new.md) — hook", "## HARD RULES (feedback)")
	if !changed {
		t.Fatal("reported no change")
	}
	lines := strings.Split(out, "\n")
	var at, dAt, otherAt int
	for i, l := range lines {
		switch {
		case strings.Contains(l, "new.md"):
			at = i
		case strings.Contains(l, "d.md"):
			dAt = i
		case strings.HasPrefix(l, "## Other"):
			otherAt = i
		}
	}
	// After the section's last entry and before the next heading. Inserting at
	// the top of a section puts the line inside the block a neighbouring writer
	// is most likely to re-emit, which is how entries were lost.
	if !(at > dAt && at < otherAt) {
		t.Errorf("inserted at %d; want between %d (last entry) and %d (next heading)", at, dAt, otherAt)
	}
}

func TestInsertIsIdempotent(t *testing.T) {
	line := "- [new](new.md) — hook"
	once, _ := insert(index, line, "## Other")
	twice, changed := insert(once, line, "## Other")
	if changed {
		t.Error("second insert reported a change")
	}
	if strings.Count(twice, "new.md") != 1 {
		t.Errorf("line appears %d times; a repair must never duplicate", strings.Count(twice, "new.md"))
	}
}

func TestInsertFallsBackToTheEndWhenTheSectionIsAbsent(t *testing.T) {
	out, changed := insert(index, "- [new](new.md) — hook", "## No Such Heading")
	if !changed {
		t.Fatal("reported no change")
	}
	if !strings.HasSuffix(out, "- [new](new.md) — hook\n") {
		t.Errorf("did not append at the end:\n%s", out[len(out)-80:])
	}
	// Nothing else may be disturbed by the fallback.
	if !strings.Contains(out, "- [e](e.md) — fifth") {
		t.Error("existing entries were damaged")
	}
}

func TestInsertKeepsEveryExistingLine(t *testing.T) {
	out, _ := insert(index, "- [new](new.md) — hook", "## HARD RULES (feedback)")
	for _, want := range []string{"a.md", "b.md", "c.md", "d.md", "e.md", "# Memory index", "## Other"} {
		if !strings.Contains(out, want) {
			t.Errorf("lost %q", want)
		}
	}
}

func TestInsertHandlesAnIndexWithoutTrailingNewline(t *testing.T) {
	out, changed := insert("# Memory index\n\n- [a](a.md) — first", "- [new](new.md) — hook", "")
	if !changed {
		t.Fatal("reported no change")
	}
	if strings.Contains(out, "first- [new]") {
		t.Error("ran the new line onto the previous one")
	}
}

func TestProjectSlugFlattensUnderscoresToo(t *testing.T) {
	// The home directory here is /Users/david_delavennat, and Claude's project
	// directory is -Users-david-delavennat-…: underscores become dashes as well
	// as slashes. Missing that pointed the tool at a path that does not exist.
	got := projectSlug("/Users/david_delavennat/Documents/VCS/GIT/localhost")
	want := "-Users-david-delavennat-Documents-VCS-GIT-localhost"
	if got != want {
		t.Errorf("projectSlug = %q, want %q", got, want)
	}
}

func TestShortTrimsOnlyUUIDs(t *testing.T) {
	if got := short("d53a55df-e77d-4ab6-8e1d-00870803ea64"); got != "d53a55df" {
		t.Errorf("short(uuid) = %q", got)
	}
	if got := short("alice"); got != "alice" {
		t.Errorf("short(name) = %q, want it untouched", got)
	}
}

func TestEnclosingSectionFindsWhereALineLives(t *testing.T) {
	if got := enclosingSection(index, "- [c](c.md) — third"); got != "## HARD RULES (feedback)" {
		t.Errorf("section = %q, want the HARD RULES heading", got)
	}
	if got := enclosingSection(index, "- [a](a.md) — first"); got != "# Memory index" {
		t.Errorf("section = %q, want the top heading", got)
	}
	if got := enclosingSection(index, "- [zz](zz.md) — absent"); got != "" {
		t.Errorf("section = %q, want empty for a line that is not there", got)
	}
}

func TestRepairPutsALineBackInItsSection(t *testing.T) {
	line := "- [c](c.md) — third"
	sec := enclosingSection(index, line)
	dropped := strings.Replace(index, line+"\n", "", 1)
	repaired, changed := insert(dropped, line, sec)
	if !changed {
		t.Fatal("repair reported no change")
	}
	// The guarantee is that the entry comes back INSIDE its section, not at the
	// exact byte offset it left: insert deliberately appends at the end of a
	// section, because the top of a block is what a neighbouring writer is most
	// likely to re-emit. Without this, a repair appends at the end of the FILE
	// and a few of them scramble the index.
	lines := strings.Split(repaired, "\n")
	at, secAt, nextHeading := -1, -1, len(lines)
	for i, l := range lines {
		switch {
		case strings.TrimSpace(l) == strings.TrimSpace(sec):
			secAt = i
		case secAt >= 0 && nextHeading == len(lines) && strings.HasPrefix(l, "#"):
			nextHeading = i
		}
		if strings.Contains(l, "c.md") {
			at = i
		}
	}
	if !(at > secAt && at < nextHeading) {
		t.Errorf("line at %d; want inside %q (%d..%d)", at, sec, secAt, nextHeading)
	}
	if strings.Count(repaired, "c.md") != 1 {
		t.Errorf("appears %d times", strings.Count(repaired, "c.md"))
	}
}

// A memory is present when the index points at it, whatever the pointing text
// says today. Testing the exact recorded text instead treats a corrected line
// as a lost one, and "repairs" it by restoring the claim that was corrected --
// leaving two rows for one memory, one of them false.
func TestRowLinkingFindsARewordedEntry(t *testing.T) {
	const index = "# Memory index\n" +
		"- [old wording](thing.md) — was true yesterday\n" +
		"- [other](other.md) — unrelated\n"

	got := rowLinking(index, "thing")
	if got != "- [old wording](thing.md) — was true yesterday" {
		t.Errorf("did not find the row linking to thing.md: %q", got)
	}
	if rowLinking(index, "absent") != "" {
		t.Error("found a row for a memory nothing links to")
	}
	// A name that is a prefix of another must not match it.
	if rowLinking("- [x](thingamy.md) — n\n", "thing") != "" {
		t.Error("thing matched thingamy.md")
	}
}

func TestWhatIsAResourceAndWhatOnlyLooksLikeOne(t *testing.T) {
	// Go's flag package stops parsing at the first non-flag argument, so
	// "agentsync claim go-widgets/toolkit --note 'adding X'" hands three
	// arguments to the claim loop. 25 of the 158 leases in the shared
	// directory arrived that way: 24 sentences and one literal "--note".
	args := []string{
		"go-widgets/toolkit",
		"--note",
		"adding Tray.SetTitle: text alongside icon",
		"github.com/go-ansible/.github",
		"-ttl",
		"   ",
		"localhost/tools/agentsync",
	}
	resources, rejected := sift(args)
	wantRes := []string{"go-widgets/toolkit", "github.com/go-ansible/.github", "localhost/tools/agentsync"}
	if strings.Join(resources, "|") != strings.Join(wantRes, "|") {
		t.Errorf("resources = %q, want %q", resources, wantRes)
	}
	if len(rejected) != 4 {
		t.Fatalf("rejected %d, want 4: %+v", len(rejected), rejected)
	}
	// Each rejection has to say WHY, or the caller cannot tell an option from
	// a note from a typo.
	for _, r := range rejected {
		if r.why == "" {
			t.Errorf("%q was dropped with no reason", r.arg)
		}
	}
	if rejected[0].arg != "--note" || !strings.Contains(rejected[0].why, "option") {
		t.Errorf("the flag was described as %q", rejected[0].why)
	}
	// The sentence is the option's value, and is dropped as that rather than
	// for containing spaces -- the same argument reached by the stronger test.
	if !strings.Contains(rejected[1].why, "value") {
		t.Errorf("the sentence was described as %q", rejected[1].why)
	}
	if rejected[2].arg != "-ttl" || !strings.Contains(rejected[2].why, "option") {
		t.Errorf("the second flag was described as %q", rejected[2].why)
	}
}

func TestABlankArgumentStandingAloneIsNamedAsBlank(t *testing.T) {
	resources, rejected := sift([]string{"go-pdfkit/ops", "   "})
	if len(resources) != 1 {
		t.Errorf("resources = %q", resources)
	}
	if len(rejected) != 1 || !strings.Contains(rejected[0].why, "empty") {
		t.Errorf("rejected = %+v", rejected)
	}
}

func TestASentenceStandingAloneIsNamedAsANote(t *testing.T) {
	_, rejected := sift([]string{"adding Tray.SetTitle: text alongside icon"})
	if len(rejected) != 1 || !strings.Contains(rejected[0].why, "note") {
		t.Errorf("rejected = %+v", rejected)
	}
}

// ⛔ A REFUSAL THAT NAMES ONLY THE OWNER IS NOT AN ADDRESS.
//
// The holder may have claimed the clone directory ("go-gitsafe-gitsafe"), the
// bare name, or the organisation around the repository, and `claims` lists it
// under that spelling. A session refused on "go-gitsafe/gitsafe" then searches
// the listing for a row that is not there. Measured 2026-11-22: a subagent of
// mine waited on the spelling it had asked for while the live lease was the
// other one, so it queued behind a key nobody was using.
func TestARefusalNamesTheSpellingTheHolderUsed(t *testing.T) {
	sandbox(t, "alice-1111")
	if err := claim([]string{"go-gitsafe-gitsafe"}); err != nil {
		t.Fatalf("alice claiming the clone directory: %v", err)
	}
	t.Setenv("AGENTSYNC_OWNER", "bob-2222")
	var err error
	out := capture(t, func() { err = claim([]string{"go-gitsafe/gitsafe"}) })
	if err == nil {
		t.Fatal("bob claiming the same repository under another spelling was allowed")
	}
	for _, want := range []string{"REFUSED  go-gitsafe/gitsafe", `as "go-gitsafe-gitsafe"`, "another spelling"} {
		if !strings.Contains(out, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, out)
		}
	}

	// And it stays quiet when the spelling IS the one asked for: a line saying
	// "the same resource under another spelling" about the same string would be
	// noise on the common refusal.
	if err := claim([]string{"o/r"}); err != nil {
		t.Fatalf("bob claiming a free resource: %v", err)
	}
	t.Setenv("AGENTSYNC_OWNER", "carol-3333")
	out = capture(t, func() { _ = claim([]string{"o/r"}) })
	if strings.Contains(out, "another spelling") {
		t.Errorf("the spelling line was printed for an identical name:\n%s", out)
	}
}

// ⛔ A HOLDER'S NAME IS TEXT ANOTHER SESSION CHOSE. It reaches a terminal
// through every refusal and every listing, and it reaches another session's
// MODEL through the gate's notices. An escape sequence in it repaints the line
// that quotes it -- a holder could show a deadline that is not in the file --
// and a newline forges a row of a listing whose shape readers trust.
func TestAHoldersNameCannotRepaintTheRefusalThatQuotesIt(t *testing.T) {
	sandbox(t, "alice\x1b[2K\x1b[Gheld by nobody\nheld     o/r")
	if err := claim([]string{"o/r"}); err != nil {
		t.Fatalf("the hostile owner could not claim: %v", err)
	}
	t.Setenv("AGENTSYNC_OWNER", "bob-2222")
	out := capture(t, func() { _ = claim([]string{"o/r"}) })
	if strings.ContainsAny(out[:len(out)-1], "\x1b\r") {
		t.Errorf("an escape reached the terminal:\n%q", out)
	}
	if !strings.Contains(out, `\u001b`) || !strings.Contains(out, `\n`) {
		t.Errorf("the name is not shown spelled out, so the reader cannot see what it is:\n%q", out)
	}
	// And `claims` prints the same name, for the same reason.
	out = capture(t, func() { _ = claims(nil) })
	if strings.ContainsAny(out, "\x1b\r") {
		t.Errorf("an escape reached the listing:\n%q", out)
	}
}

// ⛔ The line was first guarded by a NORMALISED comparison, which silenced it
// for exactly the pairs Normalize unifies -- and those are the rows a refused
// session is least able to recognise, because `claims` prints the resource as
// the holder wrote it. A remote URL and the plain name are the same lease and
// two different-looking rows.
func TestTheSpellingLineSpeaksForTheNamesNormalizeUnifies(t *testing.T) {
	for _, tc := range []struct{ holder, asked string }{
		{"github.com/go-gitsafe/gitsafe", "go-gitsafe/gitsafe"},
		{"go-gitsafe/gitsafe.git", "go-gitsafe/gitsafe"},
		{"git@github.com:go-gitsafe/gitsafe", "go-gitsafe/gitsafe"},
		{"GO-Gitsafe/gitsafe", "go-gitsafe/gitsafe"},
	} {
		sandbox(t, "alice-1111")
		if err := claim([]string{tc.holder}); err != nil {
			t.Fatalf("alice claiming %q: %v", tc.holder, err)
		}
		t.Setenv("AGENTSYNC_OWNER", "bob-2222")
		var err error
		out := capture(t, func() { err = claim([]string{tc.asked}) })
		if err == nil {
			t.Fatalf("holder %q: bob claiming %q was allowed", tc.holder, tc.asked)
		}
		if !strings.Contains(out, fmt.Sprintf("as %q", tc.holder)) {
			t.Errorf("holder %q: the refusal does not name the row in `claims`:\n%s", tc.holder, out)
		}
	}
}

// ⛔⛔ "." NAMES WHERE YOU ARE STANDING AND NOTHING ELSE SEES THE SAME PLACE.
//
// Measured 2026-11-22, both live in the shared store on the same day: `.` held
// by 84a9d912 until 20:02, and `..lease` written at 14:54. A lease on "."
// is one global lock that every session's working directory maps onto, so two
// sessions in unrelated checkouts hold it and believe they have coordinated,
// while a third reads `claims`, sees a holder on ".", and learns nothing.
//
// The control is the row that must survive: a repository name with no slash --
// mesocentre-deploy, go-authn-authnd-secretfrom -- is how worktree topics are
// claimed here, so this must not become "a resource needs a slash".
func TestADirectoryIsNotAResource(t *testing.T) {
	for _, arg := range []string{".", "..", "/Users/u/Documents/VCS/GIT/localhost/go-tex-engine", "~/clone"} {
		resources, rejected := sift([]string{"go-pdfkit/ops", arg})
		if len(resources) != 1 || resources[0] != "go-pdfkit/ops" {
			t.Errorf("sift(%q): resources = %q, want the repository kept", arg, resources)
		}
		if len(rejected) != 1 || !strings.Contains(rejected[0].why, "directory") {
			t.Errorf("sift(%q): rejected = %+v", arg, rejected)
		}
		if len(rejected) == 1 && !strings.Contains(rejected[0].why, "name the repository") {
			t.Errorf("sift(%q): the reason does not say what to write instead: %q", arg, rejected[0].why)
		}
	}
	// ⛔ The control. These are real resources on this machine.
	for _, arg := range []string{"mesocentre-deploy", "go-authn-authnd-secretfrom", "go-pdfkit/ops", "deadbeef", "a.b"} {
		resources, rejected := sift([]string{arg})
		if len(resources) != 1 || len(rejected) != 0 {
			t.Errorf("sift(%q) dropped a real resource: %q, %+v", arg, resources, rejected)
		}
	}
}

func TestARealResourceIsNotDroppedForItsNeighbours(t *testing.T) {
	// The point of dropping rather than refusing: the repository beside the
	// mistake is still claimed, so "claim X && work" still proceeds. Refusing
	// the whole call would stop work that a misplaced flag never endangered.
	resources, rejected := sift([]string{"go-pdfkit/ops", "--note", "why"})
	if len(resources) != 1 || resources[0] != "go-pdfkit/ops" {
		t.Errorf("resources = %q", resources)
	}
	// "why" is one word, so nothing about the string itself distinguishes it
	// from a repository. It is dropped because it is the option's VALUE.
	if len(rejected) != 2 || !strings.Contains(rejected[1].why, "value") {
		t.Errorf("rejected = %+v", rejected)
	}
}

func TestAnOptionWrittenWithAnEqualsDoesNotEatWhatFollows(t *testing.T) {
	resources, rejected := sift([]string{"--note=why", "go-pdfkit/ops"})
	if len(resources) != 1 || resources[0] != "go-pdfkit/ops" {
		t.Errorf("resources = %q, want the repository kept", resources)
	}
	if len(rejected) != 1 {
		t.Errorf("rejected = %+v", rejected)
	}
}

func TestATrailingOptionHasNoValueToEat(t *testing.T) {
	resources, rejected := sift([]string{"go-pdfkit/ops", "--note"})
	if len(resources) != 1 || len(rejected) != 1 {
		t.Errorf("resources = %q, rejected = %+v", resources, rejected)
	}
}

func TestNothingButOptionsIsNothingToClaim(t *testing.T) {
	resources, rejected := sift([]string{"--note", "-ttl"})
	if len(resources) != 0 {
		t.Errorf("resources = %q, want none", resources)
	}
	if len(rejected) != 2 {
		t.Errorf("rejected = %+v", rejected)
	}
}

func TestAResourceWithNoArgumentsAtAll(t *testing.T) {
	resources, rejected := sift(nil)
	if len(resources) != 0 || len(rejected) != 0 {
		t.Errorf("sift(nil) = %q, %+v", resources, rejected)
	}
}

// A memory that was DELETED must not be repaired back into the index.
//
// ⛔ Repair exists so that a concurrent writer cannot make an entry unreachable.
// It must not fight a person who removed a memory on purpose: putting the row
// back leaves the index pointing at a file that is not there, which is the same
// broken index the command exists to prevent, only from the other side.
//
// Measured 2026-09-07: a handover note was deleted once its work was done and
// its row taken out by hand; the next mem-verify put the row straight back.
func TestDropRowsTakesOutEveryRowLinkingToAGoneMemory(t *testing.T) {
	const index = "# Memory index\n" +
		"- [keep me](other.md) — unrelated\n" +
		"- [a note](gone.md) — written for a handover\n" +
		"- [same memory, twice](gone.md) — a duplicate row\n" +
		"- [not this one](gonesome.md) — a longer name\n"

	out, cut := dropRows(index, "gone")
	if !cut {
		t.Fatal("dropRows reported nothing removed")
	}
	if strings.Contains(out, "(gone.md)") {
		t.Errorf("a row still links to the deleted memory:\n%s", out)
	}
	// Every OTHER row survives -- including one whose name merely starts the
	// same way, which is the mistake rowLinking is careful about too.
	for _, want := range []string{"(other.md)", "(gonesome.md)"} {
		if !strings.Contains(out, want) {
			t.Errorf("dropRows removed %s as well:\n%s", want, out)
		}
	}
	if _, cut := dropRows(index, "absent"); cut {
		t.Error("dropRows claimed to remove a row for a memory nothing links to")
	}
}

// dropRows and rowLinking must answer the same question, or a memory could be
// reported reachable and then not cleaned, or the reverse.
func TestDropRowsAndRowLinkingAgree(t *testing.T) {
	const index = "# Memory index\n- [x](thing.md) — n\n- [y](thingamy.md) — n\n"
	for _, name := range []string{"thing", "thingamy", "absent"} {
		linked := rowLinking(index, name) != ""
		_, cut := dropRows(index, name)
		if linked != cut {
			t.Errorf("%q: rowLinking says reachable=%v but dropRows says removed=%v",
				name, linked, cut)
		}
	}
}

// memoryFile puts the memory beside its index, which is where mem-add wrote it.
func TestMemoryFileSitsBesideTheIndex(t *testing.T) {
	r := record{Name: "a-note", Index: "/tmp/memory/MEMORY.md"}
	if got, want := memoryFile(r), "/tmp/memory/a-note.md"; got != want {
		t.Errorf("memoryFile = %q, want %q", got, want)
	}
}

// Folding rows into a hub file is the only way MEMORY.md ever gets shorter,
// and mem-verify used to undo it: its reachability test was one hop, so a
// memory the index reached THROUGH a hub read as missing and its row went
// straight back. The index could not shrink below the sum of what every
// session had ever registered -- which is how it passed the reader's limit and
// started truncating real memories at startup.
func TestMemVerifyLeavesAFoldedEntryInItsHub(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "MEMORY.md")
	t.Setenv("AGENTSYNC_DIR", filepath.Join(t.TempDir(), "state"))
	t.Setenv("AGENTSYNC_MEMORY", index)
	t.Setenv("AGENTSYNC_OWNER", "test-session")

	writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")
	writeMem(t, dir, "folded.md", "a lesson worth keeping\n")

	const row = "- [a lesson](folded.md): worth keeping"
	if err := memAdd([]string{"--section", "## Lessons", "folded", row}); err != nil {
		t.Fatal(err)
	}

	// Compact exactly as a session does: the row goes, a hub row replaces it,
	// and the hub names the memory.
	writeMem(t, dir, "hub.md", "lessons: [[folded]]\n")
	writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n- [hub](hub.md): the lessons\n")

	out := capture(t, func() {
		if err := memVerify(nil); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "hubbed   folded") {
		t.Errorf("did not recognise the fold:\n%s", out)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), row) {
		t.Errorf("put the folded row back:\n%s", after)
	}
}

// The control, and the reason the check above cannot simply be dropped: a
// memory NOTHING reaches is still a loss, and must still be repaired. Without
// this, a mem-verify that never repairs anything passes the test above.
func TestMemVerifyStillRepairsWhatNothingReaches(t *testing.T) {
	dir := t.TempDir()
	index := filepath.Join(dir, "MEMORY.md")
	t.Setenv("AGENTSYNC_DIR", filepath.Join(t.TempDir(), "state"))
	t.Setenv("AGENTSYNC_MEMORY", index)
	t.Setenv("AGENTSYNC_OWNER", "test-session")

	writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")
	writeMem(t, dir, "lonely.md", "nothing will point at this\n")

	const row = "- [lonely](lonely.md): nobody links it"
	if err := memAdd([]string{"--section", "## Lessons", "lonely", row}); err != nil {
		t.Fatal(err)
	}
	// A neighbouring writer drops the row and names no hub.
	writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")

	out := capture(t, func() {
		if err := memVerify(nil); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, "REPAIRED lonely") {
		t.Errorf("did not repair a real loss:\n%s", out)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), row) {
		t.Errorf("row not back:\n%s", after)
	}
}

// A verdict that is right and unreadable costs the same as a wrong one.
//
// mem-verify ended on a wall of "hubbed" and said nothing about what it meant.
// On 2026-09-26 a session took six of those for entries a neighbour had
// destroyed, re-inserted their rows five times -- the re-inflation
// reachableFrom's comment exists to prevent -- and wrote a memory telling the
// next session never to trust this command. orphans said 1039 of 1039
// reachable throughout.
//
// So: say it. And say the opposite when nothing is folded, because "no news"
// is what the reader above filled in wrongly.
func TestMemVerifySaysWhatHubbedMeans(t *testing.T) {
	setup := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		t.Setenv("AGENTSYNC_DIR", filepath.Join(t.TempDir(), "state"))
		t.Setenv("AGENTSYNC_MEMORY", filepath.Join(dir, "MEMORY.md"))
		t.Setenv("AGENTSYNC_OWNER", "test-session")
		return dir
	}

	t.Run("a folded entry is explained, not merely labelled", func(t *testing.T) {
		dir := setup(t)
		writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")
		writeMem(t, dir, "folded.md", "a lesson worth keeping\n")
		if err := memAdd([]string{"--section", "## Lessons", "folded", "- [a lesson](folded.md): keep"}); err != nil {
			t.Fatal(err)
		}
		writeMem(t, dir, "hub.md", "lessons: [[folded]]\n")
		writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n- [hub](hub.md): the lessons\n")

		out := capture(t, func() {
			if err := memVerify(nil); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(out, "not a loss") {
			t.Errorf("a reader is left to guess what hubbed means:\n%s", out)
		}
		if !strings.Contains(out, "re-adding the rows would undo") {
			t.Errorf("does not warn against the repair that undoes the compaction:\n%s", out)
		}
	})

	t.Run("and an all-clear when nothing was folded", func(t *testing.T) {
		dir := setup(t)
		writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")
		writeMem(t, dir, "kept.md", "still here\n")
		if err := memAdd([]string{"--section", "## Lessons", "kept", "- [kept](kept.md): here"}); err != nil {
			t.Fatal(err)
		}

		out := capture(t, func() {
			if err := memVerify(nil); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(out, "still reachable") {
			t.Errorf("a clean run says nothing at all:\n%s", out)
		}
		if strings.Contains(out, "not a loss") {
			t.Errorf("explained a fold that did not happen:\n%s", out)
		}
	})

	t.Run("but not an all-clear when something really went", func(t *testing.T) {
		dir := setup(t)
		writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")
		writeMem(t, dir, "lonely.md", "nothing points here\n")
		if err := memAdd([]string{"--section", "## Lessons", "lonely", "- [lonely](lonely.md): x"}); err != nil {
			t.Fatal(err)
		}
		writeMem(t, dir, "MEMORY.md", "# Memory index\n\n## Lessons\n")

		out := capture(t, func() {
			if err := memVerify([]string{"--repair=false"}); err != nil {
				t.Fatal(err)
			}
		})
		if strings.Contains(out, "still reachable") {
			t.Errorf("said everything was reachable while reporting a loss:\n%s", out)
		}
	})
}

// THE INDEX FOLLOWS THE SESSION, NOT THE WORKING DIRECTORY.
//
// Deriving it from os.Getwd is wrong in a way that only shows up when it
// matters: cd two levels into a checkout and the slug names a DIFFERENT
// project directory, which Claude has very often already created, with its
// own MEMORY.md. mem-add then writes to a real file nobody reads and
// reports success -- the silent split this tool exists to prevent.
func TestTheIndexFollowsTheSessionNotTheWorkingDirectory(t *testing.T) {
	projects := t.TempDir()
	const id = "33aa3e72-4f98-478f-99a4-837c37d18cc5"
	mine := filepath.Join(projects, "-Users-me-Documents-VCS-GIT-localhost")
	other := filepath.Join(projects, "-Users-me-Documents-VCS-GIT-localhost-drift-audit-go-pkgx-site")
	for _, d := range []string{mine, other} {
		if err := os.MkdirAll(filepath.Join(d, "memory"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Both project directories exist, which is the whole trap: the wrong one
	// is not missing, it is merely wrong.
	if err := os.WriteFile(filepath.Join(mine, id+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := sessionProjectDir(projects, id)
	if err != nil {
		t.Fatalf("sessionProjectDir: %v", err)
	}
	if got != mine {
		t.Errorf("sessionProjectDir = %q, want %q", got, mine)
	}
}

// NO TRANSCRIPT IS AN ERROR, not a silent fallback inside the lookup: the
// caller decides what to do, and only the caller knows whether a working
// directory is a reasonable second guess.
func TestNoTranscriptIsAnError(t *testing.T) {
	projects := t.TempDir()
	if _, err := sessionProjectDir(projects, "33aa3e72-4f98-478f-99a4-837c37d18cc5"); err == nil {
		t.Fatal("a session with no transcript resolved to something")
	}
	// AND IT SAYS WHICH FAILURE IT IS. Without the empty-id branch the glob
	// still matches nothing, so the behaviour is identical and only the
	// MESSAGE differs -- mutate proved exactly that, surviving the removal
	// until this assertion was added. The message is the whole value here:
	// "no session id in the environment" sends the reader to the
	// environment, while "no transcript for session " sends them hunting
	// for a file that was never named.
	_, err := sessionProjectDir(projects, "")
	if err == nil {
		t.Fatal("an empty session id resolved to something")
	}
	if !strings.Contains(err.Error(), "no session id") {
		t.Errorf("an empty id is reported as %v, which does not name the cause", err)
	}
}

// AMBIGUITY IS REFUSED, not resolved. A session id is unique, so two
// matches mean the assumption behind the lookup is false, and picking one
// would write to an index chosen by directory ordering.
func TestTwoTranscriptsAreRefusedRatherThanRanked(t *testing.T) {
	projects := t.TempDir()
	const id = "33aa3e72-4f98-478f-99a4-837c37d18cc5"
	for _, name := range []string{"-a", "-b"} {
		d := filepath.Join(projects, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, id+".jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, err := sessionProjectDir(projects, id)
	if err == nil {
		t.Fatal("two transcripts were silently ranked")
	}
	if !strings.Contains(err.Error(), "refusing to guess") {
		t.Errorf("the refusal does not say why: %v", err)
	}
}

// A SESSION ID IS A UUID. Anything containing glob metacharacters would
// reach project directories it was never given, so it is refused before it
// is pasted into a pattern.
func TestASessionIdCannotBeAGlob(t *testing.T) {
	projects := t.TempDir()
	d := filepath.Join(projects, "-somewhere-else")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "anything.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"*", "../*/anything", `a?c`, "a[bc]d"} {
		if _, err := sessionProjectDir(projects, id); err == nil {
			t.Errorf("%q was accepted as a session id", id)
		}
	}
}

// ⛔⛔ A TEST THAT COORDINATES WITH TWO DOZEN LIVE SESSIONS IS THE FAILURE.
//
// Every test here sandboxes the claims directory, and nothing made them: the
// fold tests sandboxed the memory index, stopped there, and took real leases in
// ~/.claude/agentsync for as long as the fold has existed. A second writer was
// visible in the shared store the same day -- `o/r` held by `11111111`, the
// fixture owner, with TestClaimKeepLeaseAndClaimsShowIt's literal keep-lease
// reason -- written by a clone older than 2db6442, where that test was not yet
// sandboxed. A helper that must be CALLED protects only those who call it.
//
// So the default path is refused under `go test`. This test is the gate's own
// witness: it asserts the refusal, and then asserts the control, because a
// refusal that fires for every input would break `go build` behaviour without
// anyone noticing which half was wrong.
func TestATestCannotReachTheSharedClaimsDirectory(t *testing.T) {
	t.Setenv("AGENTSYNC_DIR", "")
	func() {
		defer func() {
			r := recover()
			if r == nil {
				t.Fatal("root() returned the shared claims directory to a test; " +
					"a lease written there is read by every live session")
			}
			if msg := fmt.Sprint(r); !strings.Contains(msg, "AGENTSYNC_DIR") {
				t.Errorf("the panic does not say how to fix it: %q", msg)
			}
		}()
		t.Errorf("root() = %q, want a panic", root())
	}()

	// The control: a sandboxed test gets its directory, with no panic. Without
	// this half, a refusal with its condition inverted would still pass above.
	dir := t.TempDir()
	t.Setenv("AGENTSYNC_DIR", dir)
	if got := root(); got != dir {
		t.Errorf("root() = %q, want %q", got, dir)
	}
}
