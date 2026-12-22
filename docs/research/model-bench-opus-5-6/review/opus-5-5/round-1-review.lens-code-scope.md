```yaml
lens: code-scope
outcome: reported
```

Task: code-scope lens. I traced each change in the diff to a goal point of the board entry and found two scope findings.

**Decisions.** These are the goal points of the board entry under `## Goal`. The record has no `Added after Discussion` entries.

- **G1:** Judge every spawned agent, not each task.
- **G2:** Before a launch, estimate the row's agent's usage from the usage records of earlier runs of that row, recipe and profile.
- **G3:** Admit the agent on an account only when the account's window has room for that estimate before its limit.
- **G4:** When no account has room, the launch waits for room as a refused launch does today.
- **G5:** A row with too few earlier runs falls back to today's forecast.

**Changes and the decision each traces to**

- **C1. Session span history.** `internal/shedrun/usagehistory.go`, `internal/shedrun/doc.go`, `internal/hubgeom/usagegeom.go`, `internal/hubgeom/doc.go`, `internal/lymdirs/dirs.go`, `pattern/PATTERN-lym-files.md`.
  - Traces to G2. The source deviates from the entry's wording (finding F2).
  - Adding the role to the key traces to G1 and needs no finding.
  - The edits to the lymdirs doc and the pattern file are forced by the new file.
- **C2. Span recording at session end.** `recordSessionSpan` and `UsageRecorder`'s new `historyPath` input in `internal/shedadapters/sessionusage.go`.
  - Traces to G2.
  - The callers updated in battencli (`drive.go`, `wire.go`), `gatecli/cardfixer.go` and loomcli (`looparm.go`, `wiring.go`) are forced.
- **C3. Launch estimate seam.** `LaunchEstimator`, `Runner.SetLaunchEstimate`, the `launchEstimate` field in `run.go`, the new `expected` input of `ReserveLaunchRoom`, the `expected` field on the wait's log line, and the `SetLaunchEstimate` wiring at each caller.
  - Traces to G1 and G2.
- **C4. Fit check.** `fitRefusal`, `forecastOver` and `usageLimitPercentage` in `forecast.go`, `fitOrder` in `pickorder.go`, and the `expected` input of `admitAndReserve` in `accountreserve.go` and `launchroom.go`.
  - Traces to G3. Holding the five-hour window to the target rather than the limit is stricter than G3 asks and needs no finding.
  - Swapping the literal `100` in `weekSpent` for `usageLimitPercentage` is forced: `fitRefusal` shares the constant, and PATTERN-code-conventions asks for one named constant.
- **C5. Waiting when no account has room.** A fit refusal ranks the account among the refusing ones, so `ReserveLaunchRoom` returns a refusal, the ledger records the wait, and `waitForAccountRoom` keeps asking.
  - Traces to G4.
- **C6. Fallback.** `ExpectedSessionTime` reports unknown below three spans, `LaunchEstimator` returns 0, and `admitAndReserve` skips `fitOrder` when `expected` is 0.
  - Traces to G5.
- **C7. Docs.** `docs/reference/claude-accounts.md` and the `doc.go` paragraphs in shuttleengine and claudeengine.
  - Forced by C3 and C4.
- **C8. Tests.** `usagehistory_test.go`, `sessionusage_test.go`, `accountroom_test.go`, `forecast_test.go`, `launchroom_test.go`.
  - Forced by C1 to C6.

No change traces to nothing.

**Decisions and the changes that build each**

- **G1:** C3, partly. The run's first launch is left out (finding F1).
- **G2:** C1, C2 and C3. The estimate's source differs from the entry's wording (finding F2).
- **G3:** C4.
- **G4:** C5.
- **G5:** C6.

**Findings**

**F1. The run's first launch is never judged by its expected time** (severity MEDIUM, class scope).
- **Location:** `internal/shuttleengine/claudeengine/accountreserve.go:54`.
- **What happens:** The run-start reservation, `AdmitTaskStart` → `ReserveAccount`, calls `admitAndReserve(..., session, 0, ...)` with `expected` hard-coded to 0. The run's first launch then takes that reservation unjudged, because `ReserveLaunchRoom` admits at once on `holdsPending` (`launchroom.go:93-96`).
- **Why it matters:** G1 asks to judge every spawned agent. The first agent can still be admitted late in a window and meet the limit mid-row.
- **The key is available:** `firstSessionKindAndModel` (`internal/battencli/accountpick.go:96`) already reads the first session's row from the recipe. The summary states the gap ("The run's first launch still takes the reservation made when its run started, unjudged by its expected time"), but no ruling or added entry accepts it.
- **Evidence:** `accountreserve.go:54`, `launchroom.go:93-96`, `battencli/accountpick.go:96-100`, `_lym/landing/summary.md:44`.

**F2. The estimate does not come from the usage records the entry names** (severity LOW, class scope).
- **Location:** `internal/shedrun/usagehistory.go:77`.
- **What happens:** G2 asks for an estimate drawn from the usage records of earlier runs. The diff instead adds a new hub cache, the session span history, which `recordSessionSpan` fills only for sessions that end after this change lands.
- **Why it matters:** The run usage records that already exist and carry `Started` and `Ended` per session (`internal/shedrun/usage.go:59-73`) are never read. Every key therefore starts unknown and falls back to the forecast until three new spans have accrued.
- **Standing of the deviation:** The summary's design decisions explain the choice, but no `Added after Discussion` entry records it.
- **Evidence:** `usagehistory.go:77-94`, `shedrun/usage.go:59-73`, `sessionusage.go:81-97`, `_lym/landing/summary.md:39-41`.

**Tool calls**
1. I searched for `ReserveAccount(` callers and read the start of `ReserveAccount`, because the manifest lacked the run-start reservation path.
2. I read `internal/battencli/accountpick.go:70-120` to check whether the first session's row is known at run start, which the manifest lacked.

I created no throwaway repository.
