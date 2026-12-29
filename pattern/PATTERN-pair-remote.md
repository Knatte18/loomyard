# PATTERN-pair-remote

## Push both sides

Rule: Pushing run records from Go: the records side first and the code branch only once it landed;
a push refused after retry leaves a failed-push record and creel notice.
A teardown's push of a weft branch it archives and deletes goes with no code branch and only logs a refusal. (test)

`internal/runpusher`'s `doc.go` holds the pusher's targets, timing, retries, stops and pause rules.

- One background pusher runs per target.
  It pushes records on a milestone of the hub or at their max age, in push rounds the hub's pushers share.
- A pair's records push carries the code branch rebase-free under fabric's absorbing push lock,
  in `lym fabric push` too (`PushPairAnchored`).
- The push is never left to an agent, no transition waits for it, and no detached push spawn pushes in its own flow.
- Every detached pusher process starts through `internal/pusherspawn`, which sends its standard error to the target's
  stderr file, so a takeover of a stalled pusher finds its goroutine stacks whoever started it.
  Review holds this.
- Every remote git call of a pusher, and its every unbounded wait for a push lock, the push round lock
  or the remote-refs lock, ends with the context the pusher runs under.
- Nothing but another machine's ownership of the run, or a secret in an unpushed commit,
  stops a run's commits from reaching origin.
  A push or rescue refused over a secret pauses the run and names the commit and the file.
- A pair's pusher never forces the run's branch and never pauses the run for what origin did to it.
  When origin moved a branch of the pair past this machine's tip, rewound it or no longer has it, or ended the run,
  the pre-push check pushes both branches' tips to rescue branches on origin instead,
  fast-forward only, on each attempt until origin takes the branch;
  a tip rewritten again opens a new one.
  Each rescue branch opened alarms the orch once, with the way forward, and a failed rescue alarms once per divergence.
  A rescue deferred by an unreachable origin or a held teardown lock alarms no one.
  A refusal of those classes stops no pair's pusher.
- The prime's records pusher stays records-only,
  and the landing target pushes the prime's code branch only to a tip a landing recorded as owed, fast-forward only.
- While a landing entry stands, no push of its run's pair carries the records commit the entry holds, nor any after it.
- A push reset of origin's code branch is refused past a commit that no local branch or reflog reaches,
  since a person or another clone made it.
- These pushes stay synchronous, since their caller reads the result:
  the board owner write, `lym config`'s hub-wide commit, `weaver reset`'s move of the code branch,
  the dobby's catch-up push, and PR-Review's task-branch push, which GitHub needs before opening or merging.
- A teardown's archive step pushes the weft branch before the archive tag naming its tip.

### A review pair is never pushed

A pair made over a branch origin already holds carries the review mark in its origin record.
Both its branches carry another author's branch name, so nothing of it goes to origin:

- `PushPairAnchored` pushes neither side, and the pair's pusher never starts.
- Its records branch is forked from the hub's own, never taken from origin's branch of that name.
- The origin reconcile judges none of its branches.
- Every removal of it is local, whatever the request asks, and no verb archives or deletes a branch on origin for it.
  Its records tip stays under a local set-aside tag, a `lym fabric cleanup` sweep's included.
- A `lym fabric cleanup --remote` sweep lists a branch only origin holds as skipped, never archiving or deleting it,
  when a local set-aside tag of its slug sits on a commit whose origin record carries the review mark.
  A set-aside tag whose commit lacks the mark, as a replay makes, keeps nothing;
  a tag or record that cannot be read keeps the branch.
  Two gaps are accepted: a pair made by hand on another machine with no board entry,
  and a review pair whose slug differs from the slug its branch name gives.
- An owner archive, a hand-over's included, pushes no tag of it.

Enforced by `TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection` in `internal/fabricengine`
(records-first order and the failed-push record) and `TestInstallPushNotifier` in `internal/orchcli` (the notice);
integration tests in `internal/fabricengine`, `internal/pairteardown` and `internal/battencli` compare origin's refs.

## Slug remote order

Rule: Touching a slug's pair or origin branches:
under its teardown lock, shared for a pair push outside a removal and else exclusive;
a teardown's detached child holds it to its last remote step;
an origin weft delete leases the tip read.

Held by review alone; no test enforces it.

## Pair teardown

Rule: Tearing down a pair: only via `internal/pairteardown`;
a producer creating or destroying a task worktree never runs inside it. (test)

`internal/pairteardown`'s `doc.go` holds the sequence, which pairs skip the driver checks,
and what a removal settles afterwards.

- No production package outside `internal/pairteardown` and `internal/fabricengine` calls `Topology.Remove`.
- The order is owned processes, step loop, session end, then worktree removal,
  and a refused removal ends no owned process.
- The run-lock wait is never skipped while the task worktree is present.
  For a pair that skips the driver checks it comes before the refusal probe and the owned-process end.
- `--force` answers dirtiness only and never shortens or skips the driver wait.
- A batten cancel's phase (`EndForCancel`) instead ends the owned processes and strands first
  and waits for the run lock after, and its removal leaves the board claim to the cancel, which clears it.
- Bench pairs are another exception: Worktree-Teardown ends each one's live processes first,
  then archives and removes it with the driver checks skipped and no prime lock held,
  before it hands on the push of the run's own pair.
  So a failed archive or removal leaves the processes ended.
- A forced removal leaves the pair standing while a submodule of it holds work found nowhere else,
  since no archive or snapshot covers that work.
  Only a request with `DiscardSubmoduleWork` removes such a pair,
  and only `lym fabric remove --force` and a batten cancel, which the operator asks for, set it.
- A review pair stands while origin holds its branch or its pull request is open, and a failed read of either keeps it.
- Worktree-Teardown pushes nothing itself: with the prime lock released it hands the pair's push to the pusher.
  It removes the pair only if the pair then reads level, and otherwise leaves it for the dobby,
  which removes it once origin holds both tips and no landing of it is owed.
  With git or pushes off it removes the pair without that read.
- Every teardown refuses before it touches anything while a landing entry of the pair stands.

Enforced by `TestEnforcement_PairTeardownChokepoint` in `internal/pairteardown`, a tripwire, not a proof:
it flags a five-argument `Remove` call in a file importing `internal/fabricengine`,
and any reference to `RemovePairBranch`, a name that stays retired.

### Batten bookend

A producer that creates or destroys a task worktree never runs from inside that worktree.

- The batten Shed is anchored at the prime: its status file is durable under prime's own anchor,
  and its locks stay ephemeral there, never under the worktree being managed.
- A teardown row sequences session shutdown before worktree removal, in one producer, never two rows.
- "Prime" means the warp prime.
  The weft sibling is a repository whose prime is itself, so a name comparison alone admits it;
  `battencli`'s pre-run therefore calls `fabricengine.RequireDrivableWorktree` ahead of the name check,
  covered by `TestTaskPair_ServesEverySeamAndRowThenTearsDownOnAResumedRun`.

No test enforces the driver's working directory, which has no static shape; review holds it.
Two partial proxies: `internal/battenshed`'s seam-enforcement scan bars a direct resolver import,
and `internal/battencli`'s path-derivation tests pin the status and lock paths to prime's anchor.

## Archive tags expire only through housekeeping

Rule: Only `internal/fabricengine/housekeeping.go` deletes an `archive/<slug>/*` tag, on origin or locally.
On origin it deletes only the records store's tags past `fabric.origin_archive_tag_retention_days`,
each leased on its ref as it read it;
locally it deletes a tag past `fabric.archive_tag_retention_days` that origin holds at the same commit,
or one past the origin retention that origin no longer holds and nothing keeps.

- The origin retention is hub-wide and off by default.
  The prime dobby's daily expiry runs only while no other machine owns the hub's root and no pause covers the hub.
- A tag's age is the committer date of its run's last record commit, not when it was archived,
  so a run idle past the value loses its records at the first attempt after its teardown deletes its origin branch.
- The origin expiry keeps a tag whose slug does not parse, whose date cannot be read,
  or whose slug has a records branch on origin, under any prefix.
  An origin that cannot be listed deletes nothing.
- With the origin retention on, the records store's daily compaction, which a pair removal runs,
  also deletes the local copies origin expired.
  It keeps the removed pair's own tags and a slug with a pending-teardown record, a held teardown lock
  or an origin records branch; an unreadable origin keeps every tag.
  A clone's existing-hub check counts such a discarded copy as no work.
- The code store's archive tags and the `archive-owner/` tags are never deleted on origin.
- A stale local tag pushed back to origin is deleted again by the next daily attempt.

Within `internal/fabricengine`, `TestNoDestructiveBypass_FabricengineProductionSource` in `cmd/lym` enforces it:
the origin delete's call token is banned in every file of the package, the whole-file allowlisted ones included,
and a token-scoped exemption admits it in `housekeeping.go` alone.
Outside the package, `PATTERN-fabric-boundary` keeps the call out by review.
