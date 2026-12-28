# Measured: the decision path of a waiting child, and the doubled watch states

```yaml
date: 2026-12-27
commit: 457db6b53
by: cuts-batten-decisions, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-batten-decisions | a6c97f889, 8db89d531 | 40,416 → 40,394 | 54,704 → 54,713 | 52,499 → 52,521 | 758.5 → 652.3 | 58.1 → 460.3 | 103,617 → 103,588 | none over the limit | none over the limit | none | 47.6 to 102.5 | 22 tests fewer. Gate CPU passed its limit, but this cut does not explain it (see Spread). Other reason: a field added to one of the two types and not the other was lost at every pass, and nothing reported it. |

## Tests that are gone

23 names are gone and one is new.
No other name of the before run is missing from the after run.

These tested only the resume of a waiting child on a decision, which production never reached:

- `TestInnerRunRules/AwaitingActionOf`
- `TestInnerRunRules/ResumeFailureEnd`
- `TestInnerRun_AwaitingAgainAfterResumeGetsReapproveHint`
- `TestInnerRun_AwaitingRefusedResumeRetriesWithoutMarkerThenResumes`
- `TestInnerRun_AwaitingRefusedResumeRetriesWithoutMarkerThenResumes/a_second_stall_after_the_resume_landed_queues_a_second_notice`
- `TestInnerRun_AwaitingRefusedResumeRetriesWithoutMarkerThenResumes/busy_pane`
- `TestInnerRun_AwaitingRefusedResumeRetriesWithoutMarkerThenResumes/not_parked`
- `TestInnerRun_AwaitingSpawnErrorWritesNoMarkerAndRetries`
- `TestInnerRun_OwnerCheck/an_awaiting_child_whose_resume_spawn_is_refused_as_owned_elsewhere_spawns_no_more`
- `TestInnerRun_ReadFailuresLogOncePerEpisode/an_awaiting_resume_refused_not_parked_logs_Info_for_the_first_attempt_and_Debug_after`

These tested only the read of a decision, which production always answered with none:

- `TestInnerRun_ReadDecisionErrorIsHardError`
- `TestInnerRun_ReadFailuresLogOncePerEpisode/the_notice_step's_decision_read`
- `TestNotice_AwaitingLeavesTheRelayToTheDriver/ADecisionRecordKeepsItHeld`

These tested only the content of the marker for a decision already acted on:

- `TestParseDecisionActed`
- `TestParseDecisionActed/length_without_trailing_newline`
- `TestParseDecisionActed/negative_second_line`
- `TestParseDecisionActed/no_newline`
- `TestParseDecisionActed/non-numeric_second_line`
- `TestParseDecisionActed/old_one-line_layout`
- `TestParseDecisionActed/round_trip_multi-digit`
- `TestParseDecisionActed/round_trip_zero`

The other two:

- `TestWire_BattenStatusSeamsReadBattensOwnStatus/HistoryLength` tested a value nothing read.
- `TestNotice_AwaitingLeavesTheRelayToTheDriver/TenMinutesAfterTheReportUndecidedReleasesIt` was renamed to
  `TestNotice_AwaitingLeavesTheRelayToTheDriver/TenMinutesAfterTheReportReleasesIt`, the one new name.

## Spread

The before side is one run, `1798410172553466178-1472643`, made for `cuts-abort-guard` on the same tree.
The after side was run twice, since gate CPU differed by more than 10 %:

| Run | Call | Result | Tests | Skipped | Test processes | Git calls | Gate CPU s | Gate wall s |
|---|---|---|---|---|---|---|---|---|
| 1 | `1798410794149275650-1726425` | green | 40,394 | 58 | 54,713 | 52,521 | 652.3 | 460.3 |
| 2 | `1798411741484367863-2244511` | no test failed, over budget | 40,373 | 88 | 54,710 | 52,512 | 649.8 | 268.9 |

- The table's row uses run 1, the green one.
- **Run 2 ended with exit code 1.**
  `internal/loomcli` took 79.1 seconds, and 80.8 in its re-run, over its budget of 60,
  and slept 31 seconds in its re-run where its baseline allows 26.7.
  In run 1 its re-run took 38.7 seconds and stayed within both.
  This cut changes one file of that package, a test, by taking two lines out of a fake.
  Whether anything but load on the machines slowed run 2 was not looked into.
- Run 2 skipped 30 tests the farm lacks a capability for, and did not run them on Neve as run 1 did.
  Their 21 subtests are the whole difference in the number of tests.
- **Gate CPU is 14 % lower in both after runs, but it is no effect of this cut.**
  The tests of `internal/battenshed`, where most of the cut lies, used 1.2 CPU seconds before and 0.9 after.
  The before side was run once, some ten minutes earlier.
- **Gate wall time went from 58.1 to 460.3 and 268.9 seconds, and is claimed as no effect of this cut.**
  The method takes wall time as context only.
  The logs show `-p=32` for the before call and `-p=8` for both after calls,
  so the after calls ran fewer packages at once.
- The commands ran 15 times with each build in turn, and every exit code was 0.
  The largest change in median CPU is `version`, 0.047 → 0.052 s, and in median memory `quarry toc`, 82,456 → 81,032 KB.
