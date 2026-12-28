# Code cuts: terminals, desktop and machine

```yaml
date: 2026-12-27
commit: 3ac44f37b
by: cuts-terminals, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  `cuts-process-and-locks` made step 2 of finding 6, and one function in `internal/lock` for the copies of `Live`,
  save the one in `loomcli/entryobservation.go`, whose answer to a missing directory differs;
  `cuts-test-repeats` made the counted part of finding 9, but for the waiting loops in `carrier_test.go`;
  `cuts-launch-wiring` made finding 5, but for four places in `reedcli`, whose differences cost as much as the copy;
  `cuts-config-and-reed-options` removed `lym ide menu`, `--if-absent` and `--unless-name` of `lym reed add`,
  and `tmux_conf` and `window_split` of `reed.yaml`;
  `cuts-reed-dead-code` made findings 1, 2, 3, 4 and 7, but for `AttachArgv` in finding 3,
  which warns about a client between the session check and the state read;
  nothing else has yet acted on the study.
```

What can go from the code that runs the tmux server, opens desktop and editor windows,
names the machine and puts it to sleep, with the same behaviour left.
The area is `reedengine`, `reedcli`, `kwinplace`, `termwindow`, `desktophook`, `desktoplauncher`, `consoletitle`,
`idecli`, `ideengine`, `ideconfig`, `vscode`, `machinecli`, `machinesetup`, `machinename`, `sleepjournal`
and the `hibernate` packages, all under `internal/`.

## Result

Nearly everything worth cutting is in `reedengine`:
two operations only tests call, and the same few steps written many times.
The desktop, editor, machine and hibernate packages gave nothing above the bound in production code.

| # | Finding | Production lines | Test lines | Risk | Size of the change |
| --- | --- | --- | --- | --- | --- |
| 1 | Opening a named or hidden window, which nothing does | about 90 | about 220 | low | medium |
| 2 | Changing a strand's display, which nothing does | about 63 | about 80 | low | small |
| 3 | The opening steps of each pane operation, written about 15 times | 85 to 110 | none | low | medium |
| 4 | Nine builders of click and key lines | about 80 | about 70 | low | medium |
| 5 | Building the engine for a worktree, written in many packages | 55 to 70 | none | low | medium |
| 6 | The watchdog's own binary check and lock wait | about 60 | about 160 | medium | small, in two steps |
| 7 | Fields, options and helpers without a use | about 125 | about 50 | low | small, in steps |
| 8 | The second tmux version floor | about 28 | about 22 | low | small |
| 9 | Repeated tests and test helpers | none | about 550 | low | medium, in steps |

Together that is about 600 production lines and 1,150 test lines.
Start with 1, 2 and 7: they are deletions, and they shrink the files the others work in.

**Wait for one task.** The task `boot-kills-live-tmux-server` is changing `reedcli/up.go`
and `lifecycle.go`, `strand.go`, `hold.go`, `replace.go`, `lock.go` and other files of `reedengine`.
Every cut in those files should be made after it lands.

Line counts leave out blank lines and comments.
"Counted" means the lines of the named functions were counted;
"estimated" means the replacement was not written, so the net figure is a judgement.
No cut was tried out: no code was changed and no test was run.
Where one reader found something and it was not checked a second time, the text says so.

## Findings that keep behaviour

### 1. Named and hidden windows

**Where.** In `internal/reedengine`:

- `window.go`: `OpenWindow`, `OpenWindowIn`, `WindowResult`, `findWindowLocked`, `namedWindow`, `windowListFormat`
  and `hiddenWindowOption`.
- `windoworder.go`: `hiddenWindowInsertArgs`, the `Hidden` field of `sessionWindow`
  and the `visibleOnly` argument of `highestWindow`.
- `bindings.go`: `hiddenWindowCondition`, and the `if-shell` end of the M-Up and M-Down bindings.
- `bar.go`: the tests of `@lym_hidden` in the window list.

**Replacement.** None.
`createCommandWindowLocked`, `commandWindow` and `composeWindowCommand` stay,
since `pausedwindow.go` opens its window with them.

**How it is known.** A search of `internal`, `cmd` and `tools` for `OpenWindow` finds only tests
and the unrelated `kwinplace.Session.OpenWindow`.
Only these two methods set `@lym_hidden`, so without them no window is hidden.
A search of the whole checkout finds no other writer of the option.
The guard in `cmd/lym/testonlycode_linux_test.go` does not report them;
the likely reason is that it counts every exported method of a type held in an interface as reached.

**Lines.** About 90 production: 76 counted, the rest estimated.
About 260 test lines fall, and about 40 of them move:
the cases on the command line and on reading the window back should then drive the paused window.

**What could break.** `windowflow_integration_test.go`, `ownwindowplan_test.go`, `bindings_test.go`, `bar_test.go`,
the `windoworder` tests and the loop over engine operations in `verbfamilies_test.go` name the parts.
`window_test.go` goes.
The recording `testkit/tmuxrec/testdata/session-paste.json` holds the changed formats and must be recorded again.
A window a much older binary hid on a running server would show in the bar.

**Behaviour.** The same.

### 2. Changing the display of a strand

**Where.** In `reedengine/strand.go`:
`UpdateStrand`, `updateStrandLocked`, `refuseWindowMove` and `needsLaunchOnSurface`.

**Replacement.** None.

**How it is known.** A search for each name in `internal`, `cmd` and `tools`
finds no production caller outside the four functions.
`docs/research/bug-hunt-sessions.md` named it unused before.
The guard misses it for the reason given in finding 1.

**Lines.** 63 production, counted; about 80 test, estimated.

**What could break.** `testUpdateStrandLocked` and `TestNeedsLaunchOnSurface` go,
and so does the `UpdateStrand` row of `testWriteOpsRefuseRetiredAnchor`.
Nothing needs them, since no program can reach what they check.

**Behaviour.** The same.

### 3. The opening steps of a pane operation

**Where.** About 15 operations of `reedengine` start alike:
take the operation lock, require the session, load the state.
They stand in `io.go`, `hold.go`, `strand.go`, `replace.go`, `lifecycle.go`, `attach.go`, `follow.go`
and `remotecontrol.go`.
Seven of them then find the strand's pane:
`SendText`, `PasteSubmit`, `OperatorActive`, `SendKey`, `SetWaitMark`, `capturePane` and `MarkRemoteControlOn`.

**Replacement.** Two methods:

- `withSessionState(fn func(st *ReedState) error)` for the three steps;
- `withStrandPane(guid string, fn func(paneID string) error)` on top of it.

**How it is known.** The seven were read side by side, and their opening text is the same.

**Lines.** 85 to 110 production, estimated.

**What could break.** `ReplaceStrand` checks its arguments before it asks for the session, and must go on doing so.
`io_test.go`, `remotecontrol_test.go` and `strand_test.go` cover the operations.

**Behaviour.** The same.

### 4. The builders of click and key lines

**Where.** `composeSwitchCommand` to `composeMarkingCopyCommand` in `reedengine/panebin.go`, nine functions,
with `bindingLinesLocked` and `bindingArgvs` in `bindings.go`.

**Replacement.**

- Find the executable once, in `bindingLinesLocked`, and return no lines when it is not found.
- Let one small function quote a token and double its `#`, and one add the socket, `tmux` and client flags.
- Replace the six booleans of `bindingArgvs` with one.

**How it is known.** Each builder looks up the same executable, and that is the only way it returns false.
`bindingLinesLocked` returns early for all lines when the socket or `tmux` is not found.
So the six booleans always have the same value, and the mixed cases cannot happen.
The two copy lines are also left out on Windows; `bindingArgvs` does not take them.

**Lines.** About 80 production of 143 counted in the nine builders, estimated.
About 70 test lines, estimated:
the rows for mixed booleans in `bindings_test.go` and the unresolved rows in `panebin_test.go`.

**What could break.** A wrong quote breaks a click without an error.
`panebin_test.go` compares every line word for word, and those tests stay.

**Behaviour.** The same, except that a missing executable logs one warning in place of nine.

### 5. Building the engine for a worktree

**Where.** Three steps go together:
`reedengine.LoadConfig`, `hubgeom.ReedGeometry`, and `reedengine.New` with `shuttleengines.EnvScrub()`.
They stand in:

- `loomcli/wiring.go`, `orchcli/cli.go`, `orchroute/live.go`, `tendercli/deps.go`, `pairteardown/reedsession.go`;
- `primeReed` in `adoptcli/check.go`, `reviveWorktree` in `hubgeom/spawnorder.go`, `taskReed` in `battencli/wire.go`;
- `placewindowchild.go`, `watchdog.go`, `list.go` and `cli.go` in `reedcli`.

**Replacement.** `hubgeom.ReedEngine(location)`, which returns the engine and its geometry.
`hubgeom` already imports everything it needs.

**How it is known.** A search for `reedengine.New(` lists every site.
Two are different and stay:
`burlercli/wiring.go` uses the standalone geometry, and `shuttleengines/access.go` is told its config.

**Lines.** 55 to 70 production, estimated.

**What could break.** `watchdog.go` sets the `tmux` path on the config before it builds,
`list.go` logs each step apart, and `cli.go` sets the revival after.
Leave a site as it is where keeping its difference saves nothing.
The integration tests of each package cover the wiring.

**Behaviour.** The same, as long as the wrapped error texts are kept.

### 6. What the watchdog does by hand

Two steps, both in `reedcli`.

**Where.**

1. `exeReplaced`, `exeWatch` and `ownExecutableStat` in `watchdog.go`, with the test seam `watchdogExeStat`.
2. `probeWatchdogLock`, `waitWatchdogLockFree` and `watchdogDownPoll`,
   with the four `downLock` seams that `down` in `up.go` fills in.

**Replacement.**

1. `Replaced` in `internal/selfexec`.
2. `lock.AcquireWriteLockWithin` followed by `Release`.
   A missing directory gives an error there, which must go on meaning that there is nothing to wait for.

**How it is known.** Both replacements were read beside the code they replace.

**Lines.** About 25 and 35 production; about 90 and 70 test.
The first pair is mostly counted, the second is estimated.

**What could break.**

- The shared check asks for two equal readings in a row.
  That removes a fault: today the watchdog can retire on a half-written binary.
- `selfexec/identity_windows.go` gives no identity, so on Windows the watchdog would stop retiring.
  Give it one first.
- `TestExeReplaced` goes, since `selfexec_test.go` covers the shared check.
  `TestDownCmd_WaitsForTheWatchdogOnlyWhenItEndedTheServer` is rewritten on a real lock.

**Behaviour.** The same, except that the watchdog retires one reading later.

### 7. Fields, options and helpers without a use

Each row is a step of its own in `reedengine`.

| What | Production lines | Replacement |
| --- | --- | --- |
| `withTryOpLock` in `lock.go` repeats `withOpLock` | about 30 | one body, told how to take the lock |
| `stripTraceID` and `stripIdentityEnv` in `spawnenv.go`, and `spawnWatchdogEnv` | about 27 | `EnvScrub` with their names |
| `Color` on `Strand` and `StrandStatus`, with `withColor` | about 15 | none |
| `LymBin` on both, and the second result of `composePaneLaunchLine` | about 10 | none |
| `Width` and `Height` of `LivePane`, with their parsing | about 15 | none |
| `wouldFormCycle` in `strand.go` | about 12 | none |
| The pane option `@lym_console` | about 11 | none |
| `strandIndexByGUID` in `identity.go` | 8 | `strandIndex` |

**How it is known.** For the fields and the option, a search of `internal`, `cmd` and `tools`
finds writers and tests but no production reader.
No verb prints a whole strand: `status` and `remove` in `reedcli` pick their keys by name.
`wouldFormCycle` can never be true, since the new strand's GUID is made in the same call and so has no children.
A `reed.json` that still holds `lymBin` loads as before, because unknown keys are ignored.

**Lines.** The table is counted for `withTryOpLock`, the environment filters and `strandIndexByGUID`.
The rest is estimated.
About 50 test lines, estimated.

**What could break.** `withTryOpLock` answers "not done" when the lock is taken,
and it does not pin stale bindings again; both must stay so.
`strandflow_integration_test.go`, `strand_test.go`, `spawn_test.go` and `state_test.go` check the fields.
`bottommostPaneID` reads `Top` of `LivePane`, so that field stays.
The `list-panes` format changes, and with it the recordings in `testkit/tmuxrec`.

**Behaviour.** The same.

### 8. The second tmux version floor

**Where.** In `reedengine/version.go`:
`parseTmuxVersion`, `minTmuxVersion` and its pattern, and the choice by operating system around them.

**Replacement.** Run the version part of `probeCapability` in `probe.go` on Windows only.
Off Windows, `internal/toolfloor` already checks every `tmux` call.

**How it is known.** `TmuxCmd.output` in `overlay.go` calls `checkFloor` before it runs anything, and that floor is 3.4.
The second floor is 3.3, so it can never refuse a version the first let through.

**Lines.** About 28 production and 22 test, estimated.
It is under the bound and stands here because it removes a fault:
the first floor admits a line without a number, such as `tmux master`, and the second then refuses the boot.

**What could break.** The rows for native tmux in `version_test.go` go, and rows in `probe_test.go` change.

**Behaviour.** The same, except that such a build now boots.

### 9. Repeated tests and test helpers

**Counted or read side by side:**

- **`hibernateengine/watch_test.go`**, about 145 lines, estimated.
  In `TestSequence` these subtests repeat what others show:
  - "a failure before the hibernate lifts the entry of a request that keeps its pause…";
    the tests of a failed pause and a failed hibernate show it once they run a request that keeps its pause.
  - "a hub entry live before the request is neither owned nor lifted"
    and "a request that keeps its pause and owns none ends done…";
    their checks move into "a wake under an operator's hub pause skips the reconcile…".
  - "a paused run whose records could not move…"; the tests of a kept pause and of a failed pair pause show it.
  - "a status reading error counts as unconfirmed…"; it becomes a row of "each withholding condition…".
  - "sessions busy only on background shells…" and "a parent lock held alone…";
    they become rows of "idle-stalled, idle-fresh, asking and dead…".

  Four waiting loops in `carrier_test.go` become `pollkit.Until`.
- **`reedcli/smoke_test.go`**, about 90 lines, estimated.
  `stopHubPushersOnCleanup` becomes `testmain.KillPushersOnCleanup`,
  which also ends the pusher's children; the copy leaves them.
  `paneProcessTree`, `panePaneSubtree` and `pidClosure` hold one PowerShell script three times.
- **`reedengine/retiredkeys_test.go`**, 74 lines, counted, whole.
  `TestDisplayDecodesRetiredKeysIgnored` in `render/types_test.go` shows
  that the retired keys and anchors load as today's.
- **Engine builders in `reedengine/realtmux_helper_test.go`**, about 100 lines, estimated.
  `newSharedServerEngine`, `newIntegrationEngine`, `newColdScratchEngine` and `newHubEngine`
  load the config and fill the geometry alike.
  `newHubEngine` can serve the others.
  Keep what differs: the shared server's key, the scratch engine's signal path and environment,
  and which cleanup each registers.
- **`testAddStrandUnlessSkips`** in `strand_test.go`, about 30 lines.
  Its rows `Live` and `AfterAnotherStrand` move to `addUnlessSkipsForADormantStrand`,
  which makes the same checks on a real server.
- **`testLoadConfigUnknownKeysAreIgnored`** in `config_test.go`, about 14 lines.
  No row fills in `droppedKeys`, so the check behind it never runs.

**Found by one reader:**

- Rows of `machinecli` and `machinesetup` tests that others cover, about 80 lines:
  `NothingRecordedReportsNothingToSweep`, `AFailedBeamStartFailsTheVerb`, `ACoveredSenderThatNamedNoHubKeepsTheServer`
  and `AnEmptyAnswerInstallsNothing`.
  Check each against its neighbours before it goes.
- `encodeTitledPanes` in `namerepair_test.go` beside `encodeLivePanes`, about 12 lines.
  `encodeLivePanes` drops a title without a word when a pane has no command.

**What could break.** Production code stays as it is.
Make each group a step of its own.

## For the operator

Each of these removes a feature, a verb or a setting, or a guard against something done by hand.

- **`lym reed add --if-absent` and `--unless-name`**: about 95 production and 450 test lines, estimated.
  A search of the code, the stencils, the docs, the scripts and the hub's config finds no caller;
  `loomcli/bootstrap.go` leaves the first one off.
  `validateIfAbsent`, `ifAbsentDecision`, `classifyIfAbsent` and two branches of `AddStrandUnless` would go.
- **The strand identity records**, `reedengine/identity.go`:
  305 production lines, counted, with about 40 at the call sites and 300 test lines.
  They let a sandboxed session's strand be placed from files it cannot write.
  The two readers outside `reedengine`, the strand broker and creel's check of senders, are gone;
  only `pairteardown/reedsession.go` still names the directory, to remove it.
  Inside, the records still keep a pane from being ended when `reed.json` lost it.
  The question is whether that guard is worth the file.
  A search of the `tenter` and `tenter-legacy` checkouts on this machine for the directory's name found nothing.
- **`lym ide menu`**: 95 production lines in `ideengine/menu.go` and about 16 in `idecli/cli.go`;
  155 test lines, counted.
  `docs/research/cleanup/unused-features-2026-11-18/report.md` already lists the verb as unused, and the choice is open.
- **Settings of `reed.yaml` that no hub sets**:
  `tmux_conf`, about 90 production and 200 test lines, and `window_split`, about 25.
  Both are estimates by one reader.
  No `reed.yaml` in the nine hubs on this machine has a line that is not a comment.
- **Moving a strand out of the shell window**:
  `planShellWindowMoves`, `listReconcilePanesLocked` and `moveShellWindowStrandsLocked`,
  about 65 production and 220 test lines, estimated.
  It was written to move strands of an older layout.
  Today it also repairs a pane joined to that window by hand, and the case of fault 5 below.
  Fix that fault first.
- **The report channel through the journal in `kwinplace`**: about 50 production and 80 test lines, by one reader.
  Decide it after the second trial of window placement, on the machine of the domain user.
- **A strand with the anchor `hidden`**: about 40 production lines, by one reader.
  Once finding 2 is done, nothing can ever show such a strand.
  Many tests add one to avoid a launch, so the tests would grow.
- **The retired anchors `below-parent` and `top`**: about 15 production and 60 test lines, estimated.
  No `reed.json` found in the hubs on this machine holds them.
  Other machines were not looked at, and there a strand would fail to load its place.

## Faults

Each is filed as a bug note, was found by reading and was not reproduced.

1. `setName` and `forgetFormer` in `machinecli` can overwrite a machine id another command has just written.
2. `Read` in `sleepjournal` answers that the machine did not sleep when it found a sleep without its wake.
3. A tmux build without a version number is admitted and then refused at boot, as finding 8 tells.
4. `writeSettings` and `barColors` in `vscode` fail on a settings file that starts with a byte order mark.
5. After the operator closes the shell window, `AttachArgv` can mark an agent's window as the shell window.
6. The watchdog can retire on a half-written binary, as finding 6 tells.

## Looked at and left

- **The question whether a lock is held.** Finding 9 of `cuts-daemon.md` in this directory holds it.
  More copies than it names stand in `Live` in `hubview/state.go`, `DeployRunning` in `netstate/netstate.go`,
  `ProbeLock` in `driftengine/spawn.go`, and inside `loomcli/start.go` and `loomcli/entryobservation.go`.
  Take them in the same change.
- **Which window the viewer lands on** is decided twice,
  by `relevantWindow` in `ownwindow.go` and `followTargetWindow` in `follow.go`.
  The first reads the state and the second the marks on the windows,
  so they can differ when a mark or a binding is missing.
  Joining them would save about 55 production lines and change those cases.
- **The three parsers of pane lists** read different formats; about 50 lines, and little would be left to share.
- **The four ways a server is ended** are being reworked by `boot-kills-live-tmux-server`.
- **`SendText` and `PasteSubmit`** differ in what an agent receives.
- **`internal/testkit/kdekit`** repeats cases of `kwinplace/prelaunch_test.go`,
  but it is the recorded stand-in with a contract test that `pattern/PATTERN-test-stand-ins.md` asks for.
- **The two ends of the window placement**, the child verbs in `reedcli` and the code in `kwinplace`,
  are one protocol, not two copies.
  The two readers of the home directory do different jobs.
- **`termwindow`, `desktophook`, `consoletitle`, `ideconfig` and `hibernateconfig`**
  each have more than one user or are registered config modules.
- **`desktoplauncher` and `termwindow`** both start programs, but different ones.
- **Machine start, the registry and hibernation** already use the shared packages.
  `Request.Owned` of `hibernateengine` is in finding 9 of `cuts-state-copies.md`.
- **`reinterpret.go`, the atomic writes, the `/proc` readers and the smoke tests' release helpers**
  are in `cuts-base.md` and `cuts-sessions.md`.

## What was not read

- Every production file of the area was read, by one of six readers or by the writer.
  The findings above were checked again in the source, except where the text says one reader.
- The raw KWin recordings and `template_windows.yaml`.
- Other machines and their hubs, running tmux servers, and the shell history, which could show the use of a verb.
- Native Windows support through `psmux` was not judged; that is a question for the whole program.
- The search for unused methods went by name, so a method that shares its name with a used one can be missed.
