# Hindsight from 2026-12-28 21:00 to 2026-12-29 06:21 UTC

```yaml
date: 2026-12-29
commit: 97c07f9f1
by: hindsight-20261229-062100, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  proposals 1, 2, 5 and 6 are built (`triage-waits-and-drafts`);
  proposal 3 is dropped, and proposal 4 is left to `farm-old-faults`.
```

The stretch ran from 2026-12-28T21:00:00Z to 2026-12-29T06:21:00Z.
The hub hunted for faults in its own code, turned the findings into tasks and landed the fixes.
Every time is UTC.
Counts and durations come from `lym report stretch` for these times, unless the text says they were read in a transcript or in git.

The stretch went well: stops held runs for minutes, and every fix the hunt led to had landed by 02:44.
What it lost was order.
Tasks waited for tasks they shared no changed file with, and finished drafts waited while most places stood free.

## What the figures lack

- Only worktrees that still exist are read, so orch turns, held starts and runs of a beam removed since are missing.
- No record holds how many slots a farm machine has.
- Machine sleep is left out of every interval, but not out of the time a stop held a run.

## The figures

| Hour | Runs in flight | Stops | Orch turns | Gate runs | Queued | Farm slots held | Farm CPUs allowed, fewest |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 21:00 | 6.2 | 1 | 22 | 276 | 17m03s | 0.8 | 20 of 32 |
| 22:00 | 20 | 3 | 23 | 740 | 4h28m06s | 4.4 | 20 of 32 |
| 23:00 | 15.3 | 2 | 16 | 712 | 1h52m25s | 3.8 | 24 of 32 |
| 00:00 | 5.2 | 1 | 6 | 322 | 14m34s | 1 | 24 of 32 |
| 01:00 | 3.7 | 0 | 4 | 281 | 12m36s | 0.8 | 24 of 32 |
| 02:00 | 1.8 | 0 | 1 | 90 | 3m35s | 0.3 | 24 of 32 |
| 03:00 to 06:21 | 1 | 0 | 0 | 0 | 0s | 0 | no data |

The hub has places for 20 runs.
No start was held or refused.

| Stop | Row | At | Held |
| --- | --- | --- | --- |
| `shell-guard-command-prefix` | Code-Burler-Review | 22:15 | 4m03s |
| `autonomy-set-by-task-session` | Darn-Write | 22:19 | 1m00s |
| `uncarried-pass-recorded` | Code-Bouncer | 00:04 | 31s |
| `autonomy-set-by-task-session` | Darn-Write | 22:14 | 29s |
| `verify-pass-over-edited-tree` | Darn-Write | 21:43 | 17s |
| `ts-coverage-folder-untested` | Darn-Write | 23:03 | 12s |
| `uncarried-pass-recorded` | Darn-Write | 23:43 | 4s |

| Orch turns started by | Turns | Time |
| --- | --- | --- |
| typed line | 26 | 20m23s |
| triage mail | 5 | 5m38s |
| draft offers | 4 | 4m46s |
| board tidy | 13 | 3m11s |
| run mail | 8 | 2m02s |
| batched report | 5 | 1m12s |
| notices | 3 | 53s |
| everything else | 8 | 1m28s |

## The moments read

All spans are of the orch's session `031e203a-0dc9-4ced-b320-9336b5b94a31.jsonl` in the worktree `loomyard`.

| Moment | Span | What it covers |
| --- | --- | --- |
| A | 21:33 to 21:42 | the first drafts |
| B | 21:58 to 22:03 | the offer of 34 drafts, the longest turn |
| C | 22:08 to 22:34 | the run count, two stops, triage, a report |
| D | 23:05 to 23:47 | the push notice, tidy mail, the held run |
| E | 00:02 to 02:29 | the last turns |
| F | `contracts/stencils/autonomy/autonomy-kind-draft-offer.md` | the instruction the orch followed in B |
| G | `contracts/stencils/beam/beam-template-board-tidy.md` | the instruction behind the tidy mail in D and E |

## Proposals

### 1. Keep a whole package out of `touches` when the task names files

**Severity:** high.
**Route:** a check.
**File:** `internal/boardengine/touches.go`, shown in the notice of `lym board upsert`.
**Traces to:** moments B and E, 21:58:42 and 00:04:44.

Two tasks overlap when one path lies under the other, so a task that lists a package waits on every task that lists a file in it.
The files each landed commit changed show waits that ordered nothing:

- `origin-down-stops-dobby-tick` waited on `pull-request-text-secret`, because both listed `internal/beamcli`.
  The two commits share no file.
  Its other wait, `start-claim-without-status`, ended at 22:31, and it started at 23:46.
  Three later tasks in `internal/dobbyengine` ran one after another behind it, until 02:07.
- `killed-landing-halts-others` waited on `handover-reset-drops-landing` over `internal/loomcli/landingdeps.go`.
  The two commits share one document and no code.
  It started at 00:46, and its last other wait had ended at 00:20.
  It headed the chain that ended the stretch's work at 02:44.
- `pattern-section-blocks-fixer` listed `internal/loomcli` and waited on three tasks, the last until 02:15.
  It shares no file with any of them.

The check: when `touches` holds a directory and the body names files inside it, the notice lists those files and asks for them instead.
The offer of a draft also marks a wait that rests on a directory alone, so the orch sees which waits are guesses.
It would have caught the first case: that body names only test files in `internal/beamcli`.
It would not have caught the third, whose body names no file at all, so there only the mark in the offer helps.
In the second both tasks named the same file, and no check on paths can tell that one of them would leave it alone.
The cost of a missed overlap is a merge conflict at landing, which a run already resolves.

### 2. Let the module order and offer drafts that are ready

**Severity:** high.
**Route:** code in place of a judgement, and a shorter instruction.
**Files:** `internal/autonomyengine/release.go` and `contracts/stencils/autonomy/autonomy-kind-draft-offer.md`.
**Traces to:** moments A, B and F, 21:39:59 and 21:59:47.

The triage agent had settled its last line at 21:47:33.
The offer of the 34 drafts came at 21:58:33, and they were released at 22:01:53.
The hour had 6.2 runs in flight on average, and 12 of the drafts waited on nothing.

- **The quiet window.**
  An offer goes out only when no draft has changed for 10 minutes (`offerQuietWindow`).
  That protects a draft the orch is still writing.
  Drafts the triage agent made are finished when it settles its line.
  Offer those at once, and keep the window for drafts another session wrote.
- **The order.**
  The offer names overlaps with released tasks only, and leaves the overlaps between its own drafts to the orch.
  The orch wrote its own `jq` comparison of the paths for this, twice in moment B and again at 00:04:37.
  The board already has the rule in code, so the offer can carry the waits ready to accept.
- **The writes.**
  The instruction names `lym board set-deps`, one entry at a time.
  By the transcript, 24 such writes took 1m48s of the 3m25s turn, and 12 writes took 1m39s of the turn at 21:39:43.
  `lym board upsert-batch` writes many entries in one commit.
  Name it in the instruction in place of `set-deps`.

### 3. Ask for the deploy when the operator goes away

**Severity:** medium.
**Route:** code.
**File:** `internal/slackengine/away.go`, where the relay notes that the operator is away.
**Traces to:** moments D and E, 23:10:11 and 02:28:54.

The installed build was `b546bae8d` for the whole stretch, by the build stamps in the records repository.
One commit that had landed before 21:00 lay unused while both of its cases came up:

| Landed, not installed | What happened without it |
| --- | --- |
| `8f917b86b`, no mail for a tidy report that asks nothing | the orch got tidy mail 13 times |
| `8f917b86b`, a line when a farm's threads change | nobody was told of the farm's 20 and 24 CPUs |

The study found no stop that a fix landed before it would have spared.
`0892a0dc4`, which landed at 02:14, answers the cost limit that stopped `autonomy-set-by-task-session` twice.

The orch had asked for the deploy earlier that day and noted not to ask again.
The operator went away at 23:10, and nothing said then that landed fixes were waiting.

When the relay notes that the operator is away and landed commits are not installed, it posts one line:
how many landings wait, and the `%lym deploy` command that releases them.
The command itself is `f320469c3`, which was not installed either.

The autonomy table has no row for the release of a deploy.
A row that gives it to the orch at `auto on` would also have closed the gap.
It is not proposed: the design of `%lym deploy` keeps every agent out of that release on purpose.

### 4. Show the farm's allowed CPUs in `lym gate status`

**Severity:** medium.
**Route:** code.
**File:** the status verb in `internal/gatecli`.
**Traces to:** moments C and D, 22:08:34, 22:14:44 and 23:06:15.

The farm was allowed as few as 20 of its 32 CPUs in the busiest hour, while gate runs queued for 4h28m06s.
The orch looked at 22:08 and found 32 in the newest records, by reading lym's own record files.
It kept 20 runs on that ground and repeated the number at 22:14.
At 23:06 it asked `lym gate status`, saw no queue at that instant and kept 20 again.
That hour queued for 1h52m25s and was allowed as few as 24 CPUs.

The verb prints slots and the queue of the moment, and no CPU count.
It should print the CPUs of the farm's newest run and the time queued in the last hour.
The line of `8f917b86b` tells of a change once; the verb answers the question whenever it is asked.

### 5. Measure the push notice by each branch, not by the period

**Severity:** low.
**Route:** code, with a test row.
**File:** `internal/dobbyengine/pushsummary.go`.
**Traces to:** moment D, 23:05:50 and 23:22:02.

The notice is meant for what has stayed unpushed past a threshold.
Its period lasts while anything at all is owed, and on a busy board something always is.
At 23:05 it named branches owed for 0 to 2 minutes, and the orch spent 40 seconds finding nothing wrong.
The all-clear at 23:22 took another turn.
The notice should list a branch only when that branch has been owed past the threshold.

### 6. Leave triage's own drafts out of the batched report

**Severity:** low.
**Route:** code.
**File:** `internal/dobbyengine/reportflush.go`.
**Traces to:** moments A, C, D and E, 21:33:00, 22:33:10, 23:33:15, 00:33:24 and 01:33:25.

The report's mail says itself that it asks for nothing, and it started five orch turns.
Each time it told of drafts the triage agent had made.
Four of the turns led to nothing, since the orch had already released the same tasks.
The first, at 21:33, led the orch to a needless wait, before any offer had come.
With proposal 2 the offer comes at once, and the report has nothing left to add.
Take this one only together with proposal 2.

## The questions

**What made each hour that stands out differ?**
At 21:00 the hunts were still writing their findings, so few tasks could run.
At 22:00 the 34 drafts were released together and filled every place, and the farm's queue followed.
At 23:00 the same tasks were landing.
At 03:00 and 04:00 no gate ran because no work was left.

**Which stops held a run longest, and who settled them?**
`shell-guard-command-prefix` held for 4m03s, after a review agent left an empty file in the worktree.
The two stops of `autonomy-set-by-task-session` came from a cost limit that earlier landings had already passed.
The figures name the run itself as the settler of all seven.
The open task `trial-files-left-in-worktree` covers the first, so it is no proposal here.

**What started the orch's turns, and which led to nothing?**
Typed lines started the most.
Of the mail, most tidy reports led to no act.
Two did, at 23:33:59 and 01:35:11: each named a fault its landings had left open, and the orch had it fixed.
Today's tidy instruction sends such a matter on only when the agent lists it under `## Left to decide`.
It asks there for notes that need a decision, and does not mention faults a landing left open.
Watch for that once the build is in use.

**When did places stand unused while released work waited?**
From 23:00 to 02:44, behind the waits of proposal 1.
Before 22:02 the work that waited was drafts, which proposal 2 covers.
From 02:44 to 06:21 nothing released was waiting.
The one run in flight was `docs-architecture-figures`, held before its landing so the operator could see its drawings.
The orch had posted them to Slack at 23:38, and the hold kept no other work back.

**Which landed fixes would have spared a stop or a wait?**
See proposal 3.

**Which waits were not needed?**
In the stretch, those of proposal 1.
The audit of waits lists three links among today's tasks, none of them from the stretch:

- `goal-hours-run-past-done` on `one-way-to-open-the-board` is not needed.
  One corrects how hours are counted, the other how the board is opened.
- `dossier-leaves-once-filed` on `one-way-to-open-the-board` is not needed by what either body says.
  The task has two other waits, so dropping this one alone may start nothing sooner.
- `landing-fixer-change-unnamed` on `gate-and-ruling-call-gaps` is not needed by what either body says.
  Its other wait, on `landing-closing-sequence`, works on the landing too and should stay.

**Where did the orch choose wrongly, given what it could see?**

- At 22:15 it took up the longest stop on mail that said it asked for no step.
  It deleted the stray file and resumed the run, and the answer was that the run was already going.
  The deletion was harmless: it had first checked that the file was empty and untracked, and which command had made it.
- It wrote board entries one by one when one command could write them all, as its instruction told it to.
- It corrected needless waits well when it saw them, at 21:33, 22:18, 23:33 and 00:04.

## Questions with no answer

- Whether the farm's fewer CPUs lengthened the queue: the figures give the fewest allowed per hour, not for how long.
- Who or what changed the farm's CPU count.
- How much earlier the last landing would have come without the waits of proposal 1, since places and the farm were full for part of the time.
