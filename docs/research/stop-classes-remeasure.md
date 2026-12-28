# Run stops measured again: halts per landed run on the current build

```yaml
date: 2026-12-03
commit: 62b8de13f
by: stop-classes-remeasure, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the refused arbiter verbs were traced to a hold written only once the arbiter's session had ended,
  and the hold is now written before its agent starts (`895a67e2a`, `arbiter-verbs-refused-no-hold`).
  For the rise in `decision` escalations, the arbiter rules such findings itself and may grant one extra round (`3229d5a47`),
  at every autonomy level since `1cf49012a`.
  Halts per landed run were not counted again by this method.
```

This study repeats the halt count of [stop-classes-2026-11-27](autonomy/stop-classes-2026-11-27.md)
on runs landed after the stop fixes, on the loomyard hub on one machine.
`main` stood at `62b8de13f` when the records were read.
Nothing was run or probed; every figure is read from records.

## Findings

- **Halts per landed run did not fall: 0.38 before, 0.45 now** (115 halts over 301 runs, 18 over 40).
- **Review escalations rose from 0.17 to 0.35 per landed run**, and they are 14 of the 18 halts.
  All 14 are at Code-Review, and 11 have cause `decision`.
- **All other halts fell from 0.22 to 0.10 per landed run** (65 to 4).
- **Driver stops that leave no halted state went from 46 to none** in the same runs.
- **The arbiter settled 1 of the 14 escalations.**
  It judged 13 of them and handed 12 on.
  In 4 of those 12 it had chosen a verb, and the verb refused it with "no arbiter attempt holds the stop".
- **Halts are shorter**: an escalation's median hold fell from 92 s to 62 s, and its longest from 95 min to 86 s.
- The sample is 40 runs landed within 16 hours.
  It shows the rise in escalations, but a class that was rare before cannot be shown gone by a zero in it.

## Windows read

| | Before | Now |
|---|---|---|
| Runs landed | 11-13 00:00 to 11-27 19:30 UTC | the 40 newest landed from 12-01 on: 12-02 18:47 to 12-03 10:14 UTC |
| Landed runs | 301 | 40 (of 131 landed from 12-01 00:00 UTC) |
| Of them on the darn recipe | 249 | 39 (the other is jacquard) |
| Runs with at least one halt | 78 (26 %) | 14 (35 %) |
| Halts | 115 | 18 |
| Halts per landed run | **0.38** | **0.45** |
| Halts per landed darn run | 0.29 (73 / 249) | 0.46 (18 / 39) |
| Escalations per landed darn run | 0.09 (23 / 249) | 0.36 (14 / 39) |
| Other halts per landed darn run | 0.20 (50 / 249) | 0.10 (4 / 39) |

The darn rows show that the rise is not an effect of a changed recipe mix.

`beam.autonomy` was off for nearly the whole earlier window,
and the arbiter verdicts of the new window that name a level name `full`.

## Method

- A halt is a `Run-Transition` commit in the records repository whose subject reads `loom:` or `batten:`,
  a row, and `-> awaiting`, `-> blocked` or `-> failed`.
  `paused` states are left out, as the earlier study left out the pauses a bench or the hub asked for.
- Run over the earlier window without regard to landing, this reproduces the earlier study's 131 halts,
  and the classing of their `status.json` error texts reproduces its count in every halted class.
  The same rules class both windows here.
- A landed run is an archive tag of the records repository that `lym report landed` lists as `indexed` or `derived`,
  or that `lym report convergence --since 2026-11-13` joins to a landing commit.
  The second source adds the runs whose history ends past `Finalize`, such as those that filed a raddle proposal.
- A halt belongs to the landed run of its slug whose archive tag follows it.
  16 of the earlier study's 131 halts belong to no run landed in its window.
- A hold runs from the halt's commit to the same run's next `running` commit.
  One new halt, the stale build, has none.
- Who settled a halt, and the stops with no halted state, are read from each run's `go-settle.jsonl`.

## Classes with a fix since 11-27

"Expected" is what 40 runs would hold at the earlier rate.
A fix marked "settles" changes who answers the halt and does not stop the halted state from being entered,
so it cannot by itself lower the count.

| Class | Before (per run) | Now (per run) | Expected | Fix since 11-27 | Did the count fall |
|---|---|---|---|---|---|
| Escalation, `decision` | 19 (0.063) | 11 (0.275) | 2.5 | `bb8030c37` routes it, `8a6906214` one settler | no, it rose |
| Escalation, `budget` | 14 (0.047) | 3 (0.075) | 1.9 | `51f7afe85` the arbiter takes it (settles) | no |
| Escalation, `hard-cap` | 13 (0.043) | 0 | 1.7 | `bb8030c37` routes a round no verb can settle (settles) | yes, weak evidence |
| Board claim push refused | 11 (0.037) | 0 | 1.5 | `aca70e66d` shorter lock holds, `e0e69cc36` (settles) | yes, weak evidence |
| Agent never ready | 12 (0.040) | 0 | 1.6 | `e0e69cc36` (settles) | yes, weak evidence |
| Gate attempts exhausted | 4 (0.013) | 0 | 0.5 | `e0e69cc36` (settles) | too rare to tell |
| Bounce budget exhausted | 3 (0.010) | 0 | 0.4 | `e0e69cc36` (settles) | too rare to tell |
| Strand lost | 3 (0.010) | 0 | 0.4 | `e0e69cc36` (settles) | too rare to tell |
| Fixer fork failed | 3 (0.010) | 0 | 0.4 | `e0e69cc36` (settles) | too rare to tell |
| Session timed out | 3 (0.010) | 0 | 0.4 | `e0e69cc36` (settles), `d8258c16b` warns before the limit | too rare to tell |
| Origin or GitHub unreachable | 4 (0.013) | 1 (0.025) | 0.5 | `3fb0787e3` quiet push retries, `281581a9c` start waits | no |
| Running build older than a stencil | 4 (0.013) | 1 (0.025) | 0.5 | `de87d0865`, for a newer config only | no |
| Webster failure or audit finding | 4 (0.013) | 0 | 0.5 | `56f209b9d`, `dabd056b6` | no evidence: one jacquard run |
| Landing stop | 1 (0.003) | 1 (0.025) | 0.1 | `6ca045222`, `132b6757f` | no |
| Deploy failed at `Land` | 1 (0.003) | 1 (0.025) | 0.1 | `ddfe92bab` `Land` waits for origin | no |
| Stops with no halted state, batten steps | 46 (0.153) | 0 | 6.1 | `3fb0787e3`; `b4236816a` landed on 11-26, inside the earlier window | yes |

The settlement bounds of `e0e69cc36` covering board claims, agent failures, gate attempts and the bounce budget
had nothing to act on in the new window, so this study says nothing about how well they settle.

No fix since 11-27 is matched to the other halted classes:
`circling` escalations (4 before, none now), review files that are not valid YAML (4 before, none now;
their fix `e6b40df6a` landed on 11-19) and defects or hub config at a row (8 before, none now).

## The 18 halts

| Class | Count | Runs | Settled by | Held: median / max |
|---|---|---|---|---|
| Escalation, `decision` | 11 | `intake-agent-guard` (2) and one each of the runs listed below | arbiter 1, parent 10 | 70 s / 86 s |
| Escalation, `budget` | 3 | `account-usage-ledger`, `account-pick-admission`, `septim-ssh-shortcut` | parent 3 | 47 s / 59 s |
| Landing stop | 1 | `status-line-row-kind` | parent | 29 s |
| Deploy failed at `Land` | 1 | `pacing-five-hour-only` | parent, after the tackler handed back | 42 s |
| Origin unreachable at `Worktree-Create` | 1 | `orch-resume-no-run-dir` | tackler | 24 s |
| Running build older than a stencil | 1 | `fabric-reader-first` | driver hand-over | not recorded |

The other `decision` runs are `account-pick-admission`, `account-task-account`, `dobby-intake-triage`,
`farm-tier2-green`, `gate-tier-local-only`, `intake-github-stand-ins`, `orch-resume-no-run-dir`,
`pacing-five-hour-only` and `usage-limit-recording`.
The arbiter's one resume was on `account-task-account`.
The second escalation of `intake-agent-guard` was recorded as an operator step with no arbiter.
The earlier study, over all its halts, gave lym 67 of 131 and, among escalations, lym 34 of 62.
In the new window lym, driver and agents together, settled 3 of 18.

## Why the arbiter handed on

- **A refused verb, 4 cases**: `gate-tier-local-only`, `account-pick-admission` (round 1),
  `pacing-five-hour-only` and `septim-ssh-shortcut`.
  Each verdict quotes `lym loom circling` answering that the caller is the run's arbiter,
  but no arbiter attempt holds the stop.
  All four come after `8a6906214` introduced that refusal.
  Every verb an arbiter of the window tried after 12-02 19:38 local time was refused this way;
  the one that went through, on `account-task-account`, was before.
  The cause was not traced.
- **Its own rules, 8 cases**: mostly an open BLOCKING finding that `full` autonomy lets no accept pass,
  or a call the record does not make after the task's scope has closed.
  Several of these verdicts turn on test stand-ins that need a recording only the operator can start,
  or on a departure from the decision record.

## Not measured

The earlier study also counted stops seen only in notices and in the orch's transcripts.
Those sources were not read, so these classes and their fixes since 11-27 have no new count:

- `driver_not_parked` refusals (`19878881c`).
- Failed-push notices and refused starts (`3fb0787e3`, `281581a9c`).
- Dead drivers, API errors, unsettled stalls and quiet notices (`eba83180a`, `1ed1c397b`, `0106cb9a5`).
- Agent questions, raddle approvals, permission dialogs and hung commands.

A run that waited on a question without entering a halted state counts here as not halted.
