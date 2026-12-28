# Measured: session code and test settings without a user

```yaml
date: 2026-12-27
commit: 457db6b53
by: cuts-session-leftovers, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-session-leftovers | a6c97f889, 1d13dcabd | 40,416 → 40,398 | 54,704 → 54,723 | 52,499 → 52,529 | 758.5 → 651.2 | 58.1 → 508.4 | 103,617 → 103,585 | none over the limit | none over the limit | none | 37.6 to 69.3 | 18 fewer tests, with nothing uncovered. Gate CPU passed its limit in both after runs, but the cut is not the likely cause, see Spread. The other reason: the resume line is now the launch line, so a setting added to one cannot be missing from the other, and one lookup of a session's live process stands where two stood. |

## Tests that are gone

20 names are gone and two are new.

They tested only removed code:

- `TestPromptCacheLifetime` with its cases `default_is_five_minutes`, `role_mapped_to_one_hour`, `invalid_default_is_an_error`
  and `invalid_claude_config`: the method is gone.
- `TestClaude_SelfTakenReading/AnAdmissionTakesAStaleReadingAfresh`: it called `AdmitAccount`, which is gone.
- `TestPollEventsTick_OutstandingBackgroundWork/an_awaited_shell_keeps_waiting_past_the_bound`,
  `TestPollEventsTick_OutstandingBackgroundWork/an_awaited_shell_beside_a_shell_keeps_the_gated_run_waiting`,
  `TestWait_RecordsEndedShells/an_awaited_shell_never_lands_in_EndedShells`,
  `TestWait_RecordsEndedShells/a_gated_run_with_its_outputs_present_holds_an_awaited_shell_to_the_deadline_and_records_it`
  and `TestShellWaitMark/an_awaited_shell_is_not_a_shell_wait`: no run can await a shell any more.
- `TestEngine_Overrides/Guard_readings`: it tested three settings of the fake engine that are gone.

Another test covers them:

- `TestClaude_ResolveAccount_ReadsEveryFormOfTheSetting/TheLegacyDefaultReadsAsAuto`:
  `ResolveAccount` no longer resolves `auto`.
  `TestReadAccount/default` holds that `default` reads as `auto`, and
  `TestPrepare_ExportsTheResolvedAccount` holds it for a launch.
- `TestRun_Wait_Finalize_PersistsOutcomeForEveryTerminalOutcome` with its cases `done`, `done_with_KeepPane`, `died` and `timeout`:
  `TestRun_Wait_Classification` has the same cases, and now checks the recorded outcome in each case that ends with one.
- `TestRun_Wait_MechanismFailure_KeepsRunIdentity`: it is the new case
  `TestRun_Wait_Classification/status_failure_cap_with_output_missing_is_a_mechanism_failure`.
- `TestShuttle_RunGated/FailCarriesReason`: it is now `TestShuttle_RunGated/Fail`, since the fake's reason is gone.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798410172553466178-1472643 | before | 758.5 | 58.1 | 54,704 | 52,499 | 40,416 |
| 1798410788193449030-1724447 | after | 651.2 | 508.4 | 54,723 | 52,529 | 40,398 |
| 1798411368888284181-1989561 | after | 656.8 | 411.8 | 54,705 | 52,517 | 40,398 |

- The before run is that of `cuts-abort-guard`, which starts from the same commit.
- Both after runs passed every test and gave the same list of names.
- CPU fell by 13 to 14 % in both after runs, while the same tests, less 18 that start no process, took seven to nine times as long.
  18 such tests cannot cost 100 CPU seconds, and the before side has one run.
  So the fall is written down here, and no gain is claimed from it.
  The likely cause, not proven, is that the two sides ran under different load.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.047 (0.036–0.082) | 0.046 (0.042–0.072) | 42.7 (41.7–44.8) | 42.4 (41.1–45.2) |
| `--help` | 0.044 (0.039–0.057) | 0.044 (0.037–0.054) | 42.2 (39.9–43.2) | 41.6 (39.9–43.7) |
| `board list` | 3.34 (2.89–3.59) | 3.24 (2.87–3.62) | 53.8 (52.3–55.4) | 53.3 (52.6–53.9) |
| `config gate --resolved` | 0.076 (0.059–0.087) | 0.074 (0.065–0.080) | 44.5 (43.3–48.4) | 44.4 (42.9–46.6) |
| `quarry toc internal/gatecli` | 0.93 (0.87–1.00) | 0.92 (0.86–0.98) | 80.5 (77.8–83.3) | 80.4 (77.3–84.4) |
| `loom peers` | 1.31 (1.18–1.41) | 1.32 (1.08–1.53) | 107.8 (106.0–109.3) | 107.8 (103.9–110.2) |
| `loom lint-limits` | 1.30 (1.20–1.59) | 1.31 (1.11–1.53) | 243.5 (210.1–286.2) | 252.7 (212.4–283.9) |
| `fabric status` | 0.73 (0.60–0.91) | 0.84 (0.59–0.96) | 142.6 (141.2–179.6) | 177.2 (140.5–178.5) |

- Every command exited 0 and started as many processes with either build.
- `fabric status` has no memory limit in the method, since some of its runs peak a quarter above the rest with either build.
