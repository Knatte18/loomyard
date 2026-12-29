# What makes fabric's engine hard to use and change

```yaml
date: 2026-12-29
commit: 1509aa268
by: deepen-fabric
status: acted-on
outcome: >-
  Proposals 1 and 2 and steps 1 and 2 of proposal 3 were built
  (`one-way-to-publish`, `unasked-removal-keeps-work`, `one-way-to-commit-records`);
  the rest was dropped as small or uncertain gain.
```

## Conclusion

Build it, but as four separate tasks and not as another redesign.
Start with the first two, which guard against publishing secrets and against deleting work.
Their evidence is strongest.

**Since the study:** proposal 1 is built, by `36743e798` (task `one-way-to-publish`), in `internal/fabricengine/publish.go`.
What this report says of how a commit is sent to origin describes the code before that landing.
Proposal 2 is built, by `f72a0e9e0` (task `unasked-removal-keeps-work`).
What this report says of the removal of a pair describes the code before that landing.
Steps 1 and 2 of proposal 3 are built too, by `290b07f37` (task `one-way-to-commit-records`).
Step 3 is not: commits made under a lock the caller already holds for more than the commit,
such as the merge, the re-anchor and the takeover entry, stay as they were.

Fabric keeps two sides of every task in step: the code, and the records of how the work went.
A third checkout, the board, holds the task list.
Its engine is large, but size is not what makes changes costly.
The cost is that four safety rules have no single home:

- Everything sent to origin must first be searched for secrets.
- A removal nobody asked for must not delete work that exists nowhere else.
- A commit to the records or the board must not pick up files that an interrupted operation left half written.
- Every call to origin must respect a pause.

Today each place that pushes, removes, commits or calls origin has to remember the rule itself.
When a rule was added or sharpened last month, somebody had to find every such place.
Three of the four rules needed one or more follow-up changes for places the first change left out.

The four proposals give each rule one way in, so that a new place gets the rule without knowing it.
In the landed changes checked, that would have saved edits in up to seven files of one change,
and made two or three follow-up changes smaller or needless.
They save few lines of code; the gain is fewer places to search and fewer places to forget.

| | Proposal | How sure |
|---|---|---|
| 1 | One way to send a commit to origin | strong |
| 2 | An unasked removal keeps work unless told otherwise | strong |
| 3 | One way to commit to the records or the board | strong for the short commit functions, worth trying for the rest |
| 4 | A call to origin must name its context | worth trying |

**Why this is no repeat of the redesign** in `docs/research/speed/fabric-engine-redesign-2026-12.md`:
that work moved *decisions* out of the engine into `internal/fabriccore`, and gave each kind of action one runner.
It left alone what must happen around an effect, such as a push or a commit, and that is all these proposals touch.
None moves a rule into the core.
That was tried further in `77ef2fb2f` and taken back in `f760f6bab`, since it added thousands of lines.

All figures were read at commit `1509aa268`, 2026-12-29, over the history since 2026-11-29.
In file counts, tests are left out.
A file named without a directory stands in `internal/fabricengine`.

## 1. One way to send a commit to origin

**Built** by `36743e798`.

**Files:** `secretfiles.go`, `pushcheckout.go`, `archive.go`, `ownerarchive.go`, `rescue.go`, `runners.go`,
`handover.go`, `pushclassified.go`, `takeoverwrite.go`, `boltpushretry.go` and `remoteteardown.go`.

### The problem

A caller that pushes must know four things:

- to look up where on origin this repository keeps its branches and tags (`originNamespaceAt`);
- to check the commit for secrets (`refuseSecretFiles` or `holdsPublishableCommit`);
- to send that checked commit, not the branch, which may have moved since;
- to tell a refusal over a secret from a failed push.

`PushRescue` in `rescue.go` does the first three by hand.
`runPush` in `runners.go` does them again, but with a `Path` set it "checks nothing" and trusts that an earlier read did.
`runRefCreate` in `handover.go` also pushes unchecked and trusts an earlier read, without saying so.
`archiveOwnerTip` checks, and then calls `pushArchiveTag`, which checks the same commit again.
Nothing stops a new push from leaving the check out.

**Example:** `abefe035a` widened the check from file names to file contents, and from code to records and the board.
The check itself is in `secretfiles.go`.
The change still had to add, widen or reroute it at the pushes in `archive.go`, `boltpushretry.go`, `pushclassified.go`,
`rescue.go`, `runners.go` and `takeoverwrite.go`.

### The change

Add one file, `publish.go`, with the only functions of the engine that send commits:
one for a branch, one for a tag and one for a leased move.
Each looks up the namespace, checks the exact commit and sends it.
On a refusal it returns an error that wraps `ErrSecretFile`.
The run's reader remembers which commits it found clean,
so a commit that a rule has already asked about is not checked twice.

```text
Before                                      After

rescue ------ namespace, check, push        rescue ------+
archive tag - namespace, check, push        archive tag -+
owner tag --- check, then archive tag       owner tag ---+--> publish.go --> gitrepo push
hand-over --- push (check elsewhere)        hand-over ---+    namespace, check once,
runPush ----- check, or none with Path      runPush -----+    send the checked commit
retry ------- check, push                   retry -------+
```

### Evidence

| Landed change | What it had to touch | With the proposal |
|---|---|---|
| `abefe035a`, secrets in content | 17 engine files | the six push files above need no change of behaviour |
| `77e79210a`, secret file names | 12 engine files | `rescue.go` needs none; callers that keep a commit local still change |
| `57015a52c`, one repository for code and records | 21 engine files | the namespace lookups beside the pushes in `archive.go`, `pushclassified.go`, `recordsgit.go` and `takeoverwrite.go` fall away |

`57015a52c` landed on 2026-11-21, before the window; it is counted because it changed the other half of the same ritual.

### What speaks against it

- Some callers need the answer before they act.
  An archive tag that holds a secret stays local, a hand-over goes on without it, and the push rule reports the commits.
  So `holdsPublishableCommit` and `readUnpushed` stay as questions; the proposal only makes the push itself safe.
- Two pushes must stay outside, each with a stated reason:
  - The board squash (`runBoltSquashPush`) rewrites old history under new commit names.
    A check there would read all of it again, and could refuse over text origin already holds.
  - The seed of a new clone has its own refusal text and its own rollback.
- `lym fabric git-push` stays as it is, since it checks the arguments of a push made by hand.

### Risk and guards

The risk is a push that is refused, or sent to the wrong place, where it was not before.
Guards today: `TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection`,
`TestPushRescue_KeepsARescueBranchCurrentAndOpensANewOneOverARewrite`,
`TestRemove_ArchivesTheRecordsTipAndTearsThePairDown`, `TestTakeOverRun_MovesARunToThisMachineOrRefusesWithNothingMoved`,
and the hand-over tests of `internal/pairteardown`.
By their own texts, `77e79210a` and `abefe035a` left untested the check of a parent branch's tip in a hand-over,
the notice of a withheld tag, and the check of a clone's seed.

### Steps

1. Add `publish.go`, and move `pushCheckout`, `pushCheckedTip` and the push of `PushRescue` onto it.
   Changes `internal/fabricengine/` (`publish.go`, `pushcheckout.go`, `secretfiles.go`, `rescue.go`).
2. Move the archive tags onto it, and drop the second check of an owner archive.
   Changes `internal/fabricengine/` (`archive.go`, `ownerarchive.go`).
3. Let the reader remember clean commits, and move `runPush`, `runRefCreate` and the push retries onto it.
   Changes `internal/fabricengine/` (`snapshotread.go`, `runners.go`, `handover.go`, `pushclassified.go`).
4. Forbid `gitrepo`'s push methods elsewhere in the engine,
   with the squash, the seed and `destroy.go` listed with reasons.
   Extend the scan `TestNoDestructiveBypass_FabricengineProductionSource` already makes.
   Changes `cmd/lym/destructiveguard_test.go`, `pattern/PATTERN-fabric-boundary.md`.

**How sure: strong.**

## 2. An unasked removal keeps work unless told otherwise

**Built** by `f72a0e9e0`.

**Files:** `internal/pairteardown/` (`teardown.go`, `removal.go`, `leftover.go`, `handover.go`, `originseams.go`),
`internal/beamcli/dobbyrules.go`, `internal/battencli/cancel.go`, `internal/fabriccli/remove.go`,
and `unsavedwork.go` in the engine.

### The problem

A pair is a task's two checkouts, code and records.
The engine refuses to remove a pair that holds unsaved work, unless the caller sets `Force`.
`Force` then switches off every check at once, the one for work inside a submodule included.
The automatic clean-ups set it because they have already saved the pair's own files,
but that saving does not reach into submodules.
So each of them must also remember a second flag, `KeepSubmoduleWork`, or a check of its own.
The comment on the flag says so:
"Set it for a forced removal no operator asked for, since Force skips that check and a snapshot does not cover the work."
A caller that forgets loses work, and nothing warns.

**Example:** `f3584d1ab` added the submodule check to four callers.
Its own text then named three more that "still delete a submodule's unpushed work".
`caaf33801` fixed those the same day, with a new flag and edits in three more places.

### The change

Turn the default round.
A forced removal in `internal/pairteardown` keeps submodule work,
unless the request says that an operator chose to discard it.
Only two callers say so: `lym fabric remove --force` and the cancel of a run.

```text
Before                                         After

fabric remove --force   Force                  fabric remove --force   Force, DiscardSubmoduleWork
cancel                  Force                  cancel                  Force, DiscardSubmoduleWork
ended run               Force, Keep            ended run               Force
cancelled leftover      Force, Keep            cancelled leftover      Force
landed review           Force, Keep            landed review           Force
orphan, bench,          Force and a            orphan, bench,          Force
  handed-over pair        check of their own     handed-over pair

A forgotten flag deletes work.                 A forgotten flag keeps the pair.
```

### Evidence

| Landed change | What it had to touch | With the proposal |
|---|---|---|
| `c48395176`, a removal without force refuses over hidden work | 10 files | its new check would have covered the automatic removals as well, had the default stood then |
| `f3584d1ab`, submodule check for four callers | 7 files | the check goes into `teardown.go` once; `leftover.go` and `handover.go` change only how they report a kept pair |
| `caaf33801`, the three callers left out | 8 files | no edit in `originseams.go`, `removal.go` or `dobbyrules.go`; the new error texts remain |

### What speaks against it

- Most of the change lies in `internal/pairteardown`, outside the three packages studied.
  The study `deepen-loom` covers a run's landing, so its result should be read before this is started.
- The early checks must stay where they save something.
  `RemoveHandedOverPair` checks before it ends any process.
  The orphan and bench removals check before they archive, so that a pair that stays gets no new tag.
  Those calls remain, but forgetting one then costs an extra tag or an ended process, and no longer the work.
- The faults are fixed today, so this guards the next caller and mends nothing now.

### Risk and guards

The risk is a pair that stays although the operator asked for it to go,
or a change to what the refusals do to a run.
Guards today: `TestRemovalsOfAReviewPair`, `TestRemoveOrphanPair`, `TestRemoveBenchPairs`
and `TestHandOverOwnedElsewhere` in `internal/pairteardown`, and `TestTeardownFlow` in `internal/beamcli`.
They give pairs a commit only a submodule holds, and cover a cancel that must still remove the pair.
No case found gives `lym fabric remove --force` such a pair; step 1 should add one.

### Steps

1. Replace `KeepSubmoduleWork` by its opposite, `DiscardSubmoduleWork`, and set that for the two operator removals.
   Changes `internal/pairteardown/`, `internal/fabriccli/remove.go`, `internal/battencli/cancel.go`,
   `internal/beamcli/dobbyrules.go`, `pattern/PATTERN-pair-remote.md`.
2. Drop the checks in `leftover.go` and `handover.go` that the removal itself now makes,
   and keep the early ones named above.
   Changes `internal/pairteardown/`.

**How sure: strong.**

## 3. One way to commit to the records or the board

**Steps 1 and 2 built** by `290b07f37`.

**Files:** `recordsgit.go`, `commitweftpaths.go`, `commit.go`, `anchormarker.go`, `takeoverwrite.go`, `pull.go`,
`remove.go`, `bolt.go`, `shortnamecommit.go`, `stencilcommit.go`.

### The problem

A function that commits to the records must know to:

- make the lock directory, and take the write lock in it;
- refuse while files of an interrupted branch move lie half written (`refuseHalfMoved`), before it writes its own;
- commit only its own paths, under the right anchor directory;
- add the commit to the list of what the command changed.

A board commit has the same steps with another lock and another guard (`refuseHalfMovedBoard`).
`commitRecordsPaths` already gathers all of it for plain records commits,
and `Bolt.CommitWritten` does so for the board, except that it records nothing.
Beside them, `commitAnchorMarker`, `CommitEmptyWithTrailers`, `CommitShortname`, `CommitSeededStencils`,
`runReanchorCommit`, `runCorrespondenceCommit` and `runTakeoverEntryCommit` each spell out their part of the steps.

**Example:** `cf8d79e3d` added a guard against half-moved files to the board commits in `bolt.go`.
It left out `CommitShortname` and `CommitSeededStencils`, which commit to the same board.
`04cb91d2a` added it there a day later, and extended it to the records in five more files.

### The change

Two functions, one per checkout, that take a function which writes the files and returns their paths.
Each takes the lock, checks, runs the write, commits those paths and records the commit.
A second form serves a caller that already holds the lock.

```text
Before                                  After

anchor marker   lock, guard, write,     anchor marker --+
                commit, record          trailers -------+
trailers        lock, guard,            plain paths ----+--> commitRecords(write)
                commit, record          takeover entry -+      lock, guard, write, commit, record
shortname       lock, guard, write,
                commit, record          shortname ------+
stencils        lock, guard,            stencils -------+--> commitBoard(write)
                commit, record          board files ----+      the same, for the board
```

### Evidence

| Landed change | What it had to touch | With the proposal |
|---|---|---|
| `cf8d79e3d`, guard on board commits | four functions in `bolt.go`; two commit functions missed | one place, and none missed |
| `04cb91d2a`, guard on every commit | 17 files | no edit in `anchormarker.go`, `commit.go`, `commitweftpaths.go`, `recordsgit.go`, `shortnamecommit.go`, `stencilcommit.go` or `takeoverwrite.go`, beyond the shared function |
| `eb8fa4287`, a long wait for the board lock is logged | 23 files | no edit in `shortnamecommit.go` or `stencilcommit.go` |

`eb8fa4287` also shows that the shape works.
It made records commits unsigned where the repository handle is opened (`openCheckout`),
"so no commit site has to ask for it".

### What speaks against it

- `cuts-fabric-engine.md` left "Taking the records write lock, or a pair's teardown lock, written out at several places"
  as it was, since "a helper saves about 30 lines each".
  A helper for the lock alone would still be too little.
  This proposal gathers the guard, and its evidence landed on 2026-12-27 to 2026-12-29.
- Verbs that run through a rule hold the lock over reads as well as the commit (`commit.go`, the merge, the pull).
  They can only use the second form, so they gain less.
- Some checks must stay: a pull asks before it moves the code side,
  `internal/boardengine/board.go` asks before it saves,
  and `internal/hubevents/record.go` asks before it appends to a log.
- The stencil commit is given files already written, so it must name them to the guard as its own.

### Risk and guards

The risk is a commit that takes in another writer's files, or a lock taken twice, which would hang.
Guards today: `TestReplay_AFailedMoveNeverLandsItsHalfWrittenFiles`,
`TestCommit_CommitsOnlyTheNamedPathsAndRecordsEachCommit`,
`TestRecordsWriteLock_CommitAndMergeInJudgeWhatHappenedWhileTheyWaited`,
`TestCommitSigning_OnlyACodeCommitRunsTheUsersSigningProgram`,
and `TestPushReplayFlow` in `internal/boardengine`.
By the text of `04cb91d2a`, no test runs the refusals of the merge, re-anchor, anchor-marker and takeover-entry commits,
nor of `CommitEmptyWithTrailers`.
With one shared function, one test covers those that use it.

### Steps

1. Move the shortname and stencil commits onto one board function with `Bolt.CommitWritten`.
   Changes `internal/fabricengine/` (`bolt.go`, `shortnamecommit.go`, `stencilcommit.go`).
2. Let `commitRecordsPaths` take a write function, and move the anchor marker and the trailer commit onto it.
   Changes `internal/fabricengine/` (`commitweftpaths.go`, `anchormarker.go`, `recordsgit.go`).
3. Move the commits made under a held lock onto the second form: takeover entry, re-anchor and merge.
   Changes `internal/fabricengine/` (`takeoverwrite.go`, `pull.go`, `commit.go`, `recordsgit.go`).

**How sure: strong for steps 1 and 2, worth trying for step 3.**

## 4. A call to origin must name its context

**Files:** `snapshotread.go`, and the engine files that fetch from, list or push to origin;
`internal/gitrepo/` (`gitrepo.go`, `push.go`, `pull.go`, `remotelisting.go`, `remoterefslock.go`, `tagdelete.go`).

### The problem

The background daemon runs several tasks in one process.
Each task's calls to origin must carry that task's context, so that a pause holds them and a cancel ends them.
The engine opens a repository through a reader, `newSnapshotReader()`, made at about 150 places.
Whoever goes to origin must also set `reader.network`, which happens at 14.
A reader without it still works.
Its calls go out under the process's own settings, and in the daemon a pause misses them.
Nothing in the code tells a call that needs no context from one that forgot it.

**Example:** `0d862c408` gave tasks their context.
Its text lists eleven kinds of call it did not reach, and says of one it did:
"No test fails if `reader.network = ctx` alone is removed from `runHandOver`".

### The change

Move the methods of `gitrepo.Repo` that reach a remote onto a small type that only `repo.Origin(ctx)` returns.
A call to origin that names no context then does not compile.
A caller that means the process's own settings writes `context.Background()`, which a reviewer can see.

```text
Before                                  After

reader := newSnapshotReader()           reader := newSnapshotReader()
reader.network = ctx   // easy to omit
reader.repo(dir).Fetch()                reader.repo(dir).Origin(ctx).Fetch()
```

### Evidence

| Landed change | What it had to touch | With the proposal |
|---|---|---|
| `0d862c408`, tasks carry a context | 6 engine files | not smaller, but the compiler lists every call left out |
| `0640d281d`, five calls left out | 25 files, 2 in the engine | the call sites need no search; the passing of the context remains |
| `255c945f4`, four more left out | 12 files, 7 in the engine | the same |
| `4d360175e`, a cancel must end the calls | 17 engine files | the missing contexts are visible; the lock waits it also changed are not covered |

### What speaks against it

- It is one pass over some 80 calls in about 30 engine files, for a rule that has shown no new miss since 2026-12-23.
- It saves the search, not the edits: a context must still be passed down to each call.
- It cannot tell a right `context.Background()` from a lazy one.

### Risk and guards

The risk is low, since behaviour stays the same while each call keeps the context it has today.
What it guards is weakly tested: `0d862c408` says that no test drives a whole task under a live pause.
The broad engine tests cover the calls themselves.

### Steps

1. Add `Origin(ctx)` to `gitrepo.Repo` beside the present methods,
   and move the fetches and listings of the engine onto it.
   Changes `internal/gitrepo/`, `internal/fabricengine/`.
2. Move the pushes and remote deletions, and the callers outside the engine.
   Do this after proposal 1, which leaves few push calls to move.
   Changes `internal/gitrepo/`, `internal/fabricengine/`, and what `go build` names.
3. Remove the old methods and `reader.network`.
   Changes `internal/gitrepo/`, `internal/fabricengine/`, `pattern/PATTERN-gitrepo-client-boundary.md`.

**How sure: worth trying.**
Do it when the next change touches these calls anyway.

## Whether it can be built, and what that rests on

Yes, all four, by reading the code and the diffs and texts of the landed changes.
There was no trial: nothing was built and no test was run.

- Proposals 1 and 3 extend functions that already exist and are in use:
  `pushCheckedTip`, `commitRecordsPaths` and `Bolt.CommitWritten`.
- Proposal 2 inverts one flag that is a few days old and has few callers.
- Proposal 4 is a mechanical move that the compiler checks.

## What the work needs

- **In place first:** nothing for 1 and 3.
  For 2, the result of `deepen-loom`; for 4, proposal 1.
- **Parts changed:** the engine for 1 and 3, `internal/pairteardown` and its callers for 2,
  and the engine with `internal/gitrepo` for 4.
- **Rough size**, estimated from the code read:
  a few hundred changed lines each for 1 and 3, under 200 for 2, and several hundred short edits for 4.
  The steps above are twelve small tasks, each landing with every test green.

## Largest risks, and what shows each early

| Risk | What shows it early |
|---|---|
| A push is refused where it went through before | step 1 of proposal 1, with `TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection` and the rescue test |
| Remembering clean commits lets a changed commit through | a commit's name changes with its content; a test that adds a commit between the check and the push shows it |
| An operator's forced removal starts to refuse | a new case for `lym fabric remove --force` over submodule work, written first |
| A lock is taken twice and a command hangs | `TestRecordsWriteLock_CommitAndMergeInJudgeWhatHappenedWhileTheyWaited`, run after each step of proposal 3 |
| The shared functions grow a flag per caller and become as hard as what they hide | a function that needs a third option after two callers moved; then stop, and leave the rest as they are |

## Whether it suits a goal project

Partly.
Proposals 1 and 4 suit one, since their end state can be checked by a run:

- **Proposal 1:** the source scan finds no push call of `gitrepo` outside `publish.go` and the listed exceptions,
  and the engine and `internal/pairteardown` tests pass.
- **Proposal 4:** the engine and all other packages build with the old methods removed, and their tests pass.

Proposals 2 and 3 suit ordinary tasks better.
Their tests can show that behaviour is kept,
but whether the early checks and the held-lock commits ended up in the right place needs a reader's judgement.

## What was not tested

- No proposal was tried in code.
  The savings in the evidence tables are read from the diffs: which edits served only the repeated rule.
- That a reader can remember clean commits without a wrong answer rests on reading `unpublishedSecretCommits` alone.
  If it fails, proposal 1 still holds, but some commits are checked twice.
- That step 1 of proposal 2 keeps every present behaviour rests on reading the callers of `pairteardown.Request`.
- The other studies of the project `deepen-modules` were not finished, so an overlap with their results was not checked.

## Looked at and dropped

- **The `Action` struct**, whose many fields serve every kind of action:
  `action.go` and `runners.go` do change together, but `PATTERN-decision-cores` asks for this shape,
  and typed actions would still touch both.
- **More rules into `internal/fabriccore`:** tried in `77ef2fb2f` and taken back in `f760f6bab`.
- **One way to move a local branch** (the resets in `destroy.go`): the moves stand in one file behind one gate,
  and last month's faults each lacked a different guard.
- **One way to ask whether origin exists** (`RemoteURL`, where some callers read any error as "no origin"):
  only two landed changes, `d01ccbdee` and `e3e34ddf6`, would have gained.
- **The throwaway recorder and options that outside callers pass to `CommitAnchoredPaths`:**
  no landed change was found that it made harder.
- **`ConfigDirs` and the path helpers**, the engine's most used exports: they seldom change.
- **Splitting the engine package by size:** no landed change was found that a split alone would have made smaller.
- **Finding the main checkout** (`PrimeName` with `ResolveWorktree`): left on purpose by the code cuts.
- **The adapters in `fabriccli`, the executors with one caller, the three replayers and the copies of `gitrepo` types:**
  cut or left on purpose by the code cuts.
- **Reading archived records under a subdirectory anchor** (`f83775ec5`): already gathered in `AnchoredRecords`.
- **The default for untracked files in a status read** (`78193087c`): already solved at the edge of `internal/gitrepo`.
