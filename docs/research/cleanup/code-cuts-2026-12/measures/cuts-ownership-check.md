# Measured: the owner check spelled by each caller

```yaml
date: 2026-12-28
commit: 051037cde
by: cuts-ownership-check, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-ownership-check | 051037cde, fdcf5825d | 40,480 → 40,474 | 55,995 → 56,011 | 53,779 → 53,795 | 771.9 → 780.5 | 54.7 → 60.5 | 103,952 → 103,938 | none over the limit | `config gate --resolved` 42.8 → 45.9 MB, not measured again, see Spread | none | 5.6 to 11.0 | Tests fell by six, each named below. Peak memory passed its limit on `version`, `--help`, `board list` and `config gate --resolved`, and was not measured again. The reason is one rule for who may drive a run: the callers that asked for the owner, the adopt subject and the verdict in turn now ask once, and two places that could read another machine's run as this one's are closed. |

## Tests that are gone

- `TestOwnersEffective/AbsentSlugReadsAsNoOwner` held the fault itself: a slug the board does not hold read as owned here.
  `TestOwnersEffective/AbsentSlugReadsItsParentsOwner` holds the answer that replaced it.
- `TestOwnersEffective/OwnedElsewhere_EmptyOwnerIsOwnedByNoOther`, `OwnedElsewhere_SameOwnerIsNotElsewhere`
  and `OwnedElsewhere_OtherOwnerIsElsewhere`:
  `TestOwnersEffective/OwnershipOf` has a case for each, through the method the callers use.
- `TestRefuseStartOwnedElsewhere/AbsentEntryPasses` held the same fault at the start of a run.
  `TestRefuseStartOwnedElsewhere/AbsentEntryReadsThePrimesOwner` holds the refusal.
- `TestSubjectRuns/TheHubsRootTakesTheRootTasksOnly` is renamed
  `TestSubjectRuns/TheHubsRootTakesTheRootTasksAndARunOffTheBoardOnly`, since a run off the board now moves with the root.
- `TestDobbyRules/pair/beam`, `pair/no_junction`, `pair/no_mark` and `pair/no_record` tested a rule of the second pair walk,
  which is gone.
  `TestHubStopWorktrees_SplitsBeamsFromTaskPairs` and `TestHubOrchs_ListsWiredBeamsAndSkipsUnwiredPairs`
  cover the one walk over real pairs: a beam, a pair without the beam mark, and a pair without its junction.
  `TestHubOrchs_ListsWiredBeamsAndSkipsUnwiredPairs` also covers a pair with a junction and no origin record.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798438506457676012-991656 | before | 771.9 | 54.7 | 55,995 | 53,779 | 40,480 |
| 1798439113399884572-1078706 | after, void | 776.1 | 67.9 | not read | not read | 39,267 |
| 1798439230622290798-1104395 | after | 780.5 | 60.5 | 56,011 | 53,795 | 40,474 |

The void run failed `TestParity_Scenario/batten_step_with_the_run_lock_busy`, a fault in this cut:
the first start in a hub writes this machine's id, and the owner check used an identity read before that.
After the failure the packages of `lymnet` and the tests the farm lacks a program for did not run, hence its lower count.
`fdcf5825d` fixes the fault, and the next run passed.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.024–0.059) | 0.028 (0.025–0.050) | 41.6 (39.7–42.9) | 44.3 (43.6–45.5) |
| `--help` | 0.027 (0.022–0.040) | 0.028 (0.023–0.041) | 40.8 (40.0–41.5) | 43.6 (42.0–48.4) |
| `board list` | 0.590 (0.523–1.013) | 0.592 (0.519–0.791) | 48.2 (47.0–49.8) | 51.6 (50.8–52.7) |
| `config gate --resolved` | 0.049 (0.035–0.061) | 0.046 (0.039–0.066) | 42.8 (41.9–43.4) | 45.9 (45.0–47.2) |
| `quarry toc internal/gatecli` | 0.870 (0.827–0.921) | 0.866 (0.794–0.879) | 79.7 (71.7–84.0) | 81.4 (77.1–88.4) |
| `loom peers` | 0.787 (0.660–1.126) | 0.772 (0.656–1.026) | 102.5 (100.7–103.0) | 105.0 (104.2–106.2) |
| `loom lint-limits` | 1.274 (1.069–1.731) | 1.226 (1.109–1.827) | 264.2 (244.0–314.2) | 266.0 (212.2–311.9) |
| `fabric status` | 0.469 (0.377–0.622) | 0.478 (0.373–0.716) | 177.4 (141.9–178.6) | 180.6 (144.5–181.6) |

Every command exited 0, and each build started the same number of processes for each command.

Peak memory rose by 2 to 3 MB on every command, `version` among them, which reads no owner.
[cuts-abort-guard](cuts-abort-guard.md) saw a rise of the same size on the same commands,
and there a second series did not show it again on `version` and `--help`.
No second series was run here, so the cause is open.
