# agentsync — coordinating the sessions that share this machine

On 2026-08-30, `ListAgents` reported **21 peer Claude sessions** working this
project at the same time. Nothing told any of them about the others, and two
failures followed. Both were silent, which is what makes them worth a tool.

**The index lost entries.** `MEMORY.md` is read-modify-written by every session:
read the whole file, insert a line, write it all back. Nothing is locked and
nobody is told. Three times in one evening the same two of my five entries
vanished — always the same two, because they sat between two lines that some
other writer re-emitted from a stale copy. Nothing broke. The memory files
stayed on disk, no link dangled, the file stayed valid Markdown. The entries
simply became unreachable, which is indistinguishable from never having written
them.

**A campaign was interrupted.** A `build.yml` run on `go-pkgx/packages` was
underway when this session dispatched two more onto the same repository, having
found it while sweeping for red branches. It ended well only because the peer
happened to message and ask.

## What it does

    agentsync claim [--ttl 45m] [--note "..."] [--keep-lease "<why>"] [--wait 30m [--every 15s]] <resource>...
    agentsync release <resource>...
    agentsync claims [--all] [--renewals K]
    agentsync tell [-f file] <resource> <what the holder needs to know>
    agentsync tell <resource> -- <text that begins with a dash>
    agentsync messages [--max-age 24h] <resource>
    agentsync forget <resource>
    agentsync mem-add [--section "## Heading"] <memory-name> [<index-line>]
    agentsync mem-verify [--repair=false]
    agentsync orphans
    agentsync mem-fold [--section H] [--hub NAME] [--dry-run]
    agentsync gate --hook          # PreToolUse payload on stdin
    agentsync gate --post          # PostToolUse payload on stdin: release after a merge/release
    agentsync gate <owner/repo>...
    agentsync whoami

`gate` is what makes the claim more than advice. As a Claude Code PreToolUse
hook it reads the Bash command and, for `gitpush`, `ghmerge`, `ghrelease`,
`ghpr`, `ghissue`, `ghrun` and `ghrel`, resolves the target repository (an
`owner/repo` or GitHub URL argument, else the remote of the working directory or
of `-C`) and **denies** it when another session holds the claim (naming the
holder and expiry) or when nobody does ("claim it first" — an expired claim is
no claim). It allows when this session holds it, an organisation claim covering
the repository counting. The session is `AGENTSYNC_OWNER`, else the payload's
`session_id`, else `CLAUDE_CODE_SESSION_ID` — the identity `claim` writes under.
A refusal is not a verdict: an unreadable payload (one over 16 MiB is unread),
claims directory or remote,
an unknown session, or `ghrelease backfill` all allow, and say so on stderr.
A gated program counts where it is the COMMAND (first word after assignments and
wrappers such as `sudo`, `timeout`, `xargs`, `nice`, `env`), or inside `bash -c`,
`eval`, `$(…)` and backticks, also within double quotes; `go test ./cmd/ghmerge`
and `cat ~/.local/bin/gitpush` name one without running it and are left alone. It
guards against mistakes, not adversaries: `'ghmerge'`, `ghm\erge` and `$x` are
deliberately not read.
The lease protects the holder's CODE (branch, pull request, merge, release), so
only code writes need it. A TRACKER write -- `ghissue` with `--new`, a comment,
`--close` or `--reopen` (plus `--dry-run` and the flags that carry text) -- is
allowed with or without a claim; when another session holds one the gate prints a
one-line notice naming the holder, so they can be told. Anything it cannot classify
(`ghissue --edit`, `--delete`, `--comment`, an unknown flag, every other program)
stays refused: fail closed.
A command that publishes NOTHING needs no claim either: `-h`, `--help`, a leading
`help`, `--version` and `--dry-run`. Measured 2026-11-22, `ghrelease --help` was
refused in a clone of a repository nobody held, which is how one reads the flags
of the very command one is about to claim for (#30). A bare `help` counts only as
the first argument, since `--title help` is a value, and `--dry-run=false` is a
publish; an unparseable value counts as publishing.
It was written after go-scikit pushed and merged `go-numerics/optimize#62` on a
claim that had lapsed and been taken by another session.

    {"hooks": {"PreToolUse": [{"matcher": "Bash",
      "hooks": [{"type": "command", "command": "agentsync gate --hook"}]}]}}

## A lease nobody is using is not a lease (v0.11.0)

A claim blocks everyone else for its whole 45 minutes, and the holder pays
nothing for that, so a note saying "release when done" failed six times
(#33): the lease kept after the work, held while only waiting on CI, load or a
quota, and a background `claim --wait` that outlived the run that asked for it.
Each is now a tool's job:

- **A `ghmerge` or `ghrelease` releases the holder's lease** on that
  repository (not `gitpush` or `ghpr`: the merge still follows). It is the
  PostToolUse hook:

      {"hooks": {"PostToolUse": [{"matcher": "Bash",
        "hooks": [{"type": "command", "command": "agentsync gate --post"}]}]}}

  A holder that needs the lease across the merge says why when it claims:
  `agentsync claim --keep-lease "ghrelease follows the merge" o/r`. The reason is
  stored, shown in `claims`, and printed when the merge leaves the lease alone.
  Only the exact repository's lease is released, never an organisation claim.

  An invocation that cannot have published anything is skipped whatever its exit
  status: `--dry-run`, and `-h`, `--help`, `help` or `--version`. Measured
  2026-11-22, a plain `ghrelease -h` released a lease, because help exits 0 and
  writes no release, so no reading of the status could have told them apart.
  It is the same predicate the pre-tool gate uses, and sharing it is what made it
  strict: here, answering "publishes nothing" too often only keeps a lease that
  could have been released, while there the same answer would let a publish run
  with no lease at all.

  ⛔ **It releases only when the payload shows a command that ran to a zero
  exit, and fails closed.** Measured 2026-11-22, a `ghmerge` refused with a 403
  for an exhausted API budget exited 1 and the lease was released anyway, on a
  merge that never happened. Nothing is released when the event is
  `PostToolUseFailure`, when `error` or `is_error` is set, when `tool_response`
  is missing, is a string, or is an object with **no fields at all**, when the
  command was `interrupted`, or when an `exit_code`/`exitCode` field is present
  and not 0. It decides from fields, never from the output text.

  The empty object was the one shape left releasing after the above, and it was
  written down here as an accepted limit before `FuzzGatePost`'s
  `ghmerge-empty-response` seed showed it releasing a lease: `{}` carries
  exactly what no `tool_response` carries, which the same check already refuses.
  What is counted is the number of fields, not the presence of `stdout` by name,
  so a Claude Code that renames a field degrades to the old behaviour — a lease
  kept by mistake, idle-takeable after 15 minutes — rather than holding every
  lease on the machine forever. Remaining limit, unchanged: a failed command
  delivered as a populated success-shaped object with none of the fields above
  still cannot be told from a success, and this errs toward keeping.
- **`claim --wait` in the background is refused** by `gate --hook`
  (`run_in_background: true`). A lease is granted to whoever is waiting, and a
  background task outlives the turn that started it, so the lease sat held by
  nobody while the queue waited. Wait in the foreground, in the turn that uses
  the lease: `agentsync claim --wait 9m <repo> && <the work> && agentsync release <repo>`.
- **A lease idle for 15 minutes may be taken.** Idle means no claim, renewal or
  publish by the holder (an allowed gated command counts). The default is 15
  minutes because a CI run, a quota reset or a load wait costs the queue far more
  than that, while a holder doing real work publishes or renews well inside it;
  `AGENTSYNC_IDLE=30m` changes it and `0` turns it off. `claims` shows
  `idle 17m, takeable`; a `claim` by another session then succeeds, is logged in
  `locks/takes.log`, and leaves the previous holder a message, shown on its next
  `claim`, `release` or refused publish.
- **A `claim --wait` is dropped when its session has gone quiet.** It asks, before
  every attempt, whether the session's transcript was written in the last
  12 minutes (`AGENTSYNC_WAIT_GRACE`; a foreground command cannot outlast ten).
  An unknown session or an unreadable transcript is never dropped.
- **Waiting is first come, first served.** A `claim --wait` that is refused
  takes a place in line (`locks/<resource>.queue`) and keeps it while it
  retries. When the lease lapses, is released or goes idle, only the session
  that has waited longest may take it; anyone else — a later waiter or a plain
  `claim` — is refused with `QUEUED` and the names ahead of it. The line binds
  every spelling the lease does (`o/r`, `o-r`, the bare `r`, the organisation
  `o`), and a holder whose own lease expired or went idle queues like anyone. A
  waiter for another spelling counts only while it could be granted what it
  waits for: one waiting for the organisation `o`, blocked by a lease on `o/b`,
  does not stop anyone taking a free `o/a` — but only for its first 2 minutes
  (`OrgWaitGrace`). Once an organisation waiter has waited longer, new claims
  on any repository of `o` are refused `QUEUED`, naming it, so a busy
  organisation cannot starve it; existing leases are untouched and drain or
  expire, and then it acquires. The block ends when the waiter's place lapses
  (a dead waiter stops blocking) and in any case 45 minutes after the grace
  (`OrgWaitCap`, one lease lifetime), after which the wait is best effort again.
  Winning a lease leaves the line for it under every spelling and for what it
  encloses, never for what encloses it. A place lives three retries (at
  least 3 minutes, at most 10) and never more than 3 minutes past its wait's
  deadline, so running `claim --wait` again right after a deadline keeps it,
  while a waiter that stopped or died blocks a free resource for at most those
  3 minutes. `claims` prints `in line:` under each lease, and a
  `free` row for a line on a resource nobody holds. A torn queue file reads as
  an empty line (as a torn lease reads as free); an unreadable one is an error.
  Before this, the first `Acquire` after a lapse won: on 2026-11-27/28 one
  session with a green pull request lost go-fleettools/fleettools ten times
  running to sessions that arrived later.

`tell` is the answer to a refusal, which until 2026-10-11 was a dead end. A
refusal names the holder and prints their note — which tells the refused session
where not to work and gives it nowhere to reply. That day a session was refused
`go-crdt/collab` by a holder whose note said it was about to measure and fix four
reachable `x/net` advisories; that work had landed two days earlier and was
tagged `v0.77.0`. The refused session knew, and could not say so.

So a message is not chat: it is the one channel a lock protocol is missing, from
whoever was turned away back to whoever is holding. `claim` prints what is
waiting on **both** outcomes, and `release` prints it too, that being the last
moment a session will ever look at the resource.

Four properties, each the answer to something that has already gone wrong here:

- **One appended write per message, never read-modify-write.** That is what
  dropped index lines out of a shared `MEMORY.md` when several sessions edited
  it at once, and this file has the same several writers. Twenty concurrent
  `tell`s all arrive.
- **One spelling.** The message file is the lease's own path with another
  suffix, so `o/r`, `https://github.com/o/r` and `git@github.com:o/r` reach one
  conversation rather than three.
- **Stale is dropped and counted.** Older than `--max-age` (a day by default,
  where leases last 45 minutes) is noise about work that has moved — but
  discarding it silently would make a channel that loses things, which is the
  one property a channel must not have.
- **`tell` says who will read it.** A message on an unheld resource still waits
  for the next claimer, and "told nobody" must not read like "told someone".
- **A session id is not a resource**, and `tell` refuses one: eight hex
  characters, which is what `claims` and every gate refusal print, or a raw
  UUID. Answering a session by its id opened a queue nobody will ever claim.
  ⛔ Measured 2026-11-22, twice in one hour by one session — and both times the
  line above printed in full, "NOBODY holds it right now, so this waits for
  whoever claims it next". It was read past anyway, because the eye was looking
  for the word *told*. **A true line is not a gate; one that cannot be read past
  is.** The refusal names what that session is holding, so the message has
  somewhere to go, and says nothing when it holds nothing rather than inventing
  a destination. A resource the store has already seen is never refused, so a
  repository whose name happens to be hex keeps working.
- **And the gate stopped instructing it.** `gate --hook`'s tracker notice ended
  with `agentsync tell <session id> ...` — the mistake above, printed by this
  program, to every session that touched a claimed repository's tracker. The
  session that lost those two handovers was following the notice. It names the
  repository now, and a test pulls the command out of the notice and hands it to
  `tell`, so the instruction and what the instruction's target accepts cannot
  drift apart. Same defect as the bullet below, in the other direction.
- **The flag works where your hand puts it.** `claim` and `messages` take their
  options before, after or between the resources, because this program *prints*
  `agentsync messages o/r --max-age 0 for all` and that command used to answer
  `usage:` — Go's flag package stops at the first non-flag argument, so
  `--max-age` and `0` were being read as resources. An instruction a tool gives
  has to be one the tool accepts. ⛔ `tell` and `mem-add` deliberately still
  stop at their first positional argument: their last argument is free text,
  and `mem-add thing "- [thing](thing.md): …"` would otherwise fail on a line
  that begins with a dash. The rule is not style — it is whether an argument
  can look like a flag, and only the command knows.

Reading does not consume them: `forget` is separate, because if reading cleared
them two holders in a row would see different halves of one conversation, and a
session that read them and then died would have consumed them for everybody.

`claims` answers one question — what is taken **right now** — so it shows the
leases that are held and says how many expired ones it left out. On this machine
that was 19 live against 527 expired: a session scanning the list to avoid a
collision read 97% history to find the 3% that could stop it. `--all` brings the
history back, and nothing is ever dropped without being counted.

`claim` says out loud what you are working on. A refusal names the holder and
prints their note, because "it is taken" is not actionable and "held by
d53a55df, *packaging campaign, ~1h*" is. It exits non-zero, so
`agentsync claim X && work` is the whole protocol.

**`--wait` is for the resource somebody is five minutes from finishing with.**
Without it the protocol has no patience: a refusal is final, and the session has
to come back and ask by hand. The gap between *their lease lapsed* and *somebody
noticed* is where two sessions pick up the same item — or where the waiting one
decides to act anyway, which is the collision this tool exists to prevent.

    agentsync claim --wait 30m --note "tag v0.8.2 once their work lands" go-embedded-ruby/ruby

It says who holds it and why **once**, not on every retry, with how many
sessions are ahead of it in line, and then one line when it gets in. If the deadline passes it returns the holder's refusal
unchanged, so a session that waited and still did not get in reads exactly what
it would have read at once.

It takes **one** resource. Waiting for several would acquire them as they free
and block on the rest, leaving the session holding part of what it asked for
while still unable to start — the half-held state `claim X && work` exists to
prevent. `--every 0` is refused too: that is a busy loop, not a wait.

⛔ It waits for a lease to **lapse**, not for the holder to finish. A holder who
renews keeps it, and a holder who dies releases it at the TTL rather than never
— which is why leases expire at all. When it lapses it goes to the session
that has waited **longest**, not to whichever asks first.

**A resource has one name, whatever you type.** `github.com/go-ansible/.github`,
`https://github.com/go-ansible/.github.git`, `git@github.com:go-ansible/.github`
and `go-ansible/.github` are one claim. They were four until 2026-09-06, when a
session holding the first and a session claiming the last were both granted it
and neither was told — the collision this tool exists for, reported by the tool
itself as no conflict, because the strings differ.

**Options go before the resources.** Go's flag package stops parsing at the
first non-flag argument, so `agentsync claim repo --note "why"` used to claim
three things: the repository, the literal `--note`, and the sentence. 25 of the
158 leases in the shared directory arrived that way. They are now named and
dropped — the repository beside them is still claimed, so `claim X && work`
still proceeds.

**A claim covers what is inside it.** Claiming `go-ansible` refuses
`go-ansible/docs` to another session, and the other way round: a sweep over the
organisation reaches the repository somebody is working in. The comparison is by
path segment, so `go-tex` does not enclose `go-texinfo`.

**One repository has three spellings, and all three are one lease.** A session
reaches for whichever name is in front of it, so `go-gitsafe/gitsafe`, the bare
`gitsafe`, and the clone directory `go-gitsafe-gitsafe` collide with each other
and with a claim on `go-gitsafe`. ⛔ Measured live on 2026-11-22: the first and
the third were held *at the same time, by two different sessions*, each
believing it had coordinated — and a subagent waiting for one of them was
queued behind a key nobody was using.

The clone-directory form is compared by **exact equality against a lease that
already exists** (`owner + "-" + repo`), never by splitting the dashed name:
`go-tex-engine` could be read as `go-tex/engine` or `go/tex-engine`, and nothing
in the string says which, so splitting it would invent an owner. What this
deliberately does **not** collide with: a worktree topic
(`go-gitsafe-gitsafe-githooks` — two checkouts of one repository are claimed
separately on purpose), a deeper path, and any repository that merely contains
a dash.

The clone directory and the **bare** name (`go-gitsafe-gitsafe` and `gitsafe`)
are one repository too, in both directions and in the waiting line. No
qualified `owner/repo` key exists for that pair — the lease *is* the dashed
spelling — so it is a suffix test by whole segment: the dashed name must end in
`-` + the bare name. The dashed name is still never split. The test over-blocks
on purpose in one case: a worktree topic equal to a bare name
(`go-agentsync-agentsync-fifo` against `fifo`) is refused, because a conflict
only sends a session to read `claims`, while two sessions silently sharing one
repository is the failure this tool exists to prevent. `go-tex` still does not
collide with `go-texinfo`, nor `info` with `go-texinfo`.

A successful publish releases the lease under **whichever spelling it was taken
under**, for the same reason: the session that claimed the clone directory is
the session that merged, and a lease it cannot be relieved of is a lease that
blocks everyone until it goes idle.

A refusal names the spelling the **holder** used when it differs from the one
asked for, because that is the row to look for in `claims`:

    REFUSED  go-gitsafe/gitsafe
             held by 6899659a until 00:34:26
             as "go-gitsafe-gitsafe" -- the same resource under another spelling

`mem-add` takes a lease on the index, inserts once, and **reads the file back**
to confirm the line survived. Trusting the write would reproduce the bug.

`<memory-name>` is the file beside the index, with or without `.md`. The index
line must link it as `[title](<memory-name>.md)`; a line that does not is refused
with exit 2 before the index is touched (a text-only row points at nothing).
With no `<index-line>`, mem-add builds `- [name](x.md): description` from the
memory's frontmatter, and refuses (exit 2) naming the missing file or
`description`.

`mem-verify` re-reads every entry this session registered and puts back the ones
that vanished, in the section they came from. An entry is `ok` only when its line
is in the index AND links a memory that the walk from `MEMORY.md` through hubs
reaches (the rule `orphans` uses); text that merely names a memory is reported
`MISSING`, and is not re-inserted when the recorded line has no link.

`orphans` reports the memories that NOTHING points at. It is the half
`mem-verify` cannot do: that one repairs what this session wrote, and a memory
written by one session and overwritten by a third belongs to nobody. Sixty-four
of six hundred and seventy-nine were unreachable when this was added, holding
real work that could not be found again.

⛔ It follows links TRANSITIVELY, because the fleet deliberately uses hub files
to keep the index small enough to be read at all — a memory linked from a
memory linked from the index is reachable. Counting only what `MEMORY.md`
mentions reported 351 unreachable when the true number was 64, and would have
sent somebody reorganising five times more than was broken.

The remedy it suggests is a hub rather than sixty-four new index lines: the
index is already past the size at which it is read whole, which is how those
memories were lost in the first place.

`mem-fold` moves one section's rows out of the index and into a hub, which
costs **one** index row for hundreds of memories — the index reaches them in two
hops instead of one, and that is reachability, not loss.

⛔ **The warning was never the missing piece.** The harness prints "MEMORY.md is
34.3KB, only part of it was loaded" at the start of every session, and the index
went 18.2 KB → 36.4 KB in the three days after the last compaction anyway. What
was missing is that ACTING on it meant forty minutes of careful hand-editing.
This is that forty minutes:

    $ agentsync mem-fold --dry-run
    would move 134 rows from "## Atterrissage" into defect-lessons-index.md
    index 36417 → 12159 bytes (read limit 24400)

It writes, then **re-reads both files and counts reachability**, and puts them
back if a single memory stopped being reachable. That post-condition earned its
place on its first run: an early `cut()` returned everything before the folded
section and nothing after, so folding an older block deleted every newer one.
Two memories went unreachable, the fold refused, and both files were restored —
after I had written in the comment above it that a correct fold could not trip
it.

It refuses a hub that does not exist, because a hub says what it collects and an
empty one would leave the rows somewhere with no explanation. It refuses a
section of one row, which trades an index row for an index row. And the quote
block a fold leaves behind is not a row, so running it twice is a no-op rather
than a fold of its own pointer.

## The discipline

1. **Claim before you touch a repository** that another session might be inside
   — anything with a running workflow, a campaign, or an open PR you did not
   open. Add a `--note`; the next session reads it instead of guessing.
2. **Set a TTL you can defend.** The default is 45 minutes. A lease that outlives
   its work blocks a resource; a lease that expires under it invites a
   collision. `claim` again to extend — re-claiming your own is not an error.
3. **`agentsync mem-fold` when the startup warning says the index is truncated.**
   It is one command and it is checked; leaving it undone hides a quarter of the
   index from every session, including yours.
4. **`agentsync mem-verify` before you finish.** Not after writing — at the end.
   The same two entries were lost three times here, and each loss happened
   minutes to hours after a successful write.
5. **If a line keeps vanishing, look at its neighbourhood, not the file.** Three
   of five entries survived every overwrite. Only those inside one contested
   two-line block were lost. Moving them a few lines away fixed it for good.

## Which index it writes to

**The session's, not the working directory's.**

A session's project directory is fixed when it starts. Deriving the index from
`os.Getwd` meant that `cd`ing two levels into a checkout named a *different*
project directory — and Claude creates one per directory it has ever been started
in, so that other directory frequently **exists**, with its own `MEMORY.md`.
`mem-add` would then write to a real file nobody reads, and report success: the
silent split this tool was written to prevent.

Observed 2026-10-07: run from `$HOME`, it aimed at
`~/.claude/projects/-Users-david-delavennat/memory/MEMORY.md`. That one did not
exist, so it failed loudly. From a repository subdirectory it would have
succeeded, into the wrong index.

So the lookup follows the **transcript**, which is written at
`<projects>/<slug>/<session id>.jsonl`: the directory holding it *is* this
session's project directory, whatever the working directory is now. No slug
arithmetic, no guess. Two matches are **refused** rather than ranked, because a
session id is unique and picking one would mean writing to an index chosen by
directory ordering.

Outside a Claude session — a person at a shell — there is no transcript to
follow, and the working directory is the best there is. `--index` overrides
everything, and `AGENTSYNC_MEMORY` overrides the lookup.

## What it is not

Advisory. Nothing enforces a lease at the filesystem level: it coordinates
sessions that ask, and cannot stop one that does not. That is precisely why
`mem-verify` repairs rather than trusts, and why a lease expires rather than
waiting for a release that a dead session will never send.

## A lease file is untrusted input

Being advisory has a second consequence, and it is not about honesty: the
claims directory is **written by every session on this machine**, and every
claim and every gate reads all of it. So the cost of what one session writes
there is paid by everybody else's next claim, and no privilege is needed to
write it — only a file in a directory everyone already uses.

Five rules follow. Each bound is read-side, because checking on the way in
proves nothing about a file that was never written through this tool:

- **The read must be able to return at all.** Before any bound can apply, the
  file has to open, and `os.OpenFile` on a named pipe with no writer blocks
  forever: one FIFO in the claims directory stopped every other session's next
  claim and every publish gate *inside the open*, with no timeout, no error and
  nothing naming the file. Every lease is opened non-blocking now, and a
  descriptor that is not a regular file is refused by name. Two ports go
  without this, `js/wasm` and `wasip1/wasm`, because neither defines
  `O_NONBLOCK`; `lease/nonblock_wasm.go` names the source lines showing that
  what each offers instead acts *after* the open. The `go vet` lanes added for
  those ports hold the *compile* on them, not that claim — a platform claim no
  step can contradict is how the previous one shipped wrong, and what
  contradicts this one is a citation a reader can open.
- **Work is linear in the input.** `Normalize` strips every leading scheme in
  one pass. Written as one strip per pass of its fixpoint loop, 128 KiB of
  repeated `https://` did not finish in 10 seconds — measured — and that is the
  whole fleet stalled on one file.
- **A resource is at most 512 bytes and a lease file at most 64 KiB** — on the
  way out *and* on the way in, since a reader-only bound would let `claim
  --note "<70 KiB>"` write a lease this tool could not read back.
- **A file this tool never read is not a file nobody holds.** A *torn* record
  was read and is not a lease; leases are linked into place whole, so it was
  never one of ours and it holds nothing. A file that broke a bound is the
  opposite case — nobody here has seen the bytes that would say *alice holds
  this until 16:00* — so `agentsync` refuses it instead of deleting it and
  taking the resource, and the publish gate refuses rather than waving everyone
  through. Be plain about the cost: the gate is not per-resource, so until a
  human looks this blocks **every** `gitpush`, `ghmerge` and `ghrelease` on the
  machine, not only work on that resource. That is still the lesser failure,
  and the only visible one: the error names the file, and one `rm` ends it.
  The *file's name* is chosen by whoever left it there, so it is spelled out
  before it is printed, like holder text below: the name reaches that refusal
  only through `lease.Display`, and the cause is unwrapped out of its
  `*os.PathError` first, because a `PathError` prints the path it carries even
  where no format verb asks for it.
- **Holder text is spelled out before it is printed.** `Owner`, `Resource` and
  `Note` are chosen by another session and land in refusals, in `claims`, and
  in the notices the gate hands to *another session's model*. An escape
  sequence in a name rewrites the deadline a reader sees; a newline forges a
  row. `Owner` and `Resource` go through `lease.Display`, which makes every
  such rune visible — including the right-to-left overrides that are invisible
  in a diff — and bounds the result. `Note` takes a different path, and it is
  the weaker one: it is printed with `%q`, which escapes the same runes but
  bounds nothing, and the `MaxNoteLen` check sits in the *write* path
  (`lease.go:615`), so it holds only for a lease this tool wrote. A note in a
  file written any other way is read back at whatever length it has and printed
  in full: bounded only by `MaxLeaseFile` (64 KiB, read side `lease.go:829`),
  which is the bound on the whole file and sixteen times the 4 KiB
  `MaxNoteLen` promises
  — the same gap this section's own heading warns about, still open,
  tracked with the display-bounds follow-up rather than claimed as fixed here.
- **Every shared file has a reader bound and the same writer bound.**
  `lease.MaxMessageText` is 8 KiB: `tell` refuses more, and `lease.DisplayText`
  prints any accepted message whole, even when every byte escapes to six (a test
  names it); its ceiling is six bytes per accepted byte.
  - **Inbox.** At most 1 MiB, held under the inbox's own lock: the room check
    and the append are one step, so concurrent `tell`s cannot overshoot (a test
    runs 32 at once against room for 4). An ordinary `tell` stops 16 KiB short
    of 1 MiB; that reserve is for the one message nobody may be refused, the
    notice to a holder whose lease was taken over. If even the reserve is full
    the take is still recorded, and its `takes.log` line carries an
    `unnotified` field saying why the holder was not told.
  - **`takes.log`.** At most 1 MiB, equal to what `takes` reads. A record that
    would pass it moves the full log to `takes.log.1` and starts a new log.
    **Only the last two logs are kept**: the next rotation replaces
    `takes.log.1`, and the records in it are then gone (a test holds this at the
    second rotation). `takes` reads both files. A take-over whose record cannot
    be written (the log's lock cannot be taken, or `takes.log` or `takes.log.1`
    is not a regular file) is refused, naming the file, before the lease moves.
  - **Queue.** At most 64 KiB. A queue file past that (an older version wrote
    it without a bound), or one that is not a regular file, is refused by name
    by `wait`, `leave` and `claim` for the resources its name MAY be about
    (file names are lossy, so that is the same name, a prefix or suffix of it at
    a `-`, or a name too long to tell) -- and left as it is: inspect it and
    remove it by hand. A file whose name cannot concern the resource asked for
    is counted in `claims` but does not stop `wait`, `claim` or the publish gate
    for that resource.
    `claims` lists what it could read, then says `UNREAD   N queue file(s) could
    not be read` on a line of its own and exits 1: the list is never silently
    short. A torn queue is still read as empty.
  - **Session record file** (`sessions/<owner>.json`, used by `mem-add` and
    `mem-verify`). At most 1 MiB for both reader and writer, read without
    blocking, and replaced atomically through a temporary of an unpredictable
    name: a FIFO is refused by name, and a link planted at `<owner>.json.tmp`
    is not written through.
  - **Lock files.** `<name>.lock` and `<name>.lock.flock` must be regular files
    this tool made. A directory or a link at either name is a named error
    ("remove it by hand"), not a wait; the sidecar is opened with `O_NOFOLLOW`
    where the platform has it (darwin, linux, the BSDs, solaris, illumos, aix
    and wasip1), so a dangling link cannot make the tool create its target
    outside the store. The inbox and `takes.log` are opened the same way, and
    `takes` reads `takes.log` through the same open. **On Windows, js/wasm and
    plan9 that flag does not exist (`lease/nofollow_other.go`) and a link at the
    final name is followed: there the protection is only the regular-file check
    made before the write and the permissions of the store's directory.**
  - **`tell -f <file>`** opens without blocking, refuses anything that is not a
    regular file by name (a FIFO no longer hangs the command), and reads at
    most 16 KiB plus one byte of any file, refusing it when there was more.
- **An unreadable answer is never an empty one.** `Store.Inventory` returns
  the leases it read *and* the files it could not; `claims` prints `UNREAD
  <file>` for each and says "no readable lease holds it (N unread)" instead of
  "nobody holds it", and `tell` lists them instead of saying NOBODY. `Takes`
  returns an error naming `takes.log` when its last 1 MiB holds no line break,
  not an empty list.

## `.` is the worst resource name there is

It reads as "here" and behaves as **one global lock**. Every session's `.` is a
different directory, so two sessions in unrelated checkouts both hold it and
believe they have coordinated, while a third reads `claims`, sees a holder on
`.`, and learns nothing about which repository is taken.

Measured 2026-11-22, both live the same day: `.` held by one session until
20:02, and `..` written into the store at 14:54. `.`, `..`, an absolute path and
a `~/`-path are now **dropped and named**, like a misplaced flag or a sentence —
the repository beside the mistake is still claimed — and the reason says what to
write instead. ⛔ A name without a slash stays valid: `mesocentre-deploy` and
`go-authn-authnd-secretfrom` are how worktree topics are claimed here, so this
is not "a resource needs a slash", and the test pins those rows as the control.

## A test must not coordinate with two dozen live sessions

The claims directory is real shared state: `~/.claude/agentsync`, read by every
session before it decides where to work. A test that reaches it writes leases
other sessions obey.

Every test here sets `AGENTSYNC_DIR` to a `t.TempDir()`, and for a long time
nothing **made** them. Two writers were found on 2026-11-22:

- the fold tests sandboxed the memory index, stopped there, and took a real
  lease through `memFold` → `withIndexLease` → `store()` — for as long as the
  fold has existed;
- `o/r`, live in the shared store, held by `11111111` with
  `TestClaimKeepLeaseAndClaimsShowIt`'s literal keep-lease reason: a clone older
  than `2db6442`, where that test was not yet sandboxed, still being tested on
  this machine.

So `root()` **panics** under `go test` when `AGENTSYNC_DIR` is unset, rather
than returning the default path. ⛔ A helper that must be *called* protects only
the tests that remember to call it; the fix for the second writer was already in
`main` and did not stop it. A panic, not a quiet fallback, because the stack
trace names the test, and the failure is unmissable. `go build` keeps the
default — `testing.Testing()` is false there, and the binary grows 16,848 bytes
(+0.34%), measured.

## Handing blocked work to the holder (v0.17.0)

When a session is blocked on a lease, the better move is often to give the work
to the session that holds it. Two places now say so, with the holder's exact
`SendMessage` name taken from agentscope's `names` package (imported as a
library, not shelled out to):

- `claim` refused, or `claim --wait` still in line after 5 minutes
  (`AGENTSYNC_HINT_AFTER`, printed once), ends with
  `hand the work to <name>: SendMessage with worktree path + full SHA + steps`.
  A name that cannot be established prints as `(unresolved)`; it is never
  guessed from the note or the session id. An unreadable registry is said.
- `claims` prints a `WARNING` under a lease whose holder has renewed more than
  K times in a row (`--renewals K`, default 3) while another session waits in
  line, naming the queue length. It never revokes anything: the holder may be
  mid-merge, and the warning is the reader's cue to ask. A renewal made with an
  empty line is not counted, and the count is stored in the lease
  (`renewals`).

## The file lock (v0.16.0)

Every read-modify-write on a lease, queue or message file runs under a short
lock. From v0.16.0 it is an OS advisory lock (`flock`; `LockFileEx` on Windows)
on a sidecar `<file>.lock.flock` that is never removed, so the OS releases it
when a session dies, even by `kill -9`, and sessions of v0.16.0 or later never
remove each other's locks. The older `<file>.lock` is still created while the
lock is held, so sessions running v0.15.x or earlier see it as held.

**Until every session runs v0.16.0 or later, the old race remains**: two
v0.15.x sessions can still both remove a stale `.lock` and enter together, and one
can remove a v0.16.0 holder's `.lock` once it is older than two seconds. A
v0.16.0 session also removes a live but slow v0.15.x holder's `.lock` once it is
older than two seconds, so old and new can overlap. Upgrade all sessions of a
shared directory together.

- **A holder that is stopped but alive** (SIGSTOP, a debugger, a hung disk) keeps
  its lock until it dies: breaking a live holder was the defect. The `.lock`
  holds `flock:pid=<n> host=<name> <token>`, and a wait that times out says
  `lock held by pid=<n> host=<name>`, so you can act on it.
- **File systems without flock** (some SMB and FUSE mounts: ENOTSUP, ENOLCK) fall
  back, per call, to the `.lock` file alone, with its old race. Platforms
  without a wired-in lock (neither unix nor Windows) always do. Such a holder
  writes `noflock:pid=<n> host=<name> <token>`, and its lock file is judged as
  any O_EXCL lock was: removed when its pid is dead on this host, or when older
  than two seconds like a v0.15.x lock, never on the one-minute rule below (that
  holder holds no OS lock, so nothing excludes it): no worse than v0.15.x for
  that case, and no better.
- **A waiter that fell back** (a transient ENOLCK or ENOTSUP on its own call)
  still breaks a live `flock:` holder's `.lock` once it is older than
  `lockStale` (two seconds), as v0.15.x did: a second way to break a live holder,
  besides a deleted sidecar followed by a stall of over a minute.
- **Containers or PID namespaces** that share both a hostname and the store
  directory can read a live holder's pid as dead. That is unsupported, like a
  network file system.
- **The store must be on a LOCAL file system.** On NFS or CIFS without a real
  cross-host `flock`, or with clock skew between hosts, exclusion is not
  guaranteed. A lock file stamped in the future (a clock set back) still delays
  its cleanup until the clock catches up, as before.
- **`<file>.lock.flock` sidecars accumulate** (one per resource ever locked) and
  should not be deleted while any session runs: a session that has one open and
  one that creates a new one would then hold "the same" lock on two files. Even
  then the second one waits while the first lives: it removes a `.lock` of
  v0.16.0 or later only when its host is this host and its pid is not alive, or
  when a `flock:` file is older than one minute (`lockAbandon`). The critical sections
  take milliseconds, so a live holder is broken only if someone deleted its
  sidecar AND it then stalled for over a minute; the age rule exists because
  proof of death is sometimes impossible (a reused pid, a host renamed by DHCP,
  a zombie), and a lock waiting for proof would wedge the resource for ever.
  To clean up, stop every session that uses the directory, then delete them.

## Layout

    lease/            the expiring advisory lock, with its tests
    cmd/agentsync/    the CLI
    internal/modzip/  can this repository be published as a module at all?

    go test ./...
    go build -o ~/.local/bin/agentsync ./cmd/agentsync

Every block of all three packages is entered by a test, and CI refuses a change
that leaves one out. The profile has to name them all, because the command
exercises the lease library too:

    go test -coverpkg=github.com/go-agentsync/agentsync/lease,github.com/go-agentsync/agentsync/cmd/agentsync,github.com/go-agentsync/agentsync/internal/modzip \
        -coverprofile=cover.out ./...
    covblocks --max 0 cover.out     # go-fleettools/fleettools/cmd/covblocks

### ⛔ v0.13.0 cannot be installed, and no gate here could have noticed

`go install github.com/go-agentsync/agentsync/cmd/agentsync@v0.13.0` fails with
`create zip: malformed file path "lease/testdata/fuzz/FuzzNormalizePath/nul"`.
That seed is named after the input it holds, a NUL byte, and `nul` is a reserved
Windows device name the module zip format refuses. **Use v0.13.1.** The tag is
left where it is: a tag is never moved or reused.

Every CI lane was green, and would be again: all of them build from a
*checkout*, which has no such rule. Nothing between the commit and the release
ever packed the module — the first thing that did was a session installing the
tag. `internal/modzip` packs the whole tree through `golang.org/x/mod/zip`, the
same package the proxy uses, in the ordinary `go test ./...` lane:

    go test ./internal/modzip

⛔⛔ And the same install written `@latest` **exited 0 and installed nothing**,
because the proxy had not indexed the tag yet; only `go version -m` on the
binary showed that the old version was still there. Pin the version when
verifying a release — `@latest` answers about the proxy, not about the tag.

Nine fuzz targets cover every parser of input this program does not write — the
other sessions' lease files, the message and takes logs, the records file, a
resource name on its way to a file path, and the hook payload both gates judge.
Their seed corpora are committed under `testdata/fuzz/<Target>/`, so `go test`
replays them without fuzzing, and CI fuzzes each for 20 s:

    go test ./...                                   # replays the committed seeds
    go test -run '^$' -fuzz FuzzGatePost -fuzztime 20s ./cmd/agentsync

The gate targets assert what the gates are *for* — a publish into a repository
nobody holds is denied, only a finishing command releases a lease — rather than
asserting that the parser survives. Three defects came out of the first runs:
`Normalize` was not a fixed point, that fixed point had no bound (`mutsweep`
answered **HUNG**, not *survived*, which is how an unguarded loop reports
itself), and an empty `tool_response` released a lease.

The unguarded loop then recurred the same day in `modzip.Root`, the check added
above, and `mutsweep` answered **HUNG** there too. The pattern is worth naming:
a walk or a normalisation whose only exit is one comparison. Bound it, take the
limit **once**, and assert the *reason* it stopped — with a bound in place both
exits return an error, so `err != nil` reads them as the same answer and the
mutation goes from HUNG to SURVIVED rather than to caught.
