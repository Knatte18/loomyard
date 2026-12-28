# Measured: the language-model driver, and the doubled verbs of `lym shed`

```yaml
date: 2026-12-28
commit: 13de3d8ba
by: cuts-llm-driver, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-llm-driver | 13de3d8ba, 02bb669dd | 39,634 → 39,364 | 57,535 → 57,254 | 55,346 → 55,081 | 760.9 → 724.9 | 56.2 → 79.4 | 104,081 → 103,911 | none over the limit | `config gate --resolved` 43.4 → 46.4 MB, see Spread | none | 3.0 to 4.9 | 270 fewer tests, 281 fewer processes and 265 fewer git calls in the gate, and a binary 170 KB smaller. The other reason: the feature is gone, and nobody has to keep it working. |

## Tests that are gone

347 names are gone and 77 are new.
A name below stands for its cases too, unless the cases are named.

### The language-model driver

They tested only the start, the prompt, the wake and the strand of that driver:

- `TestDriverPrompt`, `TestDriverSpec`, `TestDriverStencil_IsRecipeBlind`, `TestDriverWaitMark`, `TestMustSpawnDriver`,
  `TestNoLiveDriverRefusal`, `TestReedDriverDirectory_DriverRow`, `TestReedDriverPaneProbe_RemoveDriverStrand_PassesFalseCascade`,
  `TestResolveDriverStrandAction`, `TestResumeParkedDriver`, `TestStartLLMDriverArm`, `TestStartStrandFacts`,
  `TestRunDriverSpawnAndWait_ARefusedResumeLineKeepsTheMarker`, `TestIntegrationDriverBootstrap_ReturnsWithoutWaitingOnTheDriver`
  and `TestSmokeDriverStrand_ReentrantAcrossThreeBootstraps`.
- `TestProducers_CodexManifestHoldsClaudes/internal/loomcli#driverSpec`, `TestKeepWarmCaps/template_driver`,
  `TestPrepare_ThreadsSpecIntoLaunchCmds/ttl_driver_gets_five_minutes` and `TestReadStrandSessionWrites`.
- `TestStencils_MarkerPositions` cases `driver_arbiter_command` and `driver_parent_notify`,
  and the 3 `TestStencils_NameGoValues` cases of the stencils `shed-template-driver`, `-notify` and `-notify-watched`.
- `TestResolveModelsAndTimeouts`, the 4 `ResolveDriver` cases,
  `TestLoadConfig_Loads` cases `bare_driver_key_is_null`, `empty_driver_string` and `valid_driver_spec`,
  and `TestLoadConfig_Refuses/malformed_driver_spec`.
- `TestAllAtQuestion` cases `DriverInATurn`, `DriverWaitingOnItsLoop` and `DriverWaitingWithNoAgentAsking`.
- `TestSpecFor`, the 6 `RestepHold` cases, and the 3 `RestepHold` cases of `TestStatusCmd_FoundEnvelope_GenericCore`:
  only that driver read the key.
- `TestLoopSpec_LeavesBoundedClassesToAGoDriverOnly/a_bounded_class_under_the_prompt_driver`.

They tested the choice between the two drivers:

- `TestChildDriverFrom`, `TestChildDriverKind`, `TestWire_ChildDriverDelegatesToChildDriverOf`, `TestResolveSeedDriver`,
  `TestBootstrapVerb_IsEmpty`, `TestDriverChoiceSingleSiteInvariant_OnlyLoomcliReadsTheSeedDriverField`,
  `TestScanFileForDriverFieldReads_StampsTheEnclosingFunction`, `TestWriteSeed_LLMDriverGatedOnBootstrapVerbCapability`
  and `TestArmSeed_OwnDriverLLMRefusesTheSameWayOnASeededRun`.
- `TestArmSeed_DriverFlagMatrix` cases with `Both`, `ChildDriver` or `LLM` in their name,
  and the 5 cases of `TestRefuseAdoptedSeed` on a typed driver, a child driver that is refused, accepted or passed,
  and `defaulted_flags_never_contradict_an_llm_child_run`.
- `TestSeedChild_Outcomes` cases `a_cancel_during_a_child_driver_failure` and `a_child_driver_failure_is_an_error`.
- `TestCheckOverride` cases `go_driver_kind` and `unknown_driver_kind`, and `TestSeedChoice/ARecordedValueWinsOverTheDefault`.
- `TestValidateDriver/llm`, `TestWriteSeed_ReadSeed_RoundTrip/llm_driver`,
  and `TestWriteSeed_SucceedsWithNoSeedPresent` cases `default_driver` and `typed_llm_driver`.

They tested how `lym batten` watched that driver's strand and brought it back:

- `TestDriverAliveFrom`, `TestDriverStrandFrom`, `TestStopDeadArbiterStrands`
  and `TestInnerRun_ARunningChildEndsTheReviveEpisode`.
- `TestHaltQuiet_ReadsWhetherAHaltsPassHasWorkBeforeItsReStep`, the 7 cases on a driver beat, a driver session, a revive or a driver strand.
- `TestInnerRun_AdoptsARunningChildWithADriver` cases `DeadStrandWithAFreeLockSpawns`, `LiveStrandIsAdopted`,
  `RetiringStrandIsAdopted` and `StrandReadErrorIsAHardError`.
- `TestInnerRun_BinaryChangeRestepsADriverlessGoChild` cases `DeadDriverStrandDoesNot` and `LiveDriverStrandDoesNot`.
- `TestInnerRun_ResumeStopRestepsAFailedChild` cases `ADeadDriverStrandIsReplacedBeforeAnyRevive`
  and `LiveDriverStrandIsLeftToTheBootstrap`.
- `TestInnerRun_ReadFailuresLogOncePerEpisode/the_re-step_check's_driver_strand_read`.
- `TestChildSpawnError` cases `a_busy_kind_on_a_success_envelope_wraps_neither`
  and `driver_busy_refusal_wraps_its_own_sentinel_and_not_the_not_parked_one`.
- `TestEndBeforeSessionDown/ALiveDriverStrandIsRefused`
  and `TestRun_RefusalsLeaveTheSessionAndStrandsLive/ALiveDriverStrandRefusesACallerThatRefusesABusyPair`:
  a live driver is now told by its locks alone, which other cases of the same tests hold.

A test of what stays covers these now:

- The refusals of the key `driver_kind`, in 3 cases of `TestLoadConfig` and 2 of `TestPrepareRunSettings`, are turned round,
  and `TestPrepareRunSettings/shed's_driver_kind_go_is_open_to_run_settings` and `TestLoadConfig/a_base_value_is_read` go with them:
  a file or a run setting that still holds the key loads.
  `TestLoadConfig`, `TestLoadConfig_Loads` and `TestPrepareRunSettings/a_retired_driver_kind_is_admitted_…` hold that.
- `TestReadSeed_AbsentDriverDefaultsToGo` is now `TestReadSeed_AnOlderSeedReadsAsGo`, which also reads a seed that names `llm`.
- `TestRunDriverSpawnAndWait_LiveDriverWithoutParkMarker` is now `…_LeavesAWorkingDriverAlone`,
  `…_GoArm` and `…_LLMArmPutsADriverToWork` are now `…_PutsADriverToWork`,
  `…_LLMArm_ReleasesLockOnFailure` is now `…_ReleasesLockOnFailure`,
  and the 3 cases of `…_MidMerge_Refusals` are one case.
  The cases on a wake, a strand or a prompt have no successor.
- The 25 names of `TestResumeVerb`, 3 of `TestResumeVerb_WaitsForThePark`, 3 of `TestSpawnOrAwaitPark` and 4 of `TestResumeStepOf`
  are now cases in which a resume spawns a driver or refuses.
  Those in which it wakes a parked driver are gone,
  and so is `TestResumeVerb_NamesStencilsChangedSinceTheRunStarted/ParkedDriverWakeWarnsOfTheEditedStencil`.
- `TestSmokeProviderlessHubFlows/llm-seeded_start` is now `start_of_an_older_lym's_run`,
  whose last case ends a leftover driver session and starts a Go driver.
- Renamed: `TestEndBeforeSessionDown/AParkedRunWithAnUnparkedDriverStrandIsRefused`,
  `TestRun_RefusalsLeaveTheSessionAndStrandsLive/EachHeldLockRefusesAParkedPair`,
  `TestInnerRun_AdoptsARunningChildWithADriver/NoStrandWithAFreeLockSpawns`,
  `TestInnerRun_RespawnCapStopsWithoutProgress/ALiveDriverStrandBetweenTwoRespawnsDoesNotResetTheCount`,
  `TestNotice_EligibleStopHold/the_driver_strand_ending_holds_nothing_…`,
  `TestSeedChild_Outcomes` cases `named_modules_…` and `the_recipe_comes_from_the_board_…`,
  `TestStartFirstPass/TypedDriversAreCarriedThrough`, `TestValidateDriver/unknown_names_both_legal_values`,
  `TestRefuseAdoptedSeed/agreeing_batten_seed_with_no_typed_flags_is_left_alone`,
  the `…RunsBarredByALockRecordAMarkerOrALlmStep` case of `TestDobby_ReadsEveryRunStateTheHubHoldsOverOneHub`
  and the `…/acct-llm-driver` case of the long `TestBattenRun_…` flow.

### The verbs of `lym shed`

They tested only the removed verbs, their recipe table or the arming both shared:

- `TestArmFromSeed_RefusalPrecedence`, `TestArmFromSeed_RunIDDefaultsToSelf`,
  `TestRecipes_Entries`, `TestRecipes_KeySet`, `TestTable_NoInitNoRegisterSeam`, `TestShedVerbTexts_GotoAdmissionRuleOnlyOnGoto`
  and `TestArmAt_RefusesOffLoomRecipes/ArmAtNeverRefusesAnUnservedRecipe`.
- `TestParity_PositionalArgs` and `TestParity_Scenario`, which held those verbs equal to the ones that stay.
  Three of its cases held more than that, and each has a home:
  `shed_goto_records_an_event_per_move` is now part of `TestHubEvents_WritingVerbsRecordOneEventEach`,
  `batten_seed_is_refused_outside_prime` is now `TestWriteSeed_BattenIsSeededInThePrimeAlone`,
  and the reconcile before a config load is held by the `StaleStampReconciles…` steps
  of `internal/loomcli/wiringfamily_serial_test.go` and `internal/battencli/createflow_integration_test.go`.
- `TestLoopIntegration_ArmingRefusalStopsAsBootstrap/the_driver's_own_invocation_of_shed_step`
  and `…/the_loom_surface's_keeper_refuses_while_arming`: the cases that stay run the same two calls through `lym loom step`.
- The `shed_step_adds_no_status_strand` cases of `TestSmokeProviderlessHubFlows`: the `loom step` cases beside them hold the same.

`TestArmFromSeed_RefusalEnvelopeKinds` also held how `ReportLoopArmError`, which stays, treats a run's status file:

- A running status written failed: the `an_arming_refusal_over_a_dead_loop's_pid_file…` case
  of `TestUntilStop_DeadLoopStopsLoopExited` in `internal/shedverbs`.
- A held loop lock: the `an_arming_refusal_over_a_held_loop_lock…` case of the same test.
- A held run lock: `TestWriteFailedStop` in `internal/shedengine` holds that nothing is written;
  no test holds that the refusal then stops as busy.

No test holds its cases on an absent status file and on a missing run.

Renamed, since a text now names another verb:
`TestInstallPauseGate_HoldsOnlyARunsOwnVerbs/shed_step`, `TestLoopIntegration_ArmingRefusalStopsAsBootstrap/the_loom_surface`,
`TestNewDarn_Routing/New_refuses_the_batten_recipe_naming_lym_shed`
and the 2 `…naming_the_lym_shed_verbs` cases of `TestResolveReviewTarget`.

## Spread

Gate calls, one on each side that counts:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798479644546035989-248340 | before | 13de3d8ba | 760.9 | 56.2 | 57,535 | 55,346 | 39,634 | green |
| 1798483069255125331-799735 | none | 3fe81b777 | 648.7 | 99.1 | not read | not read | 38,230 | red |
| 1798483267476405598-813587 | after | 02bb669dd | 724.9 | 79.4 | 57,254 | 55,081 | 39,364 | green |

The red call is no figure.
It found that a done child stopped waiting for its driver between two reads of the driver locks, which `02bb669dd` sets right.

The after side is `02bb669dd`, and the figures were not taken again for the code commits after it:

- `461da5921` moves one closure from `internal/loomcli/wiring.go` to `internal/loomcli/leftoverdriver.go`
  and lowers two file length entries.
- `f35964a1b` ends the fabric role guard's exemption of the driver role.
- The commit that adds this list adds one test case of `ReportLoopArmError`.

The other commits after it change only comments, documents and embedded text.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.031 (0.025–0.051) | 0.026 (0.023–0.035) | 41.9 (39.9–42.8) | 44.5 (43.6–45.7) |
| `--help` | 0.026 (0.021–0.032) | 0.024 (0.020–0.031) | 41.1 (39.5–41.8) | 43.5 (42.3–45.0) |
| `board list` | 0.094 (0.080–0.126) | 0.089 (0.077–0.124) | 45.7 (45.1–46.3) | 48.7 (47.5–49.7) |
| `config gate --resolved` | 0.042 (0.036–0.046) | 0.040 (0.035–0.046) | 43.4 (42.7–44.7) | 46.4 (46.0–47.5) |
| `quarry toc internal/gatecli` | 0.902 (0.749–0.969) | 0.865 (0.738–0.948) | 78.2 (74.8–83.1) | 79.8 (77.0–84.0) |
| `loom peers` | 0.333 (0.307–0.351) | 0.323 (0.308–0.360) | 97.9 (94.5–99.1) | 100.7 (96.4–102.6) |
| `loom lint-limits` | 1.412 (1.382–1.494) | 1.430 (1.354–1.498) | 246.0 (205.7–283.2) | 254.3 (213.7–313.9) |
| `fabric status` | 0.103 (0.090–0.131) | 0.100 (0.080–0.112) | 43.2 (42.2–44.3) | 46.0 (45.1–46.9) |

- Every command exited 0 and started as many processes with either build.
- `--help` prints the same groups, with another line for `lym shed`; no command was left out.
- Peak memory rose past the limit of 5 % in `version`, `--help`, `board list` and `config gate --resolved`.
  Earlier cuts saw a rise of the same size, `cuts-dobby-orch` among them, where fresh copies of both binaries made it go away.
  That check was not repeated here, so the cause is not shown for this cut.
