# The stalls the dobby's stall watch missed

```yaml
date: 2026-12-16
commit: e1fe472e8
by: stall-watch-holes, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  Causes 2, 3 and 4 are fixed by `stall-watch-fixes`: a pause lym sets itself carries its reason and is chased once it stands,
  a halted batten run is chased by its batten verbs, and a standing stall is chased again each interval,
  posted under full autonomy after its second chase, and quieted only by a wait the orch sets with `lym beam chase-wait`.
  Cause 5 is fixed by `piecer-hold-own-run`: a piecer may pause, hold, resume and revive the run it was started for, and no other.
  Cause 1 is fixed by `step-loop-idle-stalled-unbounded`: the activity reading reads an API error that ends a run's first turn,
  and a run with no API-error re-sends re-sends a standing stall once after ten minutes and ends when that does not clear it.
  Such a run hands a stall on the usage limit to the account switch, as it does a held turn end's limit.
```

The dobby should catch a run that stands still:
it nudges the agent, starts a piecer, chases the orch and posts a knock-off.
The operator still found runs standing at `beam.autonomy: full`.
This study looks for those runs from 2026-12-02 20:00 to 2026-12-16 19:10 UTC.
It names the code that let each one stand.

## Answer

- **The watch missed five stalls in four runs with nothing recorded at all.**
  Three were sessions stopped by an API error, and two were one run under a pause lym itself had set.
- **Six more stalls were chased and the run still stood when the chase or the piecer was done.**
  The longest stood 808 minutes, most of them with its work already landed.
  Its chase named the wrong way forward.
- **Five causes explain them.**
  One is covered by the open entry `step-loop-idle-stalled-unbounded`;
  the other four were open in the code at `e1fe472e8`.
- **No gate hold or verify ran past its bound**, and no row overran unseen with its agents idle outside a recorded wait.

Every time below is UTC, and every length is awake time: machine sleep is taken out.

## Cases

| Cause | Run | Row | From | Stood | What the watch did |
| --- | --- | --- | --- | --- | --- |
| 1 | `orch-role-trim` | Darn-Write | 12-10 08:04 | 23 min | nothing; the operator typed "fortsett" |
| 1 | `ts-cmdlym-one-parse` | Darn-Write | 12-10 09:31 | 8 min | nothing; the operator typed "fortsett" |
| 1 | `farm-ssh-config-owner` | Describe | 12-06 16:23 | 8 min | nothing; the operator typed "fortsett" |
| 2 | `autonomy-executors` | Darn-Write | 12-06 19:13 | 66 min | nothing; the operator typed "fortsett" |
| 2 | `autonomy-executors` | Darn-Write | 12-07 07:05 | 166 min | nothing; the orch asked the operator, then lifted the pause |
| 3 | `tenting-na-without-landlock` | Run-Shed | 12-15 06:50 | 808 min | chase at 10 min, knock-off at 21 min, then nothing |
| 4 | `ts-loomcli-queue-flows` | Darn-Write | 12-10 14:35 | 78 min | chase at 14:56, then nothing for 57 min |
| 4 | `gate-target-list-read-cost` | Finalize | 12-05 13:30 | 72 min | chase, then a post at 13:51, then nothing for 50 min |
| 4 | `peer-link-core` | Weave | 12-15 17:53 | 43 min | chase, then a knock-off at 18:15, then nothing for 21 min |
| 5 | `heddle-shared-operator-layer` | Darn-Write | 12-10 12:58 | 63 min | nudge, a piecer whose hold was refused, then a chase |
| 5 | `area-trial-lyt` | Darn-Write | 12-15 12:11 | 49 min | nudge, a piecer whose hold was refused, then a chase |

## Cause 1: an API error in a session's first own turn is not read

The watch revives a session two idle minutes after an API error.
It sends a notice at the next probe, 30 seconds later.
None of the three runs got a notice or a piecer, and their own traces show why the dobby could have known:
each logged `state=idle-stalled cause=api-error` within a second of the error.

- `shuttleengine.ReadAgentActivity` reports an API error only from a turn end past the run's prompt.
  `newestTurnEnd` in `internal/shuttleengine/activity.go` finds that turn end.
- A turn that ends in an API error fires Claude Code's `StopFailure` hook and no `Stop`.
- `Claude.ParseEvents` in `claudeengine/events.go` turns only `Stop` and `AskUserQuestion` lines into events.
  It drops `StopFailure`.
- In the session's first own turn no earlier `Stop` follows the prompt.
  The reading then says no error, and `judgeAgents` finds no condition.
  With an earlier own turn end, the transcript is read and the error is found.

All three sessions had ended no turn of their own before the error.
The dobby does read the session state that knows of the error, but only to tell whether an agent is mid-turn.
The quiet window would have caught the stall at 30 minutes, so this hole costs up to half an hour each time.
Six sessions stopped on the weekly usage limit on 12-16 at 15:51 passed the same way with no notice;
they carried on by themselves at the reset, ten minutes later.

The open entry `step-loop-idle-stalled-unbounded` covers this stall:
its run, `peer-ssh-entry-link`, shows the same log line.
That entry asks only about the step loop, so its work should take in the dropped `StopFailure` too.

## Cause 2: a pause lym sets itself holds the watch off without end

On 12-06 at 19:13 the push check found that `autonomy-executors` had rewritten a pushed commit, and paused the run.

- The pre-push check in `internal/loomcli/prepush.go` calls `tendercli.PausePair`.
  That writes a plain pause with no reason.
- While `pause.Covered` is true, `knockOffRun` in `internal/dobbyengine/knockoff.go` holds every stall.
  `noticeCondition` in `runnotice.go` returns no condition.
- Nothing tells a pause someone chose from one lym set, and nothing speaks of a pause that stands.

The orch was told once, at 19:13, and mailed the writer how to mend the branch.
The writer stood until the operator typed into its pane at 20:20.
It then worked on under the pause, finished at 07:05 the next morning, and stood again until 09:51.
The batten run had failed at Run-Shed when the pause came,
and the run notices skip a run whose batten status is not running.
So the child would have gone unread without the pause as well.

Amending a pushed commit is refused since then, but the check still pauses a run when origin moved what it works on.

## Cause 3: the chase of a batten run's own halt names no batten verb

`tenting-na-without-landlock` stopped twice at once on 12-15:
its child at a review, and its batten run at Run-Shed, over uncommitted board files.
The orch resumed the child, which landed at 07:08.
The batten stop stood until the orch found the worktree the next morning.
Until then the pair stayed up and the board entry did not end.

- `chaseLine` picks `lym batten run` and `lym batten goto` as the way forward of a batten stop,
  but uses that text only for an arbiter or an unsettled halt (`internal/dobbyengine/knockoff.go`).
- A halt handed to the orch takes the default line, which says only "settle the halt".
- When a decision was recorded after the halt, the line adds `lym loom resume` in the task worktree.
  That resumes the child and not the batten run.

The orch had run that very command eleven minutes before the chase came.
It read the chase as being about a stop it had already settled, and left it.
No piecer took the stop, since a batten run's own stop always goes to the orch.
The dobby's teardown step logged the pair as failing through the day, in its own log alone.

## Cause 4: a standing stall is told once and then never again

A stall gets one chase, and a halt or a gate stall one knock-off post after it.
An idle or row-overrun stall is never posted at all.

- `chaseStall` in `internal/dobbyengine/knockoff.go` sends nothing more for a chased slow stall,
  or for any stall once its post has gone out.
- `coverStall` hides each later stall of the same row visit behind the chased one, and the nudge is also one per visit.
- `remindOfWaits` in `waitreminder.go` repeats an open post only while the operator's presence says Slack.

In `ts-loomcli-queue-flows` the writer waited for the machine's load to fall below 11, with six runs on it.
The orch judged the chase a wanted wait and let it stand.
The writer fell silent again, and the new idle stall at 15:05 went nowhere.
In the other two the orch had asked the operator, and nothing repeated the question.
`gate-target-list-read-cost` needed one line committed, and went on once the operator came back and said so.
Cause 3's run stood 787 minutes after its post for the same reason.

## Cause 5: the piecer's hold is always refused

The settlement table gives a piecer the verb `hold` at `full`, and its prompt names `lym tender pause <run> --hold`.
The verb refuses it each time:
`refuseOutsideOwnReach` in `internal/tendercli/cli.go` lets an agent pause only its own pair, and a piecer has none.
The same check covers `lym tender revive`, which the piecer's `respawn` verb also names.

Both piecers tried the hold, were refused and handed the stop to the orch, which acted within three minutes.
A second piecer in `heddle-shared-operator-layer` met the same refusal.
The writer in `area-trial-lyt` was not idle:
it ran one shell loop for 50 minutes, which writes nothing to its transcript.

## Already fixed

- **A parked run read as failed.**
  `bolt-squash-daily` and `tented-verbs-via-broker` waited on a dependency on 12-11,
  and batten read each wait as a failure.
  Both were chased and posted as knock-offs, and stood 34 and 25 minutes as they should.
  `03c507f52` made batten wait on a parked child.
- **A piecer's verdict that did not parse.**
  Four chases and one notice went on to the orch because the verdict's free text broke its YAML.
  Each first waited out the piecer's full ten minutes.
  `03c507f52` reads such a verdict line by line.

## Not counted as stalls

- **Runs the orch held with a reason:** `kwinplace-no-use-followup-7ae50c` (517 min), `area-host-exits` (188 min),
  `tent-drop-bolt-git-grants` (184 min), `bolt-squash-daily` (66 min) and `pytest-counter` (59 min).
  The first and third were chased, and the hold was the orch's answer.
- **Waits on the operator or the orch by agreement:** `pyt-septim-farm-trial`,
  and the Sampler sessions `readme-account-two-lines` and `gui-sketches`.
- **Runs waiting their turn to land:** up to 102 minutes at Finalize, behind the parent lock.
  The watch chased three of the four longest.
- **Long rows with a working agent**, such as `one-shot-comparison` and `farm-language-seam`.
- **Sessions cut by the network on 12-16:** silent for up to 30 minutes, under the quiet window.
- **`sonnet-fan-bench-b1`:** a replay of old records, not a run.

## How the cases were found

- **Runs:** the status record of each archived run that ended in the window, 699 in all, and of the 5 in flight.
  Each row visit, halt and gate in them was timed against the watch's bounds:
  30 idle minutes and 10 more for an idle run, 60 minutes or three times the phase's median for a row,
  10 minutes for a halt and 90 for a verify.
- **Silence:** the agents' transcripts, read for stretches of 25 minutes or more with no session of the run writing,
  for API errors that left a session silent, and for lines the operator typed into a silent pane.
- **What the watch did:** the hub's event record, the dobby's own log, the piecers' verdicts and the orch's transcripts.
- **Gates:** 15,228 tier run records; the longest ran 26 minutes.

The event record opens on 12-03 at 13:12, so a chase before that shows in no event.
No silent stretch of 25 minutes was found before that time outside a Sampler session.
Nudges began on 12-07 and piecers on 12-05, so earlier runs had only the chase and the post.
