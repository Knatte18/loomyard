---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: scope
    origin: lens:code-scope
    location: internal/shuttleengine/claudeengine/accountreserve.go:54
    summary: The run's first launch is never judged by its expected session time, so the entry's judge-every-spawned-agent point is built for every launch but the first
    fix: "Thread an expected session time into the run-start reservation. Give ReserveAccount an expected time.Duration parameter and pass it to admitAndReserve in place of the literal 0 at accountreserve.go:54. Its caller, the run-start admission that firstSessionKindAndModel in internal/battencli/accountpick.go feeds, computes it from shedrun.ExpectedSessionTime over hubgeom.UsageHistoryPath with the run's recipe, profile, first row and that row's role. Unverified: whether the run record (run.json) and the first row's role are readable at that point, since LaunchEstimator reads the row from the run status, which may not name the first row yet. If they are not, build the SessionKey from the recipe's first row directly rather than through LaunchEstimator. Then extend the docs/reference/claude-accounts.md paragraph, which today says the first launch takes dobby's reservation and does not wait, to say that reservation is judged by the expected time too."
  - id: F2
    severity: MEDIUM
    class: decision
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/forecast.go:246
    summary: An account with no measured rate passes the fit check whatever its use, because fitRefusal drops rateOf's rated flag and counts the session at 0 points an hour
    fix: "Choose one. (a) Accept it: an unrated account is already held only by the fallback cap, so state in fitRefusal's doc comment and in docs/reference/claude-accounts.md that a session with no measured rate is judged by the forecast alone. (b) Close it: in fitRefusal, take the rated flag from window.rates.rateOf(session, pacing.minimumActiveTime). When it is false and window.used is above zero, refuse with a reason naming the unmeasured rate, so a session with a known long time does not start on an account whose burn is unknown. Then change the launchroom_test.go subtest ASessionExpectedToOutrunTheFirstAccountsWindowIsReservedOnOneWithRoom, which relies on account 2 having no rate, to seed account 2 with samples of a low rate. Unverified: that the test still fails once fitOrder is broken after that change."
  - id: F3
    severity: MEDIUM
    class: scope
    origin: handler
    location: internal/shuttleengine/claudeengine/launchroom_test.go:309
    summary: No test reaches the critical path where the fit check refuses every account and ReserveLaunchRoom answers a refusal and records the launch's wait, so a break that starts an agent without room goes uncaught
    fix: "Add a row to the tests table of the subtest ASessionExpectedToOutrunTheFirstAccountsWindowIsReservedOnOneWithRoom, such as NoAccountWithRoomRefusesAndKeepsTheWait. Seed both accounts so that each admits by the one-hour forecast but neither has room over a four-hour session: account 2 needs samples of its own giving it a rate, because an unrated account passes the fit check (see F2). Ask with expected 4*time.Hour. Assert that the answer is not Admitted, that its Reason is the exact fit-refusal text worked out by hand from the seeded figures, that the ledger holds no reservation, and that waits(t, engine, forecastNow) lists the worktree's wait. The row loop then branches on a wantAdmitted field. Unverified: which accounts reservingEngine(t, \"\", \"t\") makes candidates, which is not read here."
  - id: F4
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: docs/reference/claude-accounts.md:136
    summary: The Admission section and the engine doc still say, unqualified, that the target bounds the forecast over the horizon only and that the seven-day forecast refuses no session, which the new fit check contradicts for a launch whose time is known
    fix: "In docs/reference/claude-accounts.md, end the sentence at line 136 with: for a launch whose expected time is unknown. End the one at line 138 the same way, or point both at the paragraph the diff adds below. Qualify the line in internal/shuttleengine/claudeengine/doc.go that reads 'The seven-day forecast refuses no session, but with pacing on a seven-day window already at its limit does.' the same way."
  - id: F5
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/shedrun/usagehistory.go:80
    summary: A session history that does not decode is never recovered, because UpdateJSON aborts on a decode error, so every later append fails and the estimate stays unknown until the file is removed by hand
    fix: "In AppendSessionSpan, when the error from state.UpdateJSON satisfies errors.Is(err, state.ErrDecode), log it at Warn and replace the file with a history holding only span through state.WriteJSON(path, path+usageHistoryLockSuffix, usageHistory{Sessions: []SessionSpan{span}}). The history is a cache, so a corrupt one restarts empty. Add a row to TestExpectedSessionTime that writes { to the path, then appends three spans and expects their median."
  - id: F6
    severity: LOW
    class: consistency
    origin: handler
    location: internal/shedrun/usagehistory_test.go:144
    summary: New top-level tests are not named in the change description, TestAccountForecast_FitRefusal is a new top-level test where TestAccountForecast_Refusal covers the forecast's refusals, and TestLaunchEstimator repeats the median and too-few cases TestExpectedSessionTime holds
    fix: "Name TestExpectedSessionTime, TestLaunchEstimator and TestAccountForecast_FitRefusal, with the area each covers, in _lym/landing/summary.md. In internal/shedadapters/sessionusage_test.go, drop from TestLaunchEstimator the assertion that the estimate after three done sessions is their 20-minute median. Keep the assertions that pin what only the adapter does: a stopped session adds no span, the key comes from the run record and status, another role and a spec with no row read unknown, and one known-estimate check. TestExpectedSessionTime already holds the median and too-few rows."
  - id: F7
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/accountreserve.go:97
    summary: A launch waiting on a fit refusal shows the one-hour horizon forecast, such as 66%, beside a reason saying 114%, so the overview's wait line shows an admitting figure next to the refusal
    fix: "When fitOrder refused the chosen candidate, set the outcome's Forecast from that candidate's fit forecast. One way is a helper beside forecastText that renders each window's forecastOver(rate, min(expected, window.resetsIn)). Pass expected to admitAndReserve's forecast rendering when it is above zero, and keep forecastText for expected 0."
  - id: F8
    severity: NIT
    class: consistency
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/forecast.go:248
    summary: The fit refusal's reason always says the forecast runs to the end of the session's expected time, though it runs to the window's reset when that comes first
    fix: "In fitRefusal, when window.resetsIn is less than expected, render the reason as '<window> forecasts <n>% by its reset in <FormatMinutes(window.resetsIn)>, over the <bound name> of <bound>%', and keep the present text otherwise."
---

### [MEDIUM] The run's first launch is not judged by its expected time

**Location:** `internal/shuttleengine/claudeengine/accountreserve.go:54`

**Issue:** `ReserveAccount` calls `admitAndReserve` with `expected` set to the literal `0`.
`ReserveLaunchRoom` then admits the run's first launch at once on `holdsPending` (`launchroom.go:93-96`), so that launch is never judged by the fit check.
The board entry asks to judge every spawned agent.
The change description states the gap as a design decision, but no ruling or `Added after Discussion` entry accepts it.
The run's first row is often its longest writer session, which is the case the entry describes.

### [MEDIUM] An unrated account passes the fit check vacuously

**Location:** `internal/shuttleengine/claudeengine/forecast.go:246`

**Issue:** `rateOf` returns `0, false` when no key and not the whole account reaches the minimum active time (`forecast.go:124-127`).
`fitRefusal` ignores the flag, and the account's burn is 0 for the same reason.
So an account at 94 % with no samples has room for a session expected to run four hours.
The new launch-room subtest relies on exactly this: account 2, at 80 % with no rate, is the one with room.
Whether an unmeasured rate should admit a session with a known long time is a choice the code leaves open.

### [MEDIUM] No test reaches the refusal and the wait the fit check causes

**Location:** `internal/shuttleengine/claudeengine/launchroom_test.go:309`

**Issue:** The entry's core guarantee is that no agent starts work it cannot finish: when no account has room, the launch waits.
The new subtest checks only admitted answers.
`TestAccountForecast_FitRefusal` checks `fitRefusal` in isolation.
`TestRunner_Start_WaitsForAccountRoom` uses a scripted fake engine.
None of them would catch a break in `fitOrder` or `admitAndReserve` that admits a fit-refused account, for example a sort that leaves a fit-refused candidate first with an empty refusal.

### [LOW] Older admission statements contradict the new fit check

**Location:** `docs/reference/claude-accounts.md:136`

**Issue:** The doc says the target "bounds the forecast over the horizon only", and both it and `claudeengine/doc.go` say "The seven-day forecast refuses no session".
With a known expected time, the diff's `fitRefusal` does refuse on the seven-day forecast, and bounds the five-hour forecast to the session's end.
The paragraph the diff adds lower in the same file says so.

### [LOW] A corrupt session history never heals

**Location:** `internal/shedrun/usagehistory.go:80`

**Issue:** `state.UpdateJSON` returns before `mutate` when the file does not decode (`internal/state/state.go:168-171`).
So every later `AppendSessionSpan` fails, and every `LaunchEstimator` call warns and reads unknown, for good.
The history is a cache that a fresh machine starts without, so a corrupt one can restart empty.

### [LOW] Test economy of the new tests

**Location:** `internal/shedrun/usagehistory_test.go:144`

**Issue:** The test-economy rule requires the change description to name each new top-level test and its area.
`_lym/landing/summary.md` names none of `TestExpectedSessionTime`, `TestLaunchEstimator` and `TestAccountForecast_FitRefusal`.
`TestLaunchEstimator`'s check of the three-span median repeats `TestExpectedSessionTime`'s `ThreeSpansGiveTheirMedian` row.
`TestAccountForecast_FitRefusal` is a new top-level test where `TestAccountForecast_Refusal` already covers the forecast's refusals.
It is admitted only if the description names why it is separate, since its signature differs.

### [LOW] The forecast shown for a fit-refused wait admits the launch

**Location:** `internal/shuttleengine/claudeengine/accountreserve.go:97`

**Issue:** `forecastText` renders `window.forecast(rate)`, the horizon forecast.
So a launch waiting on a fit refusal reads, for example, `5h 66%` with the reason `five_hour forecasts 114% …`.
The overview line `waits on account room on <account>` shows both side by side.

### [NIT] The fit refusal's reason misstates the forecast's reach when the reset comes first

**Location:** `internal/shuttleengine/claudeengine/forecast.go:248`

**Issue:** The forecast is taken to `min(expected, window.resetsIn)`, but the reason always says "by the end of the session's expected <expected>".

## Rejected

- Literal `100`s in `pickorder.go`'s `weeklySpendScore` and `roomScore` (lens:code-affected-set): rejected. The diff does not touch those lines, and they are the percentage scale of a headroom rather than a new name or path the diff writes.
- The session history missing from PATTERN-sole-parsers' list (lens:code-affected-set): rejected. That list holds formats with contested readers. Other `internal/state` caches under `.lym`, such as the pause record, are not on it. The history has one reader and one writer in one package.
- The estimate drawing on a new history rather than the existing usage records (lens:code-scope): rejected. The spans are written by the same session-end hook from the same `SessionEnd` data that the usage record stores. The entry names that data, not a store. Reading archived per-run records at each launch is no requirement of the entry.
- The launch key taking the row from the run status and not from `spec.RowName` (lens:code-correctness): rejected. The recorder and the estimator key the same way, and the change description states it. No launch was shown whose spec names another row than the status at launch time.
- The `path + ".lock"` lock beside the history: not a finding. The tracked-file lock rule governs tracked files, and `.lym` caches such as `pauserecord` lock the same way.
- No `Root-Cause:` trailer on the commit: not raised. The entry asks for a change to the admission design, not a fix of a defect in existing code.
- `go vet` over `internal/shedrun`, `internal/shedadapters`, `internal/hubgeom`, `internal/shuttleengine` and `internal/shuttleengine/claudeengine` passes. The doc's worked example is right: 50 + 16 × 1 = 66 and 50 + 16 × 4 = 114. So are the test rows' figures. The merge-danger call, `two-way` with blast radius `shuttle`, holds: the diff adds a new cache and changes no record another binary reads.
