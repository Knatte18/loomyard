# Measured: the second record of a farm machine

```yaml
date: 2026-12-28
commit: a33c24480
by: cuts-farm-machine-records, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-farm-machine-records | a33c24480, d8b6c4d9a | 40,279 → 40,278 | 57,635 → 57,632 | 55,415 → 55,407 | 774.8 → 775.4 | 83.3 → 84.0 | 104,508 → 104,500 | none over the limit | `version` 42.0 → 45.1 MB, not taken for the cut's, see Spread | none | 5.3 to 15.2 | 1 fewer test. The peak memory of five commands passed the limit of 5 % and is not taken for the cut's, see Spread. The other reason: the peer record is the one record of a farm machine, in place of a copy that each gate call had to repair. |

## Tests that are gone

10 names are gone and 9 are new.

- `TestRecordFarmMachines` tested the removed record: its writes, its move to a new machine name and its list of hubs.
  Its last part, a new hub that enters the record of hubs, is now `TestReadyHubForFarmRecordsANewHubAndSignalsItsListener`.
  That a throttle holds through a rename is now `TestAThrottleFollowsItsFarmMachineThroughARename`, new with its six cases.
- `TestFarmMachines_ListsEveryMachineWithItsPairingOfTheHub` tested the pairing of one hub, which is gone.
  `TestViewFarm_SwitchesRunTheirVerbsAndAHungChildEnds` reads the list from a real peer record.
- `TestHubThrottle_FollowsTheRecordOfTheHubsFarmMachine` is replaced by `TestAThrottleIsListedAndSetPerFarmMachine`,
  which sets, lists, ends and repairs a throttle as it did.
- `TestFarmPanel/HubPairedWithNoMachineListsThemAsUnpaired` showed a machine that is not paired with the hub,
  a state that can no longer occur.
- `TestPickFarmMachine/NoNameTakesTheHubsMachine` tested the choice by the hub's own pairing, which is gone.
- The other five cases of `TestPickFarmMachine` still run, in one loop with no subtest of their own:
  `AnUnknownNameIsRefused`, `NoMachineIsRefused`, `NoNameAmongSeveralIsRefused`, `NoNameTakesTheOneMachine`
  and `TheMachineNamePicks`.

The after log names 24 tests of `internal/viewcli` twice.
That package had passed its cost baseline by 1.2 git calls before the cut too,
and since the cut touches it, it was run once more alone.
It made 396 git calls and started 407 processes on both sides.

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798467853332422940-400164 | before | 774.8 | 83.3 | 57,635 | 55,415 | 40,279 |
| 1798468300084184691-509336 | after | 775.4 | 84.0 | 57,632 | 55,407 | 40,278 |

- Neither side was repeated, since gate CPU differs by 0.1 %.
- The installed `lym` drove both gate runs, so the after run measures the changed tests and code and not a changed gate.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.026–0.051) | 0.030 (0.023–0.046) | 42.0 (39.7–42.7) | 45.1 (44.1–45.9) |
| `--help` | 0.031 (0.023–0.046) | 0.025 (0.022–0.045) | 41.2 (40.1–42.0) | 43.9 (42.9–45.9) |
| `board list` | 0.172 (0.142–0.301) | 0.170 (0.142–0.274) | 47.4 (46.2–49.7) | 50.5 (49.7–54.4) |
| `config gate --resolved` | 0.050 (0.035–0.077) | 0.045 (0.033–0.069) | 43.8 (42.7–45.3) | 46.8 (45.7–49.1) |
| `quarry toc internal/gatecli` | 0.866 (0.775–0.984) | 0.845 (0.765–0.944) | 78.8 (72.3–84.7) | 82.6 (79.0–86.4) |
| `loom peers` | 0.169 (0.138–0.263) | 0.157 (0.138–0.252) | 75.7 (74.4–78.0) | 79.1 (78.0–81.4) |
| `loom lint-limits` | 0.777 (0.661–1.439) | 0.758 (0.677–1.282) | 262.6 (207.5–270.4) | 269.4 (223.3–273.7) |
| `fabric status` | 0.099 (0.089–0.127) | 0.097 (0.091–0.129) | 43.6 (42.4–44.7) | 46.3 (45.3–48.4) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 to 4 MB in most commands,
  past the limit of 5 % in `version`, `--help`, `board list`, `config gate --resolved` and `fabric status`,
  by 6.2 to 7.4 %.
  `version` and `--help` rose with the rest, and they run none of the changed code.
  [cuts-farm-releases](cuts-farm-releases.md) saw the same rise, and it was gone in a second round with fresh copies of the builds.
  No second round was run here, so that the rise has the same cause is not shown.
- The load is the 1-minute average on Neve: 9.1 and 5.5 at the start of the two gate runs, and 5.3 to 15.2 during the commands.
