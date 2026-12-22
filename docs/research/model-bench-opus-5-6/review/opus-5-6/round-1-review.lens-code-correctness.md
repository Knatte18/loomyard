```yaml
lens: code-correctness
outcome: reported
```

Task: code-correctness lens over the functions, branches and error paths the diff changes.

**List: function or branch, case run, result**

`usagehistory.go`
- `AppendSessionSpan`, absent file: creates the directory, writes one span. Correct.
- `AppendSessionSpan`, 11 spans of one key: sorts newest first, drops the 11th. Correct.
- `AppendSessionSpan`, two concurrent writers: one exclusive lock over read and write. Correct.
- `AppendSessionSpan`, file holds `{`: `UpdateJSON` returns `ErrDecode` before `mutate`, so nothing is ever written again. **Incorrect, F5.**
- `ExpectedSessionTime`, 0, 2, 3 and 4 spans: unknown, unknown, middle, mean of the middle two. Correct.
- `ExpectedSessionTime`, corrupt file: returns an error naming the path. Correct.

`sessionusage.go`
- `recordSessionSpan`, stopped outcome, empty row, zero start, end not after start, absent run record: adds none. Correct.
- `recordSessionSpan`, unreadable run record or failed append: Warn, no failure. Correct.
- `recordSessionSpan`, a resumed session that ends done: records only its tail. **Incorrect, F4.**
- `LaunchEstimator`, empty `RowName`, no row, no run record, read error, unknown key: 0. Correct.

`accountroom.go`
- `waitForAccountRoom`, nil estimate, resume, engine without the capability: expected 0 or an immediate return. Correct.
- `waitForAccountRoom`, refused then admitted, and an error from the ask: sleeps and asks again; error wrapped and returned. No path starts the agent unadmitted. Correct.

`forecast.go`
- `fitRefusal`, pacing off, and a lacking window: skipped. Correct.
- `fitRefusal`, 50 % used, 8/h rate, 8/h burn, 4h: 114 %, refused. Correct.
- `fitRefusal`, reset before the expected end: capped at the reset, as documented. Correct.
- `fitRefusal`, reset passed: used is 0 and the full window length is taken. Correct reading, but see F2.
- `fitRefusal`, no measured rate, 80 % used, 4h: forecast stays 80 %, admits. **Incorrect, F1.**
- `fitRefusal`, 0 % used, 25/h, 4h: 100 % over 95 %, refused on an empty window. **Incorrect, F2.**
- `forecast`, `forecastOver`, `weekSpent`: same results as before. Correct.

`pickorder.go`, `accountreserve.go`, `launchroom.go`
- `fitOrder`, admitting, newly refused, already refused and blocked accounts: the stable sort keeps blocked ones last. Correct.
- `fitOrder`, empty order: returns empty, then `noLogin`. Correct.
- `admitAndReserve`, expected 0: today's forecast alone. Correct.
- `admitAndReserve`, every account refused by the fit: returns the ledger unchanged with a reason. The forecast text beside it contradicts that reason. **Incorrect, F6.**
- `ReserveLaunchRoom`, expected 4h with a pending reservation: admitted before any fit check. **Incorrect, F3.**

`usagegeom.go` and the five wiring sites: path join is pure; each site passes the same location to recorder and estimator. Correct.

**Findings**

**F1. BLOCKING, design. `internal/shuttleengine/claudeengine/forecast.go:245`**
- Summary: an account with no measured rate passes the fit check at rate 0, so a long session is sent to the account whose room is unknown.
- `rateOf` returns `(0, false)` when the account has too little active time in `rate_span` (default 1h). `fitRefusal` discards `rated` and forecasts no burn.
- Case: account 1 at 60 % and 10/h is refused for a 4h session (100 %). Account 2 at 80 % with no rate is admitted at "80 %". At the same 10/h it would forecast 120 % and hit its limit after two hours.
- Before the diff, the horizon forecast picked account 1, so the change makes this case worse.
- `launchroom_test.go`, `AFourHourSessionTakesTheAccountWithRoom`, asserts this outcome.
- Fix direction: do not treat unrated as having room when the time is known. For example, take the session's rate from another candidate that measured it, or rank unrated accounts behind a measured fit.
- Evidence: `forecast.go` `rateOf` final return and `fitRefusal`; `launchroom_test.go:95-143`.

**F2. BLOCKING, design. `internal/shuttleengine/claudeengine/forecast.go:246`**
- Summary: a session that needs more than one whole five-hour target is refused even on an empty window, so waiting for a reset never helps.
- Case: 0 % used, no burn, 25/h, expected 4h gives 100 % over 95 %. After each reset the same sum recurs.
- The wait has no bound. It ends only when the account's samples age out of `rate_span`; the rate then reads 0 and the launch is admitted through F1. On an account other sessions keep rated, it may never end.
- Spans include idle and limit waits, as the change description says, which inflates `expected` and makes this easier to reach.
- Fix direction: admit when no more room can come, such as on a fresh window with no other burn.
- Evidence: `forecast.go` `forecastAccount` (reset passed reads 0 %), `measureRates` (`since`), `fitRefusal`; `accountroom.go` `waitForAccountRoom` loop.

**F3. MEDIUM, design. `internal/shuttleengine/claudeengine/launchroom.go:93`**
- Summary: a run's first launch is never judged by its expected time.
- `holdsPending` admits before `admitAndReserve` sees `expected`, and `ReserveAccount` passes a literal 0 when the reservation is made.
- Case: expected 4h, account at 50 % with one 8/h session running. The reservation is admitted at 66 %, then the launch goes though it forecasts 114 %.
- The goal asks to judge every spawned agent. The change description discloses the gap, but no added entry licenses it.
- Evidence: `launchroom.go` `holdsPending` branch; `accountreserve.go:54`.

**F4. MEDIUM, design. `internal/shedadapters/sessionusage.go:93`**
- Summary: a resumed session that ends done records only the time since its resume, which pulls the median down.
- A resume builds a new `RunState` with `CreatedAt` set to now and the old session id, and `StartedAt` is parsed from `CreatedAt`.
- Case: a session is interrupted after 3h55m, resumed, and finishes in 5 minutes. The history gets a 5m span. Enough of these under one key make a four-hour row look short, and the fit check admits it.
- `SessionEnd` carries no resume mark, so the recorder cannot tell.
- Evidence: `run.go:789`, `wait.go:2062`, `crashresume.go:73-75`.

**F5. MEDIUM, design. `internal/shedrun/usagehistory.go:60`**
- Summary: a history file that does not decode is never replaced, so the hub silently loses its estimates until someone deletes the file.
- Every append aborts with `ErrDecode` and every estimate reads unknown, each with only a Warn that names no way to repair it.
- The file is declared a cache. The engine's own cache helper, `updateCacheRecord`, replaces an undecodable file and says removing it is safe.
- No launch fails, so this is a lasting loss of the feature, not a stop.
- Evidence: `state.go` `UpdateJSON`; `accountstore.go:78-94`.

**F6. MEDIUM, design. `internal/shuttleengine/claudeengine/accountreserve.go:97`**
- Summary: a launch the fit check refuses shows the one-hour forecast, so the overview gives no sign of why it waits.
- `forecastText` uses the horizon forecast. `overviewaccounts.go:50-54` prints that forecast and never prints `wait.Reason`.
- Case: the 114 % refusal shows as `waits on account room on A [1], forecast 5h 66%`, under the 95 % target.
- The change description's claim that the wait shows in the overview with that reason is therefore false.
- Evidence: `accountreserve.go` `forecastText`; `internal/battencli/overviewaccounts.go:49-55`.

**F7. LOW, consistency. `internal/shuttleengine/claudeengine/forecast.go:242`**
- Summary: the claim that a session shorter than the horizon is judged as today does not hold for the seven-day window.
- Case: seven-day at 99.5 %, 4/h, expected 30m gives 101.5 % and is refused. Today's forecast admits it, since the week refuses only once at 100 %.
- The refusal itself fits the goal; the sentence in `_lym/landing/summary.md` is what is wrong.
- Evidence: `fitRefusal` seven-day bound against `refusalUntil`'s `weekSpent` test.

**Tool calls (4)**
1. `run.go` run-record creation and `CreatedAt` uses: context lacked where a session's start time is set.
2. Search for readers of `Waits`: context lacked the overview renderer.
3. `state/keep.go` and `appendSample`: context lacked how unknown keys in a reordered list are kept; no finding came of it.
4. `overviewaccounts.go`, the cache helpers in `accountstore.go`, `crashresume.go`: context lacked the wait line's text, the undecodable-cache convention and the resume spec.

No throwaway repository was created, and I ran no tests.
