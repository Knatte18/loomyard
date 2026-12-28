# Code cuts: the same job done in several places

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-same-job-twice, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the verified-tree record also compares the gate config, so a changed one brings a new run (`verified-tree-skips-gate-config`);
  cut 1 is made: the predicate stands in `internal/proc` and serves `parentlock`, `actionengine`
  and the six readers that asked for the id alone (`pid-records-without-start-time`),
  and `gatecli`, `slackengine` and `adoptcli` (`cuts-process-and-locks`);
  a record with no start time is read by its id, except in `gatecli`, where it names no runner;
  both faults of `early-merge-leaves-ignored-files` are fixed: the early merge removes ignored leftovers,
  and the PR-Review gate reruns once and names a watchdog quit;
  cuts 2 and 4, one paced wait and one cancellable sleep, are made in `internal/pacedwait` (`cuts-one-paced-wait`),
  with the copy of the sleep in `pauserecord` left;
  cut 3, one decode step for module config, is made (`cuts-config-loading`);
  cut 5, one atomic file write, is made (`cuts-one-atomic-write`),
  and so is cut 6, one polling helper in tests (`cuts-test-repeats`);
  the copy of `HubOfCwd` in `gatecli` is gone (`cuts-gate-scopes`);
  the other cuts stand as written.
```

This study looked across the whole program for mechanisms that exist more than once:
landing, liveness, memories of a passed check, ending processes, waits and retries,
atomic writes and locks, output, command wiring and test harnesses.

## Result

- **Copied text is rare.**
  Function bodies of six code lines or more that are equal apart from their string literals
  hold about 740 lines beyond the first copy, of 448,000 lines of production code.
  In the tests it is about 780 of 554,000.
- **The value lies in the rules, not in the lines.**
  Most of the faults found come from two copies of one rule, where a fix reached only one.
- **None of the cuts here should move gate time, CPU time, test count, or the time or memory of a command.**
  Nothing was measured; it follows from what the code does.
  Each cut below therefore stands on another reason, and what has none is under "Left out".

| # | Cut | Production | Test | Files | Reason beside the lines |
| --- | --- | --- | --- | --- | --- |
| 1 | One answer to "is the recorded process still running" | about 40 | 0 | about 12 | five copies of one rule, one of them wrong on Windows |
| 2 | One wait for a timer or a file event, with a floor | about 60 | 0 | 6 | four copies of one rule, and a fifth waiter that lacks it |
| 3 | One decode step for module config | about 105 | 0 | about 30 | 11 of 27 loaders miss a mark the package asks for |
| 4 | One cancellable sleep | about 100 | 0 | about 17 | 15 copies become one; the weakest reason of the six |
| 5 | One atomic file write | about 140 | 0 | about 14 | three copies use a fixed temporary name |
| 6 | One polling helper in tests | 0 | about 100 | 13 | the kit's own rule, broken by nine of twelve helpers |

Line counts leave out blank lines and comments.
The copies were counted from the function bodies; every net saving is an estimate, since no replacement was written.
No code was changed and no test was run.

Other reports in this folder hold more copies, found in their own areas.
"Every mechanism" below names them and does not count them again.

## Cuts that keep behaviour

### 1. One answer to "is the recorded process still running"

**Where.** A record holds a process id and the process's start time, and a reader asks whether that process still runs:

| Function | Start time missing or unreadable | Exited, not yet reaped | Windows |
| --- | --- | --- | --- |
| `ProcessAlive` in `internal/parentlock/store.go` | must match, so two empty ones match | not running | a reused id passes |
| `runnerLives` and `startReading` in `internal/actionengine/record.go` | the same | not running | reads the creation time |
| `runnerLive`, `processReading` and `startReading` in `internal/gatecli` | not running | not running | reads the creation time |
| `relayRunning` in `internal/slackengine/start.go` | none recorded: running; unreadable: not running | not running | the id alone, since none can be recorded |
| `checkAlive` in `internal/adoptcli/deps.go` | running | running | the id alone |

Six more readers ask for the id alone, since their records hold no start time:
`ReadMarker` in `verifytree`, `ReadWaits` in `gateslot`, `readBattenWatch` in `loomcli`,
and `gateHolds`, `runIsLive` and `heldMarkerLive` in `shuttleengine`.

**On purpose or not.** Accepting a record with no start time is on purpose where old records lack it.
No reason was found for the difference on Windows, nor for `checkAlive` taking a zombie as running.

**Replacement.** One predicate in `internal/proc`, which all of them already import.
It takes the id and the recorded reading, and answers no when either reading is missing.
`startReading` moves there with it, and the writers of the records must store what it returns.
A caller whose old records hold no start time, as `relayRunning` and `checkAlive` have, tests for the empty one first.

**How known.** A search for `proc.StartTime`, `proc.IsAlive`, `proc.IsRunning` and `proc.CreationTime` in production code,
then a read of each function.

**Keep apart.**

- `liveHolder` and `processLiveness` in `claudeengine` read another program's registry, across PID namespaces,
  and answer "in doubt" as a third value.
- `HolderNote` in `internal/lock` also crosses namespaces, and only words a message.
- `runproc` compares ids and start times against one reading of all processes.
- `endHolder` in `runpusher` and `killLoopProcessPlatform` in `pairteardown` must prove the identity before they kill,
  so they must never accept a missing start time.

**Lines.** The five hold 64, counted. The predicate and its reading take about 20.

**Tests and risk.** The tests of the five packages, and `TestReadMarker` and the `ReadWaits` cases for the six others. Low.

**Behaviour.** The same on Linux for a record with a start time, except that `checkAlive` stops accepting a zombie,
and that a start time which cannot be read counts as not running.
On Windows a reused id no longer passes in `parentlock`.
A Windows record written before the change holds an empty start time and would read as not running once.

**Order.** The bug entry `pid-records-without-start-time` covers the six readers and the predicate.
It names `parentlock` and `actionengine` but not `gatecli`, `slackengine` and `adoptcli`; do those three with it or right after.

### 2. One wait for a timer or a file event, with a floor

**Where.** Each of these waits for a timer or a change, and after a change waits on until a second has passed since the last wake:

- `samplerRun.pause` in `internal/loomshed/samplersession.go`, 20 lines
- `BeamAwait.pause` in `internal/pawlengine/beamawait.go`, 20 lines
- `PRReview.pause` in `internal/landingshed/prreview.go`, 18 lines
- `Waiter.pause` and `channelClosed` in `internal/parentlock/acquire.go`, 36 lines

`nextSamplerWait`, `nextAwaitWait` and `nextPRWait` beside the first three are one function with three names.

**Differences.** The first two are equal, and the third only drops the answer whether a change woke it.
`parentlock` also handles a closed channel, on purpose, since it reads the watcher's own channel.

**What lacks the rule.** `pauseWait` in `internal/shedverbs/loopwait.go` returns on an event at once, with no floor.
`PATTERN-daemon-wakeups` asks for one second between wakes, and its guard finds only short literals, so it cannot see this.
The cost is small: two files are watched, and each wake reads a few small files.
A test can show it: feed events through `LoopSpec.Watch` and count the looks within a second.

**Replacement.** One function in a small package that imports the standard library alone.
It takes the sleep, the clock, the wait, the floor, the last wake and the channel,
and returns whether a change woke it and whether the channel closed.
The doubling of the wait goes beside it.

**How known.** A search for `.pause(ctx` in the four packages finds one caller each. No configuration or script can name them.

**Tests and risk.** The wait tests of the sampler, the beam wait and the pull request review, and `parentlock/acquire_test.go`.
Low to medium, since the timing is subtle.
`internal/parentlock`, `internal/loomshed` and `internal/landingshed` have import tests that must be checked for the new package.

**Behaviour.** The same for the four. `pauseWait` would delay a second look by up to a second.

### 3. One decode step for module config

**Where.** 28 functions named `LoadConfig` load a module's YAML, and 27 of them then unmarshal it and wrap the error themselves.
In `creelconfig`, `heddleengine`, `hibernateconfig` and `viewconfig` that is the whole function, 11 equal lines each.

**What drifted.** The package doc of `internal/configengine` says that a caller marks its own unmarshal failures with `MarkInvalid`.
Eleven loaders do not:
`samplerengine`, `fabricengine`, `darnengine`, `shuttleengine`, `landingshed`, `driftengine`,
`orchengine`, `boardengine`, `loomengine`, `hardenshed` and `reedengine`.
No reader of the mark was found that one of these errors reaches, so nothing shows today.

**Replacement.** One generic function in `configengine` that takes the module's name, the resolved bytes and the load error,
and returns the decoded value with the mark set. Loaders with checks of their own run them afterwards.
`loomengine` keeps its own decode, which words errors about the shape of a key.
`TestConfigStrictness_PinnedCallSiteSets` in `cmd/lym` finds callers by the text `configengine.Load(` and `configengine.LoadOrTemplate(`,
so each package must keep that call in its own code.

**With it.** Six functions find the "not initialized" error by its text, where `boardengine` uses `errors.Is`.
`cuts-loom-shed.md` holds that finding under its small copies; its lines are not in the figure here.
Two of the wordings also differ:
`fabricengine`, `landingshed`, `loomengine` and `boardengine` say what a session does that may not run the named verb,
and `samplerengine`, `darnengine` and `driftengine` do not.

**How known.** A search for functions named `LoadConfig`, then a search of each body for the unmarshal call and the mark.

**Tests and risk.** The config tests of each package. Low, but about 30 files.

**Behaviour.** The same, except that eleven errors gain the mark.

### 4. One cancellable sleep

**Where.** "Wait this long, or until the context ends" is written 15 times:

- returning the context's error:
  `sleepCtx` in `pairteardown/teardown.go`, `sleepOnTimer` in `pauserecord/hold.go` and in `verifytree/hold.go`,
  `sleepFor` in `driftengine/capture.go` and in `shedverbs/loopwatchdog.go`, `sleepContext` in `loomcli/driftwiring.go`,
  the `Sleep` closures in `beamcli/deps.go` and `fabriccli/anchordeps.go`,
  and the last lines of `Waiter.sleep` in `parentlock/acquire.go` and `goDriver.wait` in `sheddriver/drivewait.go`;
- returning nothing:
  `waitOrCancel` in `battenshed/innerrun.go`, `sleepUnlessEnded` in `gitrepo/pushround.go`, `sleep` in `actioncli/hub.go`,
  `sleepPoll` in `gateslot/pool.go` and `sleepWithin` in `kwinplace/flow.go`.

**Differences.** None that matters. A caller of the second group can drop the error.

**Replacement.** One `Sleep(ctx, d) error` in the package of cut 2.

**How known.** A search for `time.NewTimer` and `time.After(` in production code, and one for each name.
All are unexported, and no YAML file, script or markdown file names them.

**Tests and risk.** Low. The import tests of `parentlock` and `pauserecord` allow closed lists that must admit the package.
`pauserecord` may import `internal/state` alone, so leave its copy if that list should not grow.

**Behaviour.** The same.

**Weigh it.** No copy has a fault, so the only reason is 15 copies becoming one.
Take it with cut 2, which needs the package anyway, and not alone.

### 5. One atomic file write

`cuts-base.md`, `cuts-git-records.md` and `cuts-landing-review.md` each hold a part of this finding.
This is the whole list, from a search for `os.CreateTemp(` and `os.Rename(` in production code.

**What stays.** `fsx.AtomicWriteBytes` in `internal/fsx/fsx.go`, and beside it one form that takes the file's mode.

| Function | Lines | Mode | Missing directory |
| --- | --- | --- | --- |
| `writeFileAtomically` in `shedverbs/looppid.go` | 21 | 0600 | created |
| `writeBytesAtomic` in `landingshed/mergerecord.go` | 24 | 0600 | created |
| `writeJSONAtomic` in `parentlock/store.go` | 21 | 0600 | fails |
| `writeAtomically` in `pauserecord/hold.go` | 18 | 0600 | fails |
| `WriteFileAtomic` in `runplan/fingerprint.go` | 25 | 0644 | fails |
| `writeFileAtomically` in `fabricengine/gitexclude.go` | 25 | the caller's | fails |
| `writeLaunchScript` in `reedengine/panebin.go` | 32 | 0644 | created |
| `writeFileAtomically` in `hubforge/template.go`, test support | 21 | the caller's | created |
| `writeRoundFile` in `gitrepo/pushround.go` | 15 | 0644 | fails |
| the end of `markLedgerResolved` in `shedadapters/bouncerverify.go` | 8 | 0644 | fails |
| `copyNote` in `friction/copy.go` | 14 | 0644 | fails |

**The last three** write to a temporary file with a fixed name.
Two writers at once would then write into the same temporary file, which a random name rules out.
Whether two writers can meet there was not checked.

**Not alike, and kept.**

- `replaceFile` in `discussionparser/carryover.go` checks for a second writer, and `shedadapters/circling.go` refuses to replace a file.
- `githubclient/cache.go` narrows the rights of the file before the rename.
- `slackengine/holder.go` and `heddleengine/render.go` make the temporary file outside the target's directory,
  so that a reader of that directory never sees it.
- `vscode/keybindings.go` keeps the mode of the user's file.
- `internal/state` writes through `fsx`. All of `lymnet` is a module of its own and may not import `fsx`.

**Lines.** The figure of `cuts-base.md`, about 140, for the first seven; the last three add about 15.

**What could break.** `pauserecord` and `parentlock` would create a directory that was removed, and so bring back a removed pair's directory.
Let the new form leave the directory alone, and the question does not arise.
The import tests of `parentlock`, `pauserecord`, `landingshed` and `shedverbs` need a look, and the tests of each package reach its writer.

**Behaviour.** The same apart from error texts, once missing directories are handled as said.

### 6. One polling helper in tests

**Where.** Twelve test helpers wait for a condition and fail the test with a message, 109 lines, counted.
All are named `eventually`, `waitFor` or `waitUntil`:

- with a loop of their own: `creelengine/outbound_test.go`, `driftengine/capturerig_test.go`, `gatecli/rig_test.go`,
  `gateslot/pool_test.go`, `driftcli/capture_integration_test.go`, `pairteardown/teardown_integration_test.go`,
  `reedengine/realtmux_helper_test.go`, `shedverbs/loop_integration_test.go` and `verifytree/verify_integration_test.go`;
- over `pollkit.Until`: `actioncli/actionflow_integration_test.go`, `reedcli/windowflow_integration_test.go` and `slackengine/holder_test.go`.

**Differences.** The timeout, the interval and the message. Keep the values as arguments.

**Replacement.** One function in `internal/testkit/pollkit` that calls `Until` and fails the test.
The package doc there already says that a polling test takes its loop from `Until`.
The loops written straight into tests are finding 15 of `cuts-base.md`, and can use the same function.

**Tests and risk.** Low. `PATTERN-test-isolation` limits what a kit may assert, so its list needs one entry.
`lymnet/farmserve/rig_linux_test.go` stays, since `lymnet` may not import the kit.

**Behaviour.** The same tests, with one message format. No test goes.

## Every mechanism

For each mechanism: the copies, which should stay, and where the cut is described.

### Landing

| Copies | What should stay |
| --- | --- |
| `Finalize.mergeParent` and `mergeTipIn` in `landingshed` | One step for clearing, leftovers, the merge and its record. `mergeParent` keeps its overlap check around it. Only it removes ignored leftovers, which is a fault. |
| `checkResult` and `checkHead` in `landingshed/verifygate.go` | Both, with the one rerun moved into `verifytree.Verify`. Only the first reruns and names a watchdog quit, which is a fault. |
| `resolveWithParentRule` in `landingshed/pullrequestmode.go` and `parentRuleRequired` in `beamcli/pr.go` | One read of GitHub's rule in `landingshed`, about 15 lines. Each caller decides what a failed read means: `landingshed` halts when a pull request is already recorded. |

On purpose, and kept:

- the gate of a batch writes no failure record, so a failed chain is never read as the run's own;
- the held landing merges nothing and runs no gate, and ends in the same record and push as the others;
- a failed test is rerun alone in `loomshed` as a shortcut and in `landingshed` to judge flakiness.

### Stall and liveness detection

Cut 1 holds the identity of a process, and cut 2 the wait.
`Live` in `dobbyengine/start.go` and `RelayLive` in `slackengine/start.go` are 11 equal lines, too few to act on.
The watchdogs in `gaterun` for CPU, processes and memory share about 12 lines of a sampling loop;
the first asks one test binary for its stacks, the second kills every process of the run, and the third kills one binary's tree.
They stay apart.

### Memories of "this already passed"

| Memory | Compared by | What makes it invalid |
| --- | --- | --- |
| Verified tree, `verifytree` | command and tree | another command or tree |
| Green record, `gatecli/green.go` | the tier's declaration, tree, module, arguments and held tests | any of these |
| Prebuilt `lym`, `gaterun` | build flags, Go environment and source | any of these |
| Plan fingerprint, `runplan` | the bytes of the plan's files | any edit outside the program |
| Review subject, `loomcli/subjects.go` | the plan and record without approval lines and rulings | a change of content |
| Applied marks of the tackler and the arbiter | the attempt's directory | nothing |

Only the first two answer the same question, and the outer one compares less.
It skips a call before the green record is asked, so a changed gate config brings no new run, which is a fault.
The green record should decide.
The plan fingerprint and the review subject differ on purpose: an approval must not change the second.
The two attempt records are cut 1 of `cuts-loom-shed.md`.

### Ways to end processes

| Way | Where | Checks the start time |
| --- | --- | --- |
| Ask, wait, then kill, for registered processes | `internal/runproc/end.go` | yes |
| Kill a recorded tree | `proc.KillTree` | yes |
| Kill a loop while its lock is held | `pairteardown/loop_linux.go` | yes |
| End a stalled pusher, keeping its stacks | `runpusher/holder.go` | yes |
| Wait, then kill, for the processes of a closed pane | `reapPIDsBy` in `reedengine/lifecycle.go` | no |
| End a child on cancel | `proc.ConfigureGroupKill` and `ConfigureGroupTerminate` | not needed for one's own child |

`runproc` is the one that should stay for processes the program registers.
The pane reap differs on purpose: tmux has already sent the first signal, and the processes are not registered.
`pluginhook_unix.go` in `claudeengine` repeats about 10 lines of `ConfigureGroupKill`, without its fallback.
Its command has a wait limit that covers that case.

### Retry and back-off

`runSpawning` in `gitexec/gitexec.go` and `retryExecAgain` in `reedengine/overlay.go` retry a start refused with `EAGAIN`
with the same number of tries and the same doubling wait.
One loop beside `proc.NoteSpawnAgain` saves about 12 lines; take it when either file is open.
The retry in `shedverbs/loopchild.go` waits out a busy executable, which is another error.
The other waits are cuts 2 and 4.

### Atomic writes and locks

Cut 5 holds the writes.
There is one file lock in the main module, `internal/lock` over `oslock`, and one in `lymnet`, `internal/filelock`.
`PATTERN-network-module` names them as counterparts, and only the first records a holder. Both stay.
"Is this lock held" is written five times, which is finding 9 of `cuts-daemon.md`.

The merge that keeps unknown JSON keys and the file watcher stand once in each module, equal but for the package line.
That is finding 1 of `cuts-network.md`, the surest cut found here too, 252 lines counted for the first.

### Table and status output

Four packages write markdown tables: `boardengine/render.go`, `reportengine/markdown.go`,
`shedadapters/bouncerfacts.go` and `heddleengine/overview.go`.
Together they hold under 50 lines, and they escape differently:
the first and third escape a pipe and a line break, `heddleengine` a pipe alone, `reportengine` nothing.
Whether a cell of the last two can hold such text was not checked.
If the backtick package of `cuts-board-messages.md`, finding 8, is made, the cell escape belongs in it.

The notices of `battenshed/notice.go` and `dobbyengine/runnotice.go` share `readNoticeKeys`, the cut to one line and `pairRelative`,
about 30 lines. Which keys an episode keeps differs on purpose.
Only the copy in `dobbyengine` handles an empty pair directory.
Neither package imports the other, so the cut needs a third package and is not worth it alone.

### Command wiring

The abort check at 209 places is finding 2 of `cuts-base.md`, and the largest cut in the wiring.
`hubOfCwd` in `gatecli/timedhost.go` equals the exported `HubOfCwd` in `internal/specverb`, 9 lines: call the exported one.
The rest is under "Left out".

### Test harnesses

Cut 6 is the one not described elsewhere. The others:

- the file-writing helper and the file-size-limit runner, findings 14 and 16 of `cuts-base.md`;
- the release of a hub directory on Windows, finding 11a of `cuts-sessions.md`.

On purpose, and kept: a `TestMain` in every package, which `PATTERN-test-isolation` asks for,
one starter of a farm in each module, and the fake clocks, which implement different interfaces.

## Left out

These are real copies with no reason but their lines. Take them only when the file is open for another reason.

- **Resolving the working directory.** `lymcwd.CwdFrom` followed by `lymcwd.Resolve` stands at 46 places,
  and 42 of them use the directory for nothing else. One function would save about 150 lines.
  No copy was found to be wrong, and some word the error on purpose.
- **A refusal in three lines.** `output.Err`, then `clihelp.Abort`, then a return stands at 53 places,
  beside a form that does the first two in one line.
  A search for an `output.Err` with no exit code set found no place that forgot it.
- **Helpers of a few lines.**
  Sorted map keys stand six times, 8 lines each, where the standard library has `slices.Sorted(maps.Keys(m))`.
  "Does this path exist" stands about ten times.
  The digest of a file stands in `gaterun`, `lymrelease` and `farmlisten`.

## For the operator

No cut here removes a feature, a verb or a setting.

## Faults met on the way

Five were filed as bug entries, all read from the code and not reproduced.
All have become tasks, each with the rule that a test must show the fault first, so this study did not change them.
The fifth, `pr-review-gate-misses-rerun`, was merged into `early-merge-leaves-ignored-files`.
A test can show each:

| Entry | How a test shows it |
| --- | --- |
| `tackler-arbiter-fix-each-lacks`, the tackler | Make the status write fail once, then consume the same attempt again: it is refused as already applied. |
| The same, the arbiter | List attempts with an empty attempt directory among them. A row of `loomengine/arbiter_test.go` asserts today's refusal and changes. |
| `pid-records-without-start-time` | Write a record that names the test's own process id with another start time: it reads as running. |
| `verified-tree-skips-gate-config` | Verify a tree, change the gate config, verify again: the second call is skipped. |
| `early-merge-leaves-ignored-files`, the merge | Merge a parent that deletes a directory with its `.gitignore` through `mergeTipIn`: the ignored file shows as untracked. |
| The same, the review gate | Give `checkHead` a verify whose first result says the config was refused: it stops with no second run. |

Two more are named here and not filed:

- **The pane reap can kill a stranger.**
  `reapPIDsBy` kills by process id alone after a wait of seconds, and the comment on `waitProcessExit` says so.
  The ids are read just before the pane closes, so a reused one is very unlikely.
  No test can show it without forcing the system to reuse an id. It would take ids with start times to rule out.
- **`pauseWait` has no floor**, which cut 2 removes.

## Method

- The code was split in six parts by mechanism, each read by one reader.
  Every finding used here was then read again at its place in the code.
- Copies were found in two ways: searches by mechanism, and a comparison of all function bodies.
  The comparison ran once with string literals removed, and once with all names removed too.
- Copies with differently written bodies are found only by the first way, so some are surely missing.

## What was not read

- The rules in `dobbyengine` for stalls and nudges, the delivery loops of `creelengine`, and `relayengine`.
- `shuttleengine`'s waits for a turn, and the watchdogs of `reedengine` and `reedcli`.
- The Windows files of `internal/proc`, apart from the functions named here.
- `lymnet`, apart from what the searches found in it.
- `internal/hubview`, `internal/statuspane` and most of the overview in `battencli`.
- The bodies of most test files, and the hub and config fixtures written by hand beside `hubforge`.
