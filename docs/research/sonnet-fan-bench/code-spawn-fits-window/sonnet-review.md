---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: scope
    origin: lens:code-scope
    location: internal/shuttleengine/claudeengine/launchroom.go:93
    summary: The first launch of every run takes the reservation made at run start and is never judged by its expected session time, though the entry asks to judge every spawned agent.
    fix: "In ReserveLaunchRoom, take the open untaken reservation at once only while the expected time is unknown: change the condition `if ledger.holdsPending(hub, name, now)` to `if expected == 0 && ledger.holdsPending(hub, name, now)`. With a known time the launch then falls through to admitAndReserve, which already judges over ledger.withoutPending(hub, name), so the run-start reservation is replaced by one that passes the fit check, or the launch waits. Add a row to TestClaude_ReserveLaunchRoom's AReservationNoLaunchTookIsTheLaunchsRoom subtest where the pending reservation's account lacks fit room and a known expected time moves the reservation to an account with room. Update the change description's sentence that says the first launch stays unjudged."
  - id: F2
    severity: MEDIUM
    class: decision
    origin: lens:code-scope
    location: internal/shedadapters/sessionusage.go#LaunchEstimator
    summary: The estimate comes from a new per-machine session-history cache that starts empty, not from the usage records of earlier runs the entry names, so every key stays on the fallback until three new done sessions build up on each machine.
    fix: "Defer to the run's parent, who chooses between two options. (a) Accept the session-end cache as the entry's source of earlier runs, and record the ruling. (b) Seed the history from the tracked per-run usage records: each SessionUsageRecord in a run's usage directory and in kept records carries row, role, started and ended, and the run record carries recipe and profile. A reader that derives spans from them would then feed ExpectedSessionTime."
  - id: F3
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/shedrun/usagehistory.go#AppendSessionSpan
    summary: A session history that fails to decode is never rewritten, because state.UpdateJSON aborts before mutate on a decode error. Every later append then fails with a Warn and every estimate reads unknown, so the feature stays off for that hub until the file is deleted by hand.
    fix: "In AppendSessionSpan, when state.UpdateJSON returns an error that errors.Is matches to state.ErrDecode, treat the cache as empty. Write a history holding only span through state.WriteJSON(path, path+usageHistoryLockSuffix, usageHistory{Sessions: []SessionSpan{span}}), and log the dropped history at Warn naming path. Add a row to TestExpectedSessionTime's AHistoryThatDoesNotDecodeIsNamed subtest that appends a span after the corrupt write and expects no error from AppendSessionSpan."
  - id: F4
    severity: MEDIUM
    class: consistency
    origin: lens:code-affected-set
    location: docs/reference/claude-accounts.md:136
    summary: "The Admission section still says the five-hour target bounds the forecast over the horizon only and that the seven-day forecast refuses no session. The paragraph the diff adds lower in the same file now bounds both windows to a known session's end."
    fix: "In the `### Admission` section of docs/reference/claude-accounts.md, qualify the two sentences \"The target sits close to the limit and bounds the forecast over the horizon only\" and \"The seven-day forecast refuses no session\" so they hold for a launch whose expected time is unknown. Point to the added paragraph for a launch with a known time, where the five-hour window is bounded by the target and the seven-day window by its limit up to the session's expected end."
  - id: F5
    severity: MEDIUM
    class: consistency
    origin: lens:code-affected-set
    location: internal/shuttleengine/claudeengine/template.yaml:24
    summary: The key comment of claude.pacing.five_hour_target still says it bounds the forecast over claude.pacing.horizon only and that the seven-day forecast refuses no session, which the fit check now contradicts for a launch with a known expected time.
    fix: "Edit the end-of-line comment of five_hour_target in internal/shuttleengine/claudeengine/template.yaml. Say that for a fresh launch whose expected session time is known, the target also bounds the five-hour forecast to the session's expected end or the window's reset, and that the seven-day window may then reach at most its limit by that time."
  - id: F6
    severity: MEDIUM
    class: design
    origin: lens:code-tests
    location: internal/shuttleengine/claudeengine/launchroom_test.go:293
    summary: No test pins the entry's core guarantee. That guarantee is that with a known expected time and no account with fit room, ReserveLaunchRoom refuses, reserves nothing and keeps a wait carrying the fit reason. The new subtest drives only admitted cases.
    fix: "Add a row to the ASessionExpectedToOutrunTheFirstAccountsWindowIsReservedOnOneWithRoom subtest in which account 2 also lacks room for a four-hour session, for example by seeding account 2 at 90% with a rate so its four-hour forecast passes 95%. Assert that the room is not admitted, that the ledger holds no reservation, and that the overview's wait for the worktree carries a reason opening with \"five_hour forecasts\"."
  - id: F7
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/shedadapters/sessionusage.go#LaunchEstimator
    summary: The estimate keys on the run status's current row instead of the launched spec's RowName. It checks RowName only for non-emptiness, so a launch whose row differs from status.CurrentProducer, such as after a goto, reads another row's spans.
    fix: "In LaunchEstimator, build the SessionKey with Row set to spec.RowName and drop the currentRunRow read. Keep the early return for an empty spec.RowName. Spans are still recorded under the status row at session end, since SessionEnd carries no row name; unverified that every recipe row's spec RowName equals the producer name the status records."
  - id: F8
    severity: LOW
    class: consistency
    origin: lens:code-correctness
    location: internal/shuttleengine/claudeengine/accountadmit.go#AccountOrder
    summary: The fit check runs only inside admitAndReserve, so while a launch waits on fit room, the account order listing can show the same account as admitting by the horizon forecast alone.
    fix: "In the account order listing in accountadmit.go, show the reason a waiting launch gives. When the session ledger holds a launch wait for an account, list that wait's reason beside the candidate instead of marking it admitted. Alternatively, state in the listing's doc comment and in docs/reference/claude-accounts.md that it judges by the horizon forecast alone."
  - id: F9
    severity: LOW
    class: consistency
    origin: lens:code-tests
    location: internal/shuttleengine/claudeengine/forecast_test.go:184
    summary: Row ASessionOfOneHourFitsAtFiftyEight takes the same has-room branch, on the same window and rate, as the stricter row ASessionOfFourHoursForecastsEightyTwoAndFits.
    fix: Delete the ASessionOfOneHourFitsAtFiftyEight row from TestAccountForecast_FitRefusal's table in internal/shuttleengine/claudeengine/forecast_test.go.
---

### [BLOCKING] The run's first launch is never judged by its expected time

**Location:** internal/shuttleengine/claudeengine/launchroom.go:93

**Issue:** Dobby reserves the run's first account through `ReserveAccount(kind, model)` (internal/battencli/accountpick.go:100), which passes an expected time of 0 to `admitAndReserve` (accountreserve.go:54). The first launch then finds that open reservation through `holdsPending` and is admitted at once, never reaching `fitOrder`. The entry asks to "judge every spawned agent, not each task". The run's opening producer is often its longest agent, and it is exactly the agent the change leaves unjudged. The change description admits the gap, and no ruling accepts it.

### [MEDIUM] The estimate does not read the usage records of earlier runs

**Location:** internal/shedadapters/sessionusage.go#LaunchEstimator

**Issue:** The entry asks for an estimate "from the usage records of earlier runs of that row, recipe and profile". The diff builds a new never-tracked cache, filled only by sessions that end after the change, on each machine separately. The tracked usage records, which already hold row, role, start and end per session, are never read. Choosing between those sources is the parent's call.

### [MEDIUM] A corrupt session history is never recovered

**Location:** internal/shedrun/usagehistory.go#AppendSessionSpan

**Issue:** `state.UpdateJSON` refuses to run `mutate` on a file that does not decode (state.go `UpdateJSON` doc: "A decode failure on an existing file aborts before mutate runs, and no write happens"). After one bad write the history stays corrupt: `recordSessionSpan` logs a Warn on every session, and `LaunchEstimator` reads unknown on every launch. Launches still go ahead, but the feature is silently off for the hub. The history is a cache a fresh machine starts without, so dropping it is safe.

### [MEDIUM] The Admission section contradicts the added paragraph

**Location:** docs/reference/claude-accounts.md:136

**Issue:** Lines 136 to 139 state that the target "bounds the forecast over the horizon only" and that "The seven-day forecast refuses no session". The paragraph the diff adds at line 193 makes both statements false for a launch whose expected time is known.

### [MEDIUM] The five_hour_target key comment is stale

**Location:** internal/shuttleengine/claudeengine/template.yaml:24

**Issue:** The setting's comment repeats the "horizon only" bound and says "the seven-day forecast refuses no session". `fitRefusal` now uses `pacing.fiveHourTarget` to the session's expected end and refuses at the seven-day limit.

### [MEDIUM] No test covers the no-room wait with a known expected time

**Location:** internal/shuttleengine/claudeengine/launchroom_test.go:293

**Issue:** Every new launch-room row has an account with room. Suppose a change dropped the fit refusal on the first candidate when every account lacks room. An agent would then be reserved for work it cannot finish, which is what the entry exists to prevent, and no test would fail.

### [LOW] LaunchEstimator keys on the status row, not the launched spec's row

**Location:** internal/shedadapters/sessionusage.go#LaunchEstimator

**Issue:** `currentRunRow` reads `status.CurrentProducer` at launch time. A spec launched for another row, such as after a goto moved the status, is estimated from the wrong key, even though `spec.RowName` names the row that spawns it.

### [LOW] The account order listing ignores the fit check

**Location:** internal/shuttleengine/claudeengine/accountadmit.go#AccountOrder

**Issue:** The listing marks a candidate admitted when the horizon refusal is empty. A launch can therefore wait on an account's fit room while the listing shows that account as admitting.

### [LOW] Redundant fit-refusal test row

**Location:** internal/shuttleengine/claudeengine/forecast_test.go:184

**Issue:** The one-hour row and the four-hour row both cover the has-room branch at 50% with eight points an hour, and the four-hour row is stricter.

## Rejected

- A launch whose session rate times a full window passes the target waits forever: rejected. `fitRefusal` forecasts to `min(expected, window.resetsIn)`, so as the window nears its reset the forecast shrinks to the used percentage and the launch is admitted. The correctness lens ran this case.
- The history's lock beside the file as `path+".lock"` breaks PATTERN-lym-files: rejected. The tracked-file lock rule covers `_lym` and Bolt-tracked files, and this history is a never-tracked cache under the Bolt `.lym`.
- A missing `Root-Cause:` trailer: rejected. The entry asks for new admission behaviour, not a bug fix in existing code.
- The `two-way` door and `shuttle` blast radius: kept as written. The history is a new never-tracked cache, and no record or board format another binary reads changes.
