# What makes the board's engine hard to change

```yaml
date: 2026-12-29
commit: 1509aa268
by: deepen-board
status: acted-on
outcome: >-
  Proposals 1 and 2 were built (`one-read-of-the-board`, `one-way-to-open-the-board`);
  the rest were dropped as small or uncertain gain.
```

## The answer

Build the first three of the five proposals below, in order.
Take only the first step of the fifth now, and leave the fourth until the first three stand.

**Since the study:** proposal 2 is built, by `c058bad93` (task `one-way-to-open-the-board`).
What this report says of how a board is opened describes the code before that landing.
A session's board is opened through `hubboard.OpenSession`, and the raddle filing's through `hubboard.OpenFiling`.
Proposal 1 is built too, by `5087d5cb7` (task `one-read-of-the-board`), as `boardengine.Read`.
What this report says of how a board is read, and of `NewDependencies` and `NewGoals`, describes the code before that landing.

**What is hard today.**
The board works, but whoever uses it must know rules that nothing reminds them of.
A program that asks "is this entry still waiting?" gets a wrong answer for waits on another hub unless it asks in one particular way.
A command that files a task skips some of the board's checks unless it opens the board in one particular way.
A warning the board gives reaches the user only if each command passes it on by hand.
A forgotten step gives no error in any of the three cases.

**What would change.**
There would be one way to read the board, one way to open it for a person or an agent, and one report that every write returns.
Commands, config and stored files stay as they are.

**What it would save.**
Mostly faults, and some work per change.
The first two problems have each caused faults.
Two that this study found by reading the code have since landed their fixes:

- A setup step that waits on another hub's entry was never told to the orch (`setup-step-foreign-wait`, commit `97c07f9f1`).
- `lym review` and `lym rewrite new` could file a task under a slug that `lym board upsert` refuses
  (`review-rewrite-skip-slug-checks`, commit `b4cda409f`).

| # | Proposal | How sure | Rough size |
|---|---|---|---|
| 1 | One read of the board | strong | 3 small tasks |
| 2 | One way to open the board for a caller | strong | 3 small tasks |
| 3 | One report from every write | strong on the problem, fair on the gain | 3 small tasks |
| 4 | One ordered list of write rules | worth trying | 4 tasks, one of them delicate |
| 5 | One row per entry field | step 1 strong, the rest a guess | 1 small task, then 2 |

All figures and paths are from commit `1509aa268` of 2026-12-29.
History was read from 2026-11-29 on.
"With the proposal" below is my reading of each commit's diff, not a trial.

## 1. One read of the board

**Built** by `5087d5cb7`.

**Files:** `internal/boardengine/{parentbeam,owners,dependency,goalbudget,foreign,park}.go`,
and the callers in `internal/battencli`, `internal/beamcli` and `internal/actioncli`.

**The problem.**
A caller that decides whether something can start puts the answer together from up to six calls:
`ReadTasks`, `ReadOwners`, `DependenciesAt`, `GoalsAt`, `NewParks` and `RootDrivenBeams`.
Two of them have a twin that looks right and is not.
`NewDependencies(tasks)` and `NewGoals(tasks)` count every wait on another hub as open, whatever the board has recorded.
Only `DependenciesAt(boardDir, tasks)` and `GoalsAt(boardDir, tasks)` use that record.

*Example:* `44a65716c` (a goal project runs without input) moved `dobbyreads.go` and `startguard.go` from `NewGoals` to `GoalsAt`.
In the same commit it added `SetupDue` to `internal/beamcli/dobbytriage.go`, judged with `NewDependencies(tasks)`.
That was the first fault named above, since fixed.

The separate calls also load `board.json` separately.
`DobbyTasks` loads it four times, so a write in between can give it entries and waits from two different boards.

**The change.**

```text
before                                      after
tasks  := ReadTasks(dir)                    board := Read(dir)
owners := ReadOwners(dir)                   board.Tasks    board.Owners
deps   := DependenciesAt(dir, tasks)        board.Waits()  board.Goals()  board.Parks()
goals  := GoalsAt(dir, tasks)
parks  := NewParks(tasks)                   one load; other hubs' record always included
```

`ReadTasks` stays for the many callers that want only the entries.
The two misleading constructors stop being exported.
Tests that build entries in memory use one constructor that takes the entries and the other hubs' record together.

**Evidence.**

| Commit | What it had to read and change | With the proposal |
|---|---|---|
| `029e760bb` waits on other hubs | Added the record, then switched three calls in `battencli/dobbyreads.go`, one in `battencli/accountpick.go` and two in `loomcli/aheadwiring.go` | Those six call changes fall away; the engine's part and the dobby's new lines stay |
| `44a65716c` goal without input | Added `GoalsAt`, switched two callers, and left `dobbytriage.go` on the wrong reading | Neither switch is needed, and the wrong reading cannot be written |
| `a6ede8661` start board actions | `actioncli/hub.go` put together tasks, owners and waits itself | One call in place of three |
| `5291e9c07` stop dead dobbies | Moved the same three reads into the new `battencli/hubslots.go` | One call moves |

**Against it.**
Most callers need only the entries and gain nothing.
`ReadOwners` and `ReadTasks` decode the file in different ways, so joining them needs care.

**Risk and guards.** Low.
`TestForeignWaitsOnTheBoard` and `TestDependenciesPending` in `boardengine`, the `TestDobbyTasks_*` tests and `TestStartGuard_Refuse` in `battencli`,
and `TestActionFlow_OverOneHub` in `actioncli` guard it.
`TestHubIntakeDeps_ReadsTheBoard` covers a setup step that waits on another hub.

**Steps.**

1. Done by `setup-step-foreign-wait`: `dobbytriage.go` reads the waits with `DependenciesAt`.
2. Add the one read to `internal/boardengine`, and move `battencli/dobbyreads.go`, `battencli/hubslots.go`, `battencli/startguard.go` and `actioncli/hub.go` to it.
3. Move `beamcli/dobbytriage.go` and `beamcli/dobbygoal.go`, then stop exporting `NewDependencies` and `NewGoals`, with their tests in `boardengine`.

**How sure:** strong.

## 2. One way to open the board for a caller

**Built** by `c058bad93`.

**Files:** `internal/boardengine/config.go`, `internal/hubboard`, `internal/reviewcli/cli.go`, `internal/rewritecli/cli.go`,
`internal/selfreportcli/propose.go`, `internal/loomcli/raddlewiring.go`.

**The problem.**
The board's config carries its checks as functions that the opener must fill in.
Left empty, most of them pass everything:
no slug is refused, no pair is seen, no run counts as unfinished and no gate call is refused.
There are six ways to open a board, and only `hubboard.SessionConfig` fills in all the checks for a session.

*Example:* `5c53720dc` fixed `lym retro`, whose hand-built config left out five checks,
so it could file a task that `lym board upsert` refuses.
`lym review` and `lym rewrite new` also opened the board the short way, until `b4cda409f` moved both to `hubboard.SessionConfig`.

**The change.**

```text
before                                      after
OpenHub           no checks                 boardengine.OpenHub       lym's own bookkeeping
HubConfig + name  a session, few checks     hubboard.OpenSession      anything a person or agent asks for
HubConfig + some seams                      (raddle filing: a named opener in hubboard)
hubboard.Config, SessionConfig, SetSessionSeams, SetForeignHubSeams
```

A check over the source, like the ones the repository already has, then holds that only `hubboard` sets a session's name on a board.

**Evidence.**

| Commit | What it had to read and change | With the proposal |
|---|---|---|
| `5c53720dc` retro lacks checks | Eight files, to move the session's checks out of `boardcli` and use them in `retrocli` | Not needed: `lym retro` would have had them |
| `029e760bb`, then `0ff86b5f2` six days later | The first added the check of other hubs. The raddle filing did not get it, and the second had to add it in `loomcli/raddlewiring.go` | The filing gets it with the first; the second keeps its changes to the proposal check |
| `fd59cdf94` no draft on a started run | Added the check of unfinished runs in `hubboard`. Boards opened with `HubConfig` still lack it | Every session's write gets it |

**Against it.**
lym's own steps leave the checks out on purpose: a cancel must be able to set a draft.
So `OpenHub`, with its roughly 50 callers, must stay, and choosing the wrong one of two stays possible.
`hubboard` also imports much of the repository.
None of `reviewcli`, `rewritecli`, `selfreportcli`, `loomcli`, `beamcli` or `battencli` is among those imports, so they can use it without a cycle.
`boardengine` itself cannot.

**Risk and guards.** Low to medium.
The commands would refuse what they accept today, which is the purpose, but it is a change the user sees.
The sandbox permission comes along too: a run of a hub that owns this one as a sandbox may file such tasks,
as it now may with `lym review` and `lym rewrite new`.
`TestRetro_FilesAndReleasesTheTaskOfALandedRun`, `TestFile` in `reviewtask`, `TestTaskCreationGuard` and `TestTriageStrandGuard` guard it.
`TestRewriteFilesDividesAndChecks` runs `lym rewrite new`.

**Steps.**

1. Done by `review-rewrite-skip-slug-checks`: `reviewcli` and `rewritecli` open the board through `hubboard.SessionConfig`, each with a case for a reserved slug.
2. Move `selfreportcli/propose.go`. It files only notes, which the slug rule does not judge, and it knows only the hub's path, so it must first resolve a worktree.
3. Give the raddle filing a named opener in `hubboard`, and add the source check. `loomcli/darnwiring.go` and `runpusher/parentseams.go` use `HubConfig` for other ends and stay.

**How sure:** strong.

## 3. One report from every write

**Files:** `internal/boardengine/{siblings,board,rename,queue,projectrelease,goalapproval,goalevaluation,intake,recordupsert}.go`,
`internal/boardcli/{cli,goal,intake}.go`, `internal/hubview/boardwrite.go`.

**The problem.**
A write can have four things to tell: siblings, refused steps, a chosen project and a failed render.
`WriteReport` holds them, but `UpsertResult` and `PromoteResult` copy its fields one by one, `RenameResult` and `PruneResult` hold one of them,
and other methods return the warning as a bare text.
Each command then joins the parts by hand.

*Example:* `c523a1e25` made a failed render visible.
It changed 18 production files, and its own message lists eleven methods that still drop the warning, `SetStatus` among them.

**The change.**

```text
before                                       after
write section -> (any, string, error)        write section -> (result, WriteReport, error)
UpsertResult{Task, Siblings, StepsWarning,   UpsertResult{Task, RecordWarning, WriteReport}
  ProjectNotice, RenderWarning, ...}
each verb: joinNotices(...), joinNotices(..) each verb: printWrite(out, fields, report, own notices)
```

**Evidence.**

| Commit | What it had to change | With the proposal |
|---|---|---|
| `c523a1e25` render warning | 18 production files; 103 lines of `board.go`, 52 of `boardcli/cli.go` | The write section, the report, one printer, the web page and the docs |
| `84b837342` refused steps | 14 files; 69 lines of `cli.go`, 35 of `board.go`, 51 of `siblings.go` | The new rule, one field and one line in the printer; `raddlefile.go` stays |
| `fcbd9f267` chosen project | 8 files; about 10 lines each in `cli.go` and `board.go`, 17 in `siblings.go` | The new rule, one field and one line in the printer |

**Against it.**
The larger part of these changes was made once, and the threading now exists.
The gain comes with the next warning: three were added between 2026-12-11 and 2026-12-25, and none since.
Some verbs leave a part out today, and `set-deps` prints no steps warning.
Each such verb must be checked, or its output changes.

**Risk and guards.** Low. The JSON output must stay the same.
`TestRenderFailureAfterTheSaveKeepsTheWrite` and `TestWriteSiblings` in `boardengine`, `TestCLI` in `boardcli` and `TestBoardWrites` in `hubview` guard it.
I found no test that names the project notice.

**Steps.**

1. Embed `WriteReport` in the result types in `boardengine`, with no change of output.
2. Return the report from the methods that return a bare warning, with their callers in `boardcli`.
3. Print it in one place in `boardcli`, and use the same join in `hubview/boardwrite.go`.

**How sure:** strong on the problem, fair on the gain.

## 4. One ordered list of write rules

**Files:** `internal/boardengine/{board,replay,taskguard,runlock,park,goalapproval,goalevaluation,triageguard,intakeguard}.go`.

**The problem.**
Every write passes one function of about 260 lines, `boardCriticalSectionRollingBack`.
It calls over 20 rules in a fixed order, and each takes its own mix of arguments.
Whoever adds a rule must work out where it goes, which of three versions of "before" it judges,
and which of the board's mode flags (`ownStatusWrite`, `actionRunWrite`, `goalWrite`) switch it off.
The merge of two machines' boards, in `replay.go`, runs a chosen few of the same rules, and nothing but prose in `doc.go` says which.

*Example:* `ee6296cc9` made a lifted park release the drafts it held, and its message accepts that the merge does not.
On the same day `e9bbbbcf2` added it to the merge.

**The change.**

```text
before                                       after
checkRunLocks(holdsMoved, after, vocab, ..)  change := {before, after, moved, session, kind of write}
if !ownStatusWrite { checkRunDrafts(..) }    rules  := ordered list; each row says:
checkRaddleWaits(waitsMoved, after)                    the rule, which kinds of write skip it,
... about 20 more                                      and whether it holds in a merge
```

The rules are plain functions in a list. No interface is needed.

**Evidence.**

| Commit | What it had to change | With the proposal |
|---|---|---|
| `fd59cdf94` no draft on a started run | 40 lines of `board.go`, a new mode flag among them | One row and one kind of write; the claim at a run's start stays |
| `9832621f0` a run agent's status writes | 9 lines of `board.go` beside the rule | One row |
| `99053a558` and `a49e1d38b` merges move waits and holds | 23 and 14 lines of `board.go`, for a second and a third "before" | The moved entries belong to the change; the rules themselves stay |
| `ee6296cc9`, then `e9bbbbcf2` | Two changes for one rule | The row asks about the merge the first time; the code for the merge is still needed |

**Against it.**
A plain new rule costs only three lines in `board.go`, as `e9d3b7622` and `32da8fcb7` show.
What is saved is reading, which I cannot measure.
Several steps change the entries between the checks, so the order matters, and a list can hide that.
The merge judges entry by entry and drops what fails, where a write is refused whole, so few rules could be shared as they stand.

**Risk and guards.** Medium: a rule run in the wrong place could pass a write it should refuse.
`TestTaskCreationGuard`, `TestRunLock`, `TestTriageStrandGuard`, `TestGoalGuards`, `TestUpsertVerbs`, `TestPromoteVerbs`,
`TestFabricReplay` and `TestConcurrentWriterFlow` guard it.

**Steps.**

1. Gather the arguments in one value in `board.go`, with calls and order unchanged.
2. Replace the mode flags by one kind of write in that value: `board.go`, `actionrun.go`, `goalapproval.go`, `goalevaluation.go`, `goalinterview.go`.
3. Turn the calls that only check into a list, leaving those that change entries where they are.
4. Add to each row whether it holds in a merge, with a reason where it does not, and drop the prose from `doc.go`.

Stop after step 2 if `board.go` is not clearly easier to read.

**How sure:** worth trying.

## 5. One row per entry field

**Files:** `internal/boardengine/{task,replay,runlock,events,upsertpayload,actionentry,goalapproval}.go`.

**The problem.**
An entry has over 70 stored fields.
A new one must be added by hand to several lists: what a payload may set, what a merge carries, what a running task locks,
what must be copied, what an event shows and which kinds of entry may hold it.
A field left out of the merge list would be lost between machines with no error.

*Example:* `c6d779b80` added one counter to an action.
Beside the rule itself it edited `task.go`, `replay.go`, `runlock.go`, `events.go` and `upsertpayload.go`, two of them only in comments.

**The change.**

```text
before                                       after
task.go        the field                     task.go    the field
replay.go      a line                        fields.go  one row: key, merge, locked by a run?,
runlock.go     a comparison, a copy                     set by a payload?, how an event shows it
events.go      a key in one of two lists     test       every stored field has a row
upsertpayload  a key and a comment
```

**Evidence.**

| Commit | Lists it edited beside its rule | With the proposal |
|---|---|---|
| `c6d779b80` runner deaths | merge, lock comment, events, payload comment | One row |
| `27a2b4c83` follow-up note, four fields | merge, lock comment, events, payload, action check, rename | Four rows; the rename stays |
| `e32536ed4` lane | merge, lock comment, payload, listing | One row; the listing stays |
| `bf67eead8` ahead of | merge, copy, lock comment, rename | One row; the rename stays |

**Against it.**
Nobody has forgotten the merge list.
I compared the two for 37 fields: 36 entered the entry and the merge list in the same commit, and the one exception, `isolated`, is from before this period.
Today the list lacks only six stored keys: `id`, `slug`, `handle`, `created`, `revised` and `filed_by`, and none of them looks like a mistake.
The edits are mostly one line each.
A row that covers everything may also be harder to read than five short lists.

**Risk and guards.** Low for step 1, medium after it.
`TestFabricReplay`, `TestRunLock`, `TestUpsertFieldAllowlist` and `TestBoardWritesRecordEvents` guard it.
I found no test that holds the lists together.

**Steps.**

1. Add a test in `boardengine` that walks the stored fields and fails for one that is neither merged nor named as left out. No production code changes.
2. Mark in the merge table which fields a run locks, and derive `scopeChanged` in `runlock.go` from it.
3. Derive the event and payload lists the same way, only if step 2 made the code shorter.

**How sure:** step 1 strong, the rest a guess.

## Whether it can be built

Yes.
Each proposal gathers code that exists, inside packages that already depend on each other in the right direction.
This rests on reading the code, the commits named here and the import list of `hubboard`.
No trial was built and no test was run, since the study was to build nothing.

What hangs on that:

- That the behaviour stays the same rests on the tests named under each proposal, which I matched by name and content but did not run.
- What each landed change would have needed is my reading of its diff. The case for 3, 4 and 5 hangs on it most.
- The two faults were read, not reproduced.
- `boardcli` was read less closely than `boardengine`.
- That one load is no slower than four is assumed. `BenchmarkGet` in `internal/boardengine/boardtest` can show the cost of a load.

## What the work needs

- **In place first:** nothing for 1, 2, 3 and step 1 of 5. Proposal 4 is easier after 3, since both change what the write section returns.
- **Parts changed:** mostly `boardengine`, with `battencli`, `beamcli` and `actioncli` for 1, the filing commands for 2, and `boardcli` and `hubview` for 3.
- **Size:** ten small tasks for 1, 2, 3 and step 1 of 5. Proposal 4 is four more, and the rest of 5 two more.
- **Room:** `board.go`, `store.go` and `replay.go` stand at 977, 902 and 995 lines, close to the cap of 1000. Proposals 3 and 4 should shrink the first; new code belongs in files of its own.
- **Timing:** these files change almost daily, so land each step on its own and soon after it starts.

## The largest risks

| Risk | What shows it early |
|---|---|
| A write rule runs in the wrong order and passes what it should refuse (4) | Step 1 alone must leave every guard test green with no test edited |
| A command starts to refuse something people rely on (2) | The cases for reserved slugs |
| A verb's JSON output changes (3) | `TestCLI` and `TestBoardWrites` need an edit |
| The one read decodes owners differently from today (1) | Compare it with `ReadOwners` on a real board in the first change |
| The new shape is no easier than the old (4, 5) | `board.go` or the field lists are not shorter after step 2: stop there |

## Whether it suits a goal project

Proposals 1, 2, 3 and step 1 of 5 suit one, since each has an end that can be checked:

- no package outside `boardengine` calls `NewDependencies` or `NewGoals`;
- a setup step whose wait on another hub is recorded as done reads as due;
- `lym review` and `lym rewrite new` refuse a slug that `fabric.pathspec` reserves;
- only `hubboard` sets a session's name on a board in production code;
- no board method returns a render warning as a bare text;
- a stored field that is neither merged nor named as left out fails a test;
- the tests of `boardengine`, `boardcli`, `hubboard`, `battencli`, `beamcli`, `actioncli` and `hubview` pass.

Proposal 4 does not suit one.
Its aim is that the code is easier to follow, and only a reader can judge that.

## Looked at and dropped

- **The pushed writes** (`writePushed`, `pushedWrite`): already gathered by `9c41e6dcb`.
- **Who owns a run:** already gathered by `633b17094`.
- **The merge of the board and that of heddle:** left on purpose by the earlier study, since the shared rules stand in `entrymerge`.
- **The five payload checks repeated three times in `store.go`:** a small tidy-up inside one file that no caller sees.
- **The size of `boardcli/cli.go`:** long but flat; only `cmd/lym` imports the package, and splitting it would only move code.
- **The separate displays of an entry (listing, README, hub view):** they show different things on purpose.
- **The rename and removal of slugs in other entries** (`rename.go`, `references.go`, `merge.go`): they already stand in few functions, and each follows its own rule.
- **Splitting `boardengine` into packages:** it would move code without hiding more.
- **Replacing `OpenHub` everywhere:** lym's own steps need a board without the session's checks.
