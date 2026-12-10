---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/forecast.go#fitRefusal
    summary: A session whose own rate over min(expected, the window's length) passes the bound never fits even an empty window, so its launch waits forever on every account
    fix: "In fitRefusal, inside the loop over f.windows and after rate is taken, skip a window the session alone could never fit: compute own := rate * min(expected, statusLineWindowLengths[window.window]).Hours() and `continue` when own > bound, so that window judges the launch by the horizon forecast alone, as for an unknown time. statusLineWindowLengths is the package-level map forecastAccount already reads. Add a row to TestAccountForecast_FitRefusal in forecast_test.go: samples rating buildOpus at 24 points an hour in the five_hour window, a usage record of 0% with the reset 5h away, expected 5h, no active launch, wantRefusal empty. State the exception in fitRefusal's doc comment, in the claudeengine package doc paragraph on the expected time, and in the new paragraph of docs/reference/claude-accounts.md."
  - id: F2
    severity: MEDIUM
    class: scope
    origin: lens:code-scope
    location: internal/shuttleengine/claudeengine/launchroom.go#ReserveLaunchRoom
    summary: A run's first launch takes the run-start reservation at once without the fit check, though the Idea asks to judge every spawned agent
    fix: "In ReserveLaunchRoom's updateCacheRecord closure, take the holdsPending shortcut only when expected == 0. With a known time, fall through to admitAndReserve: ledger.withoutPending(hub, name) already leaves the worktree's own pending reservation out of the forecast, a refusal returns the ledger unchanged with the reservation kept, and an admission replaces it with the new one. Add a row to the subtest AReservationNoLaunchTookIsTheLaunchsRoom in launchroom_test.go asking with a known time on an account without room, expecting a refusal. Update the doc comment of ReserveLaunchRoom, the claudeengine package doc sentence on a worktree holding an untaken reservation, docs/reference/claude-accounts.md's sentence that the first launch of a run dobby started does not wait, and the Design decisions bullet in _lym/landing/summary.md that says the first launch is unjudged."
  - id: F3
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/shedrun/usagehistory.go#AppendSessionSpan
    summary: A session history that does not decode is never repaired, so every later span is lost and every estimate stays unknown on that hub
    fix: "In AppendSessionSpan, when state.UpdateJSON's error satisfies errors.Is(err, state.ErrDecode), remove the file at path with os.Remove and run the UpdateJSON once more, so the append starts a fresh history; return the error of that second call. Unverified: whether state.WriteJSON would overwrite an undecodable file, which is why the fix removes it first. Add a row to TestExpectedSessionTime that writes `{` to the path, appends three spans of key and expects their median."
  - id: F4
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: docs/reference/claude-accounts.md:138
    summary: The Admission section still says the seven-day forecast refuses no session, while the new paragraph refuses a launch with a known time whose seven-day forecast passes its limit
    fix: "Qualify the sentence at docs/reference/claude-accounts.md:138 to the horizon forecast, adding that a launch whose expected session time is known is also held to the seven-day limit, as the paragraph on expected session time describes."
  - id: F5
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/shuttleengine/claudeengine/doc.go:140
    summary: The package doc says the seven-day forecast refuses no session, contradicting the new lines on the expected session time
    fix: "Change the sentence at internal/shuttleengine/claudeengine/doc.go:140 to say the seven-day horizon forecast refuses no session, and that a launch with a known expected time is held to the seven-day limit to its end."
  - id: F6
    severity: NIT
    class: consistency
    origin: lens:code-affected-set
    location: internal/lymdirs/doc.go:23
    summary: The package doc lists UsageDirName only among the directories under a worktree's tracked _lym, though it now also sits under the hub's .lym
    fix: "In internal/lymdirs/doc.go, after the sentence naming UsageDirName among the exceptions under a worktree's tracked LymDirName, add that UsageDirName also names the directory under the hub's never-tracked .lym that holds the session history."
  - id: F7
    severity: NIT
    class: consistency
    origin: lens:code-tests
    location: internal/shuttleengine/claudeengine/forecast_test.go#TestAccountForecast_FitRefusal
    summary: The row ASessionOfOneHourFitsAtFiftyEight pins nothing the row ASessionOfFourHoursForecastsEightyTwoAndFits does not
    fix: "Delete the row ASessionOfOneHourFitsAtFiftyEight from TestAccountForecast_FitRefusal; the four-hour row holds the same usage, rate and active count and is the stricter case of the same rule."
---

### [BLOCKING] A session that no window could ever hold waits forever

**Location:** `internal/shuttleengine/claudeengine/forecast.go#fitRefusal`

**Issue:** `forecastAccount` treats a window past its reset, or one never read, as 0 % used with its whole length left.
`fitRefusal` forecasts to `min(expected, window.resetsIn)`, so on an empty five-hour window it refuses whenever `(burn + rate) × min(expected, 5h)` passes the target.
A session rated at 20 points an hour with an expected time of five hours or more forecasts 100 % on an empty, idle account against the 95 % target.
Every account refuses it, every later window is again fresh with five hours left, and `waitForAccountRoom` loops with no exit but an admission or an error.
The row's launch therefore never starts, and the run stalls with no way forward but the operator's intervention.
The horizon forecast never causes this, being capped at `claude.pacing.horizon`.
The Idea's wait assumes room comes; for such a session it never does.

### [MEDIUM] A run's first launch is not judged by its expected time

**Location:** `internal/shuttleengine/claudeengine/launchroom.go#ReserveLaunchRoom`

**Issue:** The run-start reservation from `ReserveAccount` passes `0` to `admitAndReserve`.
The first launch then finds that untaken reservation through `holdsPending` and is admitted before any judgment, so its expected time is never weighed.
The Idea asks to "Judge every spawned agent", and no `Added after Discussion` entry exempts the first one.
The change description names this as kept behaviour, which is the writer's claim and no license.

### [LOW] An undecodable session history is never repaired

**Location:** `internal/shedrun/usagehistory.go#AppendSessionSpan`

**Issue:** `state.UpdateJSON` aborts before its mutate on a decode failure, so once the history is corrupt every session end logs a Warn and adds nothing.
`ExpectedSessionTime` errors on every read, which `LaunchEstimator` turns into unknown.
The feature stays off on that hub until someone deletes the file by hand, though the file is a cache a fresh machine starts without.

### [LOW] The reference doc still says the seven-day forecast refuses no session

**Location:** `docs/reference/claude-accounts.md:138`

**Issue:** The Admission section states without qualification that the seven-day forecast refuses no session.
The new paragraph on expected session time holds the seven-day window to its limit for a launch with a known time, so the two passages contradict each other.

### [LOW] The claudeengine package doc still says the seven-day forecast refuses no session

**Location:** `internal/shuttleengine/claudeengine/doc.go:140`

**Issue:** The package doc's admission paragraph says the seven-day forecast refuses no session, while the lines the diff adds have it refuse a launch whose forecast to the session's end passes the seven-day limit.

### [NIT] The lymdirs package doc places UsageDirName only under `_lym`

**Location:** `internal/lymdirs/doc.go:23`

**Issue:** The package doc names `UsageDirName` among the directories that sit under a worktree's tracked `_lym`.
The diff also uses it under the hub's `.lym` and updates only the constant's own comment.

### [NIT] A fit-refusal test row duplicates another

**Location:** `internal/shuttleengine/claudeengine/forecast_test.go#TestAccountForecast_FitRefusal`

**Issue:** The one-hour row and the four-hour row share the usage, rate and active count, and both fit.
The four-hour row is the stricter case, so the one-hour row pins nothing further.

## Rejected

- code-affected-set finding 3, the horizon forecast shown beside a fit refusal: the wait's forecast field is documented as the horizon forecast, and the reason line names the session-end figure, so the overview states both facts accurately.
