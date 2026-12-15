# A darn light run against one plain session on two landed tasks

```yaml
date: 2026-12-14
commit: 87eb95633
by: harness-cost-bench, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Measured 2026-12-14.
Across runs since 2026-12-13, the darn writer is about 19% of a run's spend,
and review and fixes are about 27%.
This study asks what a darn `light` run costs per landed change
against one plain Claude session doing the same task with no review,
and what darn's Code-Review catches that the plain session leaves in.

## Answer

- **The darn runs cost 3.6 times the plain sessions**: $12.60 against $3.47 over the two tasks, $9.13 more.
  The darn writer alone cost about what the plain session cost, $3.65 against $3.47;
  the difference is the review segment, the description and its review.
- **Per changed line the darn runs cost 1.9 times as much**: 1.75 cents against 0.94 cents.
  The plain diffs are smaller, 371 lines against 721, and neither landed.
- **The plain sessions leave in 8 of the 12 review findings that apply to them, in full or in part**, 5 of them MEDIUM:
  the reported mis-placement still happens when a desktop is full,
  and the takeover log can name a stacks file that holds no stacks, or name none.
- **The one BLOCKING finding is a defect the plain session never made**:
  the darn writer's design orphaned a stalled pusher's process group,
  and the plain design keeps the group in the end sequence.
- **One plain diff is red**: the pusher session added a field to the spawn request,
  and 13 `TestStart` rows still expect the old one.
  Darn's verify gate would have caught that, not its review.

## Inputs

Two darn runs with profile `light` that landed since 2026-12-13,
each between 100 and 600 changed lines, in different packages,
and each with Code-Review findings its fixer took.

| | kwinplace | pusher |
|---|---|---|
| Task slug | `kwinplace-untiled-window-covers` | `pusher-stall-stack-capture` |
| Landing commit | `0a6c3f1b0` | `761480a03` |
| Parent commit on `main` | `0cfa0a248` | `fca3d21eb` |
| Packages | `internal/kwinplace`, `internal/reedcli` | `internal/runpusher`, `internal/runproc`, `internal/proc`, `internal/lymdirs` |
| Code-Review findings taken | 5 | 8 |

## Method

The darn arm is each run as it landed:
dollars and tokens are the sums of its usage records' sessions, which list no forks,
and its changed lines are the landing commit's diff against its parent.

For the plain arm, a bench worktree was reset to each input's parent commit.
One Opus 5.5 subagent at effort `medium` got the input's board body as its brief, with four standing lines:
load the prose, code-quality, testing, Go comments and Go testing skills; never `cd`; run no tests; commit when done.
It had no plan, no review and no test run before it said done.
Its dollars come from its transcript,
each message's usage priced at the list prices `internal/shuttleengine/claudeengine/pricing.go` holds.
After it committed, `lym gate test ./internal/<pkg>` ran once for each package it changed,
and its diff was read against every finding the darn run's Code-Review took.

A finding is **present** when the plain diff holds the defect the finding names, and **absent** when it does not.
The plain commits are `0208e21b6` (kwinplace) and `175b7ca8d` (pusher),
kept on the local branches `harness-cost-bench-b1` and `harness-cost-bench-b2`.

## Cost and size

| | kwinplace darn | kwinplace plain | pusher darn | pusher plain |
|---|---|---|---|---|
| USD | 4.99 | 1.29 | 7.61 | 2.18 |
| USD, writer session alone | 1.17 | 1.29 | 2.48 | 2.18 |
| USD, review, fix and bouncer sessions | 3.41 | — | 4.45 | — |
| USD, description, its review and other sessions | 0.41 | — | 0.68 | — |
| Input tokens | 236 | 52 | 314 | 52 |
| Cache-write tokens | 498,524 | 101,408 | 731,841 | 167,231 |
| Cache-read tokens | 6,996,252 | 1,662,311 | 11,139,843 | 2,811,371 |
| Output tokens | 120,340 | 22,333 | 175,108 | 39,037 |
| Changed lines | 317 | 129 | 404 | 242 |
| Of which test lines | 139 | 62 | 151 | 102 |
| Cents per changed line | 1.57 | 1.00 | 1.88 | 0.90 |

The darn writer and review sessions ran on Opus 5.5;
the fixer, bouncer and description sessions ran on Sonnet 5.5.
The pusher run's other sessions include a $0.18 conflict session.
The plain sessions took 3.4 and 5.9 minutes.

## Gate result of the plain arm

Each call ran tier0, the default for a package call.

| Package | Passed | Failed | Skipped |
|---|---|---|---|
| `internal/kwinplace` | 224 | 0 | 2 |
| `internal/runpusher` | 134 | 14 | 3 |
| `internal/runproc` | 45 | 0 | 0 |
| `internal/proc` | 78 | 0 | 15 |
| `internal/lymdirs` | no tier0 test | | |

The 14 `internal/runpusher` failures are `TestStart` and 13 of its rows.
The plain session gave `spawnRequest` a `Stderr` field and left each row's expected request without it.

## Findings against the plain diff

### kwinplace

| ID | Severity | Finding | Plain arm |
|---|---|---|---|
| F1 | MEDIUM | Every window that may move is exempt from covering before the plan knows which get a tile, so one left in place can have another window snapped over it | present: retile and seating exempt every hub window they may move, with no second pass |
| F2 | MEDIUM | A window on all desktops, reported with an empty desktops list, never covers a tile | present: the cover test is `slices.Contains(window.Desktops, desktop)` |
| F3 | LOW | The retile help still states the old free-tile rule | present: `internal/reedcli` is unchanged |
| F4 | LOW | The `freeTiles` doc says moving windows take no tile, though a tile holding one still counts | absent: its doc says only that moving windows' frames take no tile |
| F5 | LOW | Covering ignores the window's output | absent: it requires `window.Output == tilingOutput` |

F1 is the board entry's own defect, recurring whenever a desktop runs out of tiles.

### pusher

| ID | Severity | Finding | Plain arm |
|---|---|---|---|
| F1 | BLOCKING | A holder that exits on SIGQUIT has its record pruned, so its group and descendants, such as a hung `git push`, are left running | absent: the quit runs inside the end sequence on the records read before it, so the group is still signalled; a test row pins it. Descendants outside the group are left, as its doc says |
| F2 | MEDIUM | The stacks file is judged by its modification time, so a file without the dump can be logged as the stacks | present in another form: the log line names the file unconditionally, and every spawned pusher of the target appends to it |
| F3 | MEDIUM | The kept stacks file goes unnamed when this pusher does not take the lock | present: only the took-over line names it |
| F4 | MEDIUM | No test pins the quit's guards: caller and ancestor, start time, unlisted pid, a process outliving the grace | partly present: rows cover a holder that exits and one that outlives the grace; none runs the caller, ancestor, start-time or unlisted-pid guard with the quit on |
| F5 | LOW | A failed SIGQUIT send is logged at Info, overwritten, and the full grace is waited out | absent: a failed send leaves the process out of the wait and the ordinary end follows at once |
| F6 | LOW | The child-process rule's lists disagree on the new end function | present, wider: `pattern/PATTERN-child-processes.md` is unchanged, so none of its lists names `EndRecordAfterQuit` |
| F7 | LOW | The change description overstates what the stderr file holds | not applicable: the plain session wrote no description |
| F8 | NIT | `internal/proc`'s package doc omits the new `QuitProcess` | present: `internal/proc/doc.go` is unchanged |

### Tally

| | Present | Partly present | Absent | Not applicable |
|---|---|---|---|---|
| kwinplace | F1, F2, F3 | | F4, F5 | |
| pusher | F2, F3, F6, F8 | F4 | F1, F5 | F7 |

Defects the plain diffs hold and the darn diffs lack were not sought beyond the gate result.

## What the review bought

The darn runs cost $9.13 more over the two tasks, $4.57 a task, about 1.3 cents per line the darn diffs changed;
$8.95 of it is the review segment, the description and its review.
For that, the landed diffs fix what the plain diffs still hold:
two placement defects, one of them the reported defect itself;
a takeover log that can name the wrong file or none;
an untested guard set;
three stale docs or help texts.
The review's most severe catch, the BLOCKING orphaned group, guarded against a defect of the darn writer's own design,
which the plain session's design did not make.
The plain pusher diff's red gate shows the other half of what the plain session lacks, a test run before done.
That is not review, and darn's verify gate catches it.

## Limits

- Two inputs and one plain sample each; a second sample of the same brief may design differently and hold other findings.
- Each finding was judged present or absent by reading the plain diff, not by a blind review or a test written for it.
- The plain sessions got the board body and the four standing lines above,
  without the decision record or the repository rules a darn writer's prompt carries.
- The darn figures include the sessions that land a change on `main`;
  the plain figures stop at a commit on a bench branch.
