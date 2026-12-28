# Code cuts: facts kept in several places, and the code that repairs them

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-state-copies, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  `cuts-old-config-rewrites` made cut 1, but for `carryLocalLayers` and the three fields, which stay;
  `cuts-batten-decisions` made cut 6;
  `cuts-ownership-check` made cut 8 and the `pausedExtras` step of cut 9;
  `cuts-board-and-reports` made the `WriteHold` step of cut 9;
  `cuts-old-dobby-records` made cuts 2 to 5 and the step of cut 9 on old forms with nothing on disk;
  `cuts-fabric-choices` removed the correspondence index and the rewrite of `fabric.warp_exclude`;
  bug 4 is fixed: `landed-commit` names the commit the landing record settles on.
```

Which records of a run, a landing, a pause or a session copy another record,
which repair code would go with the copies, and what moving a run between machines costs.
The study read the whole program for state, and no part of it for anything else.

## Result

Few of the copies can go.
Most records that look like copies are the only record on their machine, the only one that survives a crash,
or the one that stops a second machine.
The replay code is one engine with three users, and holds nothing to cut.

What can go is mostly code that carried old records to new forms and has done so in every hub on this machine.

| # | Cut | Production lines | Test lines | Size | Sure |
| --- | --- | --- | --- | --- | --- |
| 1 | Config rewrites that have run in every hub | about 1,500, counted | 1,100 counted, and part of 1,700 more | medium, mechanical | yes, once other machines are checked |
| 2 | The run relay's takeover of the old autonomy module | about 270 | about 130 | small | yes, once other machines are checked |
| 3 | The fold of the prime's config into the hub's | about 250 | about 160 | small | yes, once other machines are checked |
| 4 | Account numbers renamed to letters | about 200 | about 200 | small | yes, once other machines are checked |
| 5 | The retired `pull_request` and `notify_on_land` entry keys | about 175 | about 70 | small | yes, once other machines are checked |
| 6 | The memory of the inner run, declared twice | 70 to 90 | none | medium | yes |
| 7 | The queue backstop, wired twice | about 40 | none | small | yes |
| 8 | The ownership comparison, written at each caller | 100 to 150 | none | medium | the total is a judgement |
| 9 | Small copies and old forms | about 200 | few | small, separate steps | mixed, see the section |

Cuts 1 to 5 overlap by less than 100 lines.
Section "Cuts for the operator to decide" holds the ones that change an answer or remove a feature.

Line counts leave out blank lines and comments.
"Counted" means the lines of the named functions or files were counted.
Every other figure is an estimate, since no replacement was written.
No code was changed and no test was run.

## Cuts that keep the behaviour

### What cuts 1 to 5 share

Each removes code that turns an old record into a new one.
The evidence is the state of the nine hubs on this machine.
**Before any of them, check every other machine that holds a hub or a worktree**:
an old value there would no longer be carried over, and in cuts 1 and 3 nothing would say so.
A new hub needs none of this code:
`MarkReinterpretationsOnFirstWrite` marks every rewrite as done.

### 1. Config rewrites that have run in every hub

**Where.** Each rewrite has an id,
and `applyReinterpretations` in `internal/hubreconcile/reinterpret.go` runs it once per hub.
It then leaves the file `reinterpreted-<id>` in the hub's config directory.
The rewrites are registered in `internal/configreg/configreg.go`.

These go whole, each with its test file:

| File | Production lines |
| --- | --- |
| `internal/runprofile/reinterpret.go` | 482 |
| `internal/driftengine/reinterpret.go` and `askparentcarry.go` | 261 |
| `internal/loomengine/reinterpret.go` | 94 |
| `internal/fabricengine/reinterpret.go` | 61 |
| `internal/batcher/reinterpret.go` | 46 |
| `internal/orchengine/reinterpret.go` | 22 |

These go in part:

- `internal/gateslot/reinterpret.go`, 286 lines: `RetireHardenLiveCopies`, `MoveWriterKeysToOwnScope`,
  `AddCommentsLintToBurlerFix`, `FlagRiskProfileSettings`, `FlagFarmTierParallelPerTier`, `FlagDiffOnlyNarrowing`,
  `FlagRustCratesNarrowing` and `diffOnlyNarrowingLines`.
- `internal/dobbyengine/reinterpret.go`, 195 lines: `ReinterpretPerTaskSettings`, `ReinterpretPullRequestModes`,
  `ReinterpretPullRequestMergeIn`, `ReinterpretAutonomyUnattended`, `ReinterpretAutonomyLevels`, their profile twins,
  the triage batch cap and filer wait functions,
  `CarryAutonomyUnattended`, `flagSetBeamValues` and `flagProfileBeamValues`.
- `internal/dobbyengine/autonomyfold.go`, 22 lines: `ReinterpretAutonomyTwoLevels` and its profile twin.
- `internal/hubreconcile/reinterpret.go`, 49 lines:
  `carryBeamTaskSettings`, `carryAutonomyUnattended` and `carryLocalLayers`.
  The fields `CarryEntrySettings`, `CarryLocal` and `FlagEntries` go once nothing sets them.

**These rewrites stay**, since their mark is missing in at least one hub:
`gate-hub-names-its-tmux-tier`, `gate-narrowing-acts-on-every-language`, `gate-farm-enabled-names-every-farm`,
`beam-autonomy-off-on`, `profiles-autonomy-off-on` and `language-scribe-code-skills`.

**These functions stay too**, because other code uses them:

- `renamedAutonomyUnattended` and `renamedAutonomyBooleans`: `dobbyengine/config.go` names the new value in its refusal.
- `RenameWorktreeValues`, `RenameRunSettingsValues` and `CarryAutonomyLevels`:
  they serve the two autonomy rewrites that stay.
  The first two run on every walk with no mark, so an old value in a worktree or a task is still renamed.
- `rewriteHubFile`, `renameProfileValues`, `mappingEntries`, `setString`, `encodeDocument`, `rewriteLine`
  and `flagRetiredValues` in `dobbyengine`.
- `encodeGateDocument` and `resolveAlias` in `gateslot`: `languagelist.go` uses them.

**How it is known.** Every id in the code was matched against the marks in the nine hubs.
Each rewrite named above is marked in all nine.
A marked rewrite never runs again, whatever the hub's file holds, so removing it changes nothing in those hubs.
Nine more marks on disk have no code left, so old rewrites have been removed this way before.
Each function's other users were found by a search of `internal` and `cmd`.

**Not in the count.** The two `reinterpret.go` files of the renamed `board-policy` skill
are finding 10 of [cuts-sessions](cuts-sessions.md), which also leaves `claudeengine/reinterpret.go` alone.

**What could break.** A hub that has not been reconciled since 2026-12-18 would read an old value with its new meaning.
A worktree's own config on another machine has the same risk where the carry was marked per machine.

**Tests.** The `reinterpret_test.go` beside each file goes with its functions.
`internal/hubreconcile/carry_test.go` loses the cases of the removed carries.
The tests of `applyReinterpretations` stay and should use a rewrite made up in the test.
`pattern/PATTERN-config-layers.md` and `internal/hubreconcile/doc.go` describe the carries and must follow.

**A rule worth adding.** Remove a rewrite once every hub carries its mark.
Without it this file set grows with each renamed key.

### 2. The run relay's takeover of the old autonomy module

**Where.** In `internal/relayengine`:

- `takeover.go`, 177 lines, counted
- `readTakenOverMailbox` and the `takenOver` parameter in `mailbox.go`
- `holdsTakenOver`, `holder` and the fields `TakenOver*`, `TookOver` and `ReadTakenOver` in `relay.go`
- `TakenOver` in `answerer.go`, `EscalationOwed` in `held.go`, the branch in `prune.go`, `TakeOverPathsAt` in `paths.go`

Outside it, `TakeOverOffers` in `internal/autonomyengine/release.go` and the wiring in `internal/beamcli/dobbyrelay.go`.

**How it is known.** `32da8fcb7` of 2026-12-18 split the relay from the autonomy module.
Every relay record on this machine says `took_over: true`, and no old record is left to take over.

**It also ends a fault.** One relay record still lists a message the old module sent, with id 8555.
The id leaves the list only when that message is read, so `holdsTakenOver` stays true
and the relay reads the old mailbox at every tick for good.

**What could break.** A machine whose dobby has not run since 2026-12-18 would lose the offers its old module held.

**Tests.** `TestRelay_TakesOverTheOldModulesRecordAndMailbox` goes, with the rows for taken-over offers
in `held_test.go` and `release_test.go`.

### 3. The fold of the prime's config into the hub's

**Where.** `internal/hubreconcile/primefold.go`, 204 lines counted,
`planPrimeFold` in `decide.go`, and the calls in `walk.go` that snapshot, restore and commit the prime's files.

**How it is known.** Since `5f89d4a37` of 2026-12-11 the prime has no config layer of its own:
`configengine/layers.go` reads the hub's file for it, and no write reaches a file in the prime.
No prime on this machine holds a module's config file.

**What could break.** An unfolded hub on another machine would keep its old files unread, with no notice.

**Tests.** `TestEnsure_FoldsThePrimesConfigIntoTheBoard`,
`TestEnsure_CommitsAPrimeFoldOnTheNextWalkWhenItsCommitIsRejected`
and `TestPlanPrimeFold_FoldsCleanFilesAndHoldsAnOperatorsEdit` go.

### 4. Account numbers renamed to letters

**Where.** `internal/dobbyengine/accountrename.go`, 85 lines,
and `internal/hubreconcile/accountletters.go`, 74 lines, both counted.
With them go `missingAccountLetters` in `decide.go`
and the `letters` and `holdNumbers` arguments of `RenameWorktreeValues`.
`layerValues` stands in `accountrename.go` but `RenameWorktreeValues` uses it, so it moves there.
`hubgeom/accountletters.go` and `claudeengine/accountletters.go` read the letters of today and stay.

**How it is known.** The rename came with `b7ca66ce8` on 2026-12-03.
No board on this machine sets an account on a task, and every `beam.yaml` read holds a letter or `auto`.

**What could break.** A numeric account in a worktree on another machine would no longer be renamed.
How such a value is then read was not checked.

**Tests.** `accountrename_test.go` and `accountletters_integration_test.go` go.

### 5. The retired `pull_request` and `notify_on_land` entry keys

**Where.** `internal/boardengine/legacybeam.go`, 106 lines, its two calls in `store.go`,
and `CarryBeamTaskSettings` in `dobbyengine/reinterpret.go`, 48 lines, all counted.

**How it is known.** `118bee8ad` of 2026-11-22 moved both keys into `run_settings`.
A `jq` search over every entry of the nine boards finds neither key.

**What could break.** A board commit from before that date, unpushed on another machine,
would be replayed with the keys kept but unread.

**Tests.** The tests of `legacybeam.go` go, 72 lines.

### 6. The memory of the inner run, declared twice

**Where.** `internal/battenshed/innerrun_memory.go`, 176 lines.
`innerRunMemory`, `memoryEpisode`, `memoryDelivery`, `memoryRestep` and `memoryResumeRestep`
repeat the fields of `innerRunProducer`, `childWait`, `noticeEpisode`, `noticeDelivery`, `restepWatch`
and `resumeRestepWatch`.
`applyMemory` and `saveMemory` copy them across, 65 lines together.

**Replacement.** Give the live types JSON tags and let the producer hold one record, which is loaded and saved as it is.

**Why it matters more than its lines.** A field added to the live type and forgotten in one of the other places
is lost at each pass, and nothing reports it.

**What could break.** The names of the keys in the saved file: keep them, or a run in flight forgets what it has sent.
`innerrun_owner_test.go` and the other `innerrun*_test.go` files drive the record through a restart.

**A later step, not sure.** Six marker files beside the record hold more of the same memory,
such as `-decision-acted` and `-done-seen`.
They are written at once, while the record is saved at the end of `Call`.
They can join it only if the record is saved after each action.

### 7. The queue backstop, wired twice

**Where.** The `Backstop:` functions in `internal/loomcli/landingdeps.go`
and `queueBackstop` in `internal/fabriccli/anchordeps.go`, about 90 lines together.
Both state the same three rules on when a push may pass the landing queue.

**Replacement.** One builder in `internal/runpusher`.
The two differ only in how they learn that pushes are skipped, so that is its argument.

**What could break.** A landing's push could wait or pass where it did not before.
Run the tests of both packages.
This cut falls away if the operator takes the move mark out, below.

### 8. The ownership comparison, written at each caller

**Where.** At least 16 sites take the prime's owner, or else the entry's effective owner,
and compare it with this machine:

- `loomcli`: `parentOwner`, `ownerOfSubject`
- `beamcli`: the create, land, `dobbybeamland` and `rootdrive` paths
- `adoptcli`: `here`, `parentOwnerOf`, `holdStands`, `subjectOwnedElsewhere`
- `orchcli/watch.go`, `fronttask/hub.go`, `boardcli/triagestart.go`, `fabriccli/anchordeps.go`, `battencli/cli.go`,
  `boardengine/ownerplan.go`

**Replacement.** One method on `boardengine.Owners` that takes a slug
and answers with the owner and whether it is this machine.
Cut 7 of the study `cuts-git-records` covers the check that refuses a foreign run;
this method belongs in the same change.

**Two faults it would close.**

- The prime is spelled in four ways.
  `Effective` returns an empty owner for a slug it does not know, which reads as "here".
- `OwnedElsewhere` in `landingdeps.go` compares with `MachineNames.Holds`, and the others with `Registry.ReadsAsHere`.
  Only the second resolves a name through the registry, so the two can disagree when a name has been reused.

**What could break.** The site in `landingdeps.go` would change its answer in that one case.
Keep its board pull before the read.

### 9. Small copies and old forms

Each is a step of its own.

- **`boardengine.WriteHold` and `judgeHoldWrite`**, about 65 lines.
  Only tests call them; the list in `cmd/lym/testonlycode_linux_test.go` excuses them.
  Seven test packages seed a hold this way, and would seed it through `WriteAdopt` or a test helper.
- **`pausedExtras`**, about 22 lines.
  `loomcli/pausehold.go` and `battencli/arm.go` hold nearly the same text.
- **`hibernateengine.Request.Owned`**, about 45 lines, medium sure.
  The live hub pause names its caller, so whether hibernation owns the pause can be read from there.
  That closes the gap `doc.go` admits: a dobby that dies between the two writes leaves the pause standing.
  `lym hibernate status` would have to keep its `owned` key, filled from the pause.
- **Old forms with nothing on disk**, about 45 lines:
  `LegacyKnockOff`, `adoptLegacyKnockOffs` and `State.TriageAgent` in `dobbyengine/state.go`,
  `removedColorReloadStep` in `orchengine`, `RoleAdopt` and `RoleBoardServer` in `runproc`.
- **`pushledger.Landing.ParentBranch`**: written, and read only by tests.
- **`Status.Activity`**, about 20 lines, not sure.
  `composeActivity` can derive it, and the stored copy is what goes stale after a cancel, below.

## Cuts for the operator to decide

### The correspondence index

`fabric-corrindex.json` lies in the git directory of the records checkout.
It maps each code commit to its records commit.
It copies the `Warp-SHA` trailers of the records commits.

- A pull rebuilds it before it reads it, and a branch switch deletes and rebuilds it.
- Only `lym fabric diff` trusts it as it stands.
- It is incomplete by design: `CommitAnchoredPathsWithTrailers` writes trailers and records nothing in the index.
  In this hub's prime it lacks 254 of the 1,371 code commits the trailers name,
  and holds 465 that no trailer on the branch names.

Reading the trailers instead removes `corrindex.go`, most of `index.go` and `revert.go` in `fabricengine`,
three actions and a field in `fabriccore`, and a repair step in the test kit.
That is about 200 production lines net.
`scanWarpSHATrailers` stays and becomes the one reader.

**It changes an answer.** `lym fabric diff` would then find the right commit where the index misses it today.
A diff would also scan the records history each time.
Do it after the open work on replay in `fabricengine/runners.go` has landed.

The `Snapshot` trailer can go in the same change, about 45 lines.
Every production caller passes no tags, and no commit in this hub's records carries the trailer.

`lym fabric diff` itself has no caller in the code, the instructions or the docs, only its own help.
Removing the verb saves about 125 lines and leaves the pull as the only reader.

### The move mark and the queue backstop

The landing queue writes `move-mark.json` before it moves the parent, and a push stops while the mark stands.
The `Lym-Landing` trailer names the same landings,
and `prepareParent` in `runpusher` already rebuilds lost ledger entries from trailers.
The mark, its seams and the backstop are about 170 production and 150 test lines.

**What is lost.** A single landing whose process dies midway would be pushed by the next holder of the lock.
Today it waits for `lym loom resume`.
The open work on landing only gated trees changes the same files, so decide after it lands.

### Features with their cost

| Feature | Production lines | What is lost |
| --- | --- | --- |
| The check, fix loop and hold of `lym adopt` | about 2,100 | proof that a moved run builds and passes on the new machine |
| `lym adopt --archives` | about 270 | the listing; `git tag -l 'archive-owner/*'` still gives the tags |
| The daily squash of the board history, `fabric.bolt_squash` | about 900 | a short board history; one hub has it on, and folded history still needs the realign code |
| The second ownership check in `loom start` and `resume` | about 90 | the order of refusals when a run is both foreign and owes a push |

## What moving a run between machines costs

About 8,550 production lines, counted over whole files, and about 800 more inside other files, estimated.
It is an upper bound, since some of the files also serve a hub on one machine.

| Part | Lines | Without it |
| --- | --- | --- |
| The `adopt` verb | 1,193 | a run cannot move |
| The adopt check gate | 1,384 | a run moves unproven |
| Listing of owner archives | 124 | the tags must be read with git |
| Takeover of the pair and its records | 689 | the old owner's pushes are not stopped |
| Hand-over and the archive of the old owner's commits | 922 | commits that never left the old machine are lost to the run |
| Hand-over part of pair removal | 144 | the old machine keeps a dead pair |
| Owner, machine and hold records on the board | 1,264 | nothing says who owns what |
| Owner checks before each act | 949 | two machines drive one run |
| Catch-up of a run with origin | 943 | a machine acts on an old state |
| The dobby's part of catch-up | 483 | as above, for scheduled work |
| Leaving the registry, the pause during an adopt, and beam sections | 457 | small gaps around a move |

Reconciling with origin is 1,820 lines more, and stays in a hub on one machine too.
Despite their names, `relayengine/takeover.go`, `autonomyengine/handover.go` and `hubview/handover*.go`
have nothing to do with machines.

A move needs five things:
the owner on the board, the run's own records, the takeover entry, the hand-over mark and the archive tags.
Only the check gate is a proof on top of the move.

## Where each fact is held

"Shared" means tracked in git and seen by every machine; "local" means this machine only.

### A run

| Record | Written by | Read by | Kept | Kind |
| --- | --- | --- | --- | --- |
| `status.json` of the task run | `shedengine` | drivers, the dobby, the views | shared | source for its row, state and history |
| Batten status on the prime | `battencli` | the dobby, `tender`, `adopt` | shared | source for the outer rows, cancel and pause intents |
| `go-stop.json` | `saveStops` | the driver | shared | source for the open stop |
| `go-settle.jsonl` | `AppendSettleRecord` | reports | shared | source for settled stops |
| `parked` mark | the plan-ahead stop | the dobby | shared | source for a wait on another task |
| Weaver `state.json` | `weaverengine` | the weaver, on resume | shared | source for plan progress |
| Status text of the board entry | the dobby and batten | people, the scheduler | shared | copy of row and state, source of the claim |
| `Run-Transition` trailers | the status commit | reports | shared | history |
| Locks and `loop.pid` | the driver | starts and resumes | local | source for liveness |
| Inner run memory and marker files | `battenshed` | the same producer | local | source for what was sent |
| `last-commit` | `battencli/commitstatus.go` | the same file | local | cache |

### Ownership

| Record | Written by | Read by | Kept | Kind |
| --- | --- | --- | --- | --- |
| `prime_owner` and `owner_machine` in `board.json` | `adopt`, starts | every owner check | shared | source |
| Machine registry and holds in `board.json` | `boardengine` | owner checks, the dobby | shared | source |
| `machine.json` in the user's config | `machinename` | every owner check | local | source for this machine's name |
| Takeover entry in the run's status | `adopt` | the old owner's pusher and catch-up | shared | copy that stops the old owner |
| Hand-over mark | the takeover replay | the pusher, the dobby | local | source for "let go here" |
| `archive-owner/` tags | the hand-over | people, `adopt --archives` | shared | the only holder of those commits |

### A landing and its push

| Record | Written by | Read by | Kept | Kind |
| --- | --- | --- | --- | --- |
| `Lym-Landing` trailer | the landing merge | `runpusher`, `loomcore` | shared | source, for landings made here |
| `landing.json` | `landingshed` | reports, the dobby | shared | source, for merges made on GitHub |
| `landed-commit` | `landingshed` | the dobby's notice | local | copy, and it can be wrong, below |
| Queue entries and outcomes | `landingqueue` | waiting landings | local | source for the order |
| `move-mark.json` | the queue | the push backstop | local | copy of the trailers |
| Push ledger | `pushledger` | the pusher | local | source for what is owed, can be rebuilt for landings |
| `merge-record.yaml` | the merge flow | the landing, on resume | shared | source for resolved conflicts |
| `refs/held-records/` | the pusher | the pusher | local | source for held commits |

"Has it landed" is said in about eight places.
They answer different questions: landed here, landed on GitHub, pushed, and told to the operator.

### A pause

| Record | Written by | Read by | Kept | Kind |
| --- | --- | --- | --- | --- |
| Pause record of the hub | `tender`, hibernation, `adopt` | about 40 readers | local | source on this machine |
| `pause_intent` in the batten status | `tender pause` | catch-up on any machine | shared | source across machines |
| Holds in `board.json` | `adopt` | the dobby | shared | source |
| `bolt-hold` entries in the pause record | `tenderengine/bolthold.go` | sessions | local | copy of the board's holds |
| Hibernate request | `lym hibernate` | the dobby | local | source, except `owned` |
| The dobby's operator holds | the dobby | the dobby | local | source for a hold on one step |

One pause record cannot replace these: they differ in who may lift them and in which machines see them.

### Sessions and daemons

| Record | Written by | Read by | Kept | Kind |
| --- | --- | --- | --- | --- |
| `reed.json` | `reedengine` | everything that finds a session | local | source |
| `reed-identity` | `reedengine` | the identity check | local | copy, kept where a sandboxed session cannot write |
| Shuttle `run.json` and event files | `shuttleengine` | waits, sends, reports | local | source |
| Creel journal | `creelengine` | mail delivery | local | source |
| Relay, orch and beam state | each daemon | the same daemon | local | source for what was sent |
| Process records | `runproc` | cleanup, starts | local | source |

About 13 places judge whether a process or session is alive, and they do not agree on a reused process id.

### Marks and refs

| Record | Kept | Kind |
| --- | --- | --- |
| `archive/`, `set-aside/` and `rescue/` refs | shared or local | the only holder of their commits |
| `reinterpreted-<id>` | shared | source for "this rewrite has run" |
| `carried-<id>` | local | the same, per machine |
| `Warp-SHA` trailer | shared | source for which commits belong together |
| `fabric-corrindex.json` | local | copy of the trailers |
| `Lym-Bolt-Squash`, `Lym-Record-Replaced` and `Drift-*` trailers | shared | source |

## Bugs met on the way

Each was read in the code, and none was reproduced.

1. `lym tender resume` without a slug lifts the pause of a slug but leaves `pause_intent` in its batten status.
   The run still reads as paused, and the next catch-up pauses it again.
2. `PauseIntent` holds no hold reason, so a hold becomes a plain pause on the machine that takes the run over.
   A bare resume there lifts it.
3. An `adopt` that takes back a run and is killed before the last step, `ActionHandOverMarkDrop`,
   leaves the hand-over mark.
   `movedRun` then skips the run in the next adopt, and the pusher never starts for it.
4. `landed-commit` records the parent's head even when the merge made no commit,
   so the notice can name another run's commit.
5. `FinishCancel` clears only the state and the halt kind, so a cancelled run still shows its last error and wait.
6. `lym fabric diff` uses the nearest earlier commit when the index lacks the exact one.
   It rebuilds the index only when the commit it found is gone.
7. Several records hold a process id without its start time, so after a reboot a reused id reads as a live run.
   This one was known before the study.

One hub's `beam.yaml` holds `autonomy: halts`, a retired value, although its mark says the rewrite has run.
A development build rewrote the file on 2026-12-26, and an edit four minutes later put the old value back.
The mark keeps the rewrite from running again.
The edit was probably made with an older build, so a mark proves that a rewrite ran, not that the file holds new values.

## Looked at and left

- **Replay.** `fabriccore.ReplayRule` and `runReplay` are one engine, about 2,600 lines with its three replayers.
  Each replayer merges a different kind of file.
- **Takeover entry, hand-over mark and archive tags.** Each covers a crash or a late push that the others do not.
- **`pause_intent` beside the pause record.** One travels with the run and the other stops sessions here.
- **`go-stop.json` beside `go-settle.jsonl`.** An open stop and the history of settled ones.
- **`landing.json` beside the trailer.** A merge on GitHub carries no trailer.
- **The queue's outcome record.** It holds the task's head, which a squashed landing does not record.
- **`reed-identity`.** The copy is the point: a session cannot change it.
- **Old `hubs.json`.** One hub is registered only there.
- **`reconcile.go` in `stencilstore` and `yamlengine`.** Everyday work, not migration.
- **The reed watchdog's check for a replaced binary**, 29 lines.
  `selfexec` acts on one sighting, and the watchdog waits for two.
- **Whether the work reached the parent.** `childParentHolds` in `battencli` asks origin only,
  and `parentHolds` in `pairteardown` also asks the local branch.
  A comment says the first is on purpose.

## Not read

- The state on any other machine; every statement about data covers this machine only.
- The moves of retired modules: `configsync/crossmove.go`, `yamlengine/move.go` and `movedkeys.go`, about 535 lines.
  They may be done in every hub as well, but they leave no mark to check.
- The gate farm's and the peer service's own records.
- The browser side of the hub view.
- The bodies of most tests; test figures come from counts of files and named functions.
