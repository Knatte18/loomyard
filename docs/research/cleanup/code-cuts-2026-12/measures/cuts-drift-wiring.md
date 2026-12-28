# Measured: the second wiring of Drift, the seats of two removed agents, and checks made twice

```yaml
date: 2026-12-28
commit: 87bbf0bd1
by: cuts-drift-wiring, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-drift-wiring | 87bbf0bd1, 1fc3d53e6 | 39,894 → 39,885 | 57,565 → 57,559 | 55,348 → 55,351 | 870.5 → 841.1 | 87.2 → 139.2 | 104,172 → 104,147 | none over the limit | `--help` 41.4 → 44.4 MB, not from the cut, see Spread | none | 7.9 to 15.3 | 9 fewer tests, all of removed code or covered by another test. No other figure passed its limit because of the cut. The other reason: the `lym drift` verbs and a run's Drift rows now share one wiring, one set of time limits and one check before the main capture. |

## Tests that are gone

10 names are gone and 1 is new.

They tested only the code that ended the seats of the removed `drift-baseline` and `drift-verify` agents:

- `TestStrandRoleStopper_StopsOnlyTheToldRoles` with its 6 cases.
- `TestDriftBaseline/a_live_chair_of_either_removed_role_is_ended_before_the_scope_is_recorded`.

Covered by another test:

- `TestCaptureSpawnRequest_StartsInTheAnchoredDirectory` tested the run's own copy of the request that starts a capture.
  `TestWorktreeRequests_JoinOnTheWorktreeRootAndStartInTheAnchor` in `internal/driftcli` now checks the one request both use.

Renamed, since no chair is left to end:

- `TestDriftVerify/drift_switched_off_ends_no_chair_and_makes_no_commit`
  is now `drift_switched_off_makes_no_commit_and_no_capture`.

## Spread

- **Before:** call `1798472109105657948-2044451`, green, with 58 tests skipped.
- **After:** call `1798472783249564043-2236858`, green, with 58 tests skipped.
- **Each side ran once**, since gate CPU differs by 3 %, under the limit of 10 %.
- **The after run holds `internal/loomcli` twice.**
  The package took 82.0 seconds, over its budget of 60, so the gate ran it once more alone, in 76.1 seconds.
  The gate called that time unconfirmed, since other work kept the farm machine's CPUs busy.
  The before run had no such repeat.
  The second run adds names to the log but none to the test count, and the names above leave it out.
- **Command memory** first read 3 to 7 % higher for the after build in all eight commands,
  though that build is the smaller file.
  15 more rounds with fresh copies of both builds, the after build first, gave no such difference:
  `--help` took 44.0 MB after and 44.2 MB before.
  The before file of the first rounds, run again beside them, had itself gone from 41.4 to 43.5 MB.
  So the rise comes from the measuring and not from the code; what in it was not found.
- **Commands** ran 15 times on each build, in turn, and every exit code was 0, in the extra rounds too.
  The largest change of CPU time was `loom peers`, 1.04 → 0.99 s, 5 %.
- **Load** is that of the machine the commands ran on, during the first rounds.
  It was 5.9 to 11.0 during the extra ones, and 13.2 right after the before gate run.
