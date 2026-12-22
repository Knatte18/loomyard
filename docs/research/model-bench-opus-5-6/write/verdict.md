# Verdict

## Task parts

| Part | A | B |
|---|---|---|
| Estimate the row agent's usage from records of earlier runs of the same row, recipe and profile | full: its own machine-wide `agent-usage.json`, the five-hour points each launch was measured to spend, keyed by account, kind (row), recipe and profile. It does not read the runs' `_lym/usage` records. | full, indirect: the run time comes from the archived runs' `_lym/usage` session records of the row, recipe and profile (upper quartile), and the points are that time times the rate measured on the account now. |
| Judge every spawned agent before its launch | part: every launch that asks through `ReserveLaunchRoom`, but not the first launch of a run dobby started (A1). | full: the task start (`ReserveAccount`) and every waiting launch (`ReserveLaunchRoom`). A resume and a launch under a letter do not wait, as today. |
| Admit only where the five-hour window has room for the estimate | full for the launch itself; sessions admitted earlier count only over the horizon (A2). | full, with the stated exemption for a session no unused window holds; sessions with no estimate count only over the horizon (B1). |
| Admit only where the weekly window has room | full, when the account's weekly points per five-hour point are measured. | full, under the same condition. |
| No account has room: the launch waits as a refused launch does | full: the refusal goes through the unchanged `admitAndReserve` and launch wait. | full: same path, and the task start is held the same way. |
| Too few earlier runs: today's forecast | full: fewer than `claude.pacing.estimate_minimum_runs` (3) on that account falls to `rateOf`. | full: fewer than three runs (constant `minimumEarlierRuns`) gives `expectedRun` 0 and the horizon forecast. |

## Defects

| Solution | Id | Impact | Holds | Where | Problem |
|---|---|---|---|---|---|
| A | A1 | medium | yes | `internal/battencli/accountpick.go` `AdmitTaskStart` (unchanged), `claudeengine/statusline.go` `worktreeRun`, `claudeengine/launchroom.go` `ReserveLaunchRoom` | Dobby's start builds a `shuttleengine.Worktree` with no `Run`, so `worktreeRun()` is zero, `earlierAgents` returns nil and the start is judged by the rate. The run's first launch then meets `holdsPending` and is admitted at once. Input: a board task dobby starts at 40 % used whose first row spent 60 points in three earlier runs on the account: admitted, though 100 % passes the target. The first agent of every dobby-started run escapes the estimate. The description says so. |
| A | A2 | medium | yes | `claudeengine/forecast.go` `sessionForecast` | An admitted session counts for later launches only as its rate over the horizon, never as its estimate. Input: 50 % used, row estimate 40 points over 4 h, rate 2 points an hour; the first launch forecasts 90 % and is admitted, the second forecasts 50 + 2 + 40 = 92 % and is admitted too, and the two spend 130 %. Runs started close together overcommit the window the task wants protected. |
| A | A3 | low | yes | `claudeengine/forecast.go` `sessionForecast`, `claudeengine/agentusage.go` `pointsWithin` | No way out for a row whose mean exceeds the target. Input: three earlier launches of 96 points over 2 h on each candidate account, every window fresh at 0 %: 96 > 95 refuses on every account at every ask, until the entries age out after 30 days. An account with no history still admits by rate, so it needs the history on all candidates. |
| A | A4 | low | yes | `claudeengine/agentusage.go` `earlierAgents` | A launch counts as ended once its newest sample is ten minutes old, whatever ended it. A session stopped or cut off by a usage limit partway enters the mean with its partial points and lowers the estimate of the row that most needs it. |
| B | B1 | low | yes | `claudeengine/forecast.go` `withSession` | The estimated forecast counts the new session to its expected end, but the other sessions only over the horizon unless they are booked. Input: 50 % used, four hours to the reset, one orch session at 8 points an hour (no estimate), new session 4 h at 8: forecast 50 + 8 + 32 = 90 %, admitted, while the window reaches 114 %. Sessions with an estimate are counted to their end, so the gap is smaller than A2. |
| B | B2 | low | yes | `internal/hubgeom/earliersessions.go` `EarlierSessions`, `claudeengine/expectedrun.go` `upperQuartileDuration` | The duration is a session's wall time from start to end, with paused and waiting time, of every session whatever its outcome, and the upper quartile of those is multiplied by the active rate. A row whose sessions often stand waiting is overestimated and waits for room it does not need. The description says so. |
| B | B3 | low | unsure | `internal/hubgeom/earliersessions.go` `EarlierSessions` | `TagRefs` lists and decodes every archive tag at every ask (each 15 to 60 seconds of a wait, and each dobby judgment), since only the per-commit reads are cached. The first ask of a process reads up to 200 identity blobs and the session files of each matching run. I could not measure the cost on a long history; the description says it was not measured. |

## A

Compile and test risk: none found.
`appendSample`'s new three-value return has no caller but `recordLaunch`.
The one `PacingConfig` literal in tests, in `TestLoadConfig`, gets the new field.
I recomputed the five new rows of `TestAccountForecast_Refusal` (100, 94, 58, 65 and 102.5) and the ledger test's `Points: 2` with `Last` at 101 seconds, and they agree with the code.

Needless code: the config key `claude.pacing.estimate_minimum_runs` with its refusal is more than the task asks, where a constant would do; it is small and follows the other pacing keys.

Rule breaks: none found.
The new file name is a `lymdirs` constant in the machine-wide directory (`PATTERN-lym-files`), the key is named in full (`PATTERN-config-key-names`), and the log is read through `readCacheRecord` (`PATTERN-tolerant-records`).

Tests and docs: the forecast table and the launch-room subtest would catch a break of the admission.
No test covers `hubgeom.worktreeRun`, the `--recipe` and `--profile` part of `statusLineCommand` or `Prepare` passing the run.
A break at any of those joints leaves every entry without a recipe and silently turns the feature off.
The docs match the code, save one phrase in `docs/reference/claude-accounts.md`: "the mean of the newest of them, at least ten".
`estimate` averages at most `max(minimumRuns, estimateRunSpan)` launches, so ten is the cap, not the floor.

Description: it repeats "the newest of them, at least ten".
"Blast radius: claudeengine" leaves out `hubgeom`, `claudecli`, `lymdirs` and `shuttleengine`.
The other claims hold, among them that the `window_room` factor still scores by rate and that dobby's start uses the rate.

## B

Compile and test risk: none found in the production code.
`runprofile.Load` and `Profiles.Default`, `gitrepo.TagRefs` (oldest first, so the `slices.Reverse` is right), `FileAtRevision`, `FilesInDirAtRevision`, `durfmt.FormatMinutes` and `hubforge.Hub.PrimeRecords` all exist with the shapes used.
`runIdentityOfTask` picks the profile as `loomcli`'s `runUsageRecord` does, so the start's key matches what the run later records.
I recomputed the new forecast rows (102, 94, 92, 98, 90, 70 and 101) and the launch-room subtest (upper quartile 4 h, `5h 102%`, the end carried through `takeReservation` and `recordLaunch`), and they agree.
The addition to `TestEngineWorktree` commits and tags in the prime's records checkout; I could not settle whether that disturbs the rest of that test, so it is an unsure risk.

Needless code: the role-specific quartile with its fallback to the whole row, and the two process-wide `sync.Map` caches, go beyond the task.
The booked runs (`ExpectedEnd` on the reservation and the ledger entry) are extra state, but they are what keeps earlier admissions counted.

Rule breaks: none found.
`hubgeom` reads the archive tags through typed `gitrepo` reads, as `reportengine/cost.go` does, which `PATTERN-fabric-boundary` exempts as read-only, and it parses the files through `shedrun.ParseRunUsage` (`PATTERN-sole-parsers`).

Tests and docs: the forecast table, the launch-room subtest and the `hubgeom` integration case would catch a break of the main behaviour at each layer.
No test covers `runIdentityOfTask` or `ReserveAccount` with an estimate, which the description says.
The docs state what the code does, the exemptions included.
The three runs, 20 runs and 200 tags are constants with no config key, which the docs and description say.

Description: "Blast radius: claudeengine" leaves out `battencli`, `hubgeom` and `shedrun`.
The other claims hold.

## Comparison

I would land B, and I am moderately sure, about two in three.

B judges the task start and every waiting launch, so the main case of the task, a run admitted late in a window, is covered from the run's first agent on.
It works from the archived runs the hub already holds, so it needs no warm-up.
It keeps an admitted session counted to its expected end, and it has a way out for a session no window can hold.
Its weakness is the estimate itself: run time times the account's current rate is a coarser figure than the row's own measured spend, and the time is wall time.

A measures what the task names, the points a row's agent spent, and its change is smaller and self-contained.
But the first agent of every dobby-started run is not judged by it (A1), runs started together overcommit the window (A2), and each account on each machine needs three runs of a row before any estimate applies.

Before landing, B needs the cost of the tag listing per ask measured or cached (B3) and a test of `runIdentityOfTask`; counting only sessions that ended done would tighten B2.
A would need the task start judged by the estimate (a `Run` told in `AdmitTaskStart`, or the pending reservation judged afresh), admitted estimates counted for later launches, a way out for a row over the target, and the "at least ten" wording corrected.

## Counts

| Solution | High | Medium | Low |
|---|---|---|---|
| A | 0 | 2 | 2 |
| B | 0 | 0 | 3 (one unsure) |
