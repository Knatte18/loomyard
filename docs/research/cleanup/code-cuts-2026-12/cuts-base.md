# Code cuts: shared base packages and test helpers

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-base, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; finding 2, one abort check for all commands, is made (`cuts-abort-guard`),
  finding 4, one atomic file write, is made (`cuts-one-atomic-write`),
  findings 5 to 9, on config keys, the config registry, `lymdirs` and `logger`, are made (`cuts-config-loading`),
  and so is the one pattern for a redirect into a source file among the small ones,
  finding 10, one reader of `/proc/<pid>/stat`, is made (`cuts-reed-dead-code`),
  finding 11, one prompt renderer, is made (`cuts-launch-wiring`),
  finding 13, the unused settings of the shuttle and shed fakes, is made (`cuts-session-leftovers`),
  findings 14, 16 and 17, the shared test helpers and the `cmd/lym` guards, are made (`cuts-test-repeats`),
  finding 12 falls away, since `hubforge` keeps its own git setup,
  findings 1 and 3, the config migrations every hub has run and the refusals of retired batcher keys,
  are made (`cuts-old-config-rewrites`), but for `CarryBeamTaskSettings`, which went before them (`cuts-old-dobby-records`),
  of the operator's list, `lym config menu`, `lym config --set` without a hub (and with it `SetValues`)
  and the `cost` grouping with the `cautious` profile are removed (`cuts-config-and-reed-options`),
  and the other findings stand as written.
```

This study looked for code that can go from the shared base packages, the test kits and `cmd/lym`
with the same behaviour left.
Two cuts stand out:
one-time config migrations that every hub on this machine has already run, about 1,600 production lines,
and an abort check repeated at 209 places, about 600.
The rest are duplicates of 35 to 250 lines each.
Exported functions with no user were searched for and found only in the test kits.

## How to read the figures

- Lines leave out blank lines and lines that hold only a comment.
- "Counted" means summed from the function bodies; "estimate" means judged from the code that would replace it.
- No test was run and no cut was tried.
- Every finding below was read in the source a second time, apart from the reader who first found it.
  Where only part of one was, the finding says so.
- The hubs searched are the nine under `/home/knatte/Code` whose names end in `-LYMHUB`.

## Summary

| # | Cut | Production | Test | Size of change | Sure |
| --- | --- | --- | --- | --- | --- |
| 1 | Config migrations every hub has run | 1,600 | 2,400 | large, by deletion | yes, after one check on another machine |
| 2 | One abort guard for all commands | 600 | 0 | large, mechanical | yes |
| 3 | Refusals of retired batcher keys | 100 | 100 | small | yes, after the same check |
| 4 | One atomic file write | 140 | 0 | medium | yes |
| 5 | One step for a config key set and a key move | 110 | 0 | medium | fairly |
| 6 | One node lookup and one longest-prefix search | 70 | 0 | small | yes |
| 7 | Config registry rows built from their spec | 35 | 10 | small | yes |
| 8 | Unused names in `lymdirs` | 51 | 0 | small | yes |
| 9 | Standard-library fan-out in `logger` | 65 | 0 | small | yes |
| 10 | One `/proc/<pid>/stat` reader | 45 | 60 | small | yes |
| 11 | One prompt renderer | 90 | 0 | medium | fairly |
| 12 | Git setup in `hubforge` | 80 in the kit | 0 | small | yes |
| 13 | Unused settings of the shuttle and shed fakes | 90 in the kits | 100 | medium | yes |
| 14 | One file-writing test helper | 0 | 250 | large, mechanical | yes |
| 15 | Hand-written poll loops | 0 | 200 | large | fairly |
| 16 | One file-size-limit test runner | 0 | 50 | small | yes |
| 17 | Helpers in the `cmd/lym` guards | 0 | 225 | medium | yes |

All figures but those of finding 8 and the parts of finding 1 marked as counted are estimates.

## Findings that keep behaviour

### 1. Config migrations every hub has run

**Where.** A `configreg.Reinterpretation` rewrites or flags a hub's config once,
and `applyReinterpretations` in `internal/hubreconcile/reinterpret.go` skips it
when the hub's board holds the marker `_lym/config/reinterpreted-<id>`.
The code registers 44 of them, dated 2026-11-22 to 2026-12-27.
Of these, 38 have their marker in all nine hubs, so their code never runs again there.
A new hub gets every marker at its first config write, from `MarkReinterpretationsOnFirstWrite`.

**What stays.** Six have not reached every hub:
`beam-autonomy-off-on`, `profiles-autonomy-off-on`, `gate-farm-enabled-names-every-farm`,
`gate-hub-names-its-tmux-tier`, `gate-narrowing-acts-on-every-language` and `language-scribe-code-skills`.
The registry, the walk and the markers stay too, since the next change of a meaning needs them.

**What goes.** Production lines, counted per function or file:

| File | Lines | What |
| --- | --- | --- |
| `internal/runprofile/reinterpret.go` | 482 | whole file |
| `internal/gateslot/reinterpret.go` | about 290 | all but the three kept gate changes and the helpers they or `languagelist.go` use |
| `internal/dobbyengine/reinterpret.go`, `autonomyfold.go` | about 260 | see below |
| `internal/driftengine/askparentcarry.go`, `reinterpret.go` | 261 | both files |
| `internal/loomengine/reinterpret.go` | 94 | whole file |
| `internal/fabricengine/reinterpret.go` | 61 | whole file |
| `internal/batcher/reinterpret.go` | 46 | whole file |
| `internal/reedengine/reinterpret.go` | 31 | whole file |
| `internal/shuttleengine/claudeengine/reinterpret.go` | 23 | whole file, and its row in `internal/shuttleengines` |
| `internal/orchengine/reinterpret.go` | 22 | whole file |
| `internal/agentconfig/reinterpret.go` | 20 | whole file |

In `dobbyengine` these go: the pull-request mode, merge-in, unattended, levels, two-levels, triage and per-task changes,
their profile twins, and `CarryAutonomyUnattended` and `CarryBeamTaskSettings` with their callers in `hubreconcile`.
These stay, because every walk or load uses them:
`RenameWorktreeValues`, `RenameRunSettingsValues`, `CarryAutonomyLevels`, the tables of renamed values they read,
and the fold of `beam.autonomy_cells`.

After the cut nothing sets `FlagEntries`, `CarryEntrySettings` or `CarryLocal`.
Those fields and the code that runs them can go as well, about 50 lines more, not counted above.
They are part of the migration mechanism, so the next migration may want them back.

**How it is known.**

- For each registered ID, its marker file was looked up in each of the nine hubs.
- `CarryBeamTaskSettings`, `CarryAutonomyUnattended` and the drift change also run once per machine,
  behind `.lym/config/carried-<id>`; all nine hubs hold those three markers on this machine.
- For each function in these files, a word search over `internal`, `cmd` and `tools` listed the production files that name it.
  The functions that go are named only by `configreg.go`, by `shuttleengines.go`, by `hubreconcile` or by each other.

**Check first.** The machine `osl46` holds two hubs: one of this repository, whose board and markers are shared,
and one of `MIQPSolver`, which this study could not see.
Look there for the 38 markers in its board, and in both hubs for the three `carried-` markers, which are kept per machine.
A hub that lacks one must run a current build once before the cut reaches it.

**What could break.** A hub without a marker would keep the old value and read it with the new meaning.
A test cannot show that, only the check above.
The compiler shows a helper removed too many,
and the tests of `configreg`, `hubreconcile`, `dobbyengine` and `gateslot` show a wrong registry row.
Two tests in `internal/configreg/configreg_test.go` list registered changes and shrink with them:
`TestModules_RowsRegisterTheirReinterpretation`
and `TestLookup_BeamCarriesThePullRequestModesReinterpretationAfterThePerTaskOne`.
The tests that go only prove migrations that no longer exist.
Never use a removed ID again: its marker still stands in the hubs.

### 2. One abort guard for all commands

**Where.** `if clihelp.ShouldAbort(cmd.Context()) { return nil }` stands at 209 places in the `*cli` packages.
`WrapRun` and `WrapRunCtx` in `internal/clihelp/exec.go` hold it twice more.

**Replacement.** `RunRootCtx` in the same file walks the command tree before it executes
and wraps each `RunE` with that check, about 12 lines.
Every production run of a command goes through it: `.ExecuteContext(` has one production call, there.
Calls of `clihelp.Abort` stay.

**How it is known.** Each of the 209 checks returns nil and nothing else.
All but the 11 below stand at the start of a `RunE`, or after lines that only read the context or the output.

**Look at these by hand.** Eleven checks open a named function, not a `RunE` literal:
in `beamcli/cli.go`, `driftcli/cli.go`, `claudecli/cli.go`, `orchcli/refresh.go`, `hibernatecli/cli.go`, `helpcli/cli.go`,
`creelcli/cli.go`, `battencli/cli.go`, two in `battencli/lock.go`, and `battencli/drive.go`.
Keep the check where the function can run after an `Abort` in the same `RunE`.

**What could break.** `GroupRunE` has no check today, so a group whose pre-run aborted prints its help after the error.
With the guard it prints the error alone; leave `GroupRunE` unwrapped to keep today's output exactly.
The tests in `shuttlecli` and `reedcli` that call `cmd.Execute()` carry no exit state, so the check never fired in them.
The abort cases in the tests of the `*cli` packages show a break.
`PATTERN-cli-cobra` says that every `RunE` checks `clihelp.ShouldAbort` first, so its background changes with the cut.

It also removes a source of faults: a new command can no longer forget the check.

### 3. Refusals of retired batcher keys

**Where.** `internal/batcher/config.go`: `ErrRetiredKey`, `retiredKeyError`, `retiredProfileKeyError`, `retiredActiveError`,
`templateNamesProfile`, `activeInstead`, `origins`, `layerOrigins`, the `file` and `layer` fields of `profile`,
and the `RetiredKeys` and `RetiredWayForward` entries.
Also the `alone_above` check in `registry.go`, the `master_base` and `startup_context` check in `estimate.go`,
and the `ErrRetiredKey` branch in `internal/preflightshed/preflight.go`.

**How it is known.** A search for `active`, `alone_above`, `master_base` and `startup_context`
in every `batcher*.yaml` of the nine hubs, local files included, found none.
No board entry of any hub sets a `batcher` key in its `run_settings`.
The migration that removes `active` has run in all nine, as in finding 1.

**What changes.** Nothing for a file that exists.
A file written by hand with an old key would no longer be told where the setting went:
`active` would be handled as any unknown key, `alone_above` would be ignored, and `master_base` refused as an unknown weight.

**Tests.** The retired cases in `internal/batcher/config_test.go` and `internal/preflightshed/preflight_test.go` go;
the other cases there show a break.

### 4. One atomic file write

**Where.** `fsx.AtomicWriteBytes` in `internal/fsx/fsx.go` writes a temporary file beside the target and renames it.
Seven functions do the same by hand:

| Function | Mode of the file |
| --- | --- |
| `writeLaunchScript` in `internal/reedengine/panebin.go` | 0644 |
| `writeFileAtomically` in `internal/fabricengine/gitexclude.go` | the caller's |
| `WriteFileAtomic` in `internal/runplan/fingerprint.go`, which `weaverengine` calls too | 0644 |
| `writeFileAtomically` in `internal/shedverbs/looppid.go` | 0600 |
| `writeBytesAtomic` in `internal/landingshed/mergerecord.go` | 0600 |
| `writeAtomically` in `internal/pauserecord/hold.go` | 0600 |
| `writeJSONAtomic` in `internal/parentlock/store.go` | 0600 |

**Replacement.** `fsx.AtomicWriteBytes`, and beside it one form that takes a mode for the first three.

**How it is known.** A search for `os.CreateTemp(` over `internal`, `cmd`, `tools` and `lymnet` found the copies.
These also write through a temporary file and stay, since they do more or belong to `lymnet`:
`discussionparser/carryover.go`, `shedadapters/circling.go`, `githubclient/cache.go` and all of `lymnet`.

**What could break.**

- `fsx` creates a missing directory; the copies in `gitexclude.go`, `fingerprint.go`, `hold.go` and `store.go` fail instead.
  A write after its directory was removed would so bring the directory back:
  check that for `pauserecord` and `parentlock`, or let the new form leave the directory alone.
- The temporary file's name changes to `.tmp-` and random digits.
  `removeTornFiles` in `internal/loomshed/recordwrite.go` already removes that name, in its own directory.
- `gitexclude.go` is named in an allowlist of `cmd/lym/destructiveguard_test.go` for its own cleanup; the entry goes with the copy.
- The import allowlists of the packages need `fsx`.

`cuts-same-job-twice` covers atomic writes across the program and may name more copies.

### 5. One step for a config key set and a key move

**Where.** `internal/yamlengine`.
`SetValues` in `set.go` (123 lines) and `SetSparse` in `layers.go` (111 lines)
run the same loop over the pairs, with the same cases in the same order.
`MoveKeys` and `MoveBetween` in `move.go` run the same step per key, about 35 lines each.
The text of a move's outcome is written three times:
`moveOldKeys` in `internal/configsync/configsync.go`, `crossMoveLines` in `internal/configsync/crossmove.go`
and `moveLines` in `internal/configreg/runsettings.go`.

**Replacement.** One function that applies a pair to a root mapping, one that moves a key from one root to another,
and one that words a move.

**Faults it removes.** The copy in `moveOldKeys` lacks the case for a key that is dropped with no new place.
A table with such an entry would lose the key with no line to say so.
No table does that today.

**What could break.** The two loops differ on purpose in three places, and the shared step must keep them:

- an open-map entry keeps its old comments in `SetSparse` and loses them in `SetValues`;
- `SetValues` takes the tag of a text leaf from the untouched template;
- the errors for a value of the wrong shape have different texts.

`MoveKeys` also moves a key first when its new path lies under the key itself, and leaves it when it is already a mapping.
`TestSetValues*` and `TestSetSparse`, `move_test.go`, `configsync_test.go` and `runsettings_test.go` show a break.
See the operator's list for a larger cut of `SetValues`.

### 6. One node lookup and one longest-prefix search

**Where.** `nodeAt` in `internal/configengine/layers.go` has the same body as `findValueNode` in `internal/yamlengine/reconcile.go`,
save a nil check.
`valueAt` with `childAt` in `internal/configreg/runsettings.go` does the same walk.
"The longest key that covers this path" is written four times in `internal/configengine`:
`MovedAwayName`, `CoveringCategory` and `retiredCovering` in `layers.go`, and `longestCovering` in `settings.go`.

**Replacement.** Export the lookup from `yamlengine`, and let the first three searches call `longestCovering` over their map's keys.

**What could break.** `objectAt` in `runsettings.go` passes `childAt` a key that may hold dots, so that one use stays apart.
The tests of `configengine` and `configreg` show a break.

### 7. Config registry rows built from their spec

**Where.** `Modules` in `internal/configreg/configreg.go`.
Each row states `Name`, `Template`, `OpenMaps`, `PerNameMaps`, `HubWide` and `SeedOnly`,
and its `Spec` function returns the same six.
`TestModules_SeedOnlyAndHubWideFlags` exists partly to hold the two equal.
`LocalKeys` and `LocalDenied` are filled by `withLocalBounds` and read by tests alone.

**Replacement.** Fill the six from `Spec()` when the list is built.
Delete the two fields, `withLocalBounds`, and `LocalKeys` and `LocalDenied` in `internal/configengine/layers.go`,
or move those two to a test file, since `TestModules_EveryTemplateKeyClassified` checks each module's list through them.

**How it is known.** A search for `.LocalKeys` and `.LocalDenied` over `internal`, `cmd` and `tools`
found two production lines, the writes in `withLocalBounds`.

**What could break.** `Fingerprint` hashes these values; it stays the same, since the test already holds them equal.
`PATTERN-config-layers` names the two fields and changes with the cut.

It removes a second place to state each flag.

### 8. Unused names in `lymdirs`

**Where.** `internal/lymdirs/dirs.go` repeats names of `lymnet/netdirs` under its own.
For 51 of them no production file uses the `lymdirs` form.

- No use at all, 31:
  `ReleaseDirName`, `ReleasePluginTarFileName`, `ReleaseInstallLockName`,
  `FarmListenerStateName`, `FarmListenerLockName`, `FarmListenerLogName`, `FarmListenerSocketName`,
  `FarmInstallDir`, `FarmToolchainParent`, `FarmStatusDir`, `FarmStatusRecordName`,
  `OwnFarmToolchainDirName`, `OwnFarmStartLogName`, `OwnFarmMountParent`, `OwnFarmInstallMount`,
  `OwnFarmToolchainMount`, `OwnFarmBinaryMount`,
  `FarmDpkgStatusFile`, `FarmToolchainIncomingPattern`, `FarmToolchainLiveLockName`, `FarmToolchainStoreLockName`,
  `FarmServerLockName`, `FarmFetchPrefix`, `FarmUpdatePrefix`, `FarmUpdateRecordName`,
  `FarmRAMRootDir`, `FarmRunBuildName`, `FarmRunBuildIncomingName`, `FarmGoModCacheDirName`,
  `FarmDependencyRootName` and `FarmBuildStoreDirName`.
- Used by tests alone, 20: let those tests name `netdirs`.
  `OwnFarmStatusDirName`, `OwnFarmInstallDirName`, `OwnFarmStoresDirName`,
  `FarmServerPidName`, `FarmPreviousServerName`, `FarmPreviousReleaseDirName`, `FarmPairingsDirName`,
  `FarmRunTreeName`, `FarmRunPoolName`, `FarmRunHomeName`, `FarmRunTmpName`,
  `FarmDiskRootDirName`, `FarmPeersDirName`, `FarmPrebuiltDirName`, `FarmPrebuiltStoreName`,
  `FarmGoCacheDirName`, `FarmNuGetPackagesDirName`, `FarmLogName`, `FarmTreeStoreDirName` and `FarmTreeListName`.

`FarmServerName` is used by tests alone too, twice, and can go with them.

**How it is known.** For each exported name, a search for `lymdirs.<name>` over `internal`, `cmd` and `tools`,
production, tests and test kits apart.

**What could break.** Only the build.
`PATTERN-lym-files` names `lymdirs.FarmStatusDir` and changes to `netdirs`.

### 9. Standard-library fan-out in `logger`

**Where.** `dualHandler`, `durableHandler` and `stderrHandlerSnapshot` in `internal/logger/logger.go`
send each record to the stderr output and to the trace file.

**Replacement.** `slog.NewMultiHandler`, in the standard library of the Go version `go.mod` names,
over the stderr handler and `slog.NewTextHandler(durableWriter{}, ...)` with the present `durableLevel`.
Hold the logger in an atomic pointer, and build it anew in `SetOutput`, `ShortenWarnings` and `PrintWholeWarnings`.

**How it is known.** The replay of `WithAttrs` and `WithGroup` in `dualHandler` serves loggers made before a change of output.
The package logger is not exported, and each log call derives its logger afresh, so no such logger exists.

**What could break.** The level of each output and the trace file, which `logger_test.go` and `sink_test.go` cover.
No test calls `ShortenWarnings` or `PrintWholeWarnings`; add a case for the switch in the same change.

### 10. One `/proc/<pid>/stat` reader

**Where.** `parseStat` in `internal/reedengine/proctree.go`,
and the two loops over `/proc` in `descendantClosurePIDs` and `sessionMemberPIDs` in `proctree_linux.go`.
`proc.ListStats` in `internal/proc/proc_linux.go` already lists every process with its parent.

**Replacement.** Add the session id to `proc.StatEntry` and let both functions read `proc.ListStats`.

**What could break.** When `/proc` cannot be read, the first function answers the roots it was given and the second nil; keep both.
The tests of the terminal server's teardown and reap show a break.
`TestParseStat` goes, since the tests of `proc` cover the parsing left.
The package belongs to `cuts-terminals`.

### 11. One prompt renderer

**Where.** Eight functions run the same steps:
read the parent directive, read the edit directive, read the stencil, fill it and wrap each error.
They are `Prompt` in `triageagent`, `intakeagent` and `shedarbiter`, `AnswererPrompt` in `relayengine`,
`PiecerPrompt`, `BeamDescribePrompt` and `TidyPrompt` in `dobbyengine`, and `RenderTacklerPrompt` in `sheddriver`.

**Replacement.** One function that takes the parent directive, the engine, the stencil's name and its values.
Each caller keeps its own values.

**What could break.** Some callers read through `stencilstore.Read`, others through `ReadForEngine`, which also writes includes in place.
The shared function must use the second; check that no stencil of the first group holds an include that is meant to stay as text.
The order in which a missing file is reported may change.
The prompt tests of each package show a break.
The renderers in `weaverengine`, `gatefixer`, `seatengine`, `samplerengine` and `operatoragent` do more and stay.

### 12. Git setup in `hubforge`

**Where.** `initScratchRepo`, `initBareRepo`, `commitAll`, `mustGit`, `stripHookSamples` and `copyDirRecursive`
in `internal/hubforge/hub.go` have the same bodies as functions in `internal/gitkit/gitkit.go`.
The bare form in `gitkit` also adds the remote.

**Replacement.** Export them from `gitkit`, which `hubforge` already imports.
`gitkit` is in the area of `cuts-git-records`.

**What could break.** The tests of `hubforge` and `gitkit` show it.
Do not use `os.CopyFS` for the copy: it does not refuse a symlink, which the present code does on purpose.

### 13. Unused settings of the shuttle and shed fakes

**Where.** Fields no test outside the kit sets or reads:

- `internal/testkit/shuttlefake/shuttlefake.go`:
  `AuditErr`, `AuditForksFn`, `InterruptSequenceFn`, `InterruptSettleFn`, `RewindPickerFn`, `RunningTurnFn`,
  `TrustDismissSequenceFn`, `ActivityCalls`, `AddErr`, `CaptureCalls`, `EndErr`, `EndedGUIDs`, `OperatorActiveFn`,
  `PasteSubmitFn`, `RemoveStrandFn`, `RelaunchErr`, `RelaunchedStrands`, `ReleaseErr`, `ReleasedGUIDs`,
  `SendTextCalls`, `WaitMarkCalls` and `WaitMarkErr`.
- `internal/testkit/shedfake/shedfake.go`:
  `GateReason`, `GotGateSpec`, `GotAttachGateSpec`, `GotLive`, `GotLiveReviews` and `GotResumeFixOpts`.

**How it is known.** For each field, a search for `.<field>` and `<field>:` in every package that imports the kit found nothing.

**Replacement.** The methods stay and give the answer they give today when the field is unset.
The kits' own tests of these fields go.
The compiler shows a missed use.

### 14. One file-writing test helper

**Where.** 32 test files declare `writeFile`, `writeTestFile` or `writeFixtureFile`, 6 to 10 lines each.
Most make the directory and write the file; about ten only write.

**Replacement.** One small kit that imports the standard library alone, with a function for one file and one for a tree.
`plankit.WriteTree` does the second already, but `plankit` imports `planparser`, so a low package may not use it.

**Leave.** `internal/beneath` writes mode 0600, and `internal/preflight` always writes `{}`.
The one in `dotnetimpact` already calls `plankit.WriteTree`.

**What could break.** Nothing but a test that counts on a missing directory to fail.

### 15. Hand-written poll loops

**Where.** 73 places in the tests check `time.Now().After(deadline)` and then fail the test.
`pollkit.Until` does this, and its package doc says a test that polls takes its loop from there.

**How it is known.** The count is a search for that line followed by a `Fatal` call.
The loops were not read one by one: some do more work inside, and those stay.

**What could break.** The test itself.

### 16. One file-size-limit test runner

**Where.** `runUnderFileSizeLimit`, 12 lines, stands byte for byte the same in five test files:
`internal/sheddriver/tacklerrecords_linux_test.go`, `internal/battenshed/seamchild_linux_test.go`,
`internal/shedarbiter/consume_linux_test.go`, `internal/shedadapters/circling_linux_test.go`
and `internal/shedverbs/steprecord_linux_test.go`.

**Replacement.** One function in `internal/testkit/fsizekit`.
The kit would then start a process through `execkit`, so its package doc must say so, as `PATTERN-test-isolation` asks.

### 17. Helpers in the `cmd/lym` guards

Each guard checks the same as before.

- **Build constraints, about 95 lines.**
  `cmd/lym/tmuxisolation_test.go` evaluates file names and `//go:build` lines by hand, with its own lists of systems and processors:
  `fileNamePlatform`, `compilesUnder`, `buildConstraint`, `knownOS`, `knownArch` and `TestFileNamePlatform`.
  `build.Context.MatchFile` in the standard library does it, as `holdsTierTest` in `internal/gatecli/emptytier.go` shows.
  The count of tagged packages (`tagged`, `mentionsIsolationTag`, `isolationTags`) is read by the guard's own fixture test alone.
  `MatchFile` gives an error for a constraint it cannot parse; fail the guard on it.
- **Differences of sets, about 75 lines.**
  `checkedCallCountDiff`, `configStrictnessDiffSets` and `diffMethodSets` become `cmp.Diff`.
  Keep the advice each gives in the failure text.
  Drop the zero rows of `checkedCallPinnedRawSites`, since `cmp.Diff` tells a zero from an absent key.
- **Fixture trees, about 55 lines.**
  The loops that write a test's files in `baretemp_test.go`, `interactivespawn_test.go`, `llmtier_test.go`, `nocgo_test.go`,
  `removestrand_test.go` and `tmuxisolation_test.go` become the helper of finding 14.

### Small, but each removes a second copy

- `redirectWritePattern` in `internal/shellguard/rows.go` spells out
  what `redirectIntoPattern(sourceFilePattern)` in `readonly.go` returns.
  A fix to one regular expression would miss the other.
- `SeedFabricConfig` in `internal/hubforge/seed.go` is `SeedBoltConfig` with one module; only the commit message differs.
- `minInt` and `indexOfInt` in `internal/testkit/shedcheckkit/check.go` are `slices.Min` and `slices.Index`.

## For the operator: cuts that remove a feature or a rule

None of these was tried, and the line counts are estimates.

| What | What is lost | Lines |
| --- | --- | --- |
| Setting config in a checkout that has no hub | `lym config --set` there; or, kept in a simpler form, the file is written with only the changed keys. Every checkout with a `_lym` found on this machine is in a hub | 300 production |
| The `cost` way of grouping cards and the `cautious` profile that uses it | a profile that groups only neighbouring cards. A search of this machine's run records found `dag` and `wide`, never `cautious` | 110 production |
| Keeping unknown keys when a record is rewritten, `internal/state/keep.go` | an older build would drop what a newer one wrote. Advice: keep it while machines may run different builds | 255 production |
| Windows support in these packages | lym on Windows. Only a decision for the whole program makes sense | 650 production |
| `lym config menu` | the menu; an earlier study found no use of it either | 75 production |
| The list of git-running methods in `cmd/lym/gitrepoboundary_test.go` | a reviewer is no longer made to look when a local read starts to run git. The rule that git runs only through the package's runners stays checked | 185 test |
| The guards against names of removed commands, `removedverbs_test.go`, and of a retired marker | a prompt could name a removed command and fail only when an agent runs it | 95 test |
| The guard on four test files that may not change directory, `cwdmutation_test.go` | nothing else checks it; `PATTERN-cwd-resolution` does not state the rule | 60 test |

The figures for hubless config, `keep.go`, Windows, `lym config menu` and the `cautious` profile's use in run records
come from the first reader and were not checked a second time.

## Looked at and left

- Replacing `yamlengine` with `gopkg.in/yaml.v3` alone: that package has no merge that keeps comments.
- The renaming of the autonomy levels, in `stopclass` and `dobbyengine`: it landed on 2026-12-25 and has not reached every hub.
- The tables of moved config keys: the newest are days old, and a local file on another machine may still hold an old key.
- `hubgeom`'s three ways to find a parent: they differ when origin holds no record, so joining them changes behaviour.
- `text/template` in place of the marker check in `internal/stencil`: it does not see a value that is there but empty.
- The hand-written diff in `internal/stencilcli/diff.go`: no direct dependency gives a unified diff.
- Fake clocks in the test kits against `testing/synctest`: the waits differ too much to claim the same proof.
- `lymnet`'s copies of small process and record functions: it may import no lym package.

## Faults seen

Two were filed as bug notes:
an editor save of a hub config that mends one of two faults is undone,
and `lym stencil diff` counts a blank line after the end of the file.

Two weaknesses in `cmd/lym/destructiveguard_test.go` are named here alone.
It bans `code.ResetHard(` and `records.ResetHard(`, so a call through a variable of another name passes;
and it bans `UpdateRemoteBranchLeasedUnderHeldLocks`, which no longer exists.

## What was not read

- Test files were listed by name, searched and sampled, save those of `cmd/lym`, which were read whole.
  This study therefore says nothing on whether two test groups in the other packages prove the same.
- Most `doc.go` files, and doc comments in general.
- The contents of `testdata` directories, save a few samples.
- `internal/notebooklint` and `internal/patternlint`, taken as part of the lint packages that `cuts-plan-languages` names.
- Hubs on other machines.
