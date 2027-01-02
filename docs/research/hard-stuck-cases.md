# What stood hard stuck in December 2026, and what got it loose

```yaml
date: 2026-12-31
commit: c65337f8f
by: hard-stuck-cases, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; a hold now names what lifts it and is raised again (choice 1),
  and the dobby tells of a lock held too long and `lym beam status` shows it, the first part of choice 2.
  Its second part, ending the holder, waits until the notices have proved right.
  Three other choices wait for the operator: one line for a cause that stops several runs,
  a deploy when a landed fix names a stop that stands, and a check that a live dobby still works.
```

The long standstills were seldom stops of a run.
They were a lock someone held, a hold nobody raised again, a farm that was gone, or a dobby that was dead.
Lym read each of them as work in progress or as a wait someone had chosen.
In six of the cases below the operator asked before lym or the orch had seen that anything was wrong.

- `lym report timing` at `c65337f8f`, which left out failed outer rows,
  has a hold time for 352 stops from 2026-12-01 to 12-31, 266,200 seconds in all.
  Nine stops of ten minutes or more hold 94 percent of it, and two of those hold 89 percent.
- At least eight standstills of 40 minutes or more were in no stop record of that report.
  The longest are 44.5 hours on a hold, 41 hours of a board that was not pushed, and 14.6 hours of a paused run.
  A report that counts failed outer rows lists the paused run, `autonomy-executors`,
  as a failed `Run-Shed` held 52,726 seconds.
- Most of the causes are fixed, often the same day.
  Three are open: a hold has no reminder, nothing watches a lock that a live process holds too long,
  and several runs that stop for one shared cause are told and settled one by one.
- An agent that goes in circles is not a cause worth more work:
  the study `session-loop-count` found three such agents in 907 landed runs, with 24 turns lost.

## The cases

All times are UTC.
Turns are the mails and typed lines the orch took in, and calls are its tool calls.
A figure with ≈ counts only what was read as belonging to the case.
One without it counts the whole span, other work included, so it is an upper bound.
"Asked" means that the operator asked first.

### A: a live process holds a lock while it waits or hangs

| When | What stood still | How long | Turns / calls | What hid it | What freed it | Fixed since |
| --- | --- | --- | --- | --- | --- | --- |
| 12-10 12:27 | Pushes of the board, on two machines | 4.5 h | 3 / 13 | The lock was held, which reads as "someone is pushing" | The process was killed | Takeover of a stalled pusher, `91921b365` |
| 12-13 11:38 | The same, after a machine sleep | 41 h | 20 / 47 | The same | Five pushers killed on several hubs | The same, with a stack capture; the pusher's own fault was never found |
| 12-16 10:11 | The choice of Claude account on every hub of the machine | ≈10 min | 7 / 17 | Two processes each held the lock the other wanted | One was killed after a read of `lslocks` | `534f80fae`, same day |
| 12-16 12:14 | Every start, the triage and the dobby's own start, after a network outage | 50 min, asked | 19 / 64 | One run held the lock on the remote refs while it slept a doubling wait | 44 processes killed and the wait file emptied; two runs then needed a start by hand | `f5d0a5bf2`, same day |
| 12-18 06:41 | The removal and the cancel of a held run | 14 min | ≈10 / ≈35 | Both commands waited on the run that the hold kept alive | The agent was killed | `43271f832`, same day |
| 12-27 20:17 | Every start, while the board was busy; the dobby's passes took 8 to 12 minutes | 2 h 40 min | 130 / 237 | A deferred start reads as the ordinary queue; the fix itself could not start | At least eight starts by hand | `59fa7d6ba`, landed 21:55 and deployed 12.5 h later |

### B: a dead owner, or a row left failed after a restart

| When | What stood still | How long | Turns / calls | What hid it | What freed it | Fixed since |
| --- | --- | --- | --- | --- | --- | --- |
| 12-01 19:33 | The push of `main`; two landings stopped at Land | 8 min | 4 / 25 | A push record of a removed task failed first and stopped every later push | The record was deleted | `433389959` |
| 12-06 19:13 | `autonomy-executors`, paused by lym's own pusher after an agent amended a pushed commit | 14.6 h, asked | ≈14 / ≈45 | The run read as paused; the first diagnosis blamed a terminal | The pause was lifted, and the outer row was set back and run by hand | `194d57400` and a chase of lym's own pauses, `bb0b3edff` |
| 12-18 08:18 | Everything: the memory limit had killed the dobby and three runs | 2 h 20 min, asked | 31 / 126 | Nothing watched the dobby, and its log only ended | The dobby was started outside the orch's memory scope | `629789cac`, same day |
| 12-19 17:35 | Eleven runs, after the machine ran out of memory and restarted | ≈70 min | ≈35 / ≈95 | Held runs filled all 12 places, so the fix could not start; nine outer rows stood failed | The cap was raised and the rows were run by hand | In part: a row failed by a beam stop goes on by itself, `b2b39f6fc`, landed that morning; a held run still takes a place |
| 12-23 13:48 | Three runs that were lifted after a restart | 17 min | 26 / 89 | They went to failed with no agent | Started by hand | Not seen again |
| 12-27 13:26 | Every start: a cleanup had deleted objects that 1,204 tags still named | 5 min | 4 / 30 | The start's error named the fetch and not the cleanup | The objects were fetched again | `8a847df32` |

### C: a wait on a person or on another hub that nobody raises again

| When | What stood still | How long | Turns / calls | What hid it | What freed it | Fixed since |
| --- | --- | --- | --- | --- | --- | --- |
| 12-02 17:17 | A farm trial whose agent sat in its own 40-minute sampling loop, twice | ≈30 min, asked | ≈8 / ≈15 | The agent was busy, so its two refused gate calls and its unread mail showed nowhere | `lym creel post --interrupt` | No |
| 12-11 20:39 | `kwinplace-no-use-followup-7ae50c`, on the orch's hold for a step of the operator | 44.5 h, asked | ≈8 / ≈17 | The step was told once, in chat | The step was dropped | No |
| 12-15 12:03 | `tent-drop-bolt-git-grants`, on a hold for another hub's release tag | 3 h | few | The commit it needed could have been named at once | The run was told not to wait | No |
| 12-15 12:48 | `area-trial-lyt`, waiting on the orch of a sandbox hub that waited on a question in its own window | ≈60 min | 17 / 52 | The chase came after 5 minutes and was judged "no need to act" | The answer was typed in; the writer then met its time limit with nothing committed | In part: a wait on a dialog is shown, `e7ac7029c` |
| 12-15 17:53 | `peer-link-core`, stopped on a permission that a commit already gave | 13.2 h | ≈7 / ≈14 | One question in chat and one post, then silence overnight | The commit was found | No |
| 12-16 19:35 | A trial on a sandbox hub, with a gate that hung 10.6 h | >10 h | few | Chased twice; read as "not stuck" | Found in the morning | Gate and verify holds past their bound are chased, `bb0b3edff` |
| 12-19 17:44 | Nine `test-cut-*` runs, held until a fix landed | 45 min, asked | 33 / 50 | The fix landed after 20 minutes, and the landing notice never came | The holds were lifted | The notice, `b774020f3`; the hold still lifts by hand |
| 12-30 12:16 | A run whose approval had been given in its own window | 40 min | 24 / 40 | The orch did not see it and sent three reminders | The orch read the window | No |

### D: the farm is gone, older or smaller than lym believes

| When | What stood still | How long | Turns / calls | What hid it | What freed it | Fixed since |
| --- | --- | --- | --- | --- | --- | --- |
| 12-19 20:04 | Every gate, between a deploy and its release; about 10 minutes for each landing | 16 min | ≈12 / ≈20 | Each run read a refusal of its own | It passed by itself | `0d567261f` |
| 12-20 10:50 | Six runs, and `test-cut-landing-fabric` for 52.5 h with the machine's own off time | 22 min to see it | 23 / 35 | Each run reran its verify and mailed the orch again, one four times; one spent all three fixers and the arbiter on it | The hub was paused until the farm was back | `2952f3fa8`, `9c90aafd9`, `78580f595` |
| 12-25 06:42 | A landing gate that hung on the farm over a machine sleep | minutes | 4 / 18 | The farm call was still open | It was run again | `78580f595` |
| 12-25 19:57 | Four runs, stopped on time or processor cost | 70 min | 40 / 114 | A rule outside lym had bound the farm to half its processors | The rule was found by a benchmark | `b8f664df9`, `5178ddf31` |
| 12-27 11:06 | Farm calls after a deploy; a click had frozen the farm's window | 22 min | 24 / 71 | The farm answered nothing, and its machine was up | A key press in the window | `8740c9d6c` |
| 12-27 23:33 | Runs that failed their time budget while the farm had 8 of 32 threads | 5.8 h | 13 / 11 | Nobody was told of the change of threads | The threads were set back | The change is told, `8f917b86b` |

### E: a landing stopped by something other than its change

| When | What stood still | How long | Turns / calls | What hid it | What freed it | Fixed since |
| --- | --- | --- | --- | --- | --- | --- |
| 12-05 13:30 | `gate-target-list-read-cost` at Finalize, on one uncommitted line | 72 min | 57 / 129 | The stop named the tree and not the line that an earlier row had left | The line was undone | `ecab34bae` |
| 12-17 15:04 | Finalize, on a leftover test directory that another user id owned | 12 min | 9 / 18 | Neither the agent nor the orch may delete it | A command run by the operator | Not seen again |
| 12-19 13:44 and 17:02 | Land, twice, since another run landed during the deploy's gate | 12.5 min each | 15 / 22 | The failure reads as one of the deploy | Land was run again by hand | `8f03d9513` |
| 12-22 15:27 | `test-cut-landing-fabric`, whose added plan cards the weaver did not know | 40 min | 36 / 58 | The stop was marked for the operator | The run was set back by hand | `3f721ef50` |
| 12-24 14:43 | Seven large runs released at once; the provider's limit on agents stopped them | 23 min | 27 / 100 | Each agent stopped with an error of its own | All but two runs were held | No; the number of agents over all runs has no cap |

Many of the orch's calls in these cases gathered one picture: who holds what, since when, and what it waits for.
It took `lslocks`, `ps`, the kernel's wait channel and a stack dump, 10 to 20 calls in each case of group A.

## The stops that came again and again

- **Time budget, test count and cost baseline in `Darn-Write`.**
  They cost work and hardly any time.
  All 38 times that `Darn-Write` stood blocked from 2026-12-14 to 12-30, most of them for such a cause,
  make 452 seconds in all, the longest 100.
  Lym's own steps settled nearly all of them.
  By week they were 11, 18 and 9.
  Three causes lie behind them: a loaded or halved farm, costs that earlier landings had already added,
  and a baseline the parent had moved.
  Each is judged since 12-28 and 12-29 (`5178ddf31`, `49b76ae12`, `0892a0dc4`), and that build was deployed on 12-29.
  Two such stops are seen on 12-30, of 1 and 2 seconds.
  That is too few days to say that they have ended.
- **Starts held for hours.**
  32 of the 33 `starts-held` lines fall in one night, 12-27 20:56 to 12-28 04:21.
  They say that the hub's cap on runs was full, while the cap was moved from 14 to 20 to 10.
  They stood 20,731 seconds in all and the longest 8,062.
  This is the cap doing its work, not a fault.
  The fault of that evening was the board lock in group A.
- **Pauses with a median of 17 minutes to settle.**
  `lym report timing` counts 11, of which 8 pass the chase limit.
  It takes the time from the pause to the run's next step, so it measures how long a pause lasted.
  It does not show how long the orch took, and it does not tell a chosen pause from another.
  The pauses that did harm are the holds of group C, and a pause of lym's own is chased since 12-16.
- **A review stopped by a stray file.**
  `shell-guard-command-prefix` stood 243 seconds on 12-28 and `tent-gates` 90 seconds on 12-30.
  In both an agent's shell trial had left an empty file.
  `a5183bfcc` keeps such trials out of the worktree, and `46a84b438` keeps the review when the file came and went.
  The second was not in the installed build on 12-31.
- **A review stopped by a miscounted helper.**
  `review-fork-writes-into-target` stood 130 seconds on 12-29; `4e79431c0` counts only forks.
- **A settle record that matches no stop.**
  There were 40, all of the outer run, and the fault was in the report.
  26 were rows that failed: the report listed awaiting and blocked rows only,
  so these stops were missing from the counts and from the hold time.
  The other 14 were second records of a stop that was counted, since the report took one record for each stop.
  `internal/reportengine` now counts the failed rows and folds the records of one stop.

## What lym could have noticed, and what it could do alone

| Group | The sign, and when it was there | What lym could do alone | What needs a person |
| --- | --- | --- | --- |
| A | The lock file names the holder and the time it took the lock; after 10 minutes nobody should hold one | Keep the holder's stacks, tell the orch who holds it and who waits, end a holder that is one of lym's own short-lived processes | A holder that also hosts other work, or that lym did not start |
| B | The dobby's log had gone 10 minutes without its heartbeat line; a failed row whose child lives | Start the dobby again and re-step the row; both are built for a dobby that is dead | A dobby that lives and does nothing |
| C | At the time the hold is set: what it waits for is known then | Lift it when the named entry lands; ask again when the named person has not answered | The answer itself |
| D | The second run that stops for the same cause; the first probe of the farm | Tell it once, spend no attempt, start the runs again when the farm answers | Starting the farm |
| E | At the stop: the cause is not in the change's own diff | Run the row again once, which is built for the known causes | A file lym may not delete |

A wait of an agent on a permission dialog shows that this works:
on 12-26 lym told of one after 83 seconds, and it was over in minutes.

## How others do it

- **Say who blocks whom (A).**
  PostgreSQL can log each wait for a lock that passes [`deadlock_timeout`](https://www.postgresql.org/docs/18/runtime-config-locks.html), one second by default;
  the log line is [off by default](https://www.postgresql.org/docs/18/runtime-config-logging.html).
  The waiter reports, so no watcher is needed.
  Lym's lock already records its holder, and a bounded wait that runs out names it;
  the plain blocking wait says nothing.
- **Take the stacks before the kill (A, B).**
  A systemd service that misses its keep-alive is ended with [`SIGABRT`](https://man7.org/linux/man-pages/man5/systemd.service.5.html), and restarted when its unit says so.
  Lym does the same for a pusher alone.
- **Let the worker prove progress (B).**
  Temporal cannot see that a worker has crashed; it [infers it from a timeout](https://docs.temporal.io/encyclopedia/detecting-activity-failures),
  and a heartbeat makes that timeout short.
  Airflow [fails or reschedules a task](https://airflow.apache.org/docs/apache-airflow/stable/troubleshooting.html) whose heartbeats stop, and one that has stood in the queue for 600 seconds.
  The proof must come from the loop that does the work: a lock that a process holds shows only that it lives.
- **A silence has an end (C).**
  In Grafana [a silence has a fixed start and end](https://grafana.com/docs/grafana/latest/alerting/configure-notifications/create-silence/).
  A hold in lym is a silence without one.
- **One notice for one cause (D).**
  Alertmanager [groups alerts of one kind into one notification](https://prometheus.io/docs/alerting/latest/alertmanager/),
  and mutes the alerts that follow from one already firing.

## Choices

Ranked by what each would have saved in December.
A size is an estimate of changed lines with tests, set beside landed changes of the same kind.

### 1. Let a hold name what lifts it, and raise it again

`lym tender pause <slug> --hold` takes a reason in free text, and the dobby neither chases nor lifts such a hold.
The reminder of a wait on the operator goes out only while the operator is away.
Let a hold also name one of three things: a board entry that is to land, a step of the operator, or a time.
Lym lifts the first by itself, and raises the other two again after some hours, also while the operator is present.
A hold that names none of them is raised again once a day.

- **Advice:** yes, first.
- **Size:** about 300 lines, in `internal/pauserecord`, `internal/tendercli` and `internal/dobbyengine`.
- **Gives:** the 44.5 hours, the 3 hours and the 45 minutes of group C.
  With the same reminder on a stop that waits for an answer, also the 13.2 hours.

### 2. Watch locks held too long

`internal/lock` records the holder's process, its command and the time it took the lock.
Nothing reads this until another caller gives up, and most callers never do.
Let the dobby read the hub's lock files on its probe,
tell the orch of one held for 10 minutes by a live process, with the holder, its stacks and who waits,
and end the holder only when it is a kind lym starts for one short task.
Show the same reading in `lym beam status`, which replaces the search by `lslocks` and `ps`.

- **Advice:** yes.
  Begin with telling and showing, and add the ending once the notices have proved right.
- **Size:** about 350 lines; the takeover of a stalled pusher alone took 650.
- **Gives:** the first notice after 10 minutes in place of 50 minutes, 4.5 hours and 41 hours.
  The single causes in group A are fixed, so this is for the next one: the group had six in 18 days.

### 3. Tell a shared cause once

A farm that is gone is no longer read as a failure of the change, and a change of its threads is told.
Any other shared cause still comes as one stop for each run.
Let the dobby compare the reasons of stops on the hub:
when a second run stops within 30 minutes with the same row and the same reason, send one line that names them all,
hold back the fixers and the arbiter of the later ones, and start them all again once the first one passes.

- **Advice:** yes, after the first two, and at first only the one line.
- **Size:** about 120 lines for the line, and 200 more to hold back and start again.
- **Gives:** fewer turns, more than fewer hours: at most 116 turns and 269 calls went to the six cases of group D.

### 4. Deploy when a landed fix names a stop that stands

For 12 fixes with a known restart onto a build that held them, the median from landing to restart was 2.4 hours.
Three of them waited over 12 hours, and the longest 35.
The board lock's fix waited 12.5 hours, while starts were made by hand.
Let a `bug` fix that names a stop standing at that moment ask for a deploy at once,
and let the orch release that deploy itself when the operator is away.

- **Advice:** yes to the ask, since it costs one line.
  The release by the orch is a question of trust, and the smaller gain.
- **Size:** about 80 lines.
- **Gives:** at most the 12.5 hours of 12-27, and fewer stops for faults that are already fixed.

### 5. Check that a live dobby still works

The orch's watcher starts a dobby that is dead, and it learns this from the dobby's lock.
A dobby that lives and hangs holds that lock.
Let the dobby write the time of its last finished pass, and let the watcher tell the orch when it is 15 minutes old.

- **Advice:** yes, but last: December has one such standstill, of 11 minutes on 12-27.
- **Size:** about 80 lines.
- **Gives:** a guard for the one process that all the other notices come from, the notice of choice 2 included.

## How it was measured

- Stops, hold times, settlers and start holds come from `lym report timing`, `convergence` and `stretch`,
  for 2026-12-01 to 12-31 13:00.
  The hold time of a stop includes the time the machine was off.
  The records behind `stretch` begin on 12-16, so earlier start holds are not counted.
- The cases come from a search of the orch's transcripts for words of standing still, and a reading of each span found.
  They were checked against the dobby's log and the creel journal.
  In the month the orch took in about 7,700 turns and made about 21,900 tool calls.
- "Fixed" means that the commit is in the code at `c65337f8f` and that its change was read.
  "Not seen again" means that no fix was found and no later case either.
- The list is not complete.
  A standstill that left no trace in the orch's transcript is missing, and so is one it never named.
