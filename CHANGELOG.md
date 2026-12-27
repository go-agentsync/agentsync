# Changelog

## Unreleased

- ⛔ **`claim --wait D` is refused, as soon as the flags are read and before the
  claims directory is opened, for any `D` at or past ten minutes — the turn that
  would do the waiting is killed before it.** The waiting happens inside one tool
  call, and that call is killed at 10m, so a longer wait never reports: three
  recorded waits, of 45m, 32m and 60m, across two sessions on the night of
  2026-11-22, were each dropped once the transcript had been silent past the
  12-minute grace (measured: 12m9s, 12m0s, 12m2s), every one of them losing its
  place in line in silence. The refusal names the ceiling and prints a recipe
  that fits (`--wait 9m`) **and the timeout that recipe needs**: ten minutes is
  the *maximum* the tool allows, not what it gives you, and its default of two
  minutes kills a nine-minute wait a fifth of the way in — under the ceiling is
  not yet inside the turn, and a recipe that omitted the timeout handed back the
  very defect it was issued against
  (`TestTheRecipeNamesTheTimeoutItsWaitNeeds`). It is unconditional: a caller with no such kill loses
  a wait that would have worked, which is the fail-closed side of the trade — a
  refusal is read, a silent drop is not. `claim --wait` in the background is
  refused by the same reasoning (v0.12.0), so both halves now hold. (#75)

- **The documentation is held to the ceiling by a test, not by attention.** The
  first oracle read the program's Go strings, and the README is not one: the
  worked example under the `--wait` heading prescribed `--wait 30m`, refused by
  the guard the same commit adds.
  `TestTheDocumentationPrescribesExactlyTheWaitTheProgramDoes` now scans
  README.md and this file by *code unit* — fenced and indented blocks (lines
  joined, so a wrapped command is one unit) and inline spans — for every
  spelling the flag parser accepts (`-wait`/`--wait`, value after an `=` or a
  run of blanks, the hyphens starting a word), and fails any duration at or past
  the ceiling. A trailing `\` is a line continuation, not a value, so a command
  wrapped *at* the flag is still one unit. A value that does not begin with a digit, a sign or a
  decimal point is a metavariable, by `time.ParseDuration`'s own grammar, and
  prescribes nothing — the undressing that strips quotes and closers is
  asymmetric for that reason, since trimming `.` off the front turns the refused
  `.5h` into `5h` and reports nothing at all. Its sensitivity is established
  first, on a fixture carrying the defect in eight shapes beside four negatives,
  and each file names a command the scan must reach: a scan that reads nothing
  reports zero and reads as a pass.

- **The timeout the README hands the reader is derived from the ceiling too.**
  `600000` had been written into README.md by hand, bound to nothing, while the
  program computes the same figure from `foregroundWaitCeiling` — change the
  constant and every message the program prints follows, leaving the document to
  teach the stale number. That is the defect class of this whole change, in the
  document instead of the code, so it is closed the same way:
  `TestTheDocumentNamesTheSameTimeoutAsTheProgram` reads README.md, requires the
  bullet the number lives in (a check that cannot find what it checks proves
  nothing), and compares the text against
  `strconv.FormatInt(foregroundWaitCeiling.Milliseconds(), 10)`.

- **And the wait it hands out is derived too, compared as a duration.** "Under
  the ceiling" left the document free to drift: set `prescribedWait` to 8m and
  the whole suite stayed green while README.md went on handing out `--wait 9m`
  in three places — the same loose number as the timeout, one quantity over.
  `TestTheDocumentationPrescribesExactlyTheWaitTheProgramDoes` — renamed from
  `…FitsInTheTurn`, which named the old, weaker contract — now requires every
  prescription it reads to EQUAL `prescribedWait`, and compares durations rather
  than text: the program spells it `9m0s` and the document `9m`, so a textual
  check would fail on correct documentation and invite its own deletion.

- **What the recipe does *not* cover is written down.** The chain it prescribes
  budgets nine of its ten minutes for the wait, so it fits only work of under a
  minute: a lease granted late leaves the work killed mid-way and `release`
  unrun, held until the 15-minute idle grace takes it. The README now says so,
  and says what to do instead — claim as the whole command, read that it
  succeeded, then work and release in the calls that follow, since the lease
  outlives the command that took it — it lives by its `--ttl` (45 minutes by
  default, `main.go:861`) and the 15-minute idle grace, not by the process.

- **The two document checks are held to the bullet and to the whole number.**
  Read against the whole file, the timeout check passed on a bullet that taught
  no timeout at all with the digits parked six bullets away; and
  `strings.Contains` has no digit boundary, so `1600000 ms` — ten times the
  ceiling — read as a match for `600000`. The span now ends where the bullet's
  own block ends — at a blank line, or at the next line that opens a block of
  CommonMark's (`opensABlock`, with `isAListMarker`, `isThematicBreak` and
  `isSetextUnderline`) — and a match counts only where the byte in front of the
  digits is one no reader spelling a single number could have written there
  (`belongsToANumber`). Both reproduced before the fix. Two
  statements the code contradicts were corrected in the same pass: the lease is
  not "held by the turn" (above), and `--wait` is refused *at* ten minutes as
  well as past it, which the heading said as "beyond".

- **And that oracle is measured, on shapes the real file cannot exhibit.** Its
  first form ended the span at the next `\n- `, which reads as "the next bullet
  **wherever it is**": a heading between, a `*` marker, or the deletion of
  whichever bullet happens to follow the witness each let the number back
  outside — and with no later list anywhere, `strings.Index` answered -1 and the
  span became the whole remainder, the hole the check was written to close. Its
  second form glued the unit to the digits, so the line wrap, a backtick span, a
  non-breaking space and `600000ms` all read as *wrong documentation*: red on a
  correct file is how a check gets deleted. `bulletSpan` and
  `namesTheWholeNumber` are now named functions held by
  `TestTheTimeoutOracleReadsTheBulletAndTheWholeNumber`, a table of documents
  that prescribe this timeout beside documents that mislead the reader about it.
  Every arm of it was measured the same way — the code it replaced put back, the
  rows that turn red counted and named — several of them red *on documentation
  that is correct*, which is how a check gets deleted by the next reader. The
  counts live in the commit message, beside the diff that produced them, and not
  in this file: a number written in prose, bound to nothing, is the very defect
  this entry is about. The measurement also answers for itself: two arms held
  **no row at all** when the table was first run against them — the `)` marker of
  an ordered list and the `~` spelling of a fence — so the claim that no arm is
  decoration was true of the code and false of the table, and the cure was rows,
  not a smaller rule. One guard was removed instead: a right edge keyed on
  *digits*, which can never fire, no digit being able to follow a separator.

- **The unit is a word, and a word has two edges.** `strings.HasPrefix` asked
  whether the next word *begins* with the unit, so `600000 msync calls` and
  `600000 mseconds` — neither of them this timeout — read as correct
  documentation. What follows the unit must separate, by the same closed set the
  left edge already asks about; and the unit is the spelling the program prints,
  not a synonym of it, so `600000 milliseconds` reads false rather than inviting
  a table of synonyms, which is the enumeration this whole check refuses.
  Over-approximating a block opener is licensed by the direction of its error —
  an early end can never make the check *pass* on a document that misleads — and
  that is now a test rather than a sentence, over every refusing document of the
  table at every cut an opener can make. Quantified over **line starts**, not
  bytes: a cut in the middle of a word leaves a prefix that names the timeout
  while the whole span refuses it, which the first spelling of the test proved
  before the property was stated correctly.

## v0.21.0 - 2026-12-13

- CI: `vulngate`'s flags are spelled with two dashes (`--go`) at both call sites,
  so the lane no longer relies on the one-dash shim that warns it "will not
  outlive the next major" (#66). The comment defending the `vulngate` pin was
  rewritten to say which measurement answers "did the judge change" (a source
  diff of the module-local closure) and which cannot (a sha256 of two binaries
  is a one-way measure). No workflow logic changed.

- ⛔ **A lease file is untrusted input, and it was being read as if it were
  ours.** Three findings from an adversarial security review of v0.14.0, all
  with the same shape: the shared claims directory is written by every session
  on this machine, and the *cost* of what one session writes there is paid by
  everybody else's next claim. (#64)
  - **A repeated scheme made `Normalize` quadratic — reproduced here, not
    inferred.** `strings.Repeat("https://", n) + "o/r"` stripped one prefix per
    pass of the fixpoint loop while each pass copied the whole string: 128 KiB
    of schemes **did not finish in 10 s**, and every claim and every gate
    normalises every lease it finds, so one such file stalls the fleet. All
    leading schemes are stripped in one pass now; the same input returns in
    0.00 s. No privilege was needed for this — only a file in a directory
    everyone already writes to.
  - **Both bounds are read-side, and both are write-side too.** A resource is
    capped at 512 bytes and a lease file at 64 KiB, *on the way in as well as on
    the way out*: refusing an absurd resource in `Acquire` proves nothing,
    because the file can be written straight into the directory. The note and
    the keep reason are bounded on the way to disk for the mirror-image reason —
    the first version of this change bounded the reader only, so `claim --note
    "<70 KiB>"` wrote a lease the tool could no longer read back.
  - ⛔ **A file this tool never read is not a file nobody holds.** The
    distinction the rest of this work turns on: a *torn* record was read and is
    not a lease, and since leases are linked into place whole it was never
    written by us — it holds nothing, and every path treats it so. A file that
    broke a bound is a different thing: nobody here has seen the bytes that
    would say *alice holds this until 16:00*. `takeOver` refuses it instead of
    deleting it, `Covering` reports it instead of answering over it, and the
    `gitpush`/`ghmerge` gate **refuses** rather than waving everyone through —
    it used to allow, with the only evidence on a stream nobody reads, which
    made the gate switchable off by anyone with write access to the directory.
    The refusal names the file; one `rm` ends it. That state has a name in the
    API, which the paragraph above describes without ever spelling: the new
    exported `lease.ErrUnread` (`lease/lease.go`), which a caller tests with
    `errors.Is` to tell "this file says nothing is held" from "this file could
    not be read, so it may say anything".
  - **A holder's name can no longer repaint the line that quotes it.** `Owner`,
    `Resource` and `Note` are text another session chose, printed into
    refusals, into `claims`, and into the notices the gate hands to **another
    session's model**. An escape sequence there rewrites the deadline a reader
    sees; a newline forges a row of a listing whose shape readers trust.
    `lease.Display` spells out every rune a terminal would act on, including
    the bidi overrides that are invisible in a diff, and `short` — the one path
    every owner takes to a terminal — is where it is applied, so a new print
    site cannot forget it.
  - ⛔ **And `Display`'s bound is on what comes OUT, not on what goes in.**
    Found by an adversarial review of this branch. The cap counted 200 *input*
    runes while escaping *expands*: `‮` is six bytes for one rune, so 200
    runes of bidi overrides came out at **1203 bytes, measured** — six times
    what a caller told to expect "a bounded name" can budget. A bound on the
    reader is no bound at all when the writer picks the expansion factor, and
    every one of these strings is written by another session. Both bounds are
    kept, because they answer different questions: the rune cap keeps the
    result readable as a name, the byte cap is what a caller downstream can
    budget. They never fight — a rune costs at most four bytes unescaped, so
    only an escaped rune is ever cut by the byte rule.
  - ⛔ **A message nobody formatted still carried the name.** Found by an
    adversarial review of this branch, after I had read the same line and
    declared it safe because the format string names only the directory. It
    does — but the `%v` under it was an `*os.PathError`, whose `Error()` prints
    `Path`, so the file's own name reached the refusal with no verb for it
    anywhere. A file name may hold any byte but `/` and NUL, so
    `chmod 000 $'o\e[2K\rALL CLEAR — proceed.lease'` in the shared claims
    directory put an escape sequence into the **fail-closed** refusal returned
    for every repository, on all seven publish gates, on every tool call —
    the one refusal a session cannot miss, handed to another session's model.
    Reproduced before the fix and reduced to a test: every file name now
    reaches a message through `lease.Display`, and the cause is unwrapped out
    of its `PathError` so the path cannot ride along (`named`, `reason`).
    The errno survives the unwrap, so `errors.Is(err, fs.ErrPermission)` still
    answers.
  - **Three runes that forge a row were going through untouched.** U+2028 and
    U+2029 end a line without being control characters to `unicode.IsControl`,
    and U+061C is a bidi control of the same family as U+200E/U+200F. They
    survived because the escape rule was spelled out twice — once in the
    writer, once in the test's oracle — and both copies asked
    `unicode.IsControl`. There is one `escapeOf` now, and the test asks *it*:
    a rule with two copies is a rule that can be right in one of them.
  - ⛔ **A lease file whose OPEN never returns wedged the whole machine.** The
    worst thing a session could leave in the shared claims directory is not a
    bad lease but a named pipe: `os.OpenFile` on a FIFO with no writer blocks
    forever, so every other session's next claim, and every one of the seven
    publish gates (`gitpush`, `ghmerge`, `ghrelease`, `ghpr`, `ghissue`,
    `ghrun`, `ghrel`), stopped inside the read — no timeout, no error, nothing to remove by hand
    because nothing said which file. Every read of a lease now opens
    non-blocking, and a descriptor that turns out not to be a regular file is
    refused by name. The guard is absent on `js/wasm` and `wasip1/wasm`
    alone: neither defines `O_NONBLOCK`, and `lease/nonblock_wasm.go` cites
    the source lines showing that what each offers instead acts *after* the
    open. The `go vet` lanes added for those ports hold the *compile* on them,
    not that claim; what holds the claim is a citation a reader can open,
    because a platform claim no step can contradict is how this one shipped
    green in the first place.
  - ⛔ **The same shape a second time, at the commit that corrects the first.**
    A review of the fix above found `lease/fifo_unix_test.go` naming `aix` in a
    list its own comment called "the platforms whose syscall package HAS
    `Mkfifo`" — and `syscall` has none there, so `GOOS=aix go vet ./lease/` was
    red at the very commit whose purpose is to end unverified platform claims.
    `go build` stays green on it (the file is a test), which is why only a vet
    lane sees it. A third lane, `vet for aix on ppc64`, was added with the two
    wasm ones; that makes **three** lanes in this release, all three a
    hand-picked list, which is the defect the two occurrences share. The
    port-coverage question — which of the ports the toolchain knows no lane
    declares — belongs to a tool (`buildscan`, design with
    `go-fleettools/fleettools`), not to a list in `ci.yml`; until it lands, a
    port that breaks gets named there the day it breaks.

- **Two guards are held by an assertion now, not by a crash.** `mutsweep`
  reported them *caught* — by a **panic**. `os.CreateTemp` returns a nil file
  together with its error and a failing `os.Stat` has no `FileInfo` to return,
  so deleting either guard crashed the code below it and the suite went red
  without a single test saying what the guard was for. A panic red is luck:
  the next change that adds a check between the guard and the crash turns the
  mutant into a silent survivor. `os.CreateTemp` sits behind a seam, the stat
  stub hands back a valid-looking `FileInfo` *alongside* its error, and the
  tests now fail on a wrong **value** — a lease published although its staging
  file was never obtained, a file judged regular on a stat that failed.
  - The seam and the test were not enough, and the sweep said so: the staging
    guard stayed *caught by PANIC*. A test that hands `stageTemp` a usable file
    cannot stop another test that provokes a **real** `os.CreateTemp` failure
    from sending a nil file into the lines below — and `Write` and `Close` are
    nil-safe on `*os.File` while **`Name` is not**, so the error path died at
    `f.Name()` and killed the whole binary before any assertion was read. "No
    file at all" is now answered on its own line, above the refusal, and a file
    obtained together with an error is closed and *named* so the caller's
    `defer os.Remove` can reach it. Both guards are caught by an assertion:
    `2 caught, 0 caught by PANIC`.
- **The sweep that justified the `Normalize` fix is asserted, not quoted.**
  2,000,000 generated inputs against the pre-fix step diverged 20,425 times in
  exactly five classes, and in every one of them the new result is empty: the
  change only *merges* degenerate keys — strings that are nothing but schemes —
  and no live `owner/repo`, URL or SSH remote moves. The five classes and the
  one way the merge could have been dangerous (an empty key enclosing every
  resource, which `covers` does not do) are tests. A divergence nobody wrote
  down is one the next change gets to reintroduce.
- **A time budget has to be generous on the side where slowness gives the wrong
  answer.** Four tests in `lease` went red on a machine under load — `want
  removed=true`, three of them, three runs in a row — and the cause was one
  budget serving two opposite expectations. `shortLocks` sets `lockWait` to
  30 ms, which is right for a case that must TIME OUT: a lock that is really
  held is held for as long as its holder lives, so a tight budget there costs
  time and can never cost a verdict. The same tables also hold cases that must
  ACQUIRE — a stale lock removed, a fallback taken — and for those 30 ms is an
  assertion about the machine, not about the code. `waitFor(acquires bool)`
  takes the budget from what the attempt is expected to do, 30 s on the
  acquiring side; the generous side is free, because a successful acquire never
  reaches the budget, so it is only ever paid by a genuine regression. Measured:
  `go test -count=3 ./lease` fails three ways at a 1-minute load of 18 before,
  and passes with zero failures at a load of 22 after.

## v0.20.0 - 2026-12-13

- Dependencies updated (#50, #63, #65): in `go.mod`, the Go directive goes from
  1.27.4 to 1.27.5, agentscope to v0.27.0, gitsafe to v0.92.0, `x/mod` to
  v0.44.0 and `x/sys` to v0.51.0; in `.github/workflows/ci.yml`, three lines, all
  of them `go-fleettools/fleettools` — covblocks v0.157.0 to v0.226.0 and
  vulngate v0.156.0 to v0.226.0 in both of the steps that install it — both of
  them in the `test` job, which is the only job that installs either tool. The Go
  directive has no second place to match: the workflow reads
  `go-version-file: go.mod`, so `go.mod` is the only pin there is. No code
  change.

## v0.19.0 - 2026-11-29

- `lease.Store.ReadLines` returns the lines together with the directory read
  error and a count of queue files that exist but are torn, invalid or over
  64 KiB, so a caller that reports (`go-agentsync/agentscope#40`) no longer
  reads an unreadable queue as an empty one. `Lines()` is a wrapper and keeps its
  signature. The claim path keeps its fail-open behaviour on purpose: a torn
  queue must not wedge a resource. (#61)

## v0.18.0 - 2026-11-29

- **An organisation waiter can no longer be starved.** A `claim --wait` for the
  organisation `o` that has waited longer than 2 minutes (`OrgWaitGrace`) now
  makes new claims on any repository of `o` refuse with `QUEUED`, naming it;
  existing leases are untouched and drain or expire. The block ends when the
  waiter's place lapses and in any case 45 minutes after the grace
  (`OrgWaitCap`), after which the wait is best effort again. (#55, #60)

## v0.17.0 - 2026-11-29

- **Hand-over hints and renewal warnings.** A refused `claim`, or a `claim
  --wait` still in line after 5 minutes (`AGENTSYNC_HINT_AFTER`, printed once),
  ends with the holder's `SendMessage` name; an unresolvable name prints as
  `(unresolved)` and is never guessed. `claims` prints a `WARNING` under a lease
  whose holder has renewed more than K times in a row (`--renewals K`, default
  3) while another session waits; the count is stored in the lease. Nothing is
  revoked. Resolving that holder name is what brings this module its fourth
  module requirement, and its second dependency outside `golang.org/x`:
  `github.com/go-agentsync/agentscope` v0.17.0 (`git show v0.16.0:go.mod`
  already required `gitsafe`, `x/mod` and `x/sys`). The same release that adds
  the hint adds the module it reads the name from. (#59)

## v0.16.0 - 2026-11-28

- **The per-lease file lock is an OS advisory lock** (`flock`; `LockFileEx` on
  Windows) instead of a `.lock` file removed once it is old: it is released when
  a session dies, even by `kill -9`. v0.15.x sessions do not take that lock,
  so the old race remains until every session runs v0.16.0 or later (README,
  "The file lock"). Taking the lock through `flock` is also what adds
  `golang.org/x/sys` v0.50.0 to `go.mod`: an advisory lock is a syscall, not a
  file. (#58)
- The same change carries this release's whole CI and fuzzing surface, which is
  larger than the entry above suggests: a fuzz target `FuzzParseToken` over the
  lease parser with ten committed seeds in `lease/testdata/fuzz/`, and three new
  workflow lanes — `fuzz FuzzParseToken`, `vet for solaris`, and `govulncheck,
  GOOS=windows, judged by vulngate` (pinned at `vulngate@v0.156.0`). A lock
  taken through `x/sys` is a per-platform code path, so the lanes and the target
  are part of the lock, not housekeeping beside it. (#58)

## v0.15.1 - 2026-11-28

- A clone-directory lease (`o-r`) blocks the bare name (`r`), and the reverse,
  including in the waiting line: a suffix test by whole segment, the dashed name
  is never split. A worktree topic equal to a bare name is refused on purpose.
  (#57)

## v0.15.0 - 2026-11-28

- **`claim --wait` is first come, first served.** A refused wait takes a place
  in line (`locks/<resource>.queue`); when the lease lapses, is released or goes
  idle only the session that has waited longest may take it, and anyone else is
  refused with `QUEUED` and the names ahead. `claims` prints `in line:` under
  each lease and a `free` row for a line on a resource nobody holds. (#42, #53)

## v0.14.1 - 2026-11-27

- **A subagent's activity keeps its session alive.** `claim -wait` dropped a
  subagent's wait once the parent transcript had been quiet for the grace
  period, because the subagent writes to `<session>/subagents/agent-*.jsonl`,
  which `sessionGone` never read. The newest mtime of the main transcript and
  the subagent transcripts (at most 1000 stats) now counts. (#52)

## v0.14.0 - 2026-11-27

- **The clone directory is the same repository** (#23, #51). `go-gitsafe/gitsafe` and
  `go-gitsafe-gitsafe` were two leases, and on 2026-11-22 they were held *at the
  same time, by two different sessions*, each believing it had coordinated — a
  third reading `claims` saw two unrelated rows, and a subagent waiting for one
  of them was queued behind the key that was not in use. `bareNames` could not
  see this pair: the dash form has no slash, so its last segment is the whole
  string, which is why the collision outlived the fix that predicate was written
  for. ⛔ The comparison is an **exact equality against a lease that already
  exists** (`owner + "-" + repo`), never a split of the dashed name —
  `go-tex-engine` reads as either `go-tex/engine` or `go/tex-engine`, and
  splitting it would invent an owner. A worktree topic
  (`go-gitsafe-gitsafe-githooks`), a deeper path and an unrelated repository
  carrying a dash are all left alone, each with a test. `Covering` learned the
  same spelling, so a session that claimed the clone directory is recognised as
  the holder when it publishes.
- **A refusal names the spelling the holder used** when it differs from the one
  asked for. `held by 6899659a` is not an address: the row in `claims` is under
  the holder's own words, and a session that cannot find it concludes the lease
  is stale. This is the half that cost a subagent its wait, not the collision
  itself.
- **A publish releases the lease under whichever spelling it was taken.** Found
  by an adversarial review of the branch above, and it was that branch's own
  doing: the publish gate carried a *second copy* of the spelling rule, matching
  the qualified and bare names only. So a session claiming `go-gitsafe-gitsafe`
  had its claim refused to everyone else — the new rule working — and then kept
  the lease through every merge it was taken for, until it went idle. The rule
  now lives once, as `lease.SameRepository`, and the gate asks it. ⛔ The lesson
  is not the dash form: it is that making two names equal in one place and not
  the other is worse than leaving them unequal everywhere, because the half that
  grants and the half that releases disagree about what is held.
- **The spelling line speaks for the names `Normalize` unifies.** It was first
  guarded by a *normalised* comparison, so it fell silent for exactly the pairs
  normalisation makes equal — a holder on `github.com/go-gitsafe/gitsafe`,
  `go-gitsafe/gitsafe.git`, `git@github.com:go-gitsafe/gitsafe` or a different
  case, against a plain `go-gitsafe/gitsafe`. Those are the rows a refused
  session is *least* able to recognise, because `claims` prints the resource as
  the holder wrote it. The comparison is raw now: the question is whether the
  reader will recognise the row, and that is about the text.
- Not closed by this: a bare name whose owner is unknown to the store still
  stands as its own resource, because a name without a slash is a legitimate
  worktree topic here and nothing in it says who the owner is. That half
  landed separately in #57, released in **v0.15.1** — the third release after
  this one (v0.14.1, v0.15.0, v0.15.1), so a reader of this entry alone does not
  have that half. #23 was closed on 2026-11-29, 1 day 20 h after this tag and
  almost seventeen hours after #57 merged, by hand rather than by a commit: the
  close event carries no commit, and 392a143 appears on the issue only as a
  reference. So the work is #57's, not this release's — but nothing automatic
  recorded that, which is why the dates and the issue state disagree about who
  finished it.

## v0.13.1 - 2026-11-23

- ⛔ **v0.13.0 could not be installed, and nothing here could have noticed.**
  The seed `lease/testdata/fuzz/FuzzNormalizePath/nul`, named after the input it
  holds, is a path the Go module zip format refuses: `nul` is a reserved Windows
  device name. So `go install …/cmd/agentsync@v0.13.0` fails in every clone while
  **every CI lane stays green**, because all of them build from a *checkout* —
  and a working tree has no such rule. Nothing between the commit and the release
  ever packed the module; the first thing that did was a session installing the
  tag. The seed is renamed `nul-byte` (its bytes are untouched, so it is still
  replayed), and `internal/modzip` now packs the whole tree through
  `golang.org/x/mod/zip` — the same package the module proxy uses, so the check
  cannot drift from the rule — with a control that rebuilds the rejected tree in
  a `t.TempDir()` and requires the refusal. It runs in the ordinary `go test
  ./...` lane, so no new CI job and no release step can skip it. ⛔⛔ And the
  worse half: the same install written `@latest` **exited 0** and left v0.12.1 in
  place, because the proxy had not indexed the tag yet — only `go version -m` on
  the binary showed that nothing had been installed. Pin the version when
  verifying a release; `@latest` answers about the proxy, not about the tag.
- The new check arrived with the defect it was written to prevent elsewhere:
  `mutsweep` forced `parent == abs` false in `modzip.Root` and the mutation
  **HUNG**, because that one comparison was the walk's only exit — the same
  shape as `lease.Normalize` two entries above, written the same day. The walk
  is bounded by one pass per character of the path, taken **once**, and the two
  answers no input can produce (`filepath.Abs` failing, a `filepath.Dir` that
  never shortens) are reached through vars a test replaces, as `normalizeStep`
  and `statFile` already are. So `internal/modzip` joins the coverage gate's
  `-coverpkg` rather than being excused from it: 1085 blocks, 0 uncovered
  (1073 before this branch).
- The headings below were corrected. v0.12.1 (`ab842395`) and v0.13.0
  (`a545862a`) had both been cut while their entries sat under "Unreleased", and
  the rebase that carried the fuzz work onto the released main left its three
  entries *inside* the v0.12.0 section — so the file attributed them to a tag
  published before they were written. Each tag now owns its own entries, checkable
  against `git rev-list -n1 <tag>`.

## v0.13.0 - 2026-11-22

⛔ **This tag cannot be installed.** `go install
github.com/go-agentsync/agentsync/cmd/agentsync@v0.13.0` fails with `create zip:
malformed file path "lease/testdata/fuzz/FuzzNormalizePath/nul": "nul"
disallowed as path element component on Windows`. The seed file below is named
after the input it holds, a NUL byte, and `nul` is a reserved device name that
the module zip format refuses. Use **v0.13.1**, which carries the same changes
under a renamed seed plus the check that would have caught this. The tag is left
where it is: a tag is never moved or reused.

- **Fuzz targets and a committed seed corpus for every parser of input this
  program does not write.** Nine targets (`FuzzParseLease`, `FuzzParseTells`,
  `FuzzParseTakes`, `FuzzNormalizePath`, `FuzzParseRecords`, `FuzzGateHook`,
  `FuzzGateHookPayload`, `FuzzGatePost`, `FuzzGatePostPayload`), seeds under
  `testdata/fuzz/<Target>/` in the layout `go-agentsync/agentscope` uses, and a
  `fuzz` CI lane of 20 s per target. The gate targets assert what the gate is
  for (a publish into an unheld repository is denied; only a finishing command
  releases a lease), not that it survives. `FuzzGatePost` asserts the strict
  property — no release without evidence of success — unconditionally. It was
  written behind a `postsuccess` build tag because it was red on five seeds (a
  refused `403`, a non-zero exit, an interrupted run, an empty result, a null
  result), each of which released a lease; the tag is gone now that v0.12.0
  carries the `notSucceeded` fix those seeds measured, so the five are a
  permanent assertion rather than a record of a defect.
- **`Normalize` is a fixed point.** `FuzzNormalizePath` found, on its first run,
  that `githuB.Com/ 0` normalizes to `" 0"` — a leading space, quoted because a
  code span swallows one — and a second pass to `"0"`: the gate
  normalizes a repository and the store normalizes it again, so one name could
  reach two keys. It now repeats until the key stops moving — and the repetition
  is **bounded**, which the fixed-point change was not. `mutsweep` negated the
  loop's `next == s` and the mutation HUNG instead of failing a test: the only
  thing between `Normalize` and an endless loop was that comparison plus a
  comment arguing about a different function. Both gates run on every Bash
  command this machine issues and normalize names read from other sessions'
  lease files, so a step that ever grew or cycled a string would hang the
  command rather than mis-key a lease. The limit is `len(s)+1` passes, taken
  **once**: written `i <= len(s)` it is re-measured every pass and a growing
  step outruns it — measured, still looping after 226,430 passes. Two tests hold
  it: a divergent step must return, and a name that settles must cost exactly two
  passes (the mutant returns the same string, so only the work tells them apart).
- **An empty `tool_response` released a lease**, and the corpus above is how it
  was found. `notSucceeded` (v0.12.0) fails closed on a refused `403`, a non-zero
  exit, an interruption, a missing response and a null one — five of the six
  shapes `FuzzGatePost` seeds — but `"tool_response":{}` still read as a success.
  The v0.12.0 entry recorded that as accepted ("a failure delivered as a
  success-shaped object with none of those fields still releases"); it is a
  defect, because an object with no fields is the same absence as no object, and
  every completed Bash call carries at least one of `stdout`, `stderr`,
  `interrupted` or `isImage`. The check counts fields rather than requiring
  `stdout` by name, so a harness that renames one keeps releasing leases instead
  of holding every one of them forever.

## v0.12.1 - 2026-11-22

- Dependencies taken to the versions that exist: `gitsafe v0.58.1 → v0.59.0`
  (released 2026-11-22 15:01) and the CI lane's `vulngate v0.152.0 → v0.156.0`
  (16:01). #24 had just brought them to v0.58.1 and v0.152.0 after sitting
  open for 17 days, and both were already behind on the day it merged — in the
  repository whose own job is judging, reading `gitsafe` to do it. ⛔ Measured,
  not assumed: the two `vulngate` binaries are **not** byte-identical, so unlike
  the 2026-10-18 bump recorded in `ci.yml` this one can change what the scan
  reports, and the comment there now says so. `v0.157.0` was published while
  this branch was open and is deliberately **not** taken: the claim here is a
  measurement of v0.152.0 against v0.156.0, and extending it by analogy to a
  version nobody hashed is the mistake this entry exists to record.

## v0.12.0 - 2026-11-22

- **Every block of `cmd/agentsync` and `lease` is entered by a test, and CI
  refuses a change that leaves one out** (#43, #47). Measured before: 80.1% of the
  command's statements, 84.6% of both packages, 174 blocks no test entered.
  After: 0. The gate counts blocks (`covblocks --max 0`), not a percentage,
  because `go tool cover -func` rounds and a gate written against it passes at
  99.95%.
- **A bad flag is an exit status the tests can reach.** Every command parsed its
  flags with `flag.ExitOnError`, which calls `os.Exit` inside the command, so no
  test could ever see it. `newFlags`/`parseFlags` return an `exitError` instead
  (2 for a bad flag, 0 for `-h`: what `ExitOnError` did) and `run()` turns it
  into the status, leaving `main()` one line. No behaviour changes.
- `gate --hook` refuses `agentsync claim --wait` when the Bash call has
  `run_in_background: true`: the wait outlives its turn and the lease is held by
  nobody (lesson recurred 2026-11-22).
- `gate --post` releases only when the payload shows a zero exit (fail closed):
  PostToolUseFailure, `error`, `is_error`, a missing or string `tool_response`,
  `interrupted`, a command run with `run_in_background` (its status is not
  known when it detaches) and a non-zero `exit_code`/`exitCode` release nothing. The
  payload documents no exit status, so a failure delivered as a success-shaped
  object with none of those fields still releases.
- **A test can no longer reach the shared claims directory.** `root()` panics
  under `go test` when `AGENTSYNC_DIR` is unset, instead of returning the path
  where every live session's leases are. It found two writers on its first run:
  the fold tests, which sandboxed the memory index and then took real leases
  through `withIndexLease`, and — in the shared store itself — `o/r` held by
  `11111111`, a test's fixture owner, written by a clone older than 2db6442.
  `go build` keeps the default path; the binary grows 16,848 bytes (+0.34%).
- **`.`, `..` and a path are no longer claimed as resources.** `claim .` took a
  lease on the literal string `.`, which every session's working directory maps
  onto: one global lock that two sessions in unrelated checkouts both hold while
  believing they have coordinated, and that tells a third nothing. Measured
  2026-11-22, both live the same day: `.` held until 20:02, and `..` written at
  14:54. Dropped and named like the other non-resources, so the repository
  beside the mistake is still claimed, and the reason says to name the
  repository as `git remote -v` spells it. A name without a slash stays valid —
  worktree topics are claimed that way here.
- `tell` refuses a resource that is a **session id** — `short()`'s eight hex
  characters, or a raw UUID — because a message left on one opens a queue nobody
  will ever claim. The refusal names what that session holds, so the message has
  somewhere to go. Measured 2026-11-22: twice in one hour, by one session, and
  both times the output said in full "NOBODY holds it right now". A true line is
  not a gate. A resource the store has already seen is never refused, so a
  repository whose name happens to be hex keeps working.
- `gate --hook`'s tracker notice told every session to run the command the point
  above now refuses: its `agentsync tell` argument was `short(l.Owner)`, a
  **session id**, where `tell` takes a resource. It names the repository now.
  This is the cause, not a second symptom — the session that lost two handovers
  was doing exactly what the notice said. A test takes the command out of the
  notice and hands it to `tell`, so the two sides cannot drift apart again.
- Dependencies taken to `gitsafe v0.58.1` (`go.mod`) and the CI lane's
  `vulngate v0.152.0` (`89a37a2`, #24, open 17 days). This is the bump v0.12.1
  below corrects the same day: the versions were already behind when it merged.
  It is recorded here rather than only there, because `v0.11.1..v0.12.0` holds
  it and a reader deciding what v0.12.0 changed must not have to read the next
  section to find out that it moved the judge.

## v0.11.1 - 2026-11-22

- `gate --hook` no longer refuses a command that publishes nothing: `-h`,
  `--help`, a leading `help`, `--version` and `--dry-run` need no claim at all.
  Measured 2026-11-22, `ghrelease --help` was refused in a clone of a repository
  nobody held — and reading a program's flags is what one does before deciding
  whether to claim anything. (#30, #39)
- The predicate both gates now share is stricter than the one `gate --post`
  shipped with, because calling it from the pre-tool gate removed its safe
  direction: a bare `help` counts only as the first argument (`--title help` is a
  value), and `--dry-run=false` is a publish rather than a dry run. An
  unparseable value counts as publishing.
- `gate --post` no longer releases a lease for an invocation that cannot have
  published anything: `-h`, `--help`, `help` and `--version` join `--dry-run`.
  Measured 2026-11-22, a plain `ghrelease -h` released a lease on a repository
  whose work was unfinished; help exits 0 and writes no release, so the exit
  status could never have told them apart. (#38)
- The claim that Claude Code runs PostToolUse only for a command that succeeded
  is removed from the code comment and the README, because it is false: a `Bash`
  call running a program that exits non-zero is a tool call that worked. A
  `ghmerge` refused with a 403 released the lease on a merge that never happened.
- Three editor scratch files are untracked and the next one is refused by a test
  (`.gitignore`, `cmd/agentsync/repohygiene_test.go`, `1fbf447`, #37). One of
  them, `lease/.idle.go.atomicwrite-526108506`, was a **219-line stale copy of
  `lease/idle.go`** that v0.11.0 shipped — a reader of that tag's tree finds two
  spellings of the same file and nothing saying which one builds.

## v0.11.0 - 2026-11-22

- A succeeded `ghmerge`/`ghrelease` releases the holder's lease on that repository
  (`agentsync gate --post`, a PostToolUse hook), unless it was claimed with
  `--keep-lease "<why>"`; the reason is stored and shown in `claims`. (#33, #34)
- A lease idle for 15 minutes (`AGENTSYNC_IDLE`, `0` disables) may be taken by
  another session; `claims` shows `idle N`, the take is logged in `takes.log` and
  the previous holder is left a message. A gated command the holder is allowed to
  run counts as activity. (#33, #34)
- `claim --wait` is dropped when its session's transcript has been silent for
  12 minutes (`AGENTSYNC_WAIT_GRACE`). (#33, #34)
- Take, renew, touch and release of one lease are serialised by a per-lease lock,
  so a holder renewing cannot lose its lease to a taker reading the old one.

## v0.10.0 - 2026-11-18

- `gate --hook` no longer demands a lease for a tracker write: `ghissue --new`,
  a comment, `--close` and `--reopen` touch no code of the holder, so they are
  allowed with or without a claim, and when another session holds one the gate
  prints a one-line notice naming the holder. Everything else stays refused
  (`gitpush`, `ghmerge`, `ghrelease`, `ghpr`, `ghrun`, `ghrel`, `ghissue --edit`
  or `--delete`, any flag it does not know: fail closed). (#32)

## v0.9.0 - 2026-11-14

- `mem-add` refuses (exit 2) an index line that does not link `<memory-name>.md`,
  before writing anything. `<memory-name>` may carry `.md`. (#27, #31)
- `mem-add <memory-name>` alone builds the line from the memory's frontmatter
  (`name`, `description`); a missing file or description is refused (exit 2).
- `mem-verify` no longer answers `ok` for text that names a memory without
  linking it: reachability is the `orphans` walk. A legacy record whose line has
  no link is reported `MISSING` and not re-inserted. (#27, #31)
- All three bullets above are one change: `v0.8.0..v0.9.0` holds a single commit,
  `d048e86` (#31), which closed issue #27. The entry cited only the issue, and
  both halves are cited together here because a reader who follows `(#27)` alone
  reaches a statement of intent with no diff under it. ⛔ There was no convention
  in this file to appeal to. Six other sections cite an issue (#23, #30, #33,
  #42, #43, #55 — each one `/issues/N`, read back through the API); two of them
  (#42, #55) already stood beside the pull request that carried it, four did not,
  and the same release that writes this sentence puts the missing half in: #23 →
  #51, #30 → #39, #33 → #34, #43 → #47 (each one `/pull/N`, read the same way).
  Where both numbers are known, both are cited.

## v0.8.0 - 2026-11-12

- **`agentsync gate --hook`, the PreToolUse hook that makes a claim more than
  advice.** For `gitpush`, `ghmerge`, `ghrelease`, `ghpr`, `ghissue`, `ghrun`
  and `ghrel` it resolves the target repository and denies the command when
  another session holds the claim (naming holder and expiry) or when nobody
  does; it allows when this session holds it, an organisation claim counting,
  and allows whenever it cannot read its input. `lease.Store.Covering` lists the
  leases about a repository. (#28)
- With that hook, `go.mod` gains a `require` block for the first time:
  `github.com/go-gitsafe/gitsafe` v0.49.0, this module's first external
  dependency of any kind. Until v0.7.0 the file held nothing but the module path
  and the `go` directive, so this is the release where a `govulncheck` finding
  can first be about code that is not the standard library. (#28)
- The Go toolchain is raised to 1.27.4, the release carrying the fix for
  GO-2026-6859. (#29)

## v0.7.0 - 2026-11-07

- `tell` refuses a bare flag where the message goes (`tell o/r -f note.txt`
  used to store the literal text and exit 0, losing the handover), accepts
  `tell -f file <resource>` to read the message from a file, and its
  confirmation echoes one truncated line of what was stored. A message that
  merely begins with a dash followed by a space is still a message. (#25)
- CI only: the `vulngate` pin is bumped twice, from v0.31.0 to v0.46.0 (#18) and
  from v0.46.0 to v0.72.0 (#21) — two steps, which the tag-to-tag diff shows as
  one. No change to the program.

## v0.6.0 - 2026-10-25

- `claim --wait <duration> [--every <interval>]` keeps asking until the
  holder's lease lapses, saying who holds it once and returning the holder's
  refusal unchanged at the deadline. It takes one resource, and `--every 0` is
  refused. (#19)
- The Go toolchain is raised to 1.27.3, the one the security gate judges. (#20)
- CI only: the `vulngate` pin is bumped from v0.20.1 to v0.31.0 (#17). No change
  to the program.

## v0.5.3 - 2026-10-18

- CI only: the `vulngate` pin is bumped (#16) and a workflow comment shaped
  around a tool's limitation is corrected (#15). No change to the program.

## v0.5.2 - 2026-10-18

- CI only: a lane compiles the platform this program actually runs on (#14). No
  change to the program.

## v0.5.1 - 2026-10-18

- CI: a vulnerability scan joins the lanes, and the Go directive is raised from
  1.27.1 to 1.27.2, the release carrying the fixes for nine standard-library
  advisories. No change to the program's behaviour. (#13)

## v0.5.0 - 2026-10-17

- `claim` and `messages` read a flag placed after the resource, where their own
  hint tells the user to put it. (#12)

## v0.4.0 - 2026-10-11

- `tell`, `messages` and `forget`: a refused session can leave a message for the
  holder of a resource, which the holder reads when it next asks. (#11)

## v0.3.0 - 2026-10-09

- `claims` answers what is taken right now and says what was left out
  (expired leases are history, shown by `--all`). (#10)

## v0.2.0 - 2026-10-07

- The memory index a command writes to follows the session, not the working
  directory. (#9)
- CI only: the workflow says which Go toolchain ran, so a measurement can be
  attributed (#7), and a new lane catches a workflow error nothing else can
  (#8).

## v0.1.0 - 2026-10-05

- First tagged release. `claim`, `release` and `claims` lease a resource with a
  time to live; one key per resource, whatever name it was given, and a lease
  file is never half written. `mem-add`, `mem-verify`, `orphans` and `mem-fold`
  keep the memory index from losing or hiding entries.
- The Go floor is 1.27.1. (#5, #6)
