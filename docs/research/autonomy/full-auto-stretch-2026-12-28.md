# A long full auto stretch, and what would make the next one better

```yaml
date: 2026-12-28
commit: 77d1a460a
by: full-auto-stretch-look-back, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the timing report now gives halted stops their time and counts their waits,
  `lym hindsight` answers the study's table of questions but the one on tests not run (`hindsight-verb`),
  lym tells the operator when a farm's threads change, with the time limits as they were,
  and the orch gets no mail of the three kinds proposal 4 names, but for a retried fault that lasts 15 minutes;
  a bug no longer waits on an enhancement, and the board-tidy agent, not the orch, drops the needless waits of proposal 2;
  proposals 3 and 5 stand.
```

The stretch ran from 2026-12-27 20:00 to 2026-12-28 09:00, and 104 commits landed on main in it.
Every time below is local, +01:00.
Every figure is read from records; nothing was run or measured again.

"Before" is 20:00 to 05:22, when the operator was present now and then until midnight, and again from 05:18.
"After" is 05:22 to 09:00, when the orch worked alone until the operator wrote on Slack at 08:51.

## Findings

- The largest loss was the farm at 8 of its 32 threads from 23:33 to 05:19.
  Tier 2 at landing took four to five times as long, and gate runs queued for 13 hours in all.
  The orch knew from 01:57 and did not post it, and its own role text told it not to.
- Stops cost little time.
  Runs stopped 35 times without being asked to, and the longest such stop held its run for 5 minutes 20 seconds.
- After 05:22 the farm was the opposite of full: two or fewer of its six slots were in use 87 % of the time.
  Waits between tasks held the work back, and some of them were not needed.
- About one in seven of the orch's turns answered mail that asked for nothing.
- Most landed messages that name a test as not run were out of date when they landed:
  the landing gate runs the whole tree after the message is written.

## 1. The stops

A stop is a run that entered `awaiting`, `blocked`, `failed` or `paused`.
Its hold is the time until the same run's next `running` commit.

| Class | Before | Hold, total / longest | After | Hold, total / longest | Settled by |
|---|---|---|---|---|---|
| Review escalation | 8 | 671 s / 154 s | 6 | 360 s / 100 s | the arbiter 12, the orch 2 |
| Only time, cost or test count limits, at writing | 7 | 197 s / 113 s | 1 | 4 s / 4 s | lym 4, a beam's orch 1, not recorded 3 |
| The same, at a review fix | 2 | 478 s / 320 s | 0 | | the tackler and the arbiter |
| The same, at landing | 8 | 290 s / 125 s | 0 | | a beam's orch 4, lym 2, not recorded 2 |
| Writer session timed out | 1 | 3 s | 0 | | lym |
| Writer session interrupted by hand | 1 | 59 s | 0 | | a beam's orch |
| Build older than its stencils | 1 | 1 s | 0 | | lym |
| Held by the orch before `Finalize` | 7 | 7357 s / 1518 s | 0 | | the orch |
| Pause a trial asked for | 16 | none | 0 | | the trial |

The hold leaves out the work a stop makes a run do again.
One cut stopped five times at landing with holds of 267 s together, and ran its landing gate again each time.

Limits on time, cost and test count are a class that neither earlier count has.
14 of its 18 stops came while the farm had 8 threads.
One of those, at 04:17, was a test count, since tests had moved into a new package.
The stop's text names all three kinds of limit at once, so the other 13 are put down to time by when they came.
Review escalations were the largest class in [the count of 2026-11-27](stop-classes-2026-11-27.md) and in
[the later one](../stop-classes-remeasure.md) too.
The arbiter now settles most of them.

The orch had 202 turns before, with 603 model calls and 92 minutes of work,
and 20 turns after, with 74 calls and 9 minutes.
By what started the turn:

| Started by | Turns before | Turns after | Seconds, both |
|---|---|---|---|
| The operator, or lines typed as theirs | 57 | 2 | 2111 |
| The orch of the beam `code-cuts` | 23 | 0 | 665 |
| Its own background jobs | 18 | 2 | 423 |
| Notices | 15 | 0 | 408 |
| Triage | 14 | 0 | 645 |
| Planned trial pauses and other run mail | 14 | 0 | 174 |
| Board tidy | 10 | 6 | 336 |
| Run watch and chases | 13 | 1 | 182 |
| Reports | 6 | 3 | 76 |
| Questions from runs | 4 | 1 | 211 |
| Everything else | 28 | 5 | 815 |

Of the two review escalations the orch settled after 05:22, the first took four turns and 63 seconds;
the second was settled inside a turn that a Slack message started.
The limit stops reached it as mail from the beam's orch, whose own turns are not in the table.

## 2. Where code could have given the answer

- **Every test passes, and only a time limit is broken, on a farm with fewer threads than before.**
  The gate's own record holds the thread count of each run.
  This was the answer to up to 13 stops.
  `49b76ae12` and `5178ddf31` landed during the stretch and take load into account, but neither was deployed.
- **A test count that rose because tests moved.**
  The count over the whole tree had not changed.
- **A fix never waits on a cut.**
  The orch turned such waits round by hand in about ten rounds, each time by the same rule.
  The facts are the two tasks' type labels and paths.
- **A start refused by a busy board lock.**
  The dobby's log has 9 refused starts and 10 failed catch-ups, the catch-ups lasting 38 minutes together.
  The answer was to try again.
  `59fa7d6ba` fixes it and landed at 22:55, but was not deployed,
  so the orch went on starting tasks by hand until 02:39.
  The first count saw the same class.
- **A chase about a hold the orch had set itself.**
  The hold's note already gave the reason.

## 3. Where the orch chose wrongly or slowly

- **The farm's threads.**
  At 23:15 the operator set the farm to all 32 threads, and at 23:33 it fell to 8, most likely by a wrong key press.
  At 01:21 the orch heard that landing gates stopped on time alone.
  It lowered the cap on runs and ruled to run the gates again, without looking for a cause.
  It found the 8 threads at 01:57, then raised the time limits, lowered the cap again and filed a user note.
  It did not post to Slack.
  That followed its role, `contracts/orchrole/orch-role.md`, which says of a step only the operator can take:
  "Never post it to Slack or remind them of it, also when something important stands still until it is taken."
  Raising the limits was right for the runs in flight; keeping quiet was the loss.
- **The cuts as a beam.**
  The orch set `code-cuts` up as a beam of its own at 21:04, and moved the cuts out again from 23:54 to 00:15.
  Landing what was left held main from 03:44 to 04:22, because two merges of main into the beam had been overtaken.
- **Bugs filed by studies.**
  The orch's brief told fourteen study agents to file the bugs they found, which nobody had asked for.
  38 tasks came in about an hour, and many of the waits it then corrected by hand were on them.
- **The order of the cuts.**
  At 05:52 it concluded that no more waits could go.
  At 08:53, after the operator asked, it cut the longest chain from 12 tasks to 7.
  In the whole stretch it never ran `lym board deps audit`, which lists waits between tasks that share no path.

## 4. Capacity not used

| | 20:00 to 23:33 | 23:33 to 05:20 | 05:20 to 09:00 |
|---|---|---|---|
| Farm threads | 24, then 32 | 8 | 32 |
| No farm slot in use | 37 % of the time | 3 % | 34 % |
| One or two slots | 43 % | 12 % | 53 % |
| Three or four slots | 19 % | 20 % | 11 % |
| Five or six slots | 1 % | 65 % | 2 % |
| Tier runs on the farm | 642 | 1469 | 1012 |
| Their wait for a slot, total | 64 min | 795 min | 65 min |
| Tier 2 at landing, median | 108 s | 447 s | 91 s |

- The 53 landing runs of tier 2 in the middle period took 6.7 hours.
  At the later median they would have taken 1.3.
- At the 6 seconds per run of the first period, the queue would have cost 2.4 hours in place of 13.2.
- From 05:47 the dobby's log shows 2 to 7 runs in flight, with 20 places.
- The seven finished runs held for the beam's landing waited 2 hours 3 minutes together.

## 5. What woke the orch without needing it

- Planned pauses of trial runs: 14 turns of run mail, 174 seconds. One of them was about a real stop.
- Board tidy reports: 16 turns, 336 seconds and 25,000 output tokens. None asked for anything.
- The orch's own hold on landings: 12 turns of chases and run watch in 24 minutes.
  `lym beam chase-wait` can be given only once a chase has come, so each run cost its own turn.
- The notice that the dobby's catch-up had failed: sent six times, and the dobby tried again by itself each time.

The first count also found notices that fired for a correct wait.

## 6. Checks named as not run

The `finalize` gate runs tiers 0, 1, 2 and 4 over the whole tree, on the commit that already holds the message.
107 of the 108 landing calls found more than 39,000 tests each.
So a test the message names as not run was, as a rule, about to be run:

- 15 landed messages name `TestFileLength_ProductionFilesKeepToTheCapAndTheRatchet`, a tier 0 test, among their checks.
- `1b018b3e5` says `TestWindowsAndLayout_RealTmux` was not run on the final code.
  Its landing gate ran tier 2 over the whole tree on a machine with tmux.
  The orch still reported that landing as untested.

Those landing calls skipped 58 to 107 tests each, and no verb names them, so a single test cannot be shown to have run.
18 landing calls had one to three failing tests and landed or were run again; the weekly flaky test chore covers those.

These were not run by any gate, and no board entry follows them up:

- the Windows code of `97a5fa485`, `7df05b1fa` and `1b018b3e5`;
- the tests that start a real Claude or Codex session, for `5b38d9b8e` and `be0d08534`;
- a live farm for `68de38368`, `75aa874db` and `8645634b0`;
- the race detector for `b62d017e2`.

The board tidy's reports repeated some of the checks named as open, and filed nothing for them.

## Proposals

They stand in order of what each would have saved here.

### 1. Tell the operator at once when the farm loses threads

- **Saves:** about 16 hours of gate and queue time summed over runs, most of it if the count was put right by midnight,
  when the operator was still at the machine.
  It would also have spared most of the 13 limit stops put down to time.
- **Home:** code.
  The gate already records the threads of each farm run.
  When the count falls below that of the runs before, lym posts it once to Slack with both numbers,
  and scales the time limits by the count until it is back.
- **Rule that can go:** the sentence of the orch role quoted in section 3, for a step that holds up the whole hub.
  It is the one rule this stretch shows doing harm; no rule showed itself to be without effect.
- **Seen:** once, though the same evening had one earlier wrong key press.

### 2. Let code set and prune the waits between tasks

- **Saves:** most of 14 triage turns (645 seconds, 33,000 output tokens),
  and part of three and a half hours with 2 to 7 of 20 places in use.
  How much of that is free work cannot be read from the records.
- **Home:** code, in two places.
  Where triage lists a note's waits, a bug never waits on an enhancement: the wait goes the other way.
  When places stand free and no task is ready,
  the dobby runs what `lym board deps audit` does and mails the result once.
  Dropping a listed wait stays with the orch, since a task may need another's result without sharing a path.
- **Seen:** once.

### 3. A hold on landings that pauses no run

- **Saves:** 12 orch turns, and part of the 2 hours 3 minutes that seven finished runs waited.
- **Home:** code.
  A beam that lands takes the parent's place in the landing queue, and runs that finish wait behind it in the queue.
  Nothing is paused, so nothing is chased.
- **Seen:** once.

### 4. Send the orch no mail that asks for nothing

- **Saves:** about 30 of 222 turns, 510 seconds and 32,000 output tokens.
- **Home:** code.
  A pause that a trial asked for, a tidy report with nothing under its heading for the orch,
  and a notice about a fault the dobby retries go into the batched report.
  The notice is sent once the fault has lasted 15 minutes.
- **Seen:** in the first count too, for notices.

### 5. Let the landing say what its gate ran

- **Saves:** no run time.
  It takes a false line out of about 15 messages in one night, and leaves the few checks that are truly open in view.
- **Home:** code.
  lym already appends the regression check to the landing commit.
  It would leave the changed tests that the landing gate will run out of the list it gives the description's writer,
  and keep those the gate skips.
- **Seen:** once.

Deploying landed fixes during such a stretch is not a sixth proposal,
since the user note `decide-orch-release-design` already asks who may release a deploy.
This stretch adds one fact to it: the fix for the board lock lay unused from 22:55 on.

## What `lym hindsight` could answer

| Question | Can a program answer it? |
|---|---|
| Stops by class, hold and settler | Yes, from the transition commits and each run's settlements |
| Orch turns by what started them | Yes, from the transcript |
| Farm slots in use, queue time and threads by hour | Yes, from the gate records |
| Runs in flight against places, and refused starts | Yes, from the dobby's log |
| Fixes landed but not deployed | Yes, from the installed build and main |
| Which waits were not needed | In part: paths show candidates, and an agent judges them |
| Where the orch chose wrongly | No: an agent reads the moments the figures point at |
| Tests named as not run | Only once the gate reports which tests it skipped |

It should compare each hour with the hours around it.
That is what makes the farm's fall stand out, where a total over the night hides it.

## Figures that were hard to get

- **Stops.** `lym report timing` lists halted stops of these runs with no time,
  and gives 0 for every halt and escalation wait.
  They were counted from the `Run-Transition` commits of the records repository instead.
- **Farm threads, and when a slot was held.**
  `lym gate report` gives neither,
  so `farm_cpus.allowed`, `wait_start` and `slots_held` were read from the gate records.
- **Orch turns per stop.** No verb gives them.
  Turns were counted by the line that started them, so mail that came during a turn has no turn of its own.
- **Skipped and failing tests by name.** `lym gate report` gives only counts.
- **The settler of a stop.** `lym report digest` names it for most stops; five of the limit stops have none.

Other limits: which waits were needless, and why the orch chose as it did, were judged by reading its transcript once.
The slot shares of the first period cover only the part in which gates ran.
