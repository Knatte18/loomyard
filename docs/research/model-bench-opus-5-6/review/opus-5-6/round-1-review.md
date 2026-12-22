---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/forecast.go#fitRefusal
    summary: "fitRefusal discards rateOf's rated result, so an account with no rate measured in the last claude.pacing.rate_span forecasts zero burn and has room for a session of any length; the launch is then sent to the account whose room is unknown."
    fix: "Make the fit check use a real rate or say it has none. In forecastAccount, keep a second windowRates per window measured over the whole kept sample log (since now minus ledgerPruneAge, a constant of the package that pacing.go already reads). In fitRefusal take the session's rate from the rate-span rates, else from those kept-log rates; when both are unrated, take the highest rate any other candidate's forecast gives the session in that window, which fitOrder can pass in since it holds every forecast. Rate the account's active launches and open reservations the same way for this forecast, so their burn is not zero either. Only when no candidate gives a rate does the launch stay on today's forecast. Leave refusal, forecastText and the pick factors on the rate-span rates. Apply F3 in the same change, since longer-lived rates make its wait longer. In TestClaude_ReserveLaunchRoom, change the subtest ASessionExpectedToOutrunTheFirstAccountsWindowIsReservedOnOneWithRoom, which asserts the wrong outcome: give account 2 samples at 10 points an hour and a five-hour reset one hour away at 80% used, so it forecasts 90% and truly has room, and account 1 stays first by the horizon forecast. Unverified: that the changed subtest still fails once fitOrder is broken."
  - id: F2
    severity: BLOCKING
    class: scope
    origin: lens:code-scope
    location: internal/shuttleengine/claudeengine/launchroom.go#ReserveLaunchRoom
    summary: "The first agent of every run dobby starts is never judged by its expected time: ReserveAccount passes expected 0, and ReserveLaunchRoom admits on that open reservation before it looks at expected, though the entry says to judge every spawned agent."
    fix: "In ReserveLaunchRoom, take the holdsPending early admission only when expected is 0. With a known time fall through to admitAndReserve, which already judges over ledger.withoutPending(hub, name), so the worktree's own reservation does not count against it and is replaced on admission; on a refusal the ledger is returned as it was, with the wait added. Leave ReserveAccount as it is, since the run record the estimate reads is in the task's worktree. Add a subtest to TestClaude_ReserveLaunchRoom beside AReservationNoLaunchTookIsTheLaunchsRoom: a pending reservation, a rated account without room for a four-hour session, and the launch refused. Update the texts that say the first launch does not wait or is admitted at once: the ReserveLaunchRoom doc comment, the ReserveLaunchRoom lines of claudeengine/doc.go, the sentence on dobby's reservation in docs/reference/claude-accounts.md, and the first-launch bullet of _lym/landing/summary.md."
  - id: F4
    severity: BLOCKING
    class: consistency
    origin: lens:code-affected-set
    location: pattern/PATTERN-sole-parsers.md:7
    summary: "The diff adds an on-disk format, the hub's session history, but does not add it to the list that says a format another task adds joins it with its sole parser."
    fix: "In pattern/PATTERN-sole-parsers.md, under Formats and their sole parsers, add the bullet: - The hub's session history: `internal/shedrun`, through `ExpectedSessionTime`, with `AppendSessionSpan` its one writer."
  - id: F3
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/forecast.go#fitRefusal
    summary: "A session whose expected time times its rate passes the five-hour target is refused even on an idle account with a fresh window, where waiting can never bring more room; it waits until the account's samples age out of the rate span and is then admitted at rate zero."
    fix: "In fitRefusal, skip a window that can offer no more room than it does now: its used is 0, its burn is 0 and its resetsIn equals statusLineWindowLengths[window.window], the values forecastAccount gives a window with no live reading. State the exception in the fitRefusal doc comment, in the ReserveLaunchRoom lines of claudeengine/doc.go and in the expected-time paragraph of docs/reference/claude-accounts.md. Add one row to the fit table in forecast_test.go: a five-hour reading whose reset has passed, 25 points an hour or more, expected 5h, no active launch, no refusal."
  - id: F5
    severity: MEDIUM
    class: scope
    origin: handler
    location: internal/shuttleengine/claudeengine/launchroom_test.go#TestClaude_ReserveLaunchRoom
    summary: "No test covers the behaviour the entry exists for: with a known time and no account that has room, ReserveLaunchRoom must refuse, reserve nothing and keep the wait. The only expected-time subtest always ends admitted."
    fix: "Extend TestClaude_ReserveLaunchRoom with one subtest: both accounts admit by the horizon forecast and both are rated so that a four-hour session passes the target. Assert that ReserveLaunchRoom(spec, 4h) is not admitted, that its Reason is the literal by-the-end-of-the-session text, that the ledger holds no reservation, and that it holds one launch wait. The existing askExpecting, seedUsage, appendSample and readLedger helpers cover the setup."
  - id: F6
    severity: MEDIUM
    class: scope
    origin: lens:code-scope
    location: internal/webstercli/wiring.go:200
    summary: "The runner behind webster's own verbs sets no launch estimate and no session-end hook, so the recovery sessions `lym webster recover-batch` starts, and the fixers of fix-plan and fix-verify, are never judged by their expected time and build no history."
    fix: "In internal/webstercli/wiring.go, after runner.SetPause, set runner.SetSessionEnd(shedadapters.UsageRecorder(loc, hubgeom.UsageHistoryPath(loc), shuttleengines.RecordReaders(fabricengine.ConfigDirs(loc)))) and runner.SetLaunchEstimate(shedadapters.LaunchEstimator(loc, hubgeom.UsageHistoryPath(loc))), as internal/loomcli/wiring.go does. shedadapters imports websterengine and not webstercli, so the import makes no cycle. Unverified: whether this wiring path also serves a standalone repository, where loc has no hub and both calls must be skipped; and which process reports the end of a recovery session. If another process's runner already records it, set only the launch estimate."
  - id: F7
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/shedadapters/sessionusage.go#recordSessionSpan
    summary: "A resumed session that ends done records only the time since its resume, because the resume writes a new run record with a new CreatedAt; such short spans pull the median down and let a long session through."
    fix: "Add a Resumed bool to shuttleengine.SessionEnd and a `resumed,omitempty` field to RunState in internal/shuttleengine/rundir.go. Set the RunState field from spec.ResumeSessionID != \"\" where launch builds the record in run.go, and copy it from the run's state into both SessionEnd literals, in wait.go and stop.go; the state is the source because an attached run's spec is rebuilt. In recordSessionSpan return early when end.Resumed is true, and say so in its doc comment. Add one resumed session to the flow of TestLaunchEstimator that must not change the estimate. Unverified: whether an account relaunch inside one run rewrites CreatedAt."
  - id: F8
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/shedrun/usagehistory.go#AppendSessionSpan
    summary: "A history file that does not decode is never replaced: every append aborts with ErrDecode and every estimate reads unknown, so the hub loses the feature until someone deletes the file, though the file is declared a cache."
    fix: "In AppendSessionSpan, when the UpdateJSON error satisfies errors.Is(err, state.ErrDecode), write a new history holding only span with state.WriteJSON under the same lock path, as updateCacheRecord in claudeengine/accountstore.go does for its caches, and state it in the doc comment. Keep ExpectedSessionTime's decode error. Extend the subtest AHistoryThatDoesNotDecodeIsNamed: after the error, one AppendSessionSpan succeeds and ExpectedSessionTime returns no error."
  - id: F9
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/battencli/overviewaccounts.go:49
    summary: "A launch the fit check refuses shows in the overview with only its horizon forecast, such as 5h 66%, under the target, and never with its reason; the change description says the wait shows there with that reason."
    fix: "In the loop over overview.Waits in internal/battencli/overviewaccounts.go, append wait.Reason to the line when it is not empty, after the waiting time, and update the line's description in docs/reference/claude-accounts.md, which names only the forecast and the time. Update any existing test in internal/battencli that asserts the wait line; I did not look for one. Unverified: whether `lym beam status` draws the line through the same function."
  - id: F10
    severity: MEDIUM
    class: consistency
    origin: lens:code-affected-set
    location: docs/reference/claude-accounts.md:136
    summary: "Four texts still state the old admission rule as the whole rule: that the five-hour target bounds the forecast over the horizon only, and that a seven-day window refuses a session only at its limit. A launch with a known time is now refused on both."
    fix: "Qualify each text with the known-time rule: the Admission section of docs/reference/claude-accounts.md (the sentences on the target and on the seven-day forecast), the accounts bullet of docs/overview.md (the sentence that a seven-day window refuses one only at its limit), the five_hour_target comment in internal/shuttleengine/claudeengine/template.yaml, and the FiveHourTarget doc comment in internal/shuttleengine/claudeengine/pacing.go. Say that a launch whose session time is known is also held to the target, and the seven-day window to its limit, up to the session's expected end. Unverified: whether a test or a stored hash pins the template's comment text."
  - id: F11
    severity: LOW
    class: consistency
    origin: handler
    location: internal/shuttleengine/claudeengine/forecast_test.go#TestAccountForecast_FitRefusal
    summary: "The diff adds test functions and rows that existing tests could hold: TestAccountForecast_FitRefusal repeats the fixtures and loop of TestAccountForecast_Refusal, and TestExpectedSessionTime and TestLaunchEstimator both pin the minimum of three, the median and the role key. The change description names none of the new test functions."
    fix: "Fold the rows of TestAccountForecast_FitRefusal into the table of TestAccountForecast_Refusal, with an expected field and a wantFitRefusal field compared exactly when expected is set, and delete the new function. In TestExpectedSessionTime drop the rows TwoSpansAreTooFew and ThreeSpansGiveTheirMedian, which TestLaunchEstimator covers through the public hook, and keep the even count, the other profile, the ten-newest and the decode cases. Name TestLaunchEstimator and TestExpectedSessionTime, with the area each covers, in _lym/landing/summary.md. Unverified: that the folded rows still fail once fitRefusal is broken."
  - id: F12
    severity: LOW
    class: consistency
    origin: lens:code-correctness
    location: _lym/landing/summary.md:42
    summary: "The change description says a session shorter than the horizon is judged as today, which is false for the seven-day window: at 99.5% used, 4 points an hour and 30 minutes expected, the fit check refuses at 101.5% where today's forecast admits."
    fix: "In the Design decisions bullet on the fit check, replace the sentence that a session shorter than the horizon is judged as today with: In the five-hour window a session shorter than the horizon is judged as today; the seven-day window may also refuse it when its forecast passes the limit. Keep the statement that the change never admits a launch today's forecast refuses."
  - id: F13
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/lymdirs/doc.go:23
    summary: "The package doc lists UsageDirName among the constants that sit under a worktree's tracked directory, while the diff also places it under the hub's never-tracked .lym."
    fix: "In internal/lymdirs/doc.go, after the sentence on the exceptions, add: UsageDirName also sits under the hub's never-tracked directory, where it holds the hub's session history."
  - id: F14
    severity: NIT
    class: scope
    origin: lens:code-scope
    location: internal/loomcli/looparm.go:208
    summary: "The launch estimate is set on two runners that launch nothing: the step-stop runner here and the strand-stopping runner at internal/battencli/wire.go:1392."
    fix: "Delete the runner.SetLaunchEstimate line in stepStopRunner in internal/loomcli/looparm.go and the one in internal/battencli/wire.go beside stopDeadArbiterStrands, and change the sentence in _lym/landing/summary.md that every runner that records session usage also sets the estimate to say every such runner that launches sessions."
---

The build passes on the eight changed packages I named, and `go vet` passes on `shuttleengine`, `claudeengine`, `shedrun`, `shedadapters` and `hubgeom`.
I ran no test, as the focus directive asks.
Every finding below comes from reading the code.

Answers to the focus questions that raised no finding:

- The five-hour target and the seven-day limit are applied to the earlier of the session's expected end and the window's reset.
- A key with fewer than three spans gives an unknown time, and admission is then today's forecast alone.
- Once a launch is refused, `waitForAccountRoom` has no path that starts the agent.
- `fitOrder` keeps blocked accounts last, and the pick record carries the fit refusal.
- A span is recorded only for a session that ended done, keyed by recipe, profile, row and role, and the median is taken over the ten newest.
- A missing history reads as empty, a concurrent write is serialized by one lock, and no history failure fails a launch.
- Every changed caller passes the same location to the recorder and the estimator.
- The commit message states neither bound; the change description does.

### [BLOCKING] An account with no measured rate has room for any session

**Location:** `internal/shuttleengine/claudeengine/forecast.go`, `fitRefusal`

**Issue:** `rateOf` returns `(0, false)` when an account has too little active time in `claude.pacing.rate_span`, one hour by default.
`fitRefusal` drops the second result and forecasts no burn.
At 94 % used and no recent samples, a four-hour session forecasts 94 % and is admitted.
An account idle for an hour is a normal state, so a waiting launch is also let through once the samples age out.
`fitOrder` then prefers the unmeasured account over a measured one that lacks room.
The subtest `AFourHourSessionTakesTheAccountWithRoom` asserts this: account 2, at 80 % "with no rate", takes a four-hour session.
Before the diff that launch went to account 1.
Reported by both the correctness and the scope lens.

### [BLOCKING] A run's first agent is never judged by its expected time

**Location:** `internal/shuttleengine/claudeengine/launchroom.go`, `ReserveLaunchRoom`

**Issue:** The entry says "Judge every spawned agent, not each task".
Dobby's reservation is made with `expected` 0 at `accountreserve.go:54`, and the launch is admitted on it at once.
The first session of a run, such as `Darn-Write`, can therefore still start late in a window and meet the limit.
The change description states the gap, but no added entry licenses it.
Reported by both the correctness and the scope lens.

### [BLOCKING] The session history is missing from the sole-parser list

**Location:** `pattern/PATTERN-sole-parsers.md`, "Formats and their sole parsers"

**Issue:** The entry's background says "A format another task adds joins this list with its sole parser."
The diff adds `session-history.json`, with one writer and one reader in `internal/shedrun`, and does not list it.
The effect is small; the severity follows the rule that every violation of a listed constraint blocks.

### [MEDIUM] A session too large for one window waits on an idle account

**Location:** `internal/shuttleengine/claudeengine/forecast.go`, `fitRefusal`

**Issue:** On a fresh window at 0 % with no other burn, 25 points an hour over four hours forecasts 100 %, over the 95 % target.
No later window offers more room, so the wait gains nothing.
Today it ends when the samples leave the rate span and the first finding's zero rate admits the launch.
I lowered the lens's BLOCKING for that reason: the wait on an idle account is bounded at about the rate span.
Once the first finding is fixed that bound is gone, so the two are fixed together.

### [MEDIUM] The refusal when no account has room is untested

**Location:** `internal/shuttleengine/claudeengine/launchroom_test.go`, `TestClaude_ReserveLaunchRoom`

**Issue:** `TestAccountForecast_FitRefusal` pins the refusal text of one account, and the runner test pins the wait on a scripted refusal.
Nothing pins that `ReserveLaunchRoom` refuses, and reserves nothing, when the fit check refuses every account.
A break there starts the agent the entry says must not start, and no test would fail.

### [MEDIUM] Agents started by webster's verbs are not judged

**Location:** `internal/webstercli/wiring.go:200`

**Issue:** The recovery session is started with a `RowName` through the runner built here, which has neither hook.
The plan and verify fixers go through the same `starter` field.
These agents stay on the one-hour forecast, though the entry covers every spawned agent.

### [MEDIUM] A resumed session records only its tail

**Location:** `internal/shedadapters/sessionusage.go`, `recordSessionSpan`

**Issue:** `StartedAt` comes from the run record's `CreatedAt`, and a resume creates a new record with the current time.
A session interrupted after 3h55m that finishes five minutes after its resume adds a five-minute span.
`SessionEnd` carries nothing that lets the recorder tell.

### [MEDIUM] A corrupt history file disables the estimate for good

**Location:** `internal/shedrun/usagehistory.go`, `AppendSessionSpan`

**Issue:** `state.UpdateJSON` aborts before `mutate` on a decode failure, so no later session repairs the file.
No launch fails, but every launch falls back to the one-hour forecast with only a Warn.
The Claude engine's own cache helper replaces such a file.

### [MEDIUM] The overview does not show why a launch waits

**Location:** `internal/battencli/overviewaccounts.go:49`

**Issue:** The wait line prints `wait.Forecast`, which is the forecast at the horizon, and never `wait.Reason`.
A launch refused at 114 % shows "forecast 5h 66%", which looks like an account with room.
The change description's claim that the wait shows with that reason is not borne out.

### [MEDIUM] Four texts still state the old admission rule

**Location:** `docs/reference/claude-accounts.md:136`

**Issue:** The Admission section says the target "bounds the forecast over the horizon only" and "The seven-day forecast refuses no session".
`docs/overview.md`, the `five_hour_target` comment in the template and the `FiveHourTarget` doc comment say the same.
An operator tuning the key reads the template's comment.

### [LOW] New tests that existing ones could hold

**Location:** `internal/shuttleengine/claudeengine/forecast_test.go`, `TestAccountForecast_FitRefusal`

**Issue:** The test-economy rule asks for a row before a new top-level test, and for the change description to name a new one.
`TestAccountForecast_Refusal` already covers the admission of one more session with the same samples and ledger loop.
Two rows of `TestExpectedSessionTime` repeat what `TestLaunchEstimator` pins through the hook.

### [LOW] A claim about short sessions is false for the seven-day window

**Location:** `_lym/landing/summary.md`, "Design decisions"

**Issue:** Today a seven-day window refuses only once it is at 100 %.
The fit check refuses it on a forecast over 100 %, however short the session.
The refusal fits the entry; the sentence does not fit the code.

### [LOW] The lymdirs package doc places the usage directory in one place only

**Location:** `internal/lymdirs/doc.go:23`

**Issue:** The constant's own comment was updated, and the package doc that says where it sits was not.

### [NIT] The estimate is set on runners that launch nothing

**Location:** `internal/loomcli/looparm.go:208`

**Issue:** `stepStopRunner` returns the runner a step stop goes through, and the runner in `battencli/wire.go` is used only to stop dead arbiter strands.
Neither starts a session, so neither line has an effect.

## Rejected

- Scope lens, finding 4, that the estimate reads a new history and not the existing usage records: the history is written at the same session end from the same fields, so it is a record of earlier runs; the cost is three sessions per key on the fallback, which the entry itself allows for too few runs.
- A median lets half the sessions outrun their estimate: the entry asks for an estimate and names no quantile, so this is a tuning choice and no defect.
- A session that runs past a five-hour reset is not forecast into the next window: the entry asks for room in the account's window before its limit, and the diff documents the cap at the reset.
