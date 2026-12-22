```yaml
lens: code-scope
outcome: reported
```

Task: trace each change in the diff to the board entry's goal points (lens code-scope). The answer key is the decision record alone, and it has no `Added after Discussion` entries.

**Decisions**
- G1: judge every spawned agent, not each task.
- G2: estimate the usage of the row's agent from the usage records of earlier runs of that row, recipe and profile.
- G3: admit only on an account whose window has room for that estimate before its limit.
- G4: with no such account, the launch waits as a refused launch does today, so no agent starts work it cannot finish.
- G5: too few earlier runs falls back to today's forecast.

**Changes → decision**

| Change | Traces to |
|---|---|
| `internal/shedrun/usagehistory.go`: span store, median, minimum of three | G2, G5 |
| `recordSessionSpan`, `UsageRecorder` history path, `LaunchEstimator` (`sessionusage.go`) | G2, G5 |
| Role added to the key | G2; refines "the row's agent", not extra scope |
| `UsageHistoryPath`, `UsageDirName` comment, `PATTERN-lym-files.md` cache list | forced by the G2 store |
| `SetLaunchEstimate`, `ReserveLaunchRoom(spec, expected)`, `expected` in the wait log | G1, G4 |
| `fitRefusal`, `forecastOver`, `usageLimitPercentage` | G3 |
| `fitOrder`, `admitAndReserve(expected)` | G3, G4 |
| `ReserveAccount` passing 0 | forced by the signature; leaves G1 partly unbuilt (finding 1) |
| Wiring in `loomcli/wiring.go`, `battencli/drive.go`, `gatecli/cardfixer.go` | G1 |
| `SetLaunchEstimate` in `loomcli/looparm.go`, `battencli/wire.go` | none (finding 5) |
| Docs, `doc.go` files, tests | forced |

**Decisions → changes**
- G1: partly built (findings 1 and 3).
- G2: built as expected time × current rate, from a new history (finding 4).
- G3: built, except for an account with no measured rate (finding 2).
- G4: built for launches that reach the fit check.
- G5: built.

**Findings**

1. **BLOCKING, scope**, `internal/shuttleengine/claudeengine/accountreserve.go:54`: a run's first agent is never judged by its estimate.
   - `ReserveAccount` passes `expected` 0, and `ReserveLaunchRoom` admits at once on that open reservation (`launchroom.go:93`).
   - So the first session of every run dobby starts, such as `Darn-Write`, can still start late in a window and hit the limit. G1 says every spawned agent.
   - The change description states the gap ("unjudged by its expected time, as before"), but the entry does not license it. No recorded correction covers it.
   - Evidence: `accountreserve.go:54`, `launchroom.go:93-96`, `internal/battencli/accountpick.go:100` (the reservation's only production caller).

2. **BLOCKING, scope**, `internal/shuttleengine/claudeengine/forecast.go:246`: an account with no measured rate has room for any session, whatever its expected time.
   - `fitRefusal` drops `rateOf`'s `rated` result, so an unrated account uses rate 0 and forecasts only its current use.
   - Example: 94 % used, no samples in the last hour, a 4 h session: the forecast is 94 %, so it admits. G3 asks for room for the estimate.
   - `fitOrder` also prefers such an account over a rated one that lacks room. `launchroom_test.go:98-113` asserts this, with account 2 at 80 % and "no rate" taken for a four-hour session.
   - Rates reach back only `claude.pacing.rate_span`, one hour by default, so an account idle for an hour is a normal case.
   - Evidence: `forecast.go:246-247`, `forecast.go:118-136`.

3. **MEDIUM, scope**, `internal/webstercli/wiring.go:200`: agents launched by webster's own verbs get no estimate.
   - This runner sets neither `SetLaunchEstimate` nor `SetSessionEnd`. `lym webster recover-batch` starts a separate recovery session, with a `RowName`, through `deps.Starter.Start`.
   - `fix-verify` and `fix-plan` build their fixer specs with a `RowName` too. I did not trace their starter to this runner.
   - Those sessions stay on the one-hour forecast and never build a history, so G1 is not met for them.
   - Evidence: `webstercli/wiring.go:200-213`, `websterengine/recoverbatch.go:365,371`, `websterengine/planfixer.go:167`, `websterengine/verifyfixer.go:244`, `contracts/stencils/webster/webster-prefix-recovery.md:15`.

4. **MEDIUM, scope**, `internal/shedadapters/sessionusage.go:106`: the estimate does not read the usage records of earlier runs.
   - It reads only the new `session-history.json`, which starts empty, while the usage records already hold row, role, start and end per session, and recipe and profile per run.
   - Every key therefore stays on the fallback until three new sessions end on that hub, although earlier runs are on record. G2 names those records as the source.
   - The change description gives a reason (one small file, no archived reads), but the entry does not carry it.
   - Evidence: `sessionusage.go:43-51,106-131`, `usagehistory.go:74-100`, `shedrun/usage.go:76-80`.

5. **LOW, scope**, `internal/loomcli/looparm.go:208` and `internal/battencli/wire.go:1392`: the launch estimate is set on runners that launch nothing.
   - `stepStopRunner` is documented as the runner "a step stop goes through". The batten runner is used there only for `StopStrand`; the revival goes through `reedEngine.Resume()`.
   - No goal point needs these two lines, and the `SetSessionEnd` line beside each does not force them.
   - Evidence: `looparm.go:182-209`, `wire.go:1385-1401`.

Outside my lens: `docs/overview.md:531` still says a seven-day window refuses a session only at its limit, which the fit check makes untrue.

**Tool calls**
- Grep of `webstercli`, `recoverbatch.go` and `loomcli` runner uses: which runners launch agents was one hop beyond the manifest.
- Grep of `ReserveAccount` callers and of the stencils naming `recover-batch`: my context held neither.

I created no throwaway repository.
