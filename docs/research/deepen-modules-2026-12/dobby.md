# Where the dobby and batten ask a reader to know too much

```yaml
date: 2026-12-29
commit: unknown
by: deepen-dobby
status: acted-on
outcome: >-
  Proposals 1 and 2 were built (`one-rule-for-run-slots`, `one-helper-agent-life-cycle`);
  the rest were dropped as small or uncertain gain.
```

## Conclusion

Build it, in part: take proposals 1 and 2, take 4 and 5 when there is room, and treat 3 as optional.
None of them changes what LoomYard does.

**Since the study:** proposal 1 is built, by `725d254a2` (task `one-rule-for-run-slots`).
What this report says of the slot rule describes the code before that landing.
The two possible faults under proposal 2 are fixed, by `31baa1b4d` (task `helper-agents-lost-or-left`):
one watch now restarts all five kinds of agent after a dropped line,
and a dobby whose beam worktree vanished ends that worktree's whole session.
Proposal 2 is built too, by `f6e75423c` (task `one-helper-agent-life-cycle`):
the shared course stands in the type `agentLife` in `internal/dobbyengine/agentrun.go`,
except for the triage agent's start, which `triageagent.Start` keeps for itself.
What this report says of the helper agents and the dropped line describes the code before those landings.

The dobby is the background program that starts tasks, drives their runs and cleans up after them.
Its parts work, but several rules live in many places at once,
so a change to one rule is easy to make in only some of them.
That has happened:

- The rule for which runs take up a place under the run limits is written once for a dobby's own runs
  and again for the other dobbies' runs.
  A fix to the first copy left the second wrong for two days.
- The dobby starts five kinds of helper agent, and each has its own copy of "start it, watch it, stop it".
  A fix for an agent that never receives its instructions reached one kind of the five.

| | Proposal | What it would save | How sure |
|---|---|---|---|
| 1 | One rule for which runs take a place | A change to the rule is made once, and both limits follow it | Strong |
| 2 | One life cycle for the dobby's helper agents | A fix reaches every agent, and a new agent brings only its own work | Strong |
| 3 | Each step of the dobby's round states its own terms | A new step no longer edits the shared loop in four places | Worth trying |
| 4 | Move the dobby's rules out of one 994-line text | Most changes stop editing and rereading that text | Worth trying |
| 5 | Split batten's 635-line wiring function by stage | A change to one stage is read without the others | Worth trying |

This is a study of code and history.
Nothing was built, run or tried, so every saving below is a reading of what past changes touched, not a measurement.

Terms used below:

- **Dobby:** the daemon of one beam worktree or of the prime, in `internal/dobbyengine`.
- **Tick:** one round of the dobby's loop, the function `tick` in `loop.go`.
- **Slot:** a place under `beam.max_runs` (one dobby) or `beam.hub_max_runs` (all dobbies of the hub).
- **Batten run:** the outer run that creates a task's worktree, runs the task in it, lands it and tears it down.
- **Parked run:** a run closed down while it waits on another task.

## Can it be built, and what does that rest on

Yes.
Every proposal gathers code that exists already, inside the package that holds it today.
None needs a new dependency, a new package, a changed record format or a changed command.

That rests on three things read in the code:

- `internal/dobbyengine` may import `internal/boardengine` and may not import a command package.
  Proposal 1 therefore puts the rule in `dobbyengine`, which `battencli` already imports.
- The agents already share a seam, `AgentShuttle` in `tidy.go`, and one deadline function, `agentDeadline`.
  Proposal 2 extends these.
- The three daily jobs already run through one type, `dailyJob` in `dailyjob.go`.
  Proposal 3 follows that pattern.

The history since 2026-11-29 holds 364 commits that touch `dobbyengine`, `battencli` or `beamcli`.
The evidence below comes from those.

## Proposal 1: one rule for which runs take a slot

**Built** by `725d254a2`, with the rule in `internal/dobbyengine/slotrule.go`.

**How sure:** strong.

### Files and problem

The rule is spread over three layers:

- `internal/battencli/dobbyreads.go`: `runTakesNoSlot`, `entryEnded`,
  and a later line that also sets `NoSlot` for a parked run with a dependency pending.
- `internal/battencli/hubslots.go` and `dobbyreadrules.go`: `HubSlots`, `slotPrecheckOf`, `parkedHoldsNoSlot`
  and `countsInHubSlots`, for the runs of the hub's other dobbies.
- `internal/dobbyengine`: `slotsTaken` and `runsInFlight` in `starts.go`,
  `awaitingResume` and `ParkedHoldsNoSlot` in `parked.go`,
  `drivenNoFurther` in `passes.go`, and a filter of its own in `BuildView` in `view.go`.

**Example.**
`5d2c08d60` (2026-11-30) let a parked run give up its slot under `beam.max_runs`.
`HubSlots` went on counting such runs under `beam.hub_max_runs`,
so a run that only waited could hold back a start anywhere in the hub.
`c967b8de2` (2026-12-02) fixed that by adding a second function, `ParkedHoldsNoSlot`, which mirrors the first.

### The change

One function in `dobbyengine` judges one run from plain facts.
The readers gather facts and never judge.
A fact that could not be read is passed as unread, and the function says what an unread fact means.

```text
Before
  own runs      -> runTakesNoSlot + entryEnded + parked line -> RunView.NoSlot
                   -> slotsTaken + awaitingResume             -> beam.max_runs
  view          -> own filter on done and cancelled -> slotsTaken
  other runs    -> slotPrecheckOf -> parkedHoldsNoSlot -> countsInHubSlots -> beam.hub_max_runs

After
  own runs   -+
  view       -+-> SlotFacts -> TakesSlot(facts) -> count
  other runs -+
```

### Evidence

| Landed change | Production files it changed for the rule | With the proposal |
|---|---|---|
| `c967b8de2` parked runs in the hub count | `dobbyreads.go`, `parked.go`, `starts.go`, `loop.go`, `doc.go` | The counting half would not have been needed. The same commit also fixed how a resume reads the hub count, which stays. |
| `abf85362c` a cancelled run takes no slot | `dobbyreads.go`, `passes.go`, `starts.go`, `view.go`, `doc.go` | The slot part is one line in the rule. The view's list and the owed pass still change. |
| `6c1d6be77` a landing held by an action takes no slot | `dobbyreads.go`, `dobbyreadrules.go`, `dobbynotice.go`, `passes.go`, `doc.go` | One new fact and one line. `dobbynotice.go` changes for another reason and stays. |
| `525d89185` a run that does not read still counts | `hubslots.go` and `dobbyreads.go` separately, with `passes.go` and `unreadrun.go` | What an unread fact means is decided once. The listing work stays. |

Both readers must still learn to read a new fact, so a new kind of slotless run keeps touching `battencli`.

**What speaks against it:**

- The hub count stops reading early to save lock and file reads.
  One function over finished facts would lose that,
  unless it can also answer from the facts read so far, as `slotPrecheckOf` does.
- A dobby knows its own passes in flight; an outside reader sees only held locks.
  The fact "being resumed" must stay the caller's to fill.
- The copies differ today in one unread case: a done run whose driver lock does not read is left out of the hub count,
  while one whose owner does not read is counted.
  The first step must keep that difference.

### Risk and guarding tests

The risk is a wrong count, which starts too many runs or none.
Guards today:

- `battencli`: `TestSlotPrecheckOf_JudgesFromTheEntryAndTheState`, `TestDobbyReadRules`, `TestRunTakesNoSlot`,
  `TestEntryEnded`, `TestDobbyReading`.
- `dobbyengine`: `TestStartReady_HubMaxRuns`, `TestStartRules`, `TestParkedRuns`, `TestBuildView`.

### Steps

1. Add `SlotFacts` and `TakesSlot` in a new `internal/dobbyengine/slotrule.go` with a table test of every case,
   and have `slotsTaken` use it.
   Changes `starts.go`, `parked.go`, `slotrule.go`.
2. Have `BuildView` count through it and drop its own filter.
   Changes `view.go`.
3. Have the listing fill facts in place of a judged `NoSlot`.
   Changes `battencli/dobbyreads.go`, `dobbyengine/passes.go` and `standstill.go`, which reads `NoSlot` too.
   The saved run listing holds `RunView` as JSON,
   so check how a listing from an older binary reads before removing the field.
4. Have `HubSlots` count through it, and remove `ParkedHoldsNoSlot`, `countsInHubSlots` and `slotPrecheckOf`.
   Changes `battencli/hubslots.go`, `dobbyreadrules.go`, `dobbyengine/parked.go`.

## Proposal 2: one life cycle for the dobby's helper agents

**Built** by `f6e75423c`, as `agentLife`; the triage agent's start keeps its own copy.

**How sure:** strong on the problem, worth trying on the exact shape.

### Files and problem

`internal/dobbyengine` runs five kinds of agent: the board tidy (`tidy.go`), the describer (`describe.go`),
the friction reflection (`reflect.go`), the piecer (`piecer.go`) and the triage agent (`triageagent.go`).
Together these files hold 2,713 lines, prompts and outcome handling included.
Each repeats the same course: name the engine, render the prompt, start the agent, record it,
stop it if the record fails, look for its report, move the deadline by its usage-limit waits, and stop it.
A person who fixes that course must know all five.

**Example.**
`100ec7dcd` (2026-12-18) found that a provider can drop the line that gives an agent its task.
The agent then sits idle until its deadline.
The change restarts such an agent, and it did so in `triageagent.go` alone.
Its description gives the cause as "Only a waited run types a dropped prompt line again".
The other four kinds start through the same adapter, `runnerAgentShuttle` in `internal/beamcli/dobbyagents.go`,
and none of them checks for a dropped line today.

### The change

One small type in `dobbyengine` owns start, record, deadline, delivery check and stop.
Each agent keeps its prompt, its report format, its record and what follows from an outcome.

```text
Before
  tidy      : start record watch stop + its work
  describer : start record watch stop + its work
  reflection: record start watch stop + its work
  piecer    : start record watch stop + its work
  triage    : start record watch restart stop + its work

After
  tidy, describer, reflection, piecer, triage : prompt, report, outcome
                         |
                    agent life cycle : start, record or stop, deadline, delivery, stop
```

### Evidence

| Landed change | What it had to touch | With the proposal |
|---|---|---|
| `100ec7dcd` restart an agent that never got its line | `triageagent.go`, `loop.go`, `doc.go`, `beamcli/dobbyagents.go` | The check lives in the life cycle, and each agent says whether it wants it. |
| `0863bcfd3` wait out a usage limit | `describe.go`, `tidy.go`, `doc.go`, `beamcli/dobbydeps.go` for the two agents there then | One place. Its shared result, `agentDeadline`, is called from five places today. |
| `712e51340` add the friction reflection | A new `reflect.go` of 438 lines, `loop.go`, `tidy.go`, `geometry.go`, `doc.go`, and two files in `beamcli` | The start, watch and stop parts of the new file are not written again. The rest of the change stays. |

`1946d5254` (piecer) and `bca1e64bf` (triage agent) wrote the same course anew in the same way as `712e51340`.

**What speaks against it:**

- Only five commits between 2026-11-25 and this study touched three or more of the agent files, one of them comments only.
  The gain is in fixes that should have reached every agent, more than in fewer edited files.
- The agents differ in earnest.
  The reflection writes its record before it starts and adds the agent's id afterwards, several piecers run at once,
  and the triage record sits under another lock.
  A type that takes a switch for each difference would be worse than today.
- `fccfc711c` (2026-12-28) already joined how the engine, model and prompt are put together.
  This proposal covers what comes after that.
- The intake agent has a package of its own, `internal/intakeagent`, and is left out.

### Risk and guarding tests

The risk is an agent left running, or one stopped before its report is read.
Guards today: `TestCountLandingsAndTidy`, `TestDescribeStep`, `TestFrictionReflectStep`, the `TestPiecer_*` tests,
`TestTriageAgent`, `TestIntakeTriageFlow_ConcludesAndListsAtEachLevel` and `TestRun_WorktreeGoneExits`.
`100ec7dcd` added its cases for the restart to the file of `TestTriageAgent`.

### Steps

1. Add the life cycle in a new `internal/dobbyengine/agentrun.go`, and move the tidy and the describer onto it.
   Changes `tidy.go`, `describe.go`.
2. Move the piecer and the reflection onto it.
   Changes `piecer.go`, `reflect.go`.
   Stop here if either needs a switch in the shared type.
3. Move the triage agent and its delivery check onto it, with the check on for triage alone.
   Changes `triageagent.go`, `internal/beamcli/dobbyagents.go`.

### Two possible faults seen

**Both fixed** by `31baa1b4d`:
the missing restart for a dropped line, and the agents left running when a beam's worktree vanished.

## Proposal 3: each step of the tick states its own terms

**How sure:** worth trying.

### Files and problem

`tick` in `internal/dobbyengine/loop.go` is 124 lines that call about 40 steps in order.
Three things about a step are known only by reading that function:

- **What a failure does.**
  Ten places end the whole tick, nine log the failure and go on through `stepFailed`,
  two spell the same logging out by hand, and other steps log inside themselves.
- **When it is held.**
  The conditions `scheduling`, `adoptHolds`, `catchingUp` and `moving` are combined anew at several steps.
- **What it remembers.**
  The `daemon` struct has 143 lines of fields, 54 of them failure memories, most belonging to one step each.

Work in the background adds a fourth: `reexecWhenIdle` in `passpanic.go` names each job that a restart would cut short.

**Example.**
`426182d72` (2026-12-11) fixed a board-tidy notice that could not be sent.
Its error ended every tick, so the landing step, the module hook and the clearing of owed passes never ran,
and full passes were started again on every tick.

### The change

Each step becomes an entry with its name, its hold, what its failure does and its work.
Its memory moves into a struct beside the step, as `goalMemory` and `tidyMemory` already are.
The order stays an explicit list.

```text
Before
  tick: if scheduling { if err := a() ... return err; b(); stepFailed(&d.cFailures, ..., c()) } ...
  reexecWhenIdle: teardown? cacheTrim? boltSquash? archiveTagExpiry? passes?

After
  steps: { name, hold, on failure: go on | end the tick because ..., run }
  tick: for each step -> held? -> run -> treat the failure as the entry says
  reexecWhenIdle: any background job in flight?
```

### Evidence

| Landed change | What it edited in the shared loop | With the proposal |
|---|---|---|
| `85bfd4c7d` build cache trim | Seams, two fields, the restart guard and the call | One entry, and the job registers itself as in flight |
| `1620e5926` board squash | The same four | The same |
| `a86320ef3` archive tag expiry | The same four | The same |
| `426182d72` failed tidy notice | A field and the treatment of the error | One word in the entry. The table would have shown the choice, not made the right one. |

All of the first three still change their own file, `state.go` and the wiring in `beamcli`.

**What speaks against it:**

- The order carries meaning, and some steps pass a result to a later one, such as `settleActionStep` to `startActionStep`.
  A table hides that more than plain code does.
- The daily jobs already share `dailyJob`, so the next one costs less than these three did.
- Ending the tick may be right in some of the ten places.
  Which are deliberate was not judged, and changing one changes behaviour, so each needs a decision of its own.

### Risk and guarding tests

The risk is a step that runs under a hold it should respect, or in another order.
Guards today: `TestLoopFlow_LocksWakesReexecsCatchesUpAndExits`, `TestDailyJobsFlow_ExpiresSquashesTrimsTearsDownAndClears`,
`TestRun_TickFailuresLogOncePerEpisode`, `TestRun_DescribeFailureLeavesTheTidyRunning`, `TestRun_CatchUp`,
and in `beamcli` `TestDobbyKeepsTickingWhileOriginIsUnreachable`
and `TestDobbyTellsOfARunWhoseUnreadableRecordStopsEveryTick`.

### Steps

1. Keep the background jobs in flight in one list that `reexecWhenIdle` asks.
   Changes `passpanic.go`, `loop.go`, `leftover.go`, `cachetrim.go`, `boltsquash.go`, `archivetagexpiry.go`.
   This step is worth taking alone.
2. Move the memory of the small steps beside them: the login keep, the farm thread watch and the recurring filing.
   Changes `loop.go`, `logins.go`, `farmthreads.go`, `recur.go`.
3. Put the steps that already log and go on into the list of entries, with order and holds as they are.
   Changes `loop.go`.
4. Put the ten that end the tick into the list, each with its reason written down.
   Changes `loop.go`.
   Stop before this step if step 3 did not make `tick` easier to read.

## Proposal 4: move the dobby's rules beside their code

**How sure:** worth trying.

### Files and problem

`internal/dobbyengine/doc.go` is 994 lines of comment that describe every step's rules, some 34 sections of them.
Of the 197 commits that touched the package since 2026-11-29, 149 also changed production text in this one file.
The repository caps a production Go file at 1000 lines, so the text has six lines left,
and the next change that adds a rule must first cut or move another.

**Example.**
`a86320ef3` added the daily archive tag expiry in a file of its own, `archivetagexpiry.go`,
and also wrote its rules into `doc.go`: 19 lines added and 3 removed.

### The change

`doc.go` keeps what the package is for, what it offers and a map from subject to file.
Each section moves to the header of the file that implements it, and is cut where the function comments already say it.

```text
Before
  doc.go (994 lines): loop, passes, slot rule, piecer, tidy, squash, triage ...
  boltsquash.go     : the code, and part of the same rules again

After
  doc.go        : purpose, what it offers, subject -> file
  boltsquash.go : its rules, then its code
```

### Evidence

| Landed change | Lines in `doc.go` (added/removed) | With the proposal |
|---|---|---|
| `1620e5926` board squash | 24/2 | The rules are written once, in `boltsquash.go` |
| `712e51340` friction reflection | 30/0 | The same, in `reflect.go` |
| `abf85362c` cancelled runs | 4/2 | The rule's own file is edited, `doc.go` is not |

**What speaks against it:**

- It moves text more than it removes knowledge.
  The gain is that a reader of one step reads one step.
- A single text shows how steps interact, which separate headers do not.
  Rules that span steps, such as the holds, should stay in `doc.go`.
- `loop.go` (734 lines), `starts.go` (985) and `knockoff.go` (787) are near the cap themselves.
  A long section may need its file split first.

The cleanup study of December 2026 lists package docs in this area as not read, so it did not keep this file on purpose.

### Risk and guarding tests

No code changes, so no behaviour can.
The risk is a rule lost on the way, and no test guards that; a reviewer must compare the old sections with the new headers.
`pattern/PATTERN-dobby-runs.md` sends readers to the package doc for how a pass runs, and must follow the move.
`cmd/lym/filelength_test.go` guards the cap.

### Steps

1. Move the sections of the daily jobs and small watches: build cache trim, board squash, archive tag expiry, login keep,
   farm thread watch and recurring filing.
   Changes `doc.go` and those steps' files.
2. Move the sections of the agents: tidy, reflection, description rewrite, piecer, triage.
   Do this with or after proposal 2, so the text is moved once.
3. Move the notices and chases, then the parked, paused and leftover sections.
4. Move the slot rule with proposal 1, cut the rest to a map, and update `pattern/PATTERN-dobby-runs.md`.

## Proposal 5: split batten's wiring by stage

**How sure:** worth trying.

### Files and problem

`wire` in `internal/battencli/wire.go` is one function of about 635 lines.
It builds, inside one literal, everything the stages of a batten run call:
creating the worktree (about 120 lines), teardown (40), the inner run (210) and seeding the child run (117).
The file is 1,357 lines and stands on the list of files allowed over the 1000-line cap.
`git log -L` shows 35 commits that changed the function since 2026-11-29.

**Example.**
`508f35a13` (2026-12-16) let a review start from a branch on origin.
Its change to this function sits wholly in the part that creates the worktree,
between closures of the other stages that share its local variables.

### The change

One method per stage returns that stage's part.
`wire` keeps the order and the values the stages share.

```text
Before
  wire(): prime lock, [create ... | teardown ... | inner run ... | seed child ...], paths, seams

After
  wire(): shared values -> Env{ create(shared), teardown(shared), innerRun(shared), seedChild(shared) } -> paths, seams
```

### Evidence

| Landed change | Stage it changed | With the proposal |
|---|---|---|
| `508f35a13` review of an origin branch | Create | Reads the create stage and the shared values |
| `b2b39f6fc` re-step after a beam stop | Inner run, three lines | Reads the inner run stage |
| `cd98a7a7c` resume the current session | Inner run, one line | Reads the inner run stage |

The number of files changed stays the same in all three.
The saving is in what must be read, and it is the whole case for this proposal.

**What speaks against it:**

- Some changes cut across stages: `b2ce64767` changed the same kind of call in several, and would then touch several files.
- The function has already shrunk, and `9087ad37c` alone took 174 lines out of the file.
- The stages share local values, so a careless split replaces one long function with a long parameter list.
- The nil defaults of `NewInnerRun` were kept on purpose by the December cleanup and must stay.

### Risk and guarding tests

The risk is a closure bound to another value than before.
Guards today: `wiring_test.go`, `wire_test.go` and `wire_seams_test.go` in `internal/battencli`.
They were identified by name; how much of each stage they reach was not read.

### Steps

1. Move the inner run's part to a new `internal/battencli/wireinnerrun.go`, and lower the entry for `wire.go`
   in `cmd/lym/filelength_test.go`.
2. Move the create and teardown parts to a new `wirepair.go`, and lower the entry again.
3. Move the part that seeds the child run to a new `wireseedchild.go`.
   The file should then be under the cap, and its entry is removed.

## What the work needs

- **Order:** 1 and 2 are independent of each other.
  Do 4 after them, since they settle where two of its sections go.
  Step 1 of proposal 3 and all of proposal 5 can be done at any time.
- **Size:** 18 steps in all, each meant as one task.
  Proposals 1 and 2 are seven of them.
- **Prerequisites:** none outside the repository.
  `loop.go` and `beamcli/dobbydeps.go` change often, 72 and 79 commits since 2026-11-29,
  so land these steps one at a time to keep conflicts small.

## Largest risks, and what shows each early

| Risk | What shows it early |
|---|---|
| Proposal 1 changes a count in a rare case | The table test in step 1, written from today's answers before any caller moves |
| Proposal 2 grows a switch per agent | Step 2: the reflection and the piecer are the odd ones, so stop there if they do not fit |
| Proposal 3 makes the order harder to see | Step 3, which can be undone before the steps that end the tick are touched |
| Proposal 4 loses a rule | The review of step 1, on the six smallest sections |
| Proposal 5 only moves lines | Step 1: if the inner run needs a long parameter list, stop |

## Does it suit a goal project

Not well; make ordinary tasks of the steps.
The aim is that a change needs less knowledge, and no command measures that.
Green tests show only that nothing broke, and they are green today.

Some steps have a check that fails today and would pass afterwards:

- `wire.go` is under 1000 lines and has no entry in `cmd/lym/filelength_test.go`.
- `ParkedHoldsNoSlot` and `countsInHubSlots` no longer exist.
- `reexecWhenIdle` names no single job.

These prove that a step was done, not that it helped.

## What was not tested

- **No test, build or gate was run.**
  That the steps keep every test green is a judgement from reading.
- **Token or time savings were not measured.**
  The ranking hangs on which files past changes touched and on the faults they fixed.
- **Test coverage was judged from test names and parts of the code.**
  The risk sections hang on it, most of all in proposals 2 and 5.
- **The two possible faults under proposal 2 were not reproduced.**
  Its "strong" hangs on the first of them, that the fix reached one agent of five, which the code shows;
  how often a line is dropped is unknown.
- **What sessions read while making the landed changes was not looked up.**
  The tables name the files each commit changed; what had to be read is inferred from where the rule stood.

## Looked at and dropped

- **Moving the dobby's reading of the hub out of `battencli` into its own package:**
  it uses some twenty helpers from the rest of `battencli`, and would have changed which files a landed change touched in none of the cases tested.
- **One reader value in place of the repeated `prime, geom, parents, pause record` parameters:**
  only `5291e9c07` and `8f917b86b` were found to change a signature for want of it, short of three.
- **Grouping the 91 fields of `Deps` and its wiring in `beamcli/dobbydeps.go`:** a new step needs its seam wired either way.
- **One memory for lines still owed to the orch:** the five kinds differ in when they retry and what they do once sent.
- **The order `arm`, then `wire`, then `loadRouting` in `battencli`:** no landed fault was found that came from it.
- **One table for the daily jobs' schedule:** done already, in `dailyjob.go`.
- **Sharing the driver wiring of batten and loom, and the check whether a lock is held:**
  done already by the December cleanup.
- **The separate marker files of `battenshed`, and the three reads of "the parent holds this work":**
  kept on purpose by the December cleanup.
- **The way `lym batten run` detaches its step loop:** a design choice of the operator's.
