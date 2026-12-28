# Measured: the choice of which request instructions the orch's role text names

```yaml
date: 2026-12-28
commit: c0c78207b
by: cuts-orch-instructions, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-orch-instructions | c0c78207b, 43d7f7dde | 40,269 → 40,246 | 56,274 → 56,266 | 54,058 → 54,051 | 778.2 → 771.3 | 71.3 → 69.1 | 103,989 → 103,961 | none over the limit | `version` 42.1 → 45.1 MB, not taken as an effect of the cut, see Spread | none | 6.0 to 25.8 | 23 fewer tests, past the limit. The feature is gone, and nobody has to keep it working. |

## Tests that are gone

24 names are gone and one is new.

They tested only removed code, the reading of which request mails can reach the orch:

- `TestRoleRequestKeys_NameARegisteredKeyForEveryRequest`.
- `TestReleasedRunSettings_TurnARequestOnOnlyForAReleasedTaskOfTheOrchsBeam` with its cases
  `AbandonedTask`, `DefaultProfileOfTheDefaultRecipe`, `DiscussedArrasTaskTakesLight`, `DoneTask`, `DraftTask`, `EmptyList`,
  `ListNamingARow`, `NamedProfileSetsTheKey`, `Note`, `OtherKeySet`, `OwnSettingOverTheProfile`, `QueuedTaskSetsTheKey`,
  `RunningDiscussedMotifTaskKeepsItsSeededDefault`, `RunningTaskSetsTheKey`, `TaskOfABeamSeenByThatBeam`,
  `TaskOfABeamSeenByThePrime` and `UnknownProfile`.

Another test covers them:

- `TestRenderRoleFile_RendersWhatTheWorktreeHasActive` with its cases `CodeReview`, `DriftAndRows`,
  `NilSeamsReadEveryRequest` and `NoRequest` is now `TestRenderRoleFile_NamesEveryOnDemandFileBesideIt`, with no cases:
  the role renders one way, and the test holds that it names every on-demand file and that each file is there.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798448417198901647-2506611 | before | 778.2 | 71.3 | 56,274 | 54,058 | 40,269 |
| 1798448616234832314-2551187 | after | 771.3 | 69.1 | 56,266 | 54,051 | 40,246 |

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.031 (0.026–0.051) | 0.028 (0.024–0.041) | 42.1 (40.0–44.7) | 45.1 (43.9–46.1) |
| `--help` | 0.029 (0.023–0.036) | 0.027 (0.024–0.034) | 41.0 (39.5–41.8) | 43.8 (42.7–44.4) |
| `board list` | 0.390 (0.351–0.418) | 0.379 (0.332–0.408) | 48.3 (47.1–49.1) | 51.1 (50.2–52.6) |
| `config gate --resolved` | 0.043 (0.036–0.051) | 0.042 (0.038–0.060) | 43.6 (43.2–44.3) | 46.8 (46.0–48.0) |
| `quarry toc internal/gatecli` | 0.859 (0.773–0.907) | 0.849 (0.783–0.904) | 78.5 (74.0–82.6) | 82.7 (77.9–87.3) |
| `loom peers` | 0.743 (0.656–0.943) | 0.737 (0.642–0.876) | 102.4 (101.0–104.5) | 105.4 (104.2–108.8) |
| `loom lint-limits` | 0.733 (0.653–0.961) | 0.730 (0.664–0.823) | 241.7 (207.0–246.7) | 240.5 (215.2–250.3) |
| `fabric status` | 0.521 (0.401–0.633) | 0.519 (0.454–0.607) | 177.7 (140.8–178.4) | 180.7 (179.9–182.4) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 to 4 MB in every command but `loom lint-limits`,
  `version` included, which runs none of the changed code.
  That passes the limit of 5 % in `version`, `--help`, `board list`, `config gate --resolved` and `quarry toc`.
  [The measuring of `cuts-old-push-child`](cuts-old-push-child.md) saw the same rise of about 3 MB,
  which went away outside the script's sandbox.
  That check was not repeated here, so the same cause is likely and not proven.
