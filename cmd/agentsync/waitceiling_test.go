package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// ⛔ THE DEFECT THESE TESTS CLOSE, in the words of the two sessions that paid
// for it: `agentsync claim --wait 45m <repo>` was accepted, and could not
// possibly work. The tool that runs it is killed at ten minutes, so the wait
// never reaches its deadline and never reports; the place in line lapses
// placeGrace later. What is lost is not the wait. It is the minutes afterwards,
// spent believing one is queued on a lease that has meanwhile changed holder --
// three recorded waits, of 45m, 32m and 60m, across two sessions on the night of
// 2026-11-22, each dropped after about twelve minutes of transcript silence
// (measured: 12m9s, 12m0s, 12m2s), the second of them fifteen minutes after the
// lesson was written down.
//
// The gate already refused the BACKGROUND form (backgroundWaitRefusal). These
// cover the foreground half, and the reason the error survived a landed gate:
// the program itself kept prescribing 45m, in a message sitting 300 lines from
// the one that names the ceiling.

// A duration at or past the ceiling is refused as soon as the flags are read,
// before store() is opened -- an impossible wait must cost nothing to discover, and
// this test must not reach the session's real lock directory.
//
// ⛔ `--every 0s` IS DELIBERATE, AND IT IS WHAT MAKES THIS A TEST. It is refused
// by the guard that comes just after the ceiling's, so with the ceiling deleted
// this call still returns before store() and the assertions below fail by
// NAMING what is missing. Without it, a deleted ceiling let the call fall
// through to store(), where root() panics on purpose ("a test reached the shared
// claims directory", main.go:87) -- a protective panic that kills the whole test
// binary. Measured 2026-12-27: the mutation came back `caught by PANIC`, which
// mutsweep rightly refuses to call caught. A red from a crash says the code
// after the guard could not run; it never says what the guard is for.
func TestAWaitBeyondItsOwnTurnIsRefused(t *testing.T) {
	for _, d := range []string{"10m", "10m1s", "45m", "1h", "24h"} {
		err := claim([]string{"--wait", d, "--every", "0s", "go-pkgx/packages"})
		if err == nil {
			t.Fatalf("--wait %s accepted: the turn running it is killed at %s, so nothing would be queued", d, foregroundWaitCeiling)
		}
		msg := err.Error()
		for _, want := range []string{
			"does not fit in the turn",        // what is wrong
			foregroundWaitCeiling.String(),    // the number, so the reader can choose
			"agentsync claim --wait 9m0s",     // a shape that works
			"agentsync tell go-pkgx/packages", // the shape that outlives the session
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("--wait %s: refusal does not carry %q:\n%s", d, want, msg)
			}
		}
	}
}

// The boundary, measured WITHOUT touching the store: --every 0s is refused by a
// check that comes after the ceiling's, so the reason names which guard fired.
// Below the ceiling the wait must pass this guard and be refused by the next
// one; at the ceiling the ceiling must answer first.
func TestTheCeilingFiresAtTheCeilingAndNotBelowIt(t *testing.T) {
	for _, tc := range []struct{ wait, want, notWant string }{
		{"9m59s", "positive", "does not fit in the turn"},
		{"1m", "positive", "does not fit in the turn"},
		{"10m", "does not fit in the turn", "positive"},
	} {
		err := claim([]string{"--wait", tc.wait, "--every", "0s", "go-pkgx/packages"})
		if err == nil {
			t.Fatalf("--wait %s --every 0s was accepted", tc.wait)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("--wait %s: want the %q refusal, got:\n%s", tc.wait, tc.want, err)
		}
		if strings.Contains(err.Error(), tc.notWant) {
			t.Errorf("--wait %s: the wrong guard answered (%q):\n%s", tc.wait, tc.notWant, err)
		}
	}
}

// ⛔ THE REGRESSION ORACLE, and the only one that would have caught the defect:
// every `--wait D` this program hands out is read back and measured against the
// ceiling. The case-by-case version of this test is what was missing -- nobody
// writes a case for the message they forgot. Derived from the TEXTS instead, it
// fails for any prescription anyone retypes, wherever they put it.
func TestEveryWaitThisProgramPrescribesFitsInTheTurn(t *testing.T) {
	texts := map[string]string{
		"backgroundWaitRefusal": backgroundWaitRefusal,
		"waitRecipe":            waitRecipe("go-pkgx/packages"),
		"holderRefusal":         holderRefusal("go-pkgx/packages", "abcd1234", "10:31:14", " (\"fixing x/net\")"),
	}
	found := 0
	for name, text := range texts {
		for _, d := range prescribedWaits(text) {
			found++
			got, err := time.ParseDuration(d)
			if err != nil {
				t.Errorf("%s prescribes `--wait %s`, which is not a duration: %v", name, d, err)
				continue
			}
			if got >= foregroundWaitCeiling {
				t.Errorf("%s prescribes `--wait %s`, at or past the %s the turn running it is killed at: "+
					"claim() refuses exactly that, so this message teaches the error the refusal exists to stop",
					name, d, foregroundWaitCeiling)
			}
		}
	}
	// ⛔ A scan that read nothing reports zero and looks like a pass. These three
	// texts carry one prescription each; fewer means the scanner, not the code,
	// is what changed.
	if found != len(texts) {
		t.Fatalf("scanned %d prescription(s) in %d text(s); the scanner found less than it should, so its silence proves nothing",
			found, len(texts))
	}
}

// prescribedWaits returns the value of the wait flag in text, in every spelling
// the flag package ACCEPTS: one hyphen or two, the value after an `=` or after a
// RUN of blanks, and only where the hyphens start a word.
//
// ⛔ The first rule written here keyed on the literal "--wait ", one spelling of
// four. `-wait 45m` and `--wait=45m` are refused by the same binary -- and
// `claim -wait` is what this repository's own CHANGELOG writes -- so an oracle
// reading one spelling passes documentation that hands the next session a
// command exiting 1: the very defect this file exists to catch, escaping through
// a synonym. The rule is derived from the parser's grammar instead of from the
// one spelling that happened to be in front of me.
//
// ⛔ The second rule took rest[1:] as the value, so ONE extra blank between the
// flag and its duration yielded "" -- dropped as a placeholder by the caller,
// and `--wait  45m` measured as no prescription at all, while a shell collapses
// that run and hands the program the very command the guard refuses. A
// normalisation done at one call site is a hole at the others, so the judge
// normalises its own input here and does not trust the caller to have done it.
// The word boundary is the same lesson read forwards: without it `--no-wait 45m`
// and `--max-wait 45m` -- flags this program does not even have -- each yielded a
// prescription of 45m, a finding against documentation that is right.
func prescribedWaits(text string) []string {
	var out []string
	for rest := text; ; {
		i := strings.Index(rest, "wait")
		if i < 0 {
			return out
		}
		hyphens := 0
		for j := i - 1; j >= 0 && rest[j] == '-'; j-- {
			hyphens++
		}
		// An argument begins at the start of the text or after a blank; a quote
		// or a bracket may sit between, as prose and shells write them.
		boundary := true
		if j := i - hyphens - 1; j >= 0 {
			boundary = strings.ContainsRune(" \t\n\"'`([", rune(rest[j]))
		}
		rest = rest[i+len("wait"):]
		if hyphens != 1 && hyphens != 2 || !boundary || rest == "" {
			continue
		}
		if sep := rest[0]; sep != '=' && sep != ' ' && sep != '\t' && sep != '\n' {
			continue
		}
		value := rest[1:]
		if rest[0] != '=' {
			// A shell collapses a run of blanks; `=` does not, and neither does
			// `flag`, so the value after one is taken as written.
			value = strings.TrimLeft(value, " \t\n")
		}
		if j := strings.IndexAny(value, " \t\n"); j >= 0 {
			value = value[:j]
		}
		out = append(out, value)
	}
}

// ⛔ THE SECOND BLIND SPOT, the one that let THIS change ship a defect of its
// own: the oracle above reads the program's Go strings, and the README is not
// one. Six lines under the heading that introduces `--wait`, this repository's
// worked example prescribed `--wait 30m` -- refused, as soon as the flags are
// read, by the guard the same commit adds. Documentation prescribes as loudly as a refusal
// does; a session copies the worked example, not the source.
//
// A per-line scan keyed on the word `claim` was written first and is wrong
// twice over. The README's prose CITES `--wait 45m` to say what went wrong, and
// escapes only because those two lines happen not to carry the verb -- luck, not
// a rule. And a command wrapped across two lines of a code block is invisible to
// it. The rule below is derived from the document's structure instead: a command
// is prescribed where it is written to be RUN -- in a code block or a code span
// -- and nowhere else.

// codeUnits returns the runnable units of a Markdown document: each fenced or
// indented code block, its lines joined with a space so a command wrapped across
// two of them is ONE unit, and each inline code span, paired across newlines as
// CommonMark pairs them. Prose is not a unit.
func codeUnits(md string) []string {
	var units []string
	var prose strings.Builder
	var block []string
	fenced := false
	flush := func() {
		if len(block) > 0 {
			// ⛔ A TRAILING `\` IS A LINE CONTINUATION, NOT A VALUE. A shell removes
			// backslash-newline before it ever splits arguments, so a command
			// wrapped at the flag itself -- `--wait \` with its duration on the
			// next line -- IS `--wait 30m` to the program. Keeping the `\` makes it
			// the value instead: it begins with no digit, so prescriptionsIn's
			// placeholder rule drops it IN SILENCE, and a document prescribing a
			// refused wait that way reads as a document prescribing nothing. That
			// silence is the one failure this file exists to prevent, and it was
			// introduced by the placeholder rule itself -- a net gain hiding a
			// green that went quiet.
			//
			// The blanks INSIDE a line reach the judge untouched, deliberately: a
			// scanner that tidied them here would hide, rather than answer,
			// whether the judge reads `--wait  30m` as the shell that runs it
			// does. The fixture writes that shape in a block for exactly that
			// reason.
			for i, line := range block {
				block[i] = strings.TrimSpace(strings.TrimSuffix(line, "\\"))
			}
			units = append(units, strings.Join(block, " "))
			block = nil
		}
	}
	for _, line := range strings.Split(md, "\n") {
		switch {
		case strings.HasPrefix(strings.TrimSpace(line), "```"):
			if fenced {
				flush()
			}
			fenced = !fenced
		case fenced, strings.HasPrefix(line, "    "), strings.HasPrefix(line, "\t"):
			block = append(block, strings.TrimSpace(line))
		default:
			flush()
			prose.WriteString(line)
			prose.WriteString("\n")
		}
	}
	flush()
	// Once the blocks are gone the remaining backticks pair, including across
	// newlines: the odd pieces are the spans. An ODD count leaves the pairing
	// undecidable, and a single stray backtick anywhere would otherwise shift
	// every later span onto the even side and silence the rest of the document --
	// a scan that reads nothing, reporting zero, looking like a pass. So there
	// every piece is read as runnable: prose then yields findings it should not,
	// which is a test that fails loudly on correct documentation rather than one
	// that passes on wrong documentation.
	parts := strings.Split(prose.String(), "`")
	undecidable := len(parts)%2 == 0 // n backticks give n+1 parts
	for i, part := range parts {
		if i%2 == 1 || undecidable {
			units = append(units, strings.Join(strings.Fields(part), " "))
		}
	}
	return units
}

type prescription struct{ wait, unit string }

// prescriptionsIn returns every `--wait D` written in a unit that also invokes
// `claim`: a flag value is a prescription when it sits in an invocation, while a
// bare citation of a value -- which this README makes twice, to say what went
// wrong -- tells nobody to run anything. A placeholder names no number.
//
// ⛔ "Placeholder" was a LIST of two spellings, `<d>` and `[d]`, and the metavariable
// this repository's own prose uses most -- a bare `D` -- was in neither, so
// pointing the oracle at CHANGELOG.md reported `claim --wait D` as a prescription
// of an unparseable duration. The rule is derived from `time.ParseDuration`'s own
// grammar instead: a duration begins with a sign or a digit, and a value that
// does not is a name standing in for one, whatever brackets dress it.
func prescriptionsIn(md string) []prescription {
	var out []prescription
	for _, unit := range codeUnits(md) {
		if !strings.Contains(unit, "claim") {
			continue
		}
		for _, d := range prescribedWaits(unit) {
			// ⛔ DRESSING IS SYMMETRIC, PUNCTUATION IS NOT. One `strings.Trim` over
			// both sets read `--wait .5h` -- a duration `time.ParseDuration`
			// accepts -- as `5h`, ten times what the document prescribes: a judge
			// that misreads the value answers about a command nobody wrote.
			// Brackets and quotes may open on the left, a period, comma or
			// semicolon only ever follows.
			d = strings.TrimRight(d, ".,;)]`\"'")
			d = strings.TrimLeft(d, "([`\"'")
			if d == "" {
				continue
			}
			// time.ParseDuration: `[-+]?([0-9]*(\.[0-9]*)?[a-z]+)+` -- a duration
			// begins with a sign, a digit or the decimal point.
			if c := d[0]; c != '+' && c != '-' && c != '.' && (c < '0' || c > '9') {
				continue // a metavariable, not a duration
			}
			out = append(out, prescription{wait: d, unit: unit})
		}
	}
	return out
}

// Each command carries the name of the shape it is written in, so the control
// below asserts WHICH shapes were seen and not merely how many.
const markdownPrescriptionFixture = "Prose citing `--wait 45m` to say what went wrong prescribes nothing.\n" +
	"\n" +
	"    agentsync claim --wait 30m --note \"indented\" o/r\n" +
	"\n" +
	"```sh\n" +
	"agentsync claim --wait 30m --note \"fenced\" o/r\n" +
	"```\n" +
	"\n" +
	"A span: `agentsync claim --wait 30m --note \"inline\" o/r`.\n" +
	"\n" +
	"    agentsync claim \\\n" +
	"        --wait 30m --note \"wrapped\" o/r\n" +
	"\n" +
	"    agentsync claim --wait \\\n" +
	"        30m --note \"continued\" o/r\n" +
	"\n" +
	"A placeholder names no number: `agentsync claim --wait <d> o/r`.\n" +
	"\n" +
	"    agentsync claim --wait=30m --note \"equals\" o/r\n" +
	"\n" +
	"    agentsync claim -wait 30m --note \"single\" o/r\n" +
	"\n" +
	"    agentsync claim --wait  30m --note \"spaced\" o/r\n" +
	"\n" +
	"A flag this program does not have: `agentsync claim --max-wait 45m o/r`.\n" +
	"\n" +
	"A metavariable names no number either: `agentsync claim --wait D o/r`.\n"

// ⛔ THE POSITIVE CONTROL, without which the README test below proves nothing. A
// scan that reads nothing reports zero and reads as a pass, and a floor of "at
// least one" is satisfied by the synopsis alone -- it would have said the
// scanner ran while never reaching the worked example that was wrong. So the
// scanner's SENSITIVITY is established first, on a fixture holding the defect's
// shape eight ways: the one a per-line scan cannot see (the verb on one line and
// the flag on the next), the one wrapped AT the flag, the two spellings a scan
// keyed on "--wait " cannot, and the one an unnormalised block branch measured as
// zero.
func TestTheMarkdownScannerSeesEveryShapeOfPrescription(t *testing.T) {
	want := map[string]bool{
		"indented": false, "fenced": false, "inline": false, "wrapped": false,
		// Wrapped at the FLAG, the duration on the continuation line: a shell
		// removes the backslash-newline, so this prescribes 30m as plainly as the
		// others. Read the `\` as the value instead and the placeholder rule
		// discards it without a word.
		"continued": false,
		// The spellings `flag` accepts beside `--wait D`, each refused by the
		// same binary: an oracle blind to a synonym passes the defect itself.
		"equals": false, "single": false,
		// Two blanks between the flag and its duration: a shell collapses them
		// and the program receives the refused command, so documentation
		// written this way prescribes exactly what the guard rejects.
		"spaced": false,
	}
	got := prescriptionsIn(markdownPrescriptionFixture)
	for _, p := range got {
		if p.wait != "30m" {
			t.Errorf("read `--wait %s` where the fixture writes 30m, in %q", p.wait, p.unit)
			continue
		}
		shape := ""
		for name := range want {
			if strings.Contains(p.unit, name) {
				shape = name
			}
		}
		switch {
		case shape == "":
			t.Errorf("a prescription from no named shape: %q", p.unit)
		case want[shape]:
			t.Errorf("shape %q counted twice, the second time in %q", shape, p.unit)
		default:
			want[shape] = true
		}
	}
	for shape, seen := range want {
		if !seen {
			t.Errorf("the scanner is blind to a prescription written as a %s command; "+
				"its silence on README.md therefore proves nothing about that shape", shape)
		}
	}
	// The negatives, in the same pass: a cited value with no verb, two
	// metavariables (`<d>` and a bare `D`), and a flag whose name merely ENDS in
	// `wait`. Any one of them read as a prescription makes the documentation
	// test fail for documentation that is right.
	if len(got) != len(want) {
		t.Fatalf("read %d prescription(s) from a fixture holding %d; the extra ones are the citation "+
			"(`--wait 45m`, no verb), a metavariable (`--wait <d>`, `--wait D`) or `--max-wait 45m`, "+
			"which names no flag of this program: %v", len(got), len(want), got)
	}
}

// ⛔ ONE KEYSTROKE AWAY FROM A SILENT SCANNER. Spans are paired across the whole
// prose stream, so a single unmatched backtick -- a typo nobody would notice in
// a README -- moves every later span onto the even side. The scanner would then
// read the rest of the document as prose, find nothing, and report zero: the
// shape of a pass. The control is the fixture with a stray backtick prepended;
// the same prescriptions must still come out.
func TestAStrayBacktickDoesNotSilenceTheScanner(t *testing.T) {
	got := prescriptionsIn("A stray ` backtick, as a typo leaves it.\n\n" + markdownPrescriptionFixture)
	kept := 0
	for _, p := range got {
		if p.wait != "30m" {
			t.Errorf("read `--wait %s` where the fixture writes 30m, in %q", p.wait, p.unit)
			continue
		}
		kept++
	}
	if kept != 8 {
		t.Fatalf("read %d of the fixture's 8 prescriptions once a backtick went unmatched; "+
			"a scan silenced by a typo reports zero and reads as a pass: %v", kept, got)
	}
}

// ⛔ The GRAMMAR itself, judged apart from any document: the two defects above
// both lived in the judge, where no fixture shape reaches them once its caller
// normalises. A scan keyed on one spelling is blind, and a scan keyed on a
// substring is credulous -- `--max-wait 45m` is not a wait this program takes.
// The table states both directions, so a later widening of the rule has to say
// which side it moves.
func TestTheWaitGrammarReadsEverySpellingTheParserAccepts(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"agentsync claim --wait 45m o/r", []string{"45m"}},
		{"agentsync claim -wait 45m o/r", []string{"45m"}},
		{"agentsync claim --wait=45m o/r", []string{"45m"}},
		{"agentsync claim -wait=45m o/r", []string{"45m"}},
		// A run of blanks: a shell collapses it, so the program is handed the
		// same command, and a judge reading rest[1:] measured nothing at all.
		{"agentsync claim --wait  45m o/r", []string{"45m"}},
		{"agentsync claim --wait\t45m o/r", []string{"45m"}},
		// Flags this program does not have, and spellings `flag` itself refuses.
		{"agentsync claim --no-wait 45m o/r", nil},
		{"agentsync claim --max-wait 45m o/r", nil},
		{"agentsync claim ---wait 45m o/r", nil},
		{"agentsync claim wait 45m o/r", nil},
		{"agentsync claim --waitfor 45m o/r", nil},
		// Two in one unit: a document may write a wrong one beside a right one,
		// and a judge returning the first would pass the wrong one. The token is
		// returned AS WRITTEN, trailing punctuation included -- trimming it is
		// prescriptionsIn's job, and splitting the two keeps this table a
		// statement about the grammar alone.
		{"claim --wait 45m; claim --wait=9m", []string{"45m;", "9m"}},
	} {
		got := prescribedWaits(c.text)
		if len(got) != len(c.want) {
			t.Errorf("read %v from %q, want %v", got, c.text, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("read %v from %q, want %v", got, c.text, c.want)
				break
			}
		}
	}
}

// ⛔ THE VALUE AS THE DOCUMENT WRITES IT. prescribedWaits returns the token as
// written; undressing it is prescriptionsIn's job, and one `strings.Trim` over a
// single set did it on BOTH ends -- so `--wait .5h`, thirty minutes and refused,
// was read as `5h`. The table above cannot see that: it judges the grammar, not
// the undressing. A judge that alters the value answers about a command nobody
// wrote, in both directions -- it passed a prescription the guard refuses, and it
// would raise an alarm naming a duration absent from the file.
func TestTheDurationIsReadAsTheDocumentWritesIt(t *testing.T) {
	for _, c := range []struct {
		md   string
		want []string
	}{
		// `time.ParseDuration` accepts a value beginning at the decimal point,
		// and .5h is half an hour, not five.
		{"`agentsync claim --wait .5h o/r`", []string{".5h"}},
		{"`agentsync claim --wait .05h o/r`", []string{".05h"}},
		{"`agentsync claim --wait +45m o/r`", []string{"+45m"}},
		{"`agentsync claim --wait 1h0m0s o/r`", []string{"1h0m0s"}},
		// Dressing a document puts around a value, and the sentence's own
		// punctuation when the span swallows it.
		{"Run `agentsync claim --wait \"45m\" o/r`.", []string{"45m"}},
		{"Run `agentsync claim --wait 45m.`", []string{"45m"}},
		{"Two: `agentsync claim --wait 45m; agentsync claim --wait=9m`.", []string{"45m", "9m"}},
		// A name standing in for a number, however it is dressed.
		{"`agentsync claim --wait D o/r`", nil},
		{"`agentsync claim --wait <d> o/r`", nil},
		{"`agentsync claim --wait [d] o/r`", nil},
	} {
		got := prescriptionsIn(c.md)
		if len(got) != len(c.want) {
			t.Errorf("read %v from %q, want %v", got, c.md, c.want)
			continue
		}
		for i := range got {
			if got[i].wait != c.want[i] {
				t.Errorf("read `--wait %s` from %q, want %s", got[i].wait, c.md, c.want[i])
			}
		}
	}
}

// ⛔ The documentation held to the same number as the code. Keyed, per file, on a
// command the scan MUST reach -- in README.md the worked example that was wrong,
// the one six lines under the `--wait` heading -- so that a pass means the scan
// got there, not merely that it ran.
//
// ⛔ README.md alone was read at first, and CHANGELOG.md prescribes too: it
// writes `claim -wait`, and the entry for this very change hands the reader
// `--wait 9m`. A reader copies whichever file they have open, so a document that
// prescribes is in scope -- the choice of files is the part a later change is
// most likely to get wrong, which is why each one names its own witness here.
func TestTheDocumentationPrescribesExactlyTheWaitTheProgramDoes(t *testing.T) {
	for _, doc := range []struct {
		file, witness string
		prescribes    bool
	}{
		// The worked example that prescribed 30m, and which must still be read as
		// an invocation: README.md is the file the defect shipped in.
		{"README.md", "go-embedded-ruby/ruby", true},
		// The entry for this change. It writes the flag with a METAVARIABLE, so
		// the file is expected to yield no prescription at all -- the witness is
		// what distinguishes that from a scan that never arrived.
		{"CHANGELOG.md", "claim --wait", false},
	} {
		path := filepath.Join("..", "..", doc.file)
		md, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("the documentation this program prescribes from is unreadable: %v", err)
		}
		reached := false
		for _, unit := range codeUnits(string(md)) {
			if strings.Contains(unit, doc.witness) {
				reached = true
			}
		}
		got := prescriptionsIn(string(md))
		for _, p := range got {
			d, err := time.ParseDuration(p.wait)
			if err != nil {
				t.Errorf("%s prescribes `--wait %s`, which is not a duration (%v), in %q", doc.file, p.wait, err, p.unit)
				continue
			}
			if d >= foregroundWaitCeiling {
				t.Errorf("%s prescribes `--wait %s`, at or past the %s the turn running it is killed at, "+
					"in %q -- claim() refuses exactly this, so the documentation teaches the error the guard exists to stop",
					doc.file, p.wait, foregroundWaitCeiling, p.unit)
				continue
			}
			// ⛔ "Under the ceiling" leaves the document free to drift. prescribedWait
			// drives every wait the program prints, and set to 8m the whole suite
			// stayed green with the README still handing out 9m -- the same loose
			// number as `600000`, one quantity over. Compared as a DURATION and not
			// as text: the program spells it `9m0s` and the document `9m`, so a
			// strings.Contains here would fail on correct documentation and tempt
			// the next reader to delete the check.
			// ⛔ Equality, so this forbids EVERY other documented wait, a deliberately
			// short one in a worked example included -- that is a divergence the rule
			// reports but not a defect. The cure is to derive that example from
			// prescribedWait as well (`prescribedWait/9`, say, printed by the doc
			// generator), never to loosen this back to "under the ceiling".
			if d != prescribedWait {
				t.Errorf("%s prescribes `--wait %s` where the program prescribes %s, in %q -- the wait a reader "+
					"copies comes from prescribedWait or from nowhere, and a second source drifts the moment "+
					"the constant moves", doc.file, p.wait, prescribedWait, p.unit)
			}
		}
		// ⛔ A scan that reads nothing reports zero and looks like a pass. The
		// witness is a command this file is known to carry: reaching it is what
		// makes the silence about the rest of the file mean something.
		if !reached {
			t.Fatalf("the scan read %d prescription(s) in %s but no code unit holding %q; "+
				"if that command moved or was rewritten, point this test at its replacement -- a scan that no "+
				"longer reaches the line it was written for proves nothing", len(got), doc.file, doc.witness)
		}
		if doc.prescribes && len(got) == 0 {
			t.Errorf("%s yielded no prescription at all; it is the file whose worked example shipped the "+
				"defect, so a reading of zero there is the scanner having stopped working, not the file "+
				"having stopped prescribing", doc.file)
		}
	}
}

// ⛔ WHAT THE REFUSAL COSTS, measured and not asserted in prose. The claim this
// change makes is "an impossible wait must cost nothing to discover": refused as
// soon as the flags are read, before store() is opened. The control is the SAME call one
// second under the ceiling, which walks past this guard and is refused by the
// next one -- so the pair differs by exactly the comparison added here, and the
// allocation counts (exact, unlike times) answer whether it carries a cost.
// Neither benchmark may reach the store: --every 0s guarantees it.
func BenchmarkAWaitRefusedByTheCeiling(b *testing.B) {
	for b.Loop() {
		if err := claim([]string{"--wait", "45m", "--every", "0s", "go-pkgx/packages"}); err == nil {
			b.Fatal("--wait 45m accepted")
		}
	}
}

func BenchmarkAWaitRefusedByTheNextGuard(b *testing.B) {
	for b.Loop() {
		if err := claim([]string{"--wait", "9m59s", "--every", "0s", "go-pkgx/packages"}); err == nil {
			b.Fatal("--every 0s accepted")
		}
	}
}

// The two constants are one number and its safe margin; a margin of zero or
// less would hand out a wait that is killed as it reports.
func TestThePrescribedWaitIsUnderTheCeiling(t *testing.T) {
	if prescribedWait <= 0 || prescribedWait >= foregroundWaitCeiling {
		t.Fatalf("prescribedWait %s is not a usable wait under the %s ceiling", prescribedWait, foregroundWaitCeiling)
	}
}

// ⛔ UNDER THE CEILING IS NOT THE SAME AS INSIDE THE TURN. The ceiling is the
// tool's documented MAXIMUM timeout; what a command gets by default is
// foregroundWaitDefaultTimeout, a fifth of it. So the test above can pass while
// every recipe this program hands out dies at two minutes -- a wait longer than
// its own turn, which is the defect this whole file refuses, prescribed by the
// refusal itself. Loud rather than silent (the kill is reported), and wrong all
// the same: the recipe must name the timeout to ask for.
func TestTheRecipeNamesTheTimeoutItsWaitNeeds(t *testing.T) {
	if foregroundWaitDefaultTimeout >= prescribedWait {
		t.Fatalf("the default timeout %s now covers the prescribed wait %s: the recipe's timeout clause has "+
			"become noise and both should go, rather than be left to drift",
			foregroundWaitDefaultTimeout, prescribedWait)
	}
	recipe := waitRecipe("go-pkgx/packages")
	// The number as a command must spell it: milliseconds, the unit the timeout
	// is set in. Deriving it here is what keeps the text from outliving the
	// constant -- the same failure as `--wait 45m` beside a ten-minute ceiling.
	ms := strconv.FormatInt(foregroundWaitCeiling.Milliseconds(), 10)
	if !strings.Contains(recipe, ms) {
		t.Errorf("the recipe %q names no timeout of %s ms, so a session that copies it gets the default %s "+
			"and the %s wait it prescribes is killed at a fifth of the way",
			recipe, ms, foregroundWaitDefaultTimeout, prescribedWait)
	}
}

// ⛔ AND THE DOCUMENT MUST NAME THE PROGRAM'S NUMBER. `600000` shipped in
// README.md bound to nothing: change foregroundWaitCeiling and every message the
// program prints follows, while the document keeps the old figure and the reader
// copies THAT. A loose number in prose, derived nowhere, is the exact defect
// class this change exists to close -- the refusal for a held repository printed
// `--wait 45m` for the same reason. The witness is the bullet the number lives
// in: a file that no longer carries it has been rewritten, and the silence about
// the number would otherwise read as a pass.
func TestTheDocumentNamesTheSameTimeoutAsTheProgram(t *testing.T) {
	const witness = "**`claim --wait` in the background is refused**"
	md, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("the documentation this program prescribes from is unreadable: %v", err)
	}
	if !strings.Contains(string(md), witness) {
		t.Fatalf("README.md no longer carries %q, the bullet that hands the reader the timeout; "+
			"point this test at its replacement -- a check that cannot find what it checks proves nothing", witness)
	}
	ms := strconv.FormatInt(foregroundWaitCeiling.Milliseconds(), 10)
	if !namesTheWholeNumber(bulletSpan(string(md), witness), ms, "ms") {
		t.Errorf("the bullet %q names no timeout of %s ms while the program derives exactly that from "+
			"foregroundWaitCeiling (%s); a reader copying the document would ask for a different timeout than "+
			"the one the refusal prescribes", witness, ms, foregroundWaitCeiling)
	}
}

// bulletSpan returns the one markdown bullet of doc that starts at witness.
//
// ⛔ THE BULLET, NOT THE FILE. Read whole, the check above passes on a bullet
// that teaches no timeout at all while the digits sit six bullets away: the
// reader the test speaks for reads the bullet, so the test reads the bullet.
//
// ⛔ AND IT ENDS WHERE THE NEXT BLOCK OPENS, not at the next "\n- ". That cut
// meant "the next `-` bullet wherever it is": it spilled across a heading
// whenever the witness ended its list, and with no later list in the file at all
// strings.Index answered -1 and the span silently became the whole remainder --
// the very hole this check exists to close, reopened by deleting whichever
// bullet happens to follow the witness, or by writing the next one with a `*`
// marker.
//
// ⛔ AND A COLUMN-0 LINE IS NOT ALWAYS THE NEXT BLOCK. Cutting at the first one
// of any kind was the symmetric error, and red on CORRECT documentation: a
// bullet reflowed to the margin is one bullet, CommonMark folding the flush-left
// line back into its paragraph as a lazy continuation, and the cut took the
// bullet's tail with it. So the line has to open a block of its own -- a list
// marker, a heading, a fence, a quote, a thematic break -- or follow a blank
// line, after which any unindented line starts something new. An indented line
// always belongs to the item, blank line or not.
func bulletSpan(doc, witness string) string {
	at := strings.Index(doc, witness)
	if at < 0 {
		return ""
	}
	span := doc[at:]
	blank := false
	for i := 0; ; {
		nl := strings.IndexByte(span[i:], '\n')
		if nl < 0 {
			return span
		}
		nl += i
		i = nl + 1
		if i >= len(span) {
			return span
		}
		line := span[i:]
		if end := strings.IndexByte(line, '\n'); end >= 0 {
			line = line[:end]
		}
		// ⛔ THE TERMINATOR IS NOT PART OF THE LINE. Stripped once, here, so
		// every classifier below reads the line the document's grammar means.
		// Widening ONE of them for CRLF and leaving its siblings blind was the
		// shape this round was sent back for: `---\r`, `___\r` and `-\r` are the
		// same openers as without the carriage return, and a scan that reads
		// them as prose runs the span into the next block.
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.TrimSpace(line) == "":
			blank = true
		case line[0] == ' ' || line[0] == '\t':
			blank = false
		case blank || opensABlock(line):
			return span[:nl]
		default:
			blank = false
		}
	}
}

// opensABlock reports whether line, written at column 0 under a list item,
// starts a markdown block of its own instead of continuing the item's
// paragraph.
//
// ⛔ DERIVED FROM THE GRAMMAR, NOT FROM THE CASES MET. Each opener is checked
// as CommonMark defines it, because every near-miss of one is a shape ordinary
// prose produces: `**bold**` opening a wrapped line is not the `***` thematic
// break, a “ `600000` “ span is not the ``` fence, `#600000` is not a heading,
// and `600000 ms` at the margin is not an ordered list. Each of those was a
// bullet whose tail a case-by-case scan would have cut off.
//
// ⛔ AND THE SET OF OPENERS IS COMMONMARK'S, NOT THE ONES THIS FILE HAS MET. The
// first spelling held the five shapes the table happened to exhibit, so a raw
// HTML block (`<!-- … -->`, `<div>`), a setext underline (`===`, `--`) and a
// GFM table row (`| … |`) at the margin all read as PROSE, and the span ran
// through them into whatever number the next block carried. Those are blocks in
// the specification, so they are blocks here: section 4.6 for HTML, 4.3 for the
// underline, the GFM table extension for the row.
//
// ⛔ AND OVER-REACHING THE OTHER WAY IS BOUNDED BY MONOTONICITY, NOT BY THE REAL
// FILE. Calling a continuation line an opener cuts the span short, and the first
// spelling of this paragraph claimed the README itself catches that, by
// TestTheDocumentNamesTheSameTimeoutAsTheProgram going red on the file. That
// claim is FALSE past the number, and a false claim written in a comment is this
// PR's own defect class: the README's `600000` sits 433 bytes into a 1104-byte
// span, so an early end anywhere in the 665 bytes after it leaves every
// assertion in this file green. What bounds it is a property of the oracle
// rather than of any one document -- an early end can turn a `true` row red,
// which a reader investigates, and can never turn a `false` row green -- and
// that property is asserted, at every end a span can have, by
// TestNoEarlierEndOfASpanReadsATimeoutTheWholeSpanRefuses. Writing it down here
// as a measured number instead is the defect this PR is about.
//
// ⛔ AND AN ORDERED LIST INTERRUPTS A PARAGRAPH ONLY AT 1 (CommonMark 5.3). The
// arm below read EVERY `<digits>.` as a new list, so a line opening with a year
// -- `2026. …` reflowed to the margin, the shape a changelog or a dated note
// produces -- cut the bullet's tail off. That is a red on correct documentation,
// this PR's own failure mode, and the specification already says which numbers
// can do it.
func opensABlock(line string) bool {
	switch c := line[0]; c {
	case '>':
		return true
	case '<', '|':
		return true
	case '#':
		n := 0
		for n < len(line) && line[n] == '#' {
			n++
		}
		return n <= 6 && (n == len(line) || line[n] == ' ' || line[n] == '\t')
	case '-':
		return isAListMarker(line) || isSetextUnderline(line, '-')
	case '*':
		return isAListMarker(line) || isThematicBreak(line, '*')
	case '=':
		return isSetextUnderline(line, '=')
	case '+':
		return isAListMarker(line)
	case '_':
		return isThematicBreak(line, '_')
	case '`', '~':
		return strings.HasPrefix(line, strings.Repeat(string(c), 3))
	}
	for i := 0; i < len(line); i++ {
		if line[i] >= '0' && line[i] <= '9' {
			continue
		}
		if i == 0 || line[i] != '.' && line[i] != ')' {
			return false
		}
		if line[:i] != "1" {
			return false
		}
		return i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t'
	}
	return false
}

// isSetextUnderline reports whether line underlines the paragraph above it:
// one or more of c and nothing else but blanks.
//
// ⛔ THE SAME SCAN AS A THEMATIC BREAK, AT THE OTHER THRESHOLD, and that is why
// there are two routines rather than one. A break needs THREE of its character,
// which is what keeps `**600000** ms` and a reflowed `--` prose dash inside the
// bullet; an underline needs ONE, because `=` and `--` under a paragraph close
// it and make it a heading (CommonMark 4.3). Writing one threshold and calling
// it both was how `--` and `===` read as prose and let the span run on.
func isSetextUnderline(line string, c byte) bool {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 1
}

// isAListMarker reports whether line opens with a bullet marker: the character
// alone on its line, or followed by a blank. `*text*` is not one.
func isAListMarker(line string) bool {
	return len(line) == 1 || line[1] == ' ' || line[1] == '\t'
}

// isThematicBreak reports whether line is a rule written in c: three or more of
// it and nothing else but blanks. Two are not enough -- that is what keeps
// `**600000** ms` a continuation of the bullet above it.
func isThematicBreak(line string, c byte) bool {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// namesTheWholeNumber reports whether span prescribes n of unit.
//
// ⛔ THE WHOLE NUMBER. strings.Contains has no digit boundary, so `1600000 ms`
// and `9600000 ms` -- a timeout ten times the ceiling, and one the tool would
// refuse outright -- both read as a match for 600000. The LEFT edge is checked,
// and a `.` or a `,` there belongs to a number of its own, so `1.600000 ms` and
// `1,600000 ms` are not this timeout either. The right edge of the DIGITS needs
// no guard of its own at this call: the unit has to follow, `ms` opens with no
// digit, and no digit is in the separator set below, so `6000000 ms` is already
// refused where the unit is matched. That is a property of the UNIT, not of this
// routine -- asked for `600000` of `0 ms`, it answers true on `6000000 ms`,
// correctly, the unit itself being the right edge.
//
// ⛔ WHICH IS EXACTLY WHY THE UNIT NEEDS ONE. The right edge below is the
// eleventh round's only change to this routine, and it was written because two
// independent reviews of the tenth head arrived at the same shape from different
// sides: `600000 msync calls` and `600000 mseconds` both read TRUE, the next
// word merely STARTING with `ms` instead of BEING it. A wrong document reading
// true is the one failure this oracle exists to prevent -- it is how the check
// it serves stays green while the README prescribes a timeout nobody can use --
// and it is strictly worse than a red, which a reader at least investigates. The
// tenth round called this edge decoration, and its measurement was honest but
// asked a narrower question: a right edge keyed on DIGITS turns no row of the
// table red, because `ms` holds none. Keyed on WORD-NESS -- the question the
// left edge asks, and the one the skip below asks -- it holds two rows, and both
// are in the table. The rule is the one already derived, read in the other
// direction: the unit is a WORD, so the word has to BE the unit.
//
// ⛔ AND THE UNIT IS NOT GLUED TO IT. The bullet is reflowed prose, so the line
// wrap, a backtick span, the `**` closing a bolded number, a non-breaking space,
// or `600000ms` with no space at all are all the SAME prescription -- markup
// between the number and its unit is markup, not a different timeout. A check
// that went red on one of them would
// be red on correct documentation, and the next reader would delete it as a
// false alarm -- this PR's own failure mode, one level up.
//
// ⛔ SO THE SEPARATOR SET IS DERIVED, NOT LISTED. The first spelling of this
// routine trimmed " \t\n`", then grew `*` and `_` the day a bolded number was
// written, then U+00A0 and U+202F the day a non-breaking space was: a list of
// the incidents that had happened, silent about the ones that had not -- a thin
// space (U+2009) and a CRLF document both read RED on correct documentation
// under it. Naming the characters that MAY separate is the mistake itself: the
// second spelling named Unicode whitespace and CommonMark's three emphasis
// delimiters, and a strikethrough `~~600000~~ ms`, a `600000-ms` compound, a
// zero-width space -- which is not whitespace to unicode.IsSpace -- and a
// bracketed `[600000]` were the next four reds on correct documentation.
//
// ⛔ SO THE QUESTION IS ASKED OF THE UNIT, NOT OF THE MARKUP. The unit is a
// WORD, and what stands between a number and the next word is not the unit:
// everything up to that word is skipped, whatever it is, because the set of
// characters markup can use is open and the set of characters a word is made of
// is closed. That is one rule covering every spelling above and the ones nobody
// has written yet, and it stays strict where it must: `600000 s` is the wrong
// unit and `600000 of them, in ms` names a word that is not `ms`, so both read
// false -- a WORD stops the skip, and only markup is skipped.
//
// ⛔ ITS STATED LIMIT: markup that contains a word of its own -- an HTML entity
// (`&nbsp;`), a link destination (`[600000](url) ms`) -- reads false, because
// the skip stops at `nbsp` and at `url`. This check reads prose, not URLs; a
// document prescribing a timeout through a link has to be fixed rather than
// read through, as the thousands separator does.
//
// ⛔ AND ITS SECOND: THE UNIT IS THE SPELLING THE PROGRAM PRINTS, NOT A SYNONYM
// OF IT. `600000 milliseconds` reads false, and the row below says so. That one
// cannot be derived -- a table of synonyms is precisely the list of incidents
// the paragraphs above refuse, and it would never be finished -- so it stays a
// limit, paid for by the caller passing the string the program itself writes.
// The bullet exists to carry the value AS PASTED to the tool, and `ms` is how
// the tool spells it; prose that spells it out has to name that value too.
func namesTheWholeNumber(span, n, unit string) bool {
	separates := func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	for i := 0; i+len(n) <= len(span); {
		at := strings.Index(span[i:], n)
		if at < 0 {
			return false
		}
		at += i
		i = at + 1
		if at > 0 && belongsToANumber(span[at-1]) {
			continue
		}
		word := strings.TrimLeftFunc(span[at+len(n):], separates)
		if !strings.HasPrefix(word, unit) {
			continue
		}
		rest := word[len(unit):]
		if rest == "" {
			return true
		}
		if next, _ := utf8.DecodeRuneInString(rest); separates(next) {
			return true
		}
	}
	return false
}

// belongsToANumber reports whether b, sitting in front of the digits of a
// candidate match, makes those digits part of a LARGER number -- which is one
// question, not a list: could a reader writing a single number have written b
// where it stands? A digit, of course; the decimal point or the thousands
// separator that turn `1.600000` and `1,600000` into quantities of their own; a
// sign, which makes `-600000 ms` a duration this document is not prescribing;
// and a letter, which is the `x` of `0x600000` and any word glued to the digits.
// Markup is NOT in that set -- `**600000**` and “ `600000` “ are the number
// itself, wearing emphasis.
func belongsToANumber(b byte) bool {
	switch {
	case b >= '0' && b <= '9':
		return true
	case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z':
		return true
	case b == '.', b == ',', b == '-', b == '+':
		return true
	}
	return false
}

// oracleCase is one document and the verdict the oracle owes it.
type oracleCase struct {
	why  string
	doc  string
	want bool
}

// oracleWitness is the bullet every document in the table is built around.
const oracleWitness = "- **witness**"

// ⛔ AND THE ORACLE IS MEASURED BEFORE IT IS BELIEVED. Both routines above
// replace a one-line strings.Index that was green on the real README for the
// wrong reason; a successor edit to either would be green the same way. These
// shapes are the sensitivity of the check itself -- the real file cannot
// exhibit them, so they are written down rather than demonstrated once by hand
// and lost. Each `true` row is a bullet the reader can copy the timeout out of;
// each `false` row is one this check must not read that timeout from. Most of
// them mislead -- a number parked outside the bullet, or ten times the one
// wanted. FOUR DO NOT, and those four are the DECLARED COST of the rules above
// rather than a defect the table hides: `600,000 ms` is the right quantity worn
// with a thousands separator, and its row asserts the narrower contract the
// timeout actually needs, which is the value AS PASTED into the tool; `600000
// milliseconds` spells the unit by a word the program never prints; and the
// `<=` and `|600000|` lines at the margin are ordinary prose that CommonMark's
// own grammar reads as an HTML block and a table row. Each of those four is a
// red on correct documentation -- the thing this PR is against -- and each is
// written down BECAUSE it is: a cost in the table is one the next reader can
// price and reverse, where a cost left out is one they meet as a false alarm
// and delete the check for.
func oracleCases() []oracleCase {
	const w = oracleWitness
	return []oracleCase{
		{"the number inside the bullet", w + " ask for 600000 ms\n- next\n", true},
		{"on a continuation line of the same bullet", w + "\n  ask for 600000 ms\n- next\n", true},
		{"after a blank line, still indented under the bullet", w + "\n\n  600000 ms\n- next\n", true},
		{"the bullet is the last thing in the file", w + " ask for 600000 ms\n", true},
		{"no trailing newline at all", w + " ask for 600000 ms", true},
		{"wrapped between the number and its unit", w + " ask for 600000\n  ms of it\n- next\n", true},
		{"the number in a backtick span", w + " ask for `600000` ms\n- next\n", true},
		{"glued to its unit", w + " ask for 600000ms\n- next\n", true},
		{"separated by a non-breaking space", w + " ask for 600000\u00a0ms\n- next\n", true},
		{"separated by a thin space, the space the enumerated set did not hold", w + " ask for 600000\u2009ms\n- next\n", true},
		{"wrapped in a document written with CRLF line endings", w + " ask for 600000\r\n  ms of it\r\n- next\r\n", true},
		{"in an indented sub-bullet, which is part of the item the reader reads", w + " ask for a timeout\n  - sub: 600000 ms\n- next\n", true},
		{"a wrong number first, the right one after", w + " not 1600000 ms but 600000 ms\n- next\n", true},
		{"the bullet reflowed to the margin, a lazy continuation", w + " ask for\n600000 ms\n- next\n", true},
		{"a reflowed line opening with bold, not a thematic break", w + " ask for\n**600000** ms\n- next\n", true},
		{"a reflowed line opening with a backtick span, not a fence", w + " ask for\n`600000` ms\n- next\n", true},
		{"a reflowed line opening with a hash, not a heading", w + " ask for\n#600000 ms of it\n- next\n", true},
		{"a reflowed line of two asterisks, which needs a third to be a break", w + " ask for\n**\n600000 ms\n- next\n", true},
		{"a reflowed line opening with a year, which cannot start a list", w + " ask for\n2026. 600000 ms of it\n- next\n", true},
		{"the number wearing strikethrough, which the named set did not hold", w + " ask for ~~600000~~ ms\n- next\n", true},
		{"written as a compound, the way an adjective is", w + " ask for a 600000-ms timeout\n- next\n", true},
		{"separated by a zero-width space, which is not whitespace to Go", w + " ask for 600000\u200bms\n- next\n", true},
		{"a reflowed line numbered other than 1, which cannot interrupt a paragraph", w + " ask for a timeout\n2. next: 600000 ms\n", true},
		{"a table row indented under the bullet, which is part of the item", w + " ask for a timeout\n  | 600000 | ms |\n- next\n", true},
		{"parked in the NEXT bullet", w + " ask for a timeout\n- next: 600000 ms\n", false},
		{"parked in the next bullet, past a blank line inside this one", w + " ask for a timeout\n\n  more of the item\n- next: 600000 ms\n", false},
		{"parked in the next bullet, past TWO blank lines inside this one", w + " ask for a timeout\n\n\n  more of the item\n- next: 600000 ms\n", false},
		{"parked in the next bullet, written with a `+` marker", w + " ask for a timeout\n+ next: 600000 ms\n", false},
		{"parked in a numbered list after the bullet", w + " ask for a timeout\n1. next: 600000 ms\n", false},
		{"parked in a fenced block after the bullet", w + " ask for a timeout\n```\n600000 ms\n```\n", false},
		{"parked in a quote after the bullet", w + " ask for a timeout\n> 600000 ms\n", false},
		{"parked past a thematic break", w + " ask for a timeout\n---\n600000 ms\n", false},
		{"parked past a thematic break written in underscores", w + " ask for a timeout\n___\n600000 ms\n", false},
		{"parked under a heading, with a later list in the file", w + " ask for a timeout\n## h\n600000 ms\n- next\n", false},
		{"parked after the bullet with no later list at all", w + " ask for a timeout\n\n600000 ms\n", false},
		{"parked in the next bullet, written with a `*` marker", w + " ask for a timeout\n* next: 600000 ms\n", false},
		{"ten times the number", w + " ask for 6000000 ms\n", false},
		{"a digit glued in front", w + " ask for 1600000 ms\n", false},
		{"another digit glued in front", w + " ask for 9600000 ms\n", false},
		{"a decimal point in front", w + " ask for 1.600000 ms\n", false},
		{"a thousands separator in front", w + " ask for 1,600000 ms\n", false},
		{"a minus sign in front: a duration this document is not prescribing", w + " ask for -600000 ms\n", false},
		{"a hexadecimal prefix in front, which is 6291456 of them", w + " ask for 0x600000 ms\n", false},
		{"written with a thousands separator", w + " ask for 600,000 ms\n", false},
		{"the right number, the wrong unit", w + " ask for 600000 s\n", false},
		{"the number spelled out in words", w + " ask for ten minutes\n", false},
		{"the witness is not in the document", "- **other** 600000 ms\n", false},
		{"parked past a thematic break in a document written with CRLF", w + " ask for a timeout\r\n---\r\n600000 ms\r\n", false},
		{"parked past an underscore break in a document written with CRLF", w + " ask for a timeout\r\n___\r\n600000 ms\r\n", false},
		{"parked past a thematic break written in asterisks", w + " ask for a timeout\n***\n600000 ms\n", false},
		{"parked past an HTML comment at the margin", w + " ask for a timeout\n<!-- note -->\n600000 ms\n", false},
		{"parked inside a block of raw HTML", w + " ask for a timeout\n<div>\n600000 ms\n</div>\n", false},
		{"parked past a setext underline of equals", w + " ask for a timeout\n=\n600000 ms\n", false},
		{"parked past a setext underline of two dashes", w + " ask for a timeout\n--\n600000 ms\n", false},
		{"parked in a table after the bullet", w + " ask for a timeout\n| h |\n| - |\n| 600000 ms |\n", false},
		{"parked in a numbered list written with the `)` marker", w + " ask for a timeout\n1) next: 600000 ms\n", false},
		{"parked in a fence written with tildes", w + " ask for a timeout\n~~~\n600000 ms\n~~~\n", false},
		{"the unit is only the START of the next word, not the word", w + " ask for 600000 msync calls\n- next\n", false},
		{"the unit is the opening of a longer word", w + " ask for 600000 mseconds\n- next\n", false},
		{"the unit named by a synonym the program never prints", w + " ask for 600000 milliseconds\n- next\n", false},
		{"a reflowed `<=`, the declared cost of reading every `<` as an HTML block", w + " ask for\n<= 10 minutes, so 600000 ms\n- next\n", false},
		{"a reflowed `|600000|`, the declared cost of reading every `|` as a table row", w + " ask for\n|600000| ms of it\n- next\n", false},
	}
}

// TestTheTimeoutOracleReadsTheBulletAndTheWholeNumber reads every document of
// the table against the verdict it owes.
func TestTheTimeoutOracleReadsTheBulletAndTheWholeNumber(t *testing.T) {
	const w = oracleWitness
	for _, c := range oracleCases() {
		if got := namesTheWholeNumber(bulletSpan(c.doc, w), "600000", "ms"); got != c.want {
			t.Errorf("%s: the oracle reads %v, want %v, on %q -- span %q",
				c.why, got, c.want, c.doc, bulletSpan(c.doc, w))
		}
	}
	// ⛔ The left edge at index 0 is unreachable through bulletSpan, whose span
	// always opens on the witness, so the branch that keeps `at == 0` from
	// indexing span[-1] is exercised here or nowhere -- and an out-of-range panic
	// in the oracle would read as the document being wrong.
	if !namesTheWholeNumber("600000 ms", "600000", "ms") {
		t.Error("a number at index 0 of the span reads as absent; the left-edge guard rejects its own first byte")
	}
	if namesTheWholeNumber("", "600000", "ms") {
		t.Error("an empty span names a timeout; a witness that was not found would read as a pass")
	}
}

// ⛔ THE LICENCE FOR EVERY OPENER, ASSERTED INSTEAD OF CLAIMED. opensABlock
// decides where a bullet ends, and reading `<` or `|` as an opener wholesale --
// without asking whether THIS `<` opens one of CommonMark's HTML blocks -- ends
// some spans earlier than the specification would. The question is what an early
// end can do. It can turn a `true` row red: a prescription the reader can copy
// out, read as absent. That is a cost, it is declared in the table, and a reader
// meeting it investigates. What it must NEVER do is turn a `false` row green,
// because that is the direction nobody investigates -- the check stays green
// while the document it reads is wrong. This test says it cannot, over every
// span the table builds whose whole text names no timeout.
//
// ⛔ AND IT IS QUANTIFIED OVER THE CUTS AN OPENER CAN MAKE, WHICH ARE LINE
// BOUNDARIES. The first spelling of this test asked it of every BYTE prefix, and
// it went red at once, on two spans this very round added: `600000 msync calls`
// refuses, and the prefix ending at the span's 31st byte stops after `600000
// ms`, which names the timeout. That byte offset is into the SPAN, witness and
// all, not into the fragment quoted here, and the assertion below reads it from
// strings.Index rather than from this sentence. That early end is not a flaw in
// the rule and not a reason to soften it -- it is the right
// edge of the unit working. No opener can make that cut: opensABlock is asked
// about a LINE, and a span therefore ends where a line ends. The mid-word cut is
// asserted below as the counterexample the quantification is drawn around,
// rather than left in prose where the next reader would have to trust it.
//
// ⛔ AND THE CUT bulletSpan ACTUALLY MAKES IS THE TERMINATOR'S OWN INDEX, ONE
// BYTE EARLIER THAN THE LINE START. It returns `span[:nl]` with `span[nl] ==
// '\n'`, so the terminator is NOT in the prefix. The first spelling of this test
// quantified over index 0, the byte AFTER each terminator and the span's end,
// and called that set "exactly the ones the span can have" -- which was false of
// every one of them but the last: bulletSpan's own cut points lay OUTSIDE the
// set, and a comment claiming a quantification it does not perform is this PR's
// own defect class, found by two reviewers on the merged round. Both sets are
// quantified over here, so the sentence is now true of the code.
//
// ⛔ AND THE OLD SET WAS SUFFICIENT FOR A REASON NOBODY HAD WRITTEN DOWN, which
// is why it stayed green: if `span[:k]` names the timeout, so does
// `span[:k+1]` when `span[k] == '\n'`. The match sits at the same place in both,
// and a trailing terminator only lengthens what follows the unit -- `rest == ""`
// already passes, and `'\n'` separates, so a passing prefix cannot be made to
// refuse by appending it. Contrapositive: the line-start cut going green proves
// the terminator cut green. The argument is sound and it was nowhere in the
// file; an argument that exists only in a reviewer's head is not a check.
//
// ⛔ AND IT COUNTS WHAT IT READ, AT A GRAIN THAT CAN GO RED. A loop that iterates
// nothing passes, so the number of CUTS is checked per span against the number
// its own line terminators imply. The first spelling asked only `cuts <
// refusing`, which no table can falsify: index 0 is a cut of every span, so that
// clause is one comparison that is true by construction, and it read as a bound
// while bounding nothing (measured on the merged round: owed 36, refusing 36,
// cuts 71). Its replacement, a per-span count, was wrong on the SECOND spelling
// too -- it ignored that two adjacent terminators make one boundary, not two --
// and two reviewers measured that on a span the table already builds (`after a
// blank line, still indented under the bullet`: set 5, formula 6), green only
// because that row is a `true` one and so is never swept. The REFUSING twin of
// that shape is a row of the table now, so the arithmetic below is exercised
// rather than asserted of itself. A count derived from the table's own shapes
// can be wrong twice over; that it CAN is the whole difference from the clause
// it replaces.
// boundaryCount is how many distinct byte offsets the sweep below must examine
// for `span`, derived from the span's own shape rather than from the loop that
// walks it. It also returns the two figures a failure needs to be readable.
//
// The boundaries are {0} union {len(span)} union T union {t+1 : t in T}, where T
// holds the terminator indices. T and T+1 OVERLAP, exactly on the adjacent
// terminators: at a t whose successor byte is also a terminator, "the byte after
// t" and "the index of the next terminator" are the same integer. So they
// contribute 2*len(T) - adjacent, index 0 is one more unless the span opens on a
// terminator, and len(span) one more unless it ends on one. An EMPTY span has
// neither -- its end IS index 0.
//
// strings.Count cannot supply `adjacent`: it does not overlap, and "\n\n\n"
// holds two adjacent pairs where Count(span, "\n\n") reads one.
//
// It is a named function so that TestTheBoundaryCountIsTheBoundarySetOnEverySpan
// can hold it against an independently written set, over every span shape rather
// than over the handful the table happens to build.
func boundaryCount(span string) (count, terminators, adjacent int) {
	for i := 0; i < len(span); i++ {
		if span[i] != '\n' {
			continue
		}
		terminators++
		if i+1 < len(span) && span[i+1] == '\n' {
			adjacent++
		}
	}
	if len(span) == 0 {
		return 1, 0, 0
	}
	count = 2*terminators - adjacent
	if span[0] != '\n' {
		count++
	}
	if span[len(span)-1] != '\n' {
		count++
	}
	return count, terminators, adjacent
}

// TestTheBoundaryCountIsTheBoundarySetOnEverySpan brings into the repository the
// evidence that was strongest and lived outside it.
//
// Both reviewers of this change proved boundaryCount's arithmetic by brute force
// -- every string over {'a', '\n'}, one up to length 14 and one up to 15, zero
// mismatches -- one in a separate clone, one in a detached worktree of this
// repository, as an untracked file. Neither ran where this suite runs, so the
// strongest proof of the whole round reached this branch in no form but two
// reports: an argument that lives in one head is not a check, which is the
// complaint this very test was reopened for.
//
// It also reaches the two terms the table cannot reach. `span[0] != '\n'` is
// UNEXERCISABLE from oracleCases(): bulletSpan opens every span on the witness,
// which starts with '-', so no table row can ever falsify that clause. Here half
// the domain opens on a terminator. The arithmetic is held against a set built
// the naive way -- insert, let the map collapse the duplicates, count -- so the
// overlap boundaryCount reasons about is something the oracle never has to know.
func TestTheBoundaryCountIsTheBoundarySetOnEverySpan(t *testing.T) {
	// Independent of boundaryCount by construction: it enumerates the same four
	// families and lets a set absorb whatever coincides, where boundaryCount
	// predicts the coincidences arithmetically. Two spellings of one definition,
	// and the disagreement is the finding.
	boundarySet := func(span string) int {
		at := map[int]bool{0: true, len(span): true}
		for i := 0; i < len(span); i++ {
			if span[i] == '\n' {
				at[i] = true
				at[i+1] = true
			}
		}
		return len(at)
	}
	const maxLen = 14 // 2^15-1 = 32767 spans; the whole sweep runs in well under a second.
	span := make([]byte, 0, maxLen)
	var walk func(n int)
	checked, withRunOfThree := 0, 0
	walk = func(n int) {
		s := string(span)
		got, terminators, adjacent := boundaryCount(s)
		if want := boundarySet(s); got != want {
			t.Fatalf("boundaryCount(%q) = %d, where the boundary set holds %d (%d terminator(s), %d adjacent)",
				s, got, want, terminators, adjacent)
		}
		checked++
		// A RUN of three, asked for literally. `adjacent >= 2` is NOT that shape:
		// "\n\na\n\n" holds two DISJOINT pairs and no run, so a counter spelled that
		// way would be published under a name and a number it does not hold -- the
		// defect class this whole change is about, committed in the guard against it.
		if strings.Contains(s, "\n\n\n") {
			withRunOfThree++
		}
		if n == 0 {
			return
		}
		for _, b := range []byte{'a', '\n'} {
			span = append(span, b)
			walk(n - 1)
			span = span[:len(span)-1]
		}
	}
	walk(maxLen)
	// The domain is asserted too, at a grain that can go red: an enumeration that
	// silently stopped early would otherwise report agreement about almost nothing,
	// and "0 mismatches" over an empty domain is the zero that means "did not read".
	if want := 1<<(maxLen+1) - 1; checked != want {
		t.Errorf("enumerated %d spans where every string over {'a','\\n'} up to %d bytes is %d", checked, maxLen, want)
	}
	if withRunOfThree == 0 {
		t.Error("no enumerated span holds three terminators in a row, so this says nothing about adjacency above multiplicity one")
	}
	t.Logf("%d spans checked, %d of them holding a run of three or more terminators", checked, withRunOfThree)
}

func TestNoEarlierEndOfASpanReadsATimeoutTheWholeSpanRefuses(t *testing.T) {
	refusing, maxAdjacent := 0, 0
	for _, c := range oracleCases() {
		span := bulletSpan(c.doc, oracleWitness)
		// Which rows get swept is decided by the TABLE, and the span is checked
		// against it row by row. Selecting on the span instead, and comparing the
		// two COUNTS at the end, is a proxy: two rows misread in opposite
		// directions leave the totals equal, and the row this check exists for is
		// then the unswept one. Named per row, they cannot cancel.
		if got := namesTheWholeNumber(span, "600000", "ms"); got != c.want {
			t.Errorf("%s: the span reads %v where the table owes %v, so this check would sweep the wrong rows: %q",
				c.why, got, c.want, span)
		}
		if c.want {
			continue
		}
		refusing++
		here := 0
		for i := 0; i <= len(span); i++ {
			atBoundary := i == 0 || i == len(span) ||
				span[i-1] == '\n' || // the start of a line: where the NEXT span begins
				span[i] == '\n' // the terminator's own index: where bulletSpan cuts
			if !atBoundary {
				continue
			}
			here++
			if namesTheWholeNumber(span[:i], "600000", "ms") {
				t.Errorf("%s: the span cut at byte %d names a timeout the whole span refuses: %q of %q",
					c.why, i, span[:i], span)
			}
		}
		want, terminators, adjacent := boundaryCount(span)
		if adjacent > maxAdjacent {
			maxAdjacent = adjacent
		}
		if here != want {
			t.Errorf("%s: cut %d boundaries of a %d-byte span holding %d terminator(s), %d of them adjacent, where its own shape implies %d",
				c.why, here, len(span), terminators, adjacent, want)
		}
	}
	// A loop that iterates nothing passes, so the table is asked to owe something.
	// It owes it row by row above rather than by a total here: `refusing` is now
	// the count of `false` rows by construction, and a clause true by construction
	// reads as a bound while bounding nothing -- the defect this test was reopened
	// for.
	if refusing == 0 {
		t.Fatalf("the table builds no refusing span, so this check read nothing: it asserts less than it says")
	}
	// And the adjacency term is EXERCISED, not merely written: without a swept
	// span holding two terminators in a row, `adjacent` is zero everywhere and the
	// arithmetic above is the arithmetic that was wrong, passing for want of a
	// counterexample. That is how the second spelling stayed green -- the only
	// shape that falsifies it sits on a `true` row.
	//
	// It asks for TWO, not for one. At multiplicity one, `adjacent` and a boolean
	// "this span has an adjacent pair" are the same integer, so a flag-instead-of-
	// count spelling survives a table that only ever reaches one -- which is what
	// this guard let through when it asked for `> 0`. Three terminators in a row
	// separate them: `adjacent` is 2 where a flag is 1. Drop the TWO-blank-line row
	// and this goes red naming the multiplicity that went missing.
	//
	// It reads a MAX, so it is blind to the one-blank-line row: drop that one
	// instead and this stays green at 2. This line therefore says nothing about
	// that row. What visits it is the oracle read and the count comparison inside
	// the loop, each named per row; whether anything needs that row ALONE is a
	// different measurement, and is not claimed here.
	if maxAdjacent < 2 {
		t.Errorf("the most adjacent terminators any swept span holds is %d, so the adjacency term is not distinguished "+
			"from a boolean flag: it takes a span holding TWO adjacent pairs to tell 2 from 1, which in this table is "+
			"the row carrying three terminators in a row", maxAdjacent)
	}
	// ⛔ The counterexample the line-boundary quantification exists for. If a cut
	// mid-word ever stopped turning this span into a passing one, the paragraph
	// above would be describing a property the oracle no longer has.
	const midWord = oracleWitness + " ask for 600000 msync calls"
	if namesTheWholeNumber(midWord, "600000", "ms") {
		t.Error("`msync` passes as the unit `ms`; the right edge of the unit is gone")
	}
	if cut := midWord[:strings.Index(midWord, "msync")+len("ms")]; !namesTheWholeNumber(cut, "600000", "ms") {
		t.Errorf("cutting %q mid-word no longer names the timeout; the quantification above is drawn around a counterexample that has moved", cut)
	}
}
