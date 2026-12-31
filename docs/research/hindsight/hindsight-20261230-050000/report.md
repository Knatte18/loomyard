# Hindsight from 2026-12-29 17:00 to 2026-12-30 05:00 UTC

```yaml
date: 2026-12-31
commit: c65337f8f
by: hindsight-20261230-050000, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

The stretch ran from 2026-12-29T17:00:00Z to 2026-12-30T05:00:00Z.
The hub finished a day's work, went quiet for want of tasks, then hunted for faults in its language support and landed the fixes.
Every time is UTC.
Counts and durations come from `lym report stretch` for these times, unless the text says they were read elsewhere.

The stretch went well: three stops held runs for 6m19s together, and no start was held or refused.
Its worst failure lay between hubs: an order to another hub's orch was reported as passed on, and lay unread for over two hours.

## What the figures lack

- Only worktrees that still exist are read, so orch turns, held starts and runs of a beam removed since are missing.
- No record holds how many slots a farm machine has.
- Machine sleep is left out of every interval, but not out of the time a stop held a run.
- **The fixes that landed are unknown, though the figures say "None".**
  The figures' own notes do not name this gap; proposal 2 is about it.

## The figures

| Hour | Runs in flight | Stops | Orch turns | Gate runs | Queued | Slots held |
| --- | --- | --- | --- | --- | --- | --- |
| 17:00 | 5.7 | 1 | 21 | 293 | 18m27s | 1.6 |
| 18:00 | 3.2 | 1 | 9 | 180 | 10m31s | 0.6 |
| 19:00 | 1.3 | 0 | 7 | 36 | 1m49s | 0.2 |
| 20:00 | 1 | 0 | 2 | 17 | 53s | 0.1 |
| 21:00 | 1 | 0 | 4 | 20 | 52s | 0.1 |
| 22:00 | 7.5 | 0 | 13 | 474 | 54m51s | 1.7 |
| 23:00 | 11.2 | 0 | 10 | 543 | 1h04m28s | 2.6 |
| 00:00 | 14.5 | 0 | 16 | 708 | 2h15m10s | 3.5 |
| 01:00 | 6.7 | 0 | 3 | 390 | 32m26s | 2 |
| 02:00 | 4.2 | 1 | 6 | 359 | 20m22s | 1 |
| 03:00 | 3.2 | 0 | 3 | 270 | 17m36s | 1 |
| 04:00 | 0.2 | 0 | 0 | 24 | 1m29s | 0.1 |

The hub has places for 20 runs, as configured now.

| Stop | Class | Row | At | Held | Settler |
| --- | --- | --- | --- | --- | --- |
| `cs-scope-unnamed-links` | escalation-to-human | Code-Burler-Fix | 02:46 | 2m56s | arbiter |
| `review-fork-writes-into-target` | producer-hard-failure | Code-Burler-Review | 17:53 | 2m10s | shed |
| `review-fork-writes-into-target` | awaiting | Code-Bouncer | 18:21 | 1m13s | shed |

The orch's 94 turns took 50m16s.
The figures count a compaction and the reload of skills after it as typed lines.
This table splits them out, by their length and tool calls in the figures and by the transcript:

| Orch turns started by | Turns | Time |
| --- | --- | --- |
| context cycle: the request for a handoff | 8 | 4m58s |
| context cycle: the compaction | 8 | 12m12s |
| context cycle: the reload of skills | 8 | 49s |
| other typed lines | 26 | 14m06s |
| relay mail | 22 | 9m35s |
| Slack mail | 3 | 3m35s |
| autonomy mail | 6 | 3m05s |
| everything else | 13 | 1m56s |

## The moments read

All spans are of the orch's session `031e203a-0dc9-4ced-b320-9336b5b94a31.jsonl` in the worktree `loomyard`.

| Moment | Span | What it covers |
| --- | --- | --- |
| A | 17:52 to 17:59 | the stop of `review-fork-writes-into-target` |
| B | 19:21 to 19:24 | three turns started by typed lines |
| C | 20:54 to 22:14 | the quiet hours |
| D | 22:30 to 22:43 | the release of the first fixes |
| E | 22:47 to 22:57 | a context cycle, then the longest turn started by a typed line |
| F | 23:10 to 23:26 | tidy mail, a trial's end, a context cycle |
| G | 23:46 to 00:04 | the longest turn |
| H | 00:24 to 00:41 | a full `/tmp`, and the order to another hub |
| I | 00:55 to 01:44 | the report and tidy mail |
| J | 02:32 to 03:06 | the longest stop, and the lost order found |
| K | `contracts/stencils/orch/orch-template-note.md` | the template of the handoffs in E, F and J |
| L | `contracts/orchrole/orch-role.md`, "When the operator is away" | the rule the orch followed in D and G |

## Proposals

### 1. Tell the sender when mail to another hub lies undelivered

**Severity:** high.
**Route:** code, with a test.
**File:** `internal/creelengine`, where a daemon answers another hub's `deliver`.
**Traces to:** moments H and J, 00:39:18 and 02:54:34.

At 00:38 a message from the operator came on Slack.
The orch then started another hub and mailed that hub's orch an order.
The post answered `ok`, and the orch reported the order as received.
It was not: text stood unsent in the other orch's input box, and creel holds mail back while it does.
The receiving hub's journal had recorded that stall at 00:05, half an hour before the order came.

The orch found out at 02:54, when it looked for itself while writing a handoff.
By then the order was 2h15m old, and it made the task on the other hub's board by hand.

A post within the hub answers whether its receiver is live.
A post to another hub answers nothing, and the sending daemon counts the message as delivered once the other daemon has stored it.
The stall is known on the receiving side, and no one is told.

The change: when the receiver is stalled or not live, the receiving daemon says so in its answer to `deliver`.
It says so later too, when a stored message has waited past a limit.
The sending daemon then posts the sender a notice, as it already does for a message that is returned.

### 2. Map landings by their trailer, and judge fixes by the build of the time

**Severity:** medium.
**Route:** code, with a test.
**Files:** `internal/reportengine/landings.go`, `internal/reportcli/stretch.go` and `internal/stretchengine/stretch.go`.
**Traces to:** the figures' section "Fixes landed", which says "None".

Two faults hide the fixes of this stretch:

- **The landings are not mapped to their runs.**
  `lym report convergence --since 2026-12-29` finds 69 landings in the stretch and maps two of them.
  An unmapped landing has no labels, so it is never counted as a fix.
  By `git log`, 78 of the main branch's 81 commits of those hours carry a `Lym-Landing` trailer that names the run.
  The other three are pull requests merged on GitHub.
  The report never reads that trailer.
  Why its present join fails for these runs was not looked into.
- **The build is the wrong one.**
  The figures compare landings with the lym installed when the report runs, today `2d24b5fe8`.
  That build holds every fix of the stretch.
  The status output the orch read between 17:53 and 02:49 names `c058bad93`, which holds none of them.

The change: map a landing by its trailer first.
Take the installed build from the stretch's own records.
When many landings stay unmapped, say so among the notes and write "unknown" in place of "None".

### 3. Let the orch take a step that is its own while places stand free

**Severity:** medium.
**Route:** a changed sentence in the orch's role.
**File:** `contracts/orchrole/orch-role.md`, "When the operator is away".
**Traces to:** moments D and G, 22:34:27 and 23:52:19.

At 22:34 the orch asked whether to make tasks of the faults that earlier hunts had found and never filed.
Its own advice was yes.
At 23:52 mail said that the operator was away, and the orch took the step at once.
Five such tasks started between 23:55 and 23:57, about 80 minutes after the question.
The hours between had 7.5 and 11.2 runs in flight, of 20 places.

The autonomy table needs no change: with auto on, its `orch-choice` row already gives the orch this step.
The role text undoes that, since it lets the orch ask about any step the table gives it while the operator is present.
Narrow the sentence: while released work leaves places free, the orch takes such a step, reports it and does not ask.
A prompt sentence is the only home, since no code can tell a question of this kind from another.

### 4. Hold the orch's handoff to a size

**Severity:** medium.
**Route:** a check.
**File:** `internal/orchengine/watcher.go`, where the handoff is accepted.
**Traces to:** moments E, F, J and K, 22:47:53, 23:21:18 and 02:54:25.

The orch went through eight context cycles, which took 17m59s of its 50m16s.
From 22:47 to 00:48 there were four, 33 to 48 minutes apart.

The handoff itself brings the next cycle closer.
The orch starts each one as a copy of the last and adds to it.
By file size the handoffs grew from 50 kB at 17:13 to 61 kB at 02:54, and the newest one today is 77 kB.
The transcript's token counts show what that costs.
After a compaction the session held 41,000 to 43,000 tokens, and 77,000 to 87,000 once it had read its role and the handoff.
By default a cycle is due from 150,000 tokens, so the two files take about a third of the room between.

The template asks for three short sections, and nothing holds the orch to that:
the watcher checks only that the file is not empty.
The change: refuse a handoff over a set size by mail, as the watcher already refuses a `defer`, and name the size in the mail.
A limit of 20 kB leaves room for what the template asks for; tune it once it is in use.

### 5. Refuse `qdbus` where the other session bus clients are refused

**Severity:** low.
**Route:** a shell guard row.
**File:** `internal/shellguard/rows.go`, the `session-bus` row.
**Traces to:** moment F, 23:21:50.

Agents may not reach the user's session bus.
The guard refuses `systemd-run`, `busctl --user`, `gdbus` and `dbus-send`, but not `qdbus` or `qdbus6`.
The orch listed the virtual desktops with `qdbus6`, and wrote afterwards that it should not have.
The call changed nothing, but the same program can load and run scripts in the window manager.
Add both names to the row's pattern and to its message.

### 6. Name a context cycle as what started a turn

**Severity:** low.
**Route:** code, with a test row.
**File:** `internal/stretchengine/turns.go`.
**Traces to:** the figures' table of orch turns, and moments E and F.

The figures give typed lines 42 turns and 27m07s.
Sixteen of those turns and 13m01s are compactions and reloads that lym typed itself.
Read as they stand, the figures say that the operator started almost half the orch's work.
Give these lines a starter of their own, as a line after a usage limit already has.

### 7. Send no stop line for a stop the arbiter has just settled

**Severity:** low.
**Route:** code, with a test row.
**File:** `internal/dobbyengine/runwatch.go`, `arbiterHoldsStop`.
**Traces to:** moment J, 02:49:07.

The run watch holds back a stop while the arbiter works on it, but not when the run reads as paused.
The run `cs-scope-unnamed-links` read as paused at the moment the arbiter let it go.
The watch mailed the orch about it, and the orch found the run already going.
It cost one turn of 10 seconds.
Keep a paused run's line back until the next reading when the arbiter held the stop just before.

## The questions

**What made each hour that stands out differ?**

- 17:00 and 18:00: runs started earlier in the day were landing, and the operator typed often.
- 19:00 to 21:59: little work was left.
  Three documentation tasks ran one after another, the first two waiting for the operator to read a pull request.
- 22:00: five hunts started at 22:14, and their first fixes at 22:33.
- 23:00 and 00:00: the fixes filled the most places, and the tasks of proposal 3 joined at 23:55.
  The farm's queue followed: 2h02m40s at 00:00 over 538 runs, about 14 seconds a run.
- 04:00: one run was left, and it landed at 04:12.

**Which stops held a run longest, and who settled them?**
See the table of stops.
The arbiter settled the longest without the orch.
In `review-fork-writes-into-target` the review's fork count took a lookup agent for a fourth reviewer, and two finished reviews were thrown away.
The orch filed the fault and resumed the run at 17:54, and the fix landed at 19:07 as `4e79431c0`.

**What started the orch's turns, and which led to nothing?**
Context cycles took the most time, by proposal 4.
Of the turns read, these led to nothing: the batched report at 17:53, the stop line at 02:49, and the check of waits after the report at 02:57.
The batched report at 00:55 led to two shortened waits, though the mail asks for no step.

**When did places stand unused while released work waited?**
From 01:00 to 04:00, behind chains of waits.
At 02:57 three tasks ran and five waited, each for one other task.
The files each landed commit changed show that most of these waits were real: the commits share source files.
The table lists the two of those five links whose commits share least, leaving out `docs/`:

| Task | Waited for | Files both commits changed |
| --- | --- | --- |
| `farm-old-faults` | `farm-line-endings` | two files of package comments, no code |
| `dotnet-test-host-crash-reads-red` | `farm-empty-dotnet-run-passes` | `internal/gatecli/tierrun.go` |

**Which landed fixes would have spared a stop or a wait?**
None that had landed before the case it would have spared, among the moments read.
Three that landed in the stretch answer trouble seen in it, and today's build holds them:

- `89a4bfbd8` makes fewer needless waits between tasks.
  The orch had shortened waits by hand at 22:34, 22:52 and 00:55, and did so again at 02:54.
- `f6916499c` reads fewer run records for each gate, which was most of what lym's own gate processes cost this machine.
- `6b2c435d0` clears what ended runs leave in `/tmp`, after a landing failed at about 00:25 because `/tmp` was nearly full.

**Which waits were not needed?**

- `farm-old-faults` on `farm-line-endings`.
  Both listed the folder `lymnet/farmserve`, and no code overlapped.
  The wait lasted from 03:09 to 03:40, and the task was the last of the stretch to land.
- `ended-runs-fill-tmp` and `gate-narrowing-scans-thrice` had listed all of `internal/gatecli`.
  The orch corrected both at 00:55, and the second started at once.

`89a4bfbd8` works on waits like these, so they are no proposal here.
The audit of waits lists no link among today's open tasks.

**Where did the orch choose wrongly, given what it could see?**

- At 00:39 it told the operator that the other hub's orch had received the order.
  It had only the answer that the message was stored.
  At 00:55 it noted that no answer had come, and it looked no further until 02:54.
- At 22:34 it asked about a step its table gave it, by proposal 3.
- At 23:21 it reached for the session bus, by proposal 5.
- At 02:58 it judged every wait right by the paths the tasks listed, `farm-old-faults` included.

It chose well at 00:30.
When a run's agent asked about another session's files that filled `/tmp`, it checked that their run had landed and that no process used them, and moved them to disk.

## Questions with no answer

- How many of the landings were fixes, and what each would have spared: the figures map almost none of them (proposal 2).
- Whether more slots on the farm would have shortened the queue at 00:00: the figures do not hold how many it has.
- How much earlier the last landing would have come without the wait of `farm-old-faults`.
