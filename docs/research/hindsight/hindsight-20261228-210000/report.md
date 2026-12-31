# Hindsight from 2026-12-28 08:00 to 21:00 UTC

```yaml
date: 2026-12-31
commit: c65337f8f
by: hindsight-20261228-210000, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; proposals 1 and 3 are built (`waits-nobody-needs`), and proposal 2 is left.
```

The stretch ran from 2026-12-28T08:00:00Z to 2026-12-28T21:00:00Z.
Most of its runs were cuts of unused code, tied to each other by long chains of waits.
Every time is UTC.
Counts and durations come from `lym report stretch` for these times, unless the text names another source.

Little went wrong inside the runs, but places stood empty all day.
At most 6.5 runs were in flight on average in any hour, of 20 places,
and several of the waits that held the rest back rested on a shared directory and no shared code.

## What the figures lack

- **Stops.**
  The report says there were none, which is wrong: 11 runs stopped for a review escalation.
  Proposal 2 gives the cause.
  The stop figures below come from `lym report timing` and the runs' transition commits.
- **Fixes landed.**
  The report says there were none, though tasks labelled `bug` landed, such as `farm-window-q-key-by-accident`.
  It also compares landings with the build installed when the report is made, not with the build of the stretch.
  The study `hindsight-20261230-050000` proposes a repair for both, so this report does not.
- Only worktrees that still exist are read, so orch turns, held starts and runs of a beam removed since are missing.
- No record holds how many slots a farm machine has.

## The figures

| Hour | Runs in flight | Orch turns | Gate runs | Queued | Farm slots held | Farm CPUs allowed, fewest |
| --- | --- | --- | --- | --- | --- | --- |
| 08:00 | 4.5 | 37 | 185 | 8m24s | 0.8 | 32 of 32 |
| 09:00 | 5.2 | 24 | 369 | 17m43s | 1.4 | 32 of 32 |
| 10:00 | 4.9 | 26 | 214 | 13m48s | 0.7 | 32 of 32 |
| 11:00 | 3.8 | 15 | 294 | 15m06s | 1.1 | 32 of 32 |
| 12:00 | 1.6 | 11 | 135 | 6m17s | 0.4 | 32 of 32 |
| 13:00 | 2.2 | 13 | 152 | 7m06s | 0.5 | 32 of 32 |
| 14:00 | 3.5 | 6 | 134 | 7m54s | 0.7 | 20 of 32 |
| 15:00 | 6.5 | 14 | 243 | 16m53s | 2.2 | 8 of 32 |
| 16:00 | 4.8 | 8 | 175 | 21m22s | 2.9 | 8 of 32 |
| 17:00 | 2.5 | 1 | 125 | 6m25s | 0.5 | 20 of 32 |
| 18:00 | 1 | 7 | 24 | 50s | 0.1 | 20 of 32 |
| 19:00 | 1.8 | 15 | 137 | 5m44s | 0.4 | 20 of 32 |
| 20:00 | 1.8 | 12 | 121 | 5m29s | 0.5 | 20 of 32 |

No start was held or refused.

`lym report timing` gives each run's time in review escalation, 1002 seconds in all:

| Run | Held by review escalations |
| --- | --- |
| `cuts-old-dobby-records` | 183 s, over two stops |
| `cuts-process-and-locks` | 134 s, over two stops, both before 08:00 |
| `percent-lym-commands` | 119 s |
| `research-files-followup-note` | 100 s, over two stops |
| `dobby-tells-what-matters` | 99 s |
| `cuts-farm-releases` | 69 s |
| `cuts-gate-reports` | 67 s |
| `cuts-gate-scopes` | 64 s |
| `verify-gate-missing-toolchain` | 58 s |
| `run-record-keeps-old-session-id` | 55 s |
| `cuts-launch-wiring` | 54 s |

## The moments read

All spans are of the orch's session `031e203a-0dc9-4ced-b320-9336b5b94a31.jsonl` in the worktree `loomyard`.

| Moment | Span | What it covers |
| --- | --- | --- |
| A | 08:44 to 08:51 | the stop of `cuts-old-dobby-records`, and a context cycle |
| B | 09:34 to 09:59 | the longest turn, and two context cycles |
| C | 10:44 to 10:46 | a handoff before a cycle |
| D | 12:34 to 12:35 | two starts after a wait |
| E | 13:43 to 13:47 | mail from another hub, and questions on file watches |
| F | 14:23 to 14:24 | a question from `cuts-old-config-rewrites` |
| G | 14:48 to 15:01 | the farm's CPUs, and a fix that waited on cuts |
| H | 15:12 to 15:22 | a bug report from another hub, and a second such fix |
| I | 16:03 to 16:22 | farm questions from another hub, and the deploy |
| J | 18:07 to 18:32 | a cycle, a result, and a third such fix |
| K | 19:16 to 19:25 | why two ready tasks had not started |

## Proposals

### 1. List the waits between released tasks that rest on a directory alone

**Severity:** high.
**Route:** a check.
**File:** `internal/boardengine/touches.go`, shown by `lym board deps audit` in `internal/boardcli/touches.go`.
**Traces to:** the hours 12:00 to 14:19, and moment D, 12:35:09.

`cuts-config-loading` ran from 13:20 to 14:19, with 2.2 runs in flight in the first of those hours.
Three tasks that waited on it started in the minute it landed.
The board's history gives their waits and paths, and git the files each one's landed commit changed:

| Waiting task | Other waits at 13:30 | Overlap by path | Code files both changed |
| --- | --- | --- | --- |
| `cuts-run-verbs-and-rows` | none | `internal/landingshed` against `config.go` in it | none |
| `cuts-board-and-reports` | none | `internal/boardengine` against `config.go` in it | none |
| `cuts-farm-machine-records` | `cuts-gate-reports`, landed 14:02 | `internal/lymdirs`, listed by both | `internal/lymdirs/dirs.go` |

The first two so waited up to an hour for nothing but a possible merge conflict in one config file each.
Five more tasks waited behind them:
`cuts-run-wiring`, `cuts-drift-wiring`, `cuts-dobby-orch`, `cuts-gate-scopes` and `cuts-old-account-records`.

`89a4bfbd8` since marks a wait that rests on a directory alone, but only when a draft is offered.
These waits stood between tasks already released.
`lym board deps audit` does not list them, since a directory and a file inside it count as a shared path.
The board-tidy agent, which may drop a needless wait, is given only what the audit lists.

The check: the audit also lists a link whose two tasks both record paths but name no file in common,
marked as resting on a directory alone.
The tidy agent then judges it as it judges the others.
The board refuses that agent a drop that leaves two overlapping tasks unordered,
so that limit has to let a marked link through.
A wrong drop costs a merge conflict at landing, which a run already resolves.

How much sooner the last cut would have landed is not known.
Later waits in the same chains were real:
`cuts-run-wiring` and `cuts-run-verbs-and-rows` changed seven code files in common.

### 2. Count a run's stops also when it left no friction folder

**Severity:** medium.
**Route:** code, with a test row.
**File:** `internal/reportengine/stops.go`, in `readStops`.
**Traces to:** the stop at 08:41:50 in `cuts-old-dobby-records`, seen in moment A at 08:44:03.

`readStops` leaves a run's stops absent when its tree holds no friction folder, whatever state changes the run recorded.
A run that stops only for a review escalation writes no halt note, so it often has no such folder.
The archived trees of all 11 runs in the table above have none, and their stops are missing from the report.
`uncarried-pass-recorded`, from the night after, has a friction file, and its review stop is counted.

`lym report stretch` then prints "None." and names no gap,
against its own promise that a missing record is never shown as zero.
Every hindsight reads its stops from there, and so does the table of stops by settler in `lym report timing`.

An `awaiting` state needs no note to be classed.
`readStops` should match the recorded changes in every case, and leave only the note's class out when there is no folder.
A blocked or failed run then gets the class for a missing note, which exists already.

### 3. Name the open tasks whose text still waits on an entry that closes

**Severity:** medium.
**Route:** a check.
**File:** the write path of `internal/boardengine`, shown in the notice of the `lym board` verb that closes the entry.
**Traces to:** moment A, 08:44:11, and moment F, 14:23:15.

The user note `code-cuts-plan-decisions` was settled the evening before the stretch.
At 08:05 the bodies of three open tasks still said not to start before it was settled:
`cuts-old-dobby-records`, `cuts-old-config-rewrites` and `cuts-old-account-records`.
The first two each led to the same question again:

- `cuts-old-dobby-records` stopped in review at 08:41:50 over that very question.
  The arbiter handed it on, the orch gave the recorded answer, and the run went on at 08:44:20.
- `cuts-old-config-rewrites` asked its parent the same thing at 14:23:15.
  The orch searched its own transcript for the answer.

The check: when a write closes an entry, its notice lists each open entry whose body names that slug.
Whoever closes it then writes the answer into those bodies.
It costs one text search per closing write.

## The questions

**What made each hour that stands out differ?**

- 12:00: nearly all released work waited behind `cuts-launch-wiring`, which landed at 12:35.
  For part of the hour it was the only run in flight.
- 15:00 and 16:00: the four tasks released by `cuts-config-loading` at 14:19 were landing while others started.
  The farm was allowed as few as 8 of its 32 CPUs in both hours.
  At 14:49 the orch had read 20 of 32 from the farm itself.
  A key in the farm's window gives a quarter of the CPUs,
  and `farm-window-q-key-by-accident` was filed at 14:54 because it is easy to hit.
  That it was hit again is likely, and not shown.
  Fourteen runs waited 2926 seconds in all for the landing lock,
  and 1866 of those fell on runs that ended from 15:00 to 17:00.
- 18:00: only `cuts-llm-driver` ran for most of the hour, so few gates ran.

**Which stops held a run longest, and who settled them?**
The first stop of `cuts-old-dobby-records`, for 150 seconds by its transition commits; the orch settled it.
By the runs' settlement records, the arbiter settled every other stop inside the stretch.

**What started the orch's turns, and which led to nothing?**
Typed lines started 118 of the 189 turns, for 1h02m14s.
Eleven of those were context compactions, 16m17s together,
which the study `hindsight-20261230-050000` proposes to count apart.
Tidy mail started 12 turns and relay reports 11.
Eleven of the first and seven of the second made only one or two tool calls, enough to read the mail and little more.
One relay report led to an act that mattered, at 18:31:50, when the orch turned a needless wait round.
`8f917b86b`, which stops empty mail, landed at 11:41 and was not installed.

**When did places stand unused while released work waited?**
In every hour, and most from 12:00 to 14:19 and from 17:38 to 19:17.
Proposal 1 covers the first.
In the second, `code-cuts-compare` had to wait for the last cut.
`roles-load-all-language-skills` and `verify-gate-missing-toolchain`
each changed code files that `cuts-llm-driver` also changed.

**Which landed fixes would have spared a stop or a wait?**
The installed build was `b546bae8d` from about 10:36, by the build stamps in the records repository.

| Landed, not installed | What happened without it |
| --- | --- |
| `4bf936335`, 13:16, a bug goes ahead of an enhancement | triage set three fixes to wait on cuts, and the orch turned them round at 14:59, 15:21 and 18:32 |
| `8f917b86b`, 11:41, a line when the farm's CPUs change | in the moments read, nobody was told of the 8 CPUs |
| `9cd285d05`, 15:23, a safer key in the farm's window | the old key stayed in use on the farm |

The orch asked for the deploy at 16:22, and none came in the stretch.
The proposal to ask again when the operator leaves was dropped after the study of the night that followed,
so it is not repeated here.

**Which waits were not needed?**
Those of proposal 1 and the three fixes above.
`lym board deps audit` lists no link among today's tasks.

**Where did the orch choose wrongly, given what it could see?**

- It left the waits on `cuts-config-loading` standing from 13:20, with two or three runs in flight and 20 places.
  The paths of both sides were on the board.
- At 08:44 it knew that a settled answer was missing from one cut,
  and did not look for the other cuts that named the same note.
- At 19:16 it said twice that a ready task would start by itself, from a status that did not show the start under way.
  `9c8dfcd45` has since made the status say so.

## Questions with no answer

- Why this machine ran twice as many gates at 09:00 as in the hours around it:
  the figures do not say which runs they were.
- How long the farm had only 8 CPUs, and what that cost: the figures give the fewest allowed per hour, not for how long.
