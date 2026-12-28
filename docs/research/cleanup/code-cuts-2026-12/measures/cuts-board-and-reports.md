# Measured: one write path for the board, and four smaller copies

```yaml
date: 2026-12-28
commit: a33c24480
by: cuts-board-and-reports, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-board-and-reports | a33c24480, f8bd64a64 | 40,279 → 40,260 | 57,625 → 57,621 | 55,402 → 55,395 | 770.5 → 768.6 | 84.2 → 61.0 | 104,508 → 104,507 | none over the limit | `loom lint-limits` 226.9 → 263.2 MB, not shown to come from the cut, see Spread | none | 5.4 to 34.9 | 19 fewer tests; no other figure is shown to have moved because of the cut. The other reason: every board write that waits for its push now goes through one function, so a change of how the file every machine shares is written is made once. |

## Tests that are gone

28 names are gone and nine are new.

They tested only removed code:

- `TestJudgeHoldWrite` with its cases `NoHoldStands`, `TheSameKindAndSubjectsRepeat`, `AnotherKindIsAppended`,
  `OtherSubjectsAreAppended`, `AnotherMachinesHoldStands`, `AFormerNameReadsAsTheSameMachine`
  and `AnotherMachinesHoldAfterOneOfThisMachinesStillStands`: only tests called the hold writer it judged for.
- `TestOwnerAndHoldWrites_RefuseABadRequestBeforeTheBoard/AHoldOfAnUnknownKind` and `/AnAdoptFixHoldWithNoFixTask`:
  they were refusals of the same hold writer.

Renamed, with the same cases:

- `TestOwnerAndHoldWrites_RefuseABadRequestBeforeTheBoard` with its other six cases
  is `TestSetOwners_RefusesABadRequestBeforeTheBoard`.
- `TestCLI/ErrorAndEdgeCases/TestCLIRemoveNonexistentTask` is `TestCLI/Contract/TestCLIRemoveNonexistentTask`.

Another test covers them:

| Gone | Covered by |
|---|---|
| `TestCLI/Contract/TestCLIUpsertTask` | `TestCLI/RenderFailureWarning/upsert`, which checks the same `task` field, and every step that files an entry |
| `TestCLI/Contract/TestCLIGetTask` | `TestCLI/LookupContract/get_by_slug` |
| `TestCLI/Contract/TestCLISetPhase` | `TestCLI/LookupContract/set_status_by_slug`, which now also reads the stored status |
| `TestCLI/ErrorAndEdgeCases` and its case `TestCLIGetNonexistentTask` | `TestCLI/GetBody`, which gets an absent slug, and the `remove_by_slug` case of `LookupContract`, which gets a removed one |
| `TestCLI/GetAndRemoveByID` | `get_by_id`, `remove_by_id` and the new `get_carries_kind_labels_and_recipe` of `TestCLI/LookupContract` |
| `TestNewTask/ID_is_set_to_the_provided_nextID` | `TestUpsertVerbs/upsert/store_numbers_new_tasks_in_sequence` |
| `TestNewTask/short_name_field_round-trips_onto_Task.ShortName` | `TestUpsertFieldAllowlist/upsert_short_name_field_allowed_and_persisted` |
| `TestNewTask/recipe_field_round-trips_onto_Task.Recipe` | `TestUpsertFieldAllowlist/upsert_recipe_field_allowed_and_persisted` |
| `TestNewTask/absent_recipe_field_reads_back_as_the_empty_string` | `TestNewTask/omitempty_keeps_a_record_with_no_recipe_free_of_the_key` |

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798467809454883426-390959 | before | a33c24480 | 770.5 | 84.2 | 57,625 | 55,402 | 40,279 | green |
| 1798468397696593534-525719 | after | f747b23fd | 775.8 | 70.8 | not read | not read | 39,055 | red |
| 1798468557510601524-569029 | after | f8bd64a64 | 768.6 | 61.0 | 57,621 | 55,395 | 40,260 | green |

- The red run gives no figure of the cut: the tests of the `lymnet` module did not run in it.
  It failed because a report with no finding printed `null` in place of an empty list, which the last commit repairs.
- Both runs of the after side ran `internal/beamcli` and `internal/tendercli` a second time to check their cost.
  Their names therefore stand twice in the log, so the new names were compared with each name counted once.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.035 (0.027–0.069) | 0.034 (0.025–0.049) | 42.1 (39.8–42.8) | 44.9 (43.4–45.5) |
| `--help` | 0.034 (0.024–0.042) | 0.033 (0.022–0.042) | 41.3 (40.2–42.9) | 43.9 (42.9–45.1) |
| `board list` | 0.230 (0.154–0.263) | 0.231 (0.153–0.296) | 47.2 (46.3–48.8) | 50.9 (50.0–52.2) |
| `config gate --resolved` | 0.055 (0.040–0.064) | 0.055 (0.040–0.070) | 43.8 (42.7–46.3) | 47.4 (46.3–48.2) |
| `quarry toc internal/gatecli` | 0.927 (0.833–0.975) | 0.890 (0.825–0.961) | 79.5 (73.5–83.1) | 83.6 (79.1–89.0) |
| `loom peers` | 0.272 (0.182–0.307) | 0.241 (0.192–0.302) | 77.6 (75.6–80.5) | 81.1 (78.2–82.8) |
| `loom lint-limits` | 1.323 (0.918–1.564) | 1.313 (0.980–1.575) | 226.9 (207.7–315.0) | 263.2 (209.7–293.4) |
| `fabric status` | 0.112 (0.093–0.125) | 0.108 (0.094–0.127) | 43.2 (42.2–44.7) | 46.7 (46.0–47.7) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 3 to 4 MB in most commands, `version` included, which reads no board.
  `loom lint-limits` rose by more, but its runs spread over 100 MB.
- The 3 to 4 MB rise that three repeated commands show does not come from the cut.
  `loom lint-limits` was not run again,
  so its rise is not explained beyond the overlap of its two ranges, 207.7 to 315.0 MB before and 209.7 to 293.4 MB after.
  `--help`, `quarry toc`, `loom peers` and `fabric status` were not run again either.
  Fifteen more runs of the three commands, right after, with the two builds and a fresh copy of each, show no rise:

  | Command | Before, copy | After, copy | Before | After |
  |---|---|---|---|---|
  | `version` | 45.0 MB | 44.5 MB | 44.8 MB | 44.6 MB |
  | `config gate --resolved` | 46.9 MB | 46.7 MB | 46.7 MB | 46.7 MB |
  | `board list` | 50.7 MB | 50.3 MB | 50.1 MB | 50.5 MB |
