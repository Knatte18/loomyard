# Code cuts: agent sessions and accounts

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-sessions, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; finding 1 is made (`cuts-one-send-path`), but for the later step it names,
  findings 2, 4, 7 and 9 are made (`cuts-engine-shared-rules`),
  findings 5, 8, 11b and 11c are made (`cuts-session-leftovers`),
  finding 11a is made (`cuts-test-repeats`),
  finding 10, the rewrites of the renamed `board-policy` skill, is made (`cuts-old-config-rewrites`),
  findings 3 and 6 are made (`cuts-old-account-records`), but for the `default` account of older builds, which stays,
  the wait loop's check on itself, a choice of the operator, is gone (`cuts-launch-wiring`),
  the choice to drop `lym shuttle manifest` is declined, since every bench that compares engines runs it,
  and the operator's other choices stand as written.
```

What can go from the code that starts, drives and reads agent sessions and keeps their accounts, with the same behaviour left.
The area is `shuttleengine` with its engines, `shuttlecli`, `shuttleengines`, `shuttleparity`, `seatengine`, `claudecli`,
`claudeimports`, `agentconfig`, `agentname`, `modelspec` and `operatoragent`, all under `internal/`.

## Result

The area has no large dead part: the test in `cmd/lym/testonlycode_linux_test.go` already refuses functions no program reaches.
What is left is what that test cannot see: branches no real engine takes, interface methods nobody calls,
old formats nothing writes, and rules written once per engine.

| # | Finding | Production lines | Test lines | Risk | Size of the change |
| --- | --- | --- | --- | --- | --- |
| 1 | Second way of sending text, which no engine uses | about 200 | not sized, may grow | medium | large, mostly tests |
| 2 | The same rules written in both engines | about 260 | few | medium | medium, in four steps |
| 3 | Migration of the retired account keys | about 235 | about 190 | low | small |
| 4 | Repeated transcript reading in the Claude engine | about 100 | none | medium | medium |
| 5 | Interface methods nobody calls | about 90 | about 50 | low | small |
| 6 | Usage records per hub | about 80 | about 80 | low | small |
| 7 | One scan of the run directories, written 17 times | 60 to 90 | none | medium | medium |
| 8 | Small sure removals | about 55 | about 30 | low | small |
| 9 | Five hook verbs of one shape | about 50 | none | low | small |
| 10 | The renamed `board-policy` skill | about 45 | 121 | low | small |
| 11 | Repeated test code | none | about 520 | low | small, in three steps |

Together that is about 1,200 production lines and 1,000 test lines, before the test changes finding 1 needs.
Start with 3, 5, 6, 8 and 10: they are deletions, and they shrink the files 2 and 4 work in.

Line counts leave out blank lines and comments.
"Counted" means the lines of the named functions were counted;
"estimated" means the replacement was not written, so the net figure is a judgement.
No finding was tried out: no code was changed and no test was run.

## Findings that keep behaviour

### 1. The typed send path, which neither engine reaches

**Where.** In `internal/shuttleengine`:

- `run.go`, `typeVerified`: everything after the early return into `pasteVerified`.
- `run.go`, used only by that code: `scanPaneForNeedle`, `paneNeedleScan`, `deliveredBelowBaseline`, `sendNeedle`,
  `inputBoxHoldsSentText`, `boxHoldsSentText`, and the constants `sendVerifyAttempts`, `sendVerifyInterval`,
  `sendReplays`, `sendNeedleRunes` and `sendVerifyPositionMarginLines`.
- `send.go`: `settleAndConfirm`, `confirmSubmitted`, the last branch of `sendSequence`,
  and the branch of `awaitIdleSession` for an engine that is no `SessionCycler`.
- `Engine.ComposeSend` and `InputBoxReader.TypeSequence`, with their bodies in `claudeengine/startup.go` and `codexengine/pane.go`.

**Replacement.** Make `TextPaster`, `InputBoxReader` and `SessionCycler` part of `Engine`.
`typeVerified` then records the sent text and calls `pasteVerified`.
The type checks in `sendVerified`, `typeVerified` and `sendSequence` go; the `recordless` condition in `sendVerified` stays.
`normalizePaneText`, `playInputs` and `awaitSettledBox` have other users and stay.

**Proof.** `typeVerified` returns into `pasteVerified` when the engine is a `TextPaster`, an `InputBoxReader` and a `SessionCycler`.
Both engines `shuttleengines.go` registers assert all three: `claudeengine/session.go` and `codexengine/pane.go`.
A search of `internal` and `cmd` for each name above finds no other production use.
No setting, stencil or script picks the path; the engine's type alone does.

**Lines.** About 200 production: about 170 counted in `run.go` and `send.go`,
and about 30 estimated for the engine methods and the type checks.

**What could break.** Only tests run this path today, and many do:
`shuttlefake.Engine`, `fakeEngine` in `fakes_test.go`, and script engines in `creelcli` and `loomcli` paste nothing.
37 test files name `shuttlefake`.
Each such engine needs the paste methods, and `TestScanPaneForNeedle` goes.
`TestRun_Send_DeliveryVerification`, `TestRun_Send_ConfirmsSubmission` and `TestStartup_SendFailuresTearDown` are rewritten.
The work on the tests was not sized, and it decides whether the cut pays in lines.
It pays in another way: the tests would then drive the path that real sessions use.

**Same kind, a later step.** The branches for an engine that is no `SessionCycler`, `SessionSignalParser` or `InterruptGuard`
are as unreachable, such as in `sessionCycler`, `boundaryIdle` and `replyhold.go`: 60 to 80 lines, estimated.

**Behaviour.** The same with Claude and Codex. A third engine that cannot paste would have to bring its own path.

### 2. Rules both engines hold a copy of

Four pairs, each its own change.
Everything here was compared body by body; the differences named are all that were found.

**2a. The events file.** About 80 lines, counted from the bodies.
`ParseSessionSignals`, `parseStampTime`, `fileEditSignal`, `pendingStamp` and the two stamp keys
are the same text in `claudeengine/signals.go` and in `codexengine/events.go` and `command.go`.
`recordingCommand` in `claudeengine/settings.go` and `appendRecord` in `codexengine/command.go` build the same shell line.
Put one parser in `shuttleengine` that takes the engine's `signalFromPayload` as a function, and one command builder beside it.
`shQuote` in `claudeengine/settings.go` equals `shell.Posix().Quote`, so it goes too.
Different on purpose, and kept per engine: `signalFromPayload`, `typedInstruction` and `sessionStartSource`.

**2b. Manifest items.** About 40 lines, counted: 44 less the arguments the shared copy takes.
`promptEngineCandidate`, `standingCandidates` and `noticeCandidates` in the two `manifest.go` files
differ only in the constant that names where the text lies and in the type that holds the launch.

**2c. Shell guard switches.** About 35 lines, estimated.
`shellSwitchInstalled` and `shellSwitchAnnounced` in `claudeengine/settings.go`
and `switchInstalled` and `switchAnnounced` in `codexengine/guards.go` hold the same seven rules, twice each.
A new switch must today be added in four places.
Move the inputs and the two answers into `shellguard`, together with the one deny text `denyJSON` and `denyDecision` both write.
The two `pythonAllowedCheck` differ, since Claude's changes to the project directory first; they stay.

**2d. The batching nudge.** About 110 lines, estimated.
The settings block and its bounds check, the state file with its lock and seed, the frame that reads, judges and counts,
and `runEndingAt` stand in both `batchingnudge.go` files, and `sliceReason` in both `slicerule.go` files.
In Codex's `sliceFacts`, `recorded` and `resolved` can go, since `linesKnown` is only set when both are true.
Keep per engine: the payload, the transcript or rollout reader, the nudge texts and the hook output.
The copies differ in four ways that must survive:

- Claude counts the main session at the top level of the file and subagents under `agents`; Codex counts under `threads`.
  One format restarts the count of a session that is running when the build changes.
- When the wait ends without the call, Claude gives no nudge and Codex judges what it has.
- Codex waits only for a line-range read.
- Claude's error names the command that sets the key; Codex's does not.

**Tests that would show a fault.** `signals_test.go`, `events_test.go`, both `batchingnudge_test.go`, both `manifest_test.go`,
`settings_test.go`, `guards_test.go`, `slicerule_test.go`, `hookcmd_integration_test.go`, and the comparison in `shuttleparity`.

### 3. The retired account keys

**Where.** `claudeengine/accountmigrate.go`, whole.
In `claudeengine/accountconfig.go`, everything from `machineRetiredKeys` to the end of the file, and the three key constants.
Beside them, the block in `transcriptread.go` that calls `retiredAccountConfigDirs`
and the lines in `accountverbs.go` that show `retiredKeyWarningsOf`.

**Replacement.** `loadAccountConfig` becomes `loadConfigOrRefuse(c.dirs)` at its callers,
and `checkAccountLayers` becomes its first step, `refuseWorktreeAccountLetters`.
Keep the retired keys in `ConfigSpec`, so that an old machine file still loads.
The section on retired keys in `docs/reference/claude-accounts.md` goes with the code.

**Proof.** The keys were replaced on 2026-12-02 (`aecd18158`, `f1f917482`), and `pacing.target` on 2026-12-03 (`ee72e21c8`).
A search of every `claude` config file under the `_bolt` of the nine hubs on this machine finds
none of `accounts`, `registered_accounts`, `account_pins` and `target`.
`3d3b48127` removed earlier migrations on the same ground.

**Lines.** About 235 production, of which 221 counted; about 190 test, estimated.

**What could break.** A machine that still holds the old list would no longer take its accounts over or be warned.
Check the machine file on every other machine that runs lym first; only this one was read.
`TestClaude_MigratesTheRetiredAccounts` goes, with the rows on retired keys in `config_test.go`,
`transcriptread_test.go`, `accountenv_test.go` and `accountverbs_test.go`.

### 4. Reading a Claude transcript

**Where.** `claudeengine/activity.go`, `usage.go`, `prober.go`, `skillload.go` and `promptorigin.go`.

- Open, stat and `readBackward` over a path, with the same three error returns: ten calls.
- The loop that takes lines from the end of a byte slice, over `bytes.LastIndexByte`: eight copies.
- Decoding `transcript_path` out of a hook payload: five copies.
- Listing the `.jsonl` files of the `subagents` directory: `forkActivity`, `answeredSince`, `forkStoppedOnUsageLimit`,
  `AuditForks`, `SessionUsage`, `locateForks` and `launchActivity`.
- `latestReading` declares again the usage and entry types the package has.

**Replacement.** One `scanTranscript(path, scan)`, one `linesBackward(data)` that returns an `iter.Seq[[]byte]`,
one `transcriptPathOf(raw)` and one lister of subagent transcripts.

**Differences to keep.** `newestTurnProgress` drops a last line with no newline, and the others read it.
Some listings take regular files only, and others take all but directories.
`AuditForks`, `SessionUsage` and `locateForks` report a failed read, and the others take it for nothing.

**Lines.** About 100 production, estimated, with about 45 lines of new helpers taken off.

**What could break.** A wrong reading of a session's state, usage limit or context size.
`activity_test.go`, `usage_test.go`, `prober_test.go`, `transcriptread_test.go`, `corpus_test.go` and `selfreading_contract_test.go` show it.
No other package parses these transcripts: the others go through `TranscriptRead`.

### 5. Interface methods nobody calls

**Where.**

- `AccountKeeper.AdmitAccount` and `AccountKeeper.AccountOrder` in `accountkeeper.go`,
  with the types `AccountAdmission` and `AccountCandidate` and the bodies in `claudeengine/accountadmit.go`.
- `Engine.PromptCacheLifetime` in `engine.go`, with a body in each engine and in the test engines.
- The `auto` half of `ResolveAccount` in `claudeengine/accountverbs.go`.
  Its one production caller, `accountNumberOf` in `claudecli/machine.go`, refuses `auto` before it calls.

**Proof.** A search of `internal`, `cmd` and `lymnet` for `.AdmitAccount(`, `.AccountOrder(` and `.PromptCacheLifetime(`
finds one call each in `selfreading_test.go` and `prepare_test.go`, and none of `AccountOrder`.
The test for unreached functions misses them because the interface keeps them alive.
`nextAutoPick`, `resolvePromptCacheTTL` and `registeredNumbersText` have other users and stay.

**Lines.** About 90 production, of which 77 counted; about 50 test, estimated.

**What could break.** Compilation, and nothing else.
`TestPromptCacheLifetime` goes, since it tests the removed method, and so does the row
`AnAdmissionTakesAStaleReadingAfresh` in `selfreading_test.go`.
Tests that call `ResolveAccount` with `auto` ask `AccountOverview` for its `Next` in its place.

### 6. Usage records per hub

**Where.** In `claudeengine/machineusage.go`: `takeHubReading`, `newestHubReading`, `knownHubAccountDirs`,
`recordedHubAccountDirs` and the loop over hubs in `accountUsage`.
In `accountstore.go`: `usageRecord.HubReadingTaken`.

**Replacement.** `accountUsage` reads the machine's record of each account and nothing else.
Today each reading also opens every hub's old records, for a block that ran out long ago.

**Proof.** `24e3cc74e` moved the records to one place per machine on 2026-12-02, and nothing has written per hub since.
Old files remain in two hubs on this machine, the newest from 2026-12-02,
and both accounts' machine records hold a reading, so the one-time take cannot run again.

**Lines.** About 80 production, of which 66 counted; about 80 test, estimated.

**What could break.** Nothing on this machine.
On a machine that has not run lym since 2026-12-02, the first pick would lack the old reading until a session reports one.
Two cases of `TestClaude_UsageIsMachineWide` go:
`ABlockStillAheadInAnyHubsPerHubRecordReadsAsABlock` and `TheFirstReadTakesTheNewestPerHubReadingOnce`.

**Next to it.** The `default` account of older builds, in `launchedAccount.known`, `statusLineAccount`, `SwitchAccount`
and `RecordStatusLine`, is about 20 lines more.
No run record on this machine names it, but a session older than 2026-12-02 would, so take it as a step of its own.

### 7. The scan of the run directories

**Where.** `os.ReadDir` on the run root, skip what is no directory, join the path and load the record, in 17 places:
three in `activity.go`, two in `rundir.go`, and one each in `sessionread.go`, `newestturn.go`, `carryover.go`, `agentwait.go`, `attach.go`,
`crashresume.go`, `cutoffstart.go`, `enginesrun.go`, `runoutputs.go`, `stepstop.go`, `waitmark.go`
and `claudeengine/transcriptread.go`.

**Replacement.** One function that returns the run directories under a root, with none for a missing root,
and one that loads a record and logs an unreadable one once.

**Why it is worth it.** The copies have drifted:

- `activity.go`, `sessionread.go`, `agentwait.go` and `runoutputs.go` log an unreadable record.
  `newestturn.go`, `carryover.go`, `attach.go`, `crashresume.go`, `enginesrun.go` and `stepstop.go` pass over it in silence.
- Only `rundir.go`, `runoutputs.go` and `cutoffstart.go` skip the directory of kept manifests.
- `carryover.go` settles two records of the same second by directory name; `newestturn.go` takes the first.

**Differences to keep.** `attach.go` must read a directory's time before it loads the record, since loading changes that time.
`findRunByStrand` counts the records it cannot read, `sweepOrphans` needs the directory's age,
and `waitmark.go` and `transcriptread.go` read another file than the run record.
Which copies start to log is a small change of behaviour; keep the silent ones silent, or name it in the change.

**Lines.** 60 to 90 production, estimated at five to seven a place less the two helpers.

**Tests that would show a fault.** `rundir_test.go`, `attach_test.go`, `activity_test.go`, `agentwait_test.go`, `sessionread_test.go`,
`carryover_test.go` and `stop_test.go`.

### 8. Small sure removals

About 55 production lines together. Each stands alone.

- `buildResumeCmd` in `claudeengine/command.go`, 27 lines, is `buildLaunchCmd` with an empty pointer and `resume` set:
  same flags, same order, same environment.
  A setting added to one and not the other would hold at launch and be lost on revival.
  Make it a call; its three tests stand unchanged.
- `registryHoldsLiveEntry` in `claudeengine/resume.go`, 13 lines, is `sessionHolder` over one directory with the error left out.
- `Spec.AwaitedShellPrefixes`, with `awaitedShell` and `awaitedLabel` in `wait.go` and their use in `waitmark.go`, about 14 lines.
  Only tests set the field; its last production writer went with Webster (`317a2bdcd`).
  The rows of `waiting_test.go` that set it go, since no run can.
- `RunState.SettingsPath`, written in `run.go` and read only by `rundir_test.go`.
- `claudeengine/testdata/settings-golden.json`, 66 lines of data no file names.

### 9. The hook verbs

**Where.** `hookaskend.go`, `hookbatching.go`, `hookedit.go`, `hookforktarget.go` and `hookweb.go` in `internal/shuttlecli`, 274 lines.
Each repeats the same command frame, the same lookup of an engine's capability with the same refusal,
and the same reading of standard input.

**Replacement.** One function that builds a hook command from its name, help, argument count and body,
and one that looks up the capability and reads the input.
The list of verb names in `cli.go` that skips the hub lookup can then read a mark on the command.

**Why it is worth it.** The copies have drifted into a fault.
`hookforktarget.go`, `hookweb.go` and `hookpython.go` opt out of the pass that brings a hub's stencils up to date.
`hookaskend.go`, `hookbatching.go` and `hookedit.go` do not,
so that pass can run, and commit, inside a hook after a tool call.
It is filed as a bug.

**Lines.** About 50 production, estimated, with about 30 lines of helpers taken off.

**What could break.** The wording of a refusal or the exit code, which the `hook*_test.go` files show.
All five verbs are still installed by an engine, so none can go.
`hook-python-allowed` answers by exit code and stays apart.

### 10. The renamed `board-policy` skill

**Where.** `internal/reedengine/reinterpret.go`, whole.
In `internal/agentconfig/reinterpret.go`, all but `ProjectSkillsDir` and `BoardPolicySkill`.
Then the two entries in `configreg.Modules`, the two `reinterpret_test.go` files and one row in `reedengine/verbfamilies_test.go`.

**Proof.** The old name `ly:board-policy` was last shipped on 2026-12-02 (`561dfce7e`).
All nine hubs on this machine hold the marks that both rewrites have run.
No config file in any of them still names it.

**Lines.** About 45 production and 121 test, counted.

**What could break.** A hub on another machine that lym has not reconciled since 2026-12-02 would keep a skill name that does not load.
Check the other machines first, as for finding 3.

### 11. Repeated test code

**11a. Releasing a hub directory on Windows.** About 220 lines, counted from the copies.
`hubHolder`, `hubHolders` with its embedded C#, and `deferHubRelease` stand in `shuttlecli/smoke_run_test.go`,
`burlerengine/smoke_round_test.go` and `reedcli/smoke_test.go`.
The first two differ only in comments.
The third has a Linux reading and finds `pwsh` through a helper, where the others name a fixed path,
and it lacks their step out of the directory before the probe.
Make one helper under `internal/testkit` with the third's lookup and the others' step.
Nothing was checked on Windows.

**11b. Settings of `shuttlefake` nobody uses.** About 195 lines, estimated: 110 in the fake and 85 in its own test.
These have no user outside `shuttlefake_test.go`, by a search of every file that imports the package:

- on `Engine`: `Audit`, `AuditErr`, `AuditForksFn`, `RunningTurnFn`, `RewindPickerFn`, `InterruptSettleFn`,
  `InterruptSequenceFn` and `TrustDismissSequenceFn`
- on `Reed`: `AddErr`, `RemoveErr`, `EndErr`, `ReleaseErr`, `RelaunchErr`, `WaitMarkErr`, `Quiet`, `RemoveStrandFn`, `StatusFn`,
  `PasteSubmitFn`, `OperatorActiveFn`, `EndedGUIDs`, `ReleasedGUIDs`, `RelaunchedStrands`, `CaptureCalls`, `WaitMarkCalls`,
  `ActivityCalls` and `SendTextCalls`

The parts of `shuttlefake_test.go` that go test the fake alone.
`docs/research/no-fake-other-modules/shuttle-reed.md` wants real modules in place of these fakes: skip this if that comes first.

**11c. Two tests of `Run.Wait`.** About 109 lines: 121 counted, less about 12 added.
`TestRun_Wait_Finalize_PersistsOutcomeForEveryTerminalOutcome` runs four cases `TestRun_Wait_Classification` also has.
Its one assertion of its own, that the outcome is in the run's record, moves into that test's loop.
It is marked `//testtiming:keep`, so the reason moves with it.
`TestRun_Wait_MechanismFailure_KeepsRunIdentity` becomes one row there, with `statusErr` and `wantIdentity` set.

## For the operator: a feature, a check or a promise goes

- **The wait loop's check on itself.**
  `waitshadow.go` compares two readings of a session's state and logs `session state disagrees`; nothing reads that log.
  Without the comparison, 56 counted lines go: `loopClassification`, `loopAgreesWithState`, `shadowPair` and their constants.
  The state history stays, since a failed run's report uses it.
  `TestWait_LogsSessionStateBesideItsClassification` goes with it.
  The question is whether the evidence for a move to the new reading is still being gathered.
- **An output key that is always empty.**
  `lym shuttle run` and `lym burler run` print `lastAssistantMessage`, and no code has a value for it.
  `Result.LastAssistantMessage` and `Half.LastAssistantMessage` go with it, about 6 lines.
  A script outside this repository could name the key.
- **Older versions of Claude Code.**
  `claudeengine/background.go` reads the transcript for running background tasks when a turn end lacks the `background_tasks` list.
  Every turn end recorded on this machine holds the list, with Claude Code 2.1.358 installed.
  About 30 lines, estimated, and a second definition of a running task would go.
  Which version first sent the list is not known.
  `OutstandingForks` uses part of the same code and stays.
- **`lym shuttle manifest`.**
  Without the verb, `shuttlecli/manifest.go` and `shuttleparity/report.go` go: 190 production and 342 test lines, counted.
  The comparison of the two engines' launches is a test and stays.
- **Codex, for scale only.**
  `codexengine` is 3,039 production and 3,809 test lines, counted, and `shuttleparity` 567 and 1,533.
  Codex is switched off on this hub but is meant to stay, so no cut is proposed.
  Findings 2a to 2d make it cheaper to keep.

## Faults found on the way

Read in the code, not reproduced. The first six are filed as bugs.

1. `hook-batching`, `hook-edit` and `hook-ask-end` run the stencil pass, as finding 9 tells.
2. A run that was attached to cannot be relaunched under another account when its caller gave no prompt engine.
   `Bouncer.awaitLiveJudge` and `awaitLiveSeed` give none, so `CheckPromptEngine` refuses and the run ends as died.
   The relaunch also lacks the skills `agents.yaml` gives the role, which only a start adds.
3. `relaunchForReprompt` does not reset the watch on API errors.
   A resumed session refused at its first turn is then not seen as refused, and gets a re-send in place of a fresh start.
4. `Run.Stop` on a record another process has ended drops the usage-limit waits that were never written.
   `updateRelaunchRecord` handles the same case right.
5. `fsx.AtomicWriteBytes` leaves its `.tmp-` file behind when the process is killed during the write.
   The account directory of this machine holds 47 of them, 58 MB, and nothing sweeps them.
6. `patchedFiles` in `codexengine/editrecord.go` trims a patch line before it looks for a file header.
   A context line that quotes the patch format is then recorded as an edit.
7. `SwitchAccount` writes a new row without the mark of an orch when the prime's or a beam's row is missing.
   It is not filed, since the next launch sets the mark and no way to lose the row was found.

## Looked at and left

- **The recovery paths** for a crash, an account switch, a usage limit and an API error share their helpers already;
  what differs is when each acts.
- **Guards before a send** are one function each: pause, gate hold and an active operator.
- **Where an account is kept:** the hub's row, the run's record and the session ledger serve different readers.
  No copy among them can go safely.
- **`ParseEvents` beside `ParseSessionSignals`** reads the same lines twice.
  Joining them changes the `Engine` interface and every caller; it was not sized.
- **`shuttleengines`** has six lookups of one shape, about 35 lines, which a generic function would only pack tighter.
- **`operatoragent`, `intakeagent`, `triageagent` and the other single agents** share a few lines of prompt filling and no more.
- **`seatengine`, `agentname`, `modelspec` and `claudeimports`** gave nothing above the bound.
  Every exported function that was searched for has a production caller.
- **Skill loading in the two engines** looks alike and is two different jobs.
- **`claude/reinterpret.go`** is under the bound, and one hub sets the key it reads.

## What was not read

- Of about 52,000 lines of tests under `shuttleengine`, about 16,000 were read whole;
  of the rest, only the function names.
  More repeated tests may stand in `session_test.go`, `stop_test.go`, `waiting_test.go`, `usagelimitwait_test.go`, `hold_test.go`,
  `accountrelaunch_test.go` and the tests of the two engines.
- Config and state of other machines. Findings 3, 6 and 10 name the check they need.
- Unmerged work that may plan to call the methods of finding 5.
- Behaviour on Windows.
