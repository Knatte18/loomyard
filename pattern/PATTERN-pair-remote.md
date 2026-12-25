# PATTERN-pair-remote

Detached pushes of lym's branches:
one background pusher per target, pushing on the hub's milestones, records before code, owed pushes retried quietly;
a push whose result its caller reads stays synchronous;
a pair's remote steps hold the slug's teardown lock;
teardown only via `internal/pairteardown`.

## Push both sides

Rule: Pushing run records from Go: the records side first and the code branch only once it landed;
a push refused after retry leaves a failed-push record and creel notice.
A teardown's push of a weft branch it archives and deletes goes with no code branch and only logs a refusal. (test)

- In a task pair the records push carries the code branch after it, rebase-free, under fabric's absorbing push lock.
  The records side goes first and the code side only once it landed:
  a failed or rejected records side pushes no code.
- The push is never left to an agent.
- The pusher (`internal/runpusher`), one per target, pushes the records side and then the code side,
  and no transition waits for it.
  A target is the prime's records, a task pair, the board's branch or the landing target of the prime's code branch.
  A pair is owed while either of its branches is ahead of origin, whatever made the commits.
- Every detached push spawn starts the pusher of its target, or leaves the commit to the one running.
  No spawn pushes in its own flow.
  A process that hosts its pushers, as the dobby does, runs each pusher it starts on a goroutine of its own,
  not a process.
  A start over a stalled pusher starts a new one, which ends it and takes its lock.
  It ends a pusher process through runproc:
  it first sends the process SIGQUIT and keeps the goroutine stacks it prints beside the lock.
  A pusher run in a host is ended only by a takeover inside that host,
  which keeps the host's goroutine stacks beside the lock and cancels that pusher's context.
  So every remote git call of a pusher ends with the context the pusher runs under,
  and so does every unbounded wait of it for a push lock, the push round lock or the remote-refs lock.
  A takeover from another process ends no pusher run in a host;
  a restart of the host frees the lock.
  A pusher is stalled once it has had its lock, and its owed attempt has been due, for over an hour.
  For an hour after a takeover that could not end it, a start spawns none.
- The prime's and a pair's records push at the hub's milestones, not on a timer.
  A transition's commit marks one, so a row's end, a run's stop and a takeover are milestones.
  The pusher's attempts for the board, for the landing target and for a target holding a landing
  go out at once and mark one too.
  Every records target owed when a milestone is marked pushes then.
  Owed work that sees no milestone for `fabric.push_max_age_min` is pushed anyway, and that push marks a milestone.
- A pusher exits once two reads in a row, at a pass or at the end of a wait, find its lym binary replaced on disk.
  So no pusher of an old build holds its target's lock past a deploy, and the next start runs the new build.
- A pusher pushes its target at most once per interval in force.
  The interval starts at `fabric.push_interval_s`,
  doubles on an owed push the remote answered up to `fabric.push_ceiling_s`,
  and returns to the start once a push lands.
  A network failure keeps the start, since the machine's wait on the host paces the retry.
  The hub's push ledger (`internal/pushledger`) keeps the timing and the last milestone,
  so they hold across pusher processes.
- A git network call that fails to reach its host, as a reset connection, a timeout or an unreachable host,
  makes every git network call on the machine to that host wait, in every hub.
  `internal/gitexec` waits it out and records it through `internal/hostwait`, under the per-user state directory.
  The wait starts at two minutes, doubles on each further network failure up to thirty, and a success clears it.
  A waiting call probes the host before each sleep of at most a minute, and a host that answers clears the wait.
  A loopback host and a local path cross no network and never wait.
- Pushes are gathered per hub and per repository, so a busy hub opens few connections to origin.
  Every plain push joins its repository's push round in `internal/gitrepo`:
  one git push per remote carries the branches queued for it, up to a capped count of refs per push,
  and each push gets its own ref's outcome.
  A ref the remote refused in a push of several is pushed again alone, so it holds back no other.
  A push made outside the pushers, as a landing's or a teardown's,
  joins the round open on its repository or starts one.
- An owed push is retried in the pusher with no record and no notice:
  one on an unreachable origin, a held teardown lock or a push lock still held after its bounded wait.
  A refused push leaves its record and notice and stops the pusher until the record's way forward clears it.
- Nothing but another machine's ownership of the run, or a secret file in an unpushed code commit,
  stops a run's commits from reaching origin.
  A push or a rescue of the code branch refused over such a file pauses the run and names the commit and the file.
  A pair's pusher never forces the run's branch and never pauses the run for what origin did to it.
  Origin may move a branch of the pair past this machine's tip, rewind it or no longer have it, or end the run.
  The pre-push check of the pusher then pushes the tips of both the pair's branches to rescue branches on origin instead,
  each named from its branch and the time.
  The pusher pushes them again on each attempt, fast-forward only, until origin takes the branch;
  a tip rewritten again opens a new rescue branch.
  Each rescue branch it opens alarms the orch once, naming it and the way forward,
  and a rescue that fails alarms once per divergence.
  A rescue deferred by an unreachable origin or a held teardown lock alarms no one.
  A refusal of those classes stops no pair's pusher.
- A pair's pusher yields to a Bolt hold of its run alone, whose hand-over pushes the run's tips to origin.
  A pause of the hub or of the run holds no push but the board's.
  Once the pre-push check has stopped a pair's push, such a pause also holds the start of its pusher.
  The other pushers pass a pause of the hub through the pause gate.
- `lym fabric push` keeps the records-then-code order in `coalescePushSides`.
- The prime's records pusher stays records-only.
  The landing target pushes the prime's code branch only to a tip a landing recorded as owed, fast-forward only.
- While a landing entry stands,
  no push of its run's pair carries the records commit the entry holds, nor any after it.
- A push reset of origin's code branch is refused past a commit that no local branch or reflog reaches,
  since a person or another clone made it.
- These pushes stay synchronous, since their caller reads the result:
  the board owner write, which is re-read after its push;
  `lym config`'s hub-wide commit, which reports whether it reached origin;
  `weaver reset`'s move of the code branch, which the reset's outcome depends on;
  the dobby's catch-up push, read before the run starts;
  and PR-Review's task-branch push, which GitHub needs before it opens or merges the pull request.
- A teardown's archive step pushes the weft branch with no code branch, in its repository's push round,
  before the archive tag naming its tip.
  A refusal of that push is logged only, since the removal archives and deletes the branch anyway.

### A review pair is never pushed

A pair made over a branch origin already holds carries the review mark in its origin record.
Both its branches carry another author's branch name, so nothing of it goes to origin:

- `PushPairAnchored` and `coalescePushSides` push neither side, and the pair's pusher never starts.
- Its records branch is forked from the hub's own, never taken from origin's branch of that name.
- The origin reconcile judges none of its branches.
- Every removal of it is local, whatever the request asks, and no verb archives or deletes a branch on origin for it.
- A `lym fabric cleanup` sweep of its records branch keeps the tip under a local set-aside tag.
- A `lym fabric cleanup --remote` sweep lists a branch only origin holds as skipped, and never archives or deletes it,
  when a local set-aside tag of its slug sits on a commit whose origin record carries the review mark.
  A set-aside tag whose commit lacks the mark, as a replay makes, keeps nothing.
  A tag or record that cannot be read keeps the branch.
  Two gaps are accepted: a pair made by hand on another machine with no board entry,
  and a review pair whose slug differs from the slug its branch name gives.
- An owner archive, a hand-over's included, pushes no tag of it.

Integration tests in `internal/fabricengine`, `internal/pairteardown` and `internal/battencli` compare origin's refs.

### A refused push stays visible

A push still refused after its retry leaves a failed-push record and a creel notice, never a silent loss.
A test enforces it.

## Slug remote order

Rule: Touching a slug's pair or origin branches:
under its teardown lock, shared for a pair push outside a removal and else exclusive;
a teardown's detached child holds it to its last remote step;
an origin weft delete leases the tip read.

Held by review alone; no test enforces it.

## Pair teardown

Rule: Tearing down a pair: only via `internal/pairteardown`;
a producer creating or destroying a task worktree never runs inside it. (test)

Every teardown of a pair goes through `internal/pairteardown`.
It ends the pair's owned processes and then its reed session before any worktree is removed.
Its driver checks are skipped for a pair that is paused, ended or owned by another machine.
They are also skipped for a pair whose board entry reads done,
or whose run finished Finalize with no batten still running,
and under `Request.QuietAtQuestion` for one whose agents are idle at a question.
Its run-lock wait is never skipped while the task worktree is present;
it then runs before the owned processes are ended.
A batten cancel's phase instead ends the owned processes and strands first and waits for the run lock after,
and its removal leaves the board claim to the cancel, which clears it.

- The dobby tears down the leftover pairs of its runs through `internal/pairteardown` alone:
  a landed run's pair, a cancelled run's pair its cancel did not keep,
  an ended run's pair through the origin reconcile, a handed-over run's local pair in local mode,
  and a halted review run's pair.
  It removes that review pair locally once neither the branch it reviews nor its pull request stands,
  with the run's batten record deleted beside it.
  The prime's dobby also tears down an orphan pair, one no board entry or batten record names,
  once it has gone idle for `dobbyengine.OrphanGrace`, its tips archived first.
  A review pair stands while origin holds its branch or its pull request is open,
  and a failed read of either keeps it.
- A run's Worktree-Teardown tears down the bench pairs its darn writer made, through `internal/pairteardown`,
  before it hands on the push of the run's own pair and with no prime lock held.
  It ends each bench pair's live processes first,
  then archives its tips and removes it with the driver checks skipped.
  That order is an exception to the ones below:
  the processes end before the run-lock wait and the refusal probe,
  so a failed archive or removal leaves them ended.
- No production package outside `internal/pairteardown` and `internal/fabricengine` calls `Topology.Remove`.
- The composite waits for the pair's driver to go quiet, bounded by `Request.QuietWait`;
  `--force` answers dirtiness only and never shortens or skips that wait.
  The wait is skipped only for the pair the opening line names.
  Such a pair waits for its run lock first, before the refusal probe and the owned-process end.
  A holder passes to that end when a live waiting marker of its own pid names it,
  or when a pause with no parent lock record covers it;
  any other holder refuses.
- The session end runs `runproc.End` for the pair's slug first,
  after the refusal probe and before anything else,
  so a refused removal ends no owned process.
  With the task worktree present the driver-lock re-check follows it.
  It then kills a live step loop and its step tree, holds the loop lock through the session end,
  and leaves the teardown's mark in the loop's pid file.
  The mark bars every later loop up to the removal and is withdrawn when the session end fails.
  It then waits for the run lock,
  keeping the order owned processes, loop, session end, then worktree removal.
- The composite copies the pair's trace and verify logs into the hub log archive.
  It does so after the run-lock wait and before the removal, and a failed copy never fails the teardown.
- After a successful removal that is not local (`Request.Local`) the composite settles the pair's board entry:
  a landed run's entry, or a review pair's whose subject is gone, is marked done
  and an abandoned run's claim is cleared.
  A request marked landed, as a halted review's teardown is, marks the entry done whatever batten's state reads,
  as `settleClaim` in `internal/pairteardown/claim.go` does.
  Neither settlement read from batten's state happens while batten's run for the slug is `running`.
  A `running` record with no live registered batten process means the run is gone.
  The composite keeps the claim and warns with `lym batten cancel <slug>`.
- After a successful removal the composite drops the hub's unread creel mail tagged with the pair's slug as its run,
  through the run mail dropper the root pre-run installs,
  so no notice about a gone run reaches an orch as live.
  A failed drop never fails the teardown.
- A request with `ClearStray` deletes a directory that is no worktree at the task worktree's path.
  It does so once the removal left the pair gone, through `fabricengine`'s `RemoveStrayTaskPath`.
  A failed delete fails the teardown.
- `EndForCancel` is a batten cancel's phase.
  It ends the owned processes under the prime's and the pair's records write locks.
  The pair's drift capture job, the strands, the loop, the run-lock wait and the session end follow.
  The caller's own locks are taken between the owned-process end and the capture job's termination.
  Its removal passes `Request.LeaveClaim`, which settles no claim, since the cancel clears it under its own locks.
- Worktree-Teardown pushes nothing itself: with the prime lock released it hands the pair's push to the pusher.
  It removes the pair only if the pair then reads level,
  and otherwise ends with the pair standing for the dobby,
  which removes it once origin holds both tips and no landing of it is owed.
  With git or pushes off nothing is pushed, and the pair is removed without that read.
- Every teardown refuses before it touches anything while a landing entry of the pair stands.
- `internal/pairteardown` stays inside the fabric-boundary entry:
  it names no side and passes `fabriclayout.RemoveResult` through whole.
- Enforced by `internal/pairteardown/teardown_enforcement_test.go`, a tripwire and not a completeness proof.
  It flags a five-argument `Remove` call in a file importing `internal/fabricengine`.
  It also flags any reference to `RemovePairBranch`, a name that stays retired.

### Batten bookend

A producer that creates or destroys a task worktree never runs from inside that worktree.

- The batten Shed is anchored at the prime.
  Its status file is durable under prime's own anchor,
  and its locks stay ephemeral there, never under the worktree being managed.
- A teardown row sequences session shutdown before worktree removal, in one producer, never two rows.
- "Prime" means the warp prime.
  The weft sibling is a repository of its own whose prime is itself, so the name comparison alone admits it.
  `battencli`'s pre-run therefore calls `fabricengine.RequireDrivableWorktree` ahead of the name check;
  that function is `RequireWarpWorktree` under a name a non-owner may say at all.
  The records-prime half of `taskPairStepNonPrimeRefusal` covers it,
  an integration step of `TestTaskPair_ServesEverySeamAndRowThenTearsDownOnAResumedRun`.

#### Enforcement

Review discipline with two partial mechanical proxies, not an enforcing test:
the rule constrains which directory a running process is driven from,
which has no static shape an AST scan can see.

- `internal/battenshed`'s seam-enforcement scan bars a direct resolver import,
  so the package cannot resolve its way into the managed worktree.
- `internal/battencli`'s path-derivation tests pin the status and lock paths to prime's anchor,
  so a relocation under the managed worktree fails there.
- Neither proves the driver's own working directory, which stays a review obligation.

## Archive tags expire only through housekeeping

Rule: Only `internal/fabricengine/housekeeping.go` deletes an `archive/<slug>/*` tag, on origin or locally.
On origin it deletes only the records store's tags past `fabric.origin_archive_tag_retention_days`,
each leased on its ref as it read it;
locally it deletes a tag past `fabric.archive_tag_retention_days` that origin holds at the same commit,
or one past the origin retention that origin no longer holds and nothing keeps.

- `fabric.origin_archive_tag_retention_days` is hub-wide and ships at `0`, which is off.
  The prime dobby runs the origin expiry once per UTC day.
  It runs only while the hub's root is not owned by another machine and no pause covers the hub.
- A tag's age is the committer date of the commit it names, its run's last record commit, not when it was archived.
  So a run idle past the value loses its records
  at the first attempt after its teardown deletes its origin branch.
- The origin expiry lists origin's archive tags, then its records branches, through the records store's namespace.
  So both hub layouts run the same code.
  It deletes a tag only when its slug parses and its date was read and lies before the cut.
  Origin must also hold no records branch of its slug.
  A records branch protects its slug whatever prefix it was made under:
  a branch whose name, its records suffix removed, ends in the slug.
  A commit only origin holds is fetched by SHA to date it, and a tag whose date cannot be read is kept.
  An origin that cannot be listed deletes nothing.
- The deletes go out in batches through the records store's push round,
  each tag leased on its ref as the expiry read it,
  so origin refuses a tag that moved since, and the refusal fails no other tag.
- With the origin retention on, the records store's daily compaction also deletes the local copies origin expired:
  a local tag past the origin retention that origin no longer holds.
  It keeps the removed pair's own tags, a slug with a pending-teardown record or a held teardown lock,
  and a slug with an origin records branch;
  an origin it cannot read keeps every tag.
  A clone's existing-hub check counts such a discarded copy as no work.
- The code store's archive tags and the `archive-owner/` tags are never deleted on origin.
- `CleanupRemoteWarp`, a teardown child and the owed-tag push still push a slug's local tags origin lacks.
  A stale copy one of them pushes back is past the retention, so the next daily attempt deletes it again.
- The run reports and the gate report's fixer tally read the local tags and those only origin holds,
  fetching the commits of the latter by SHA and writing no tag for them.
  A run whose tag origin expired drops out of them once the reading machine holds no local copy of it.

Within `internal/fabricengine`, `cmd/lym/destructiveguard_test.go` enforces it:
the origin delete's call token is banned in every file of the package, the whole-file allowlisted ones included,
and a token-scoped exemption admits it in `housekeeping.go` alone.
Outside the package, `PATTERN-fabric-boundary` keeps the call out by review.
