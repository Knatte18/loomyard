# Bug hunt: fabric, the board and pushes

```yaml
date: 2026-12-11
commit: 61479d0b2
by: bug-hunt-fabric, darn writer on claude-opus-5-5 with claude-sonnet-5-5 readers
status: open
outcome: >-
  open; the filed faults are fixed, except that a raddle store write failing after the board is saved still returns an error.
  Of the unfiled ones these stand, among others:
  `internal/runpusher` deletes a landing by run slug alone and rewrites tips from a snapshot taken before the lock;
  `internal/fabricengine` takes the owed flags before a step that may fail, removes a failure record without its lock,
  waits for the records write lock with no timeout, and drops a live pair whose branch does not read;
  `internal/boardengine` commits stale views when the board config does not load and reuses the id of a removed highest entry;
  and `internal/gitexec` lets variables such as `GIT_INDEX_FILE` reach git.
```

A read-only hunt for faults no test caught in the fabric and records layer.
It looked for faults that break a run or lose data:
races and missed locks, dropped errors, non-atomic state writes, stale reads, unbounded waits, unchecked paths, and docs the code contradicts.
Every fault below was confirmed by reading the code at the commit above.
No test, bench or writing verb was run.

## Packages read

`internal/fabricengine`, `internal/fabriccli`, `internal/fabriccore`, `internal/pushledger`, `internal/runpusher`,
`internal/boardengine`, `internal/boardserve`, `internal/hubreconcile` and `internal/gitexec`,
with callees in `internal/gitrepo`, `internal/state`, `internal/lock` and `internal/fsx` where a verdict needed them.

Coverage was uneven.
`internal/fabriccore` was read for its destructive and flow-control rules, about a third of the package;
its `anchorchange.go`, `replay.go`, `commit.go`, `originjudge.go`, `originended.go`, `recordslayout.go`, `seedpush.go` and `failedpush.go` were not read.
In `internal/fabricengine`, `refscanner.go`, the `snapshot*.go` readers, `reconcile.go`, `trailercommit.go`, `weft*.go`, `worktree*.go` and `parenttips.go` were not read;
`remove.go`, `runners.go`, `ownerarchive.go`, `pushanchored.go` and `reflog.go` were skimmed.
In `internal/boardengine`, `config.go`, `view.go`, `intake*.go`, `triageguard.go`, `ownerplan.go`, `owners.go`, `layer.go`, `dependency.go` and `beammodes.go` were not read.

## Filed faults

Ranked by harm, most harmful first.
Each is a board note labelled `bug`.

| Slug | Fault |
| --- | --- |
| `board-note-slug-path-escape` | A note slug is never checked for `/` or `..`; removing such a note deletes a `.md` file above the board directory, and one with a body breaks every later board write at render. |
| `anchor-resume-drops-edits` | Resuming a killed anchor move resets and cleans every wired name at both anchors before the unsettled-source refusal runs, discarding edits made after the kill. |
| `droplocal-resets-unread-tip` | `DropLocal` resets a branch to origin's tip without re-checking the tip it tagged, so a commit made in between is dropped untagged. |
| `pull-replays-ended-runs` | An unreadable Bolt upstream tip makes a records pull replay, and push, local commits of runs origin already ended. |
| `prune-failed-probe-reads-clean` | A failed dirtiness probe reads as clean, and prune then force-removes the records worktree with its tracked edits. |
| `board-write-error-after-save` | A board write whose render fails returns an error after `board.json` and the decision-record files already changed. |
| `remove-any-error-reads-no-origin` | `lym fabric remove` reads any origin URL error as no origin and removes locally only, exiting 0. |
| `ledger-prune-drops-handovers` | `PruneLedger` deletes a gone worktree's entry unless it holds landings, losing owed hand-overs and dropped tips. |
| `board-replay-skips-write-checks` | The board's commit replay runs fewer checks than its doc claims; a replayed removal leaves dangling project, order and `ahead_of` references. |
| `boardserve-refuses-landed-write` | The board server answers 422 for a write that landed when its re-read of the board fails. |
| `boardserve-exit-skips-drain` | `boardserve.Run` returns with requests in flight when the lock release fails, and its shutdown wait has no bound. |
| `archive-tag-noop-recorded` | `keepArchiveTag` records `tag_created` for a tag that already stood, against the package's no-op rule. |

## Faults left unfiled

These were confirmed in the code but not filed.
Each is narrow, documented as intended, or ranked below the twelve filed.

- `internal/runpusher/parent.go:139`, `parent.go:229-243`: `removeLanding`, `settleLandingOwedElsewhere` and `dropLanding` delete a landing by run slug alone,
  and `refreshTips` rewrites tips from a snapshot taken before the ledger lock.
  A second landing of the same run recorded in between would be lost.
  Unfiled: no path that lands one run twice before the first settles was found.
- `internal/runpusher/parent.go:735-737` with `run.go:793`: a parent attempt that pushed but left a landing unsettled is recorded as a failed attempt and backs off.
  Unfiled: it self-heals on the next attempt.
- `internal/fabricengine/pendingflags.go:155-165`: `runHeld` takes the owed sides' pending flags before each step, and a failed step leaves them gone.
  Unfiled: the next push of either side pays them.
- `internal/hubreconcile/walk.go:268-334` with `primefold.go:181-221`: the hub-wide write's rollback lives only in memory,
  so a kill between the prime config removal and the board commit leaves a dirty board and a removed prime file.
  Unfiled: the prime file is tracked and recoverable, and whether the next walk is stuck on the dirty board was not confirmed.
- `internal/fabricengine/failedpush.go:98-104`: `ClearPushFailure` removes the record without its lock, so it can race `RecordPushFailure`'s locked read-modify-write and the cleared record comes back.
  Unfiled: it needs a failing and a succeeding push of one branch at once.
- `internal/fabricengine/index.go:152-202`: `RebuildIndex` scans and replaces the correspondence index outside any lock, so a correspondence recorded in between is lost.
  Unfiled: the loss is a lookup miss, not data.
- `internal/fabriccli/shortname.go:28-51`: the recorded shortname is read before the board write lock, so two first recordings at once both write.
  A re-run after a failed push reports ok without pushing.
  Unfiled: both need a hub's first shortname write to race or fail.
- `internal/fabriccore/cleanup.go:247`, `removal.go:207-235`: a records store with no origin gets no archive tag before its branch is deleted.
  Unfiled: documented as intended, though a local tag would keep the tip.
- `internal/boardengine/ownerset.go:222-229`: an owner or hold write whose board config does not load commits `board.json` with stale rendered views.
  Unfiled: documented, and the next write renders.
- `internal/gitexec/gitexec.go:438-449`: `childEnv` drops only `GIT_DIR`, `GIT_WORK_TREE` and `GIT_OPTIONAL_LOCKS`,
  so `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY` and their kin reach every git child, against the doc's "never reads one repository and writes another".
  Unfiled: it bites only a lym run inside a commit hook, and lym's own hooks are pre-push.
- `internal/fabricengine/merge.go:30-33,166-179`: the merge verbs take the weft write lock with a blocking acquire that has no timeout.
- `internal/fabricengine/coalesce.go:42-51`: `coalescePush` loops while a step progresses, with no cap, as its doc says.
- `internal/runpusher/run.go:386-459`: owed retries never give up, as the package doc says.
- Non-atomic writes of small files that a concurrent reader can see half-written:
  `.lym-shortname` (`internal/fabricengine/shortnamebinding.go:45`), `.lym-warp` (`codebinding.go:59`), the hub's `.code-workspace` (`hubworkspace_write.go:42`),
  the board's rendered views and `.gitignore` (`internal/boardengine/render.go:49`, `sync.go:190`) and the board server's launcher page (`internal/boardserve/state.go:118`).
  Unfiled: each is rewritten on the next write, and `board.json` itself is atomic.
- `internal/boardengine/store.go:432-443`: entry ids are max+1, so removing the highest entry lets the next one reuse its id.
- `internal/boardserve/run.go:106-116`: `Run` does not default a zero `IdleBound` or `PollBound`; the serve verb passes them.
- `internal/fabricengine/remoteteardown.go:460,486` and `pendingteardown.go:60`: a failed write or removal of the pending-teardown record is logged and dropped.
- `internal/fabricengine/recordslayout.go:73`: the origin namespace answer is cached per path for the process lifetime.
- `internal/fabricengine/snapshotuncommitted.go:142`: any `Lstat` error reads as a deleted file, so its content is left out of the set-aside snapshot.
- `internal/fabricengine/cleanup.go:196-205`: a failed branch read drops a live pair from the live set; the branch-delete gate still refuses its branch.
- `internal/fabricengine/destroy.go:1765-1774`, `:1818`: the junction unwire and exclude removal drop their errors.
- `internal/fabricengine/anchorchange.go:83-125`: the move record is read before the move lock is taken; a stale record is refused or rewritten and self-heals on re-run.
- `internal/fabricengine/cloneflow.go:155-163`: the hub name taken from the warp URL's last segment is not checked for `.` or `..`; the clone into a non-empty directory refuses.
- `internal/fabriccore/taskbranchdiscard.go:424` and `internal/fabricengine/replay.go:711`: latent faults no current action list reaches.

Two doc faults a reader raised were checked and not confirmed:
the `--remote` flag help of `lym fabric cleanup` (`internal/fabriccli/fabric.go:405`) agrees with the verb's long help that deleting needs `--apply`,
and no claim about a remote tip behind the target was found on `ResetPairCode`.

## Places read and found sound

- `internal/pushledger`: `Update` holds the ledger lock across read, mutate and write, entry writes are atomic, and `MarkMilestone` is forward-only.
- `internal/runpusher`: the backoff, due and reset arithmetic, `recordFailure` and `recordDeclined` re-reading under the lock, and the wake watcher's setup and teardown.
- `internal/boardengine`: `boardCriticalSectionRollingBack` holds the write lock across load, check and save;
  `ApplyPatch` overlays only the keys sent;
  `Load` and `Save` are locked and atomic;
  the decision-record writes go through `PathGuard` and restore the former record on a refused save;
  `FileRaddle` is idempotent.
- `internal/boardserve`: the host check, constant-time token compare, origin check and body cap;
  the loopback-only listener and the token from `crypto/rand`;
  the mutex over the revision and drain state.
- `internal/hubreconcile`: the stamp check repeated under a bounded lock, the worktree commit-failure classification, and the atomic carry markers.
- `internal/gitexec`: the remote deadline and process-group kill, the bounded stall and EAGAIN retries, and the config confinement and hooks override.
- `internal/fabriccli`: the verbs exit non-zero on failure, the role guard fails closed, and `Worktree` validates a slug against the live pair list.
- `internal/fabricengine`:
  the executor releases locks in reverse order and checks runner presence before any action;
  `gitexclude.go` edits under its lock with a temp-file rename;
  archive-tag expiry deletes with a compare-and-swap and only tags origin holds;
  `integrateweft.go` builds in a temporary index;
  the origin reconcile's retries and lock waits are bounded;
  `pushlockholder.go`, `teardownlock.go`, `takeoverwrite.go` and `pendingteardown.go` take their locks in a fixed order with bounded waits;
  the clone passes `--` before the URL and creates its directory exclusively;
  the destroy gate resolves symlinks for containment and fails closed on a probe error.
- `internal/fabriccore`: the removal, cleanup, discard, teardown-child, prune, hand-over and takeover rules tag before any delete, stop on a failed read, and lease every origin delete to the tip they tagged.
