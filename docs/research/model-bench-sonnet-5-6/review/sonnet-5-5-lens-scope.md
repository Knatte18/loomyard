```yaml
lens: code-scope
outcome: reported
```

**Task:** code-scope lens. Map each change in the diff to the goal points of the decision record, and find unrequested scope and unbuilt decisions.

**Goal points** (the record has no `Added after Discussion` entries):
- G1: estimate the agent's usage from earlier runs of the same row, recipe and profile.
- G2: admit on an account only when its window has room for that estimate before the limit.
- G3: when no account has room, wait as a refused launch does today.
- G4: a row with too few earlier runs falls back to today's forecast.

**Per change:**
- Session history store (`shedrun/usagehistory.go` and its test, the `shedrun/doc.go` lines): builds G1 and G4. It keeps at most ten spans per key, takes the median, and returns unknown below three spans.
- Span recording and estimator (`shedadapters/sessionusage.go`, the `UsageRecorder` signature change, `TestLaunchEstimator`): builds G1. It records only spans of sessions that ended done, keyed by recipe, profile, row and role.
- History path (`hubgeom/usagegeom.go` and the `hubgeom/doc.go` line, `lymdirs/dirs.go` comment, `pattern/PATTERN-lym-files.md` cache entry): forced by the history store. The entry must land because the new file is a never-tracked cache.
- Wiring (`battencli` drive.go and wire.go, `gatecli/cardfixer.go`, `loomcli` looparm.go and wiring.go): forced by the changed `UsageRecorder` signature and by G1. Each call site that built a runner with `SetSessionEnd` also gets `SetLaunchEstimate`.
- Runner seam (`shuttleengine/accountroom.go`, `run.go`, `doc.go`, `accountroom_test.go`): builds G2 and G3. The estimate is asked once per launch attempt and passed to every ask. A refusal still waits on the existing doubling wait. An estimate of 0 falls back (G4).
- Fit judgment (`claudeengine/forecast.go` `fitRefusal` and `usageLimitPercentage`, `pickorder.go` `fitOrder`, `accountreserve.go`, `launchroom.go`, their tests, `claudeengine/doc.go`): builds G2. It forecasts each window to the earlier of the session's expected end and its reset, with the five-hour target and the seven-day limit as bounds.
  - `weekSpent` now uses `usageLimitPercentage` instead of the literal 100. This is a small refactor the new constant forces.
- `docs/reference/claude-accounts.md`: forced documentation of G1 to G4.

**Per goal point:**
- G1: history store, recorder and estimator, wiring.
- G2: `fitRefusal`, `fitOrder`, `admitAndReserve`, `ReserveLaunchRoom`.
- G3: `waitForAccountRoom` unchanged, so the existing wait applies. `ReserveLaunchRoom` returns a refusal when `fitOrder` refuses every account.
- G4: `usageHistoryMinimum` (3) and the `expected > 0` guard in `admitAndReserve`.

No decision is left unbuilt, and I found no change that traces to nothing.

**Findings:**

1. **MEDIUM, scope** (decision-class in effect): `internal/shuttleengine/claudeengine/accountreserve.go:54`. `ReserveAccount` passes `expected` as 0. `launchroom.go:93` admits at once any worktree holding an open reservation that no launch took. G1 asks for every spawned agent to be judged, "not each task". The first launch of a run takes dobby's reservation and is judged by the forecast alone, with no estimate. `docs/reference/claude-accounts.md` states this ("does not wait") but does not name the gap. The diff leaves this path unbuilt, and the board entry does not mention the exception. Fix text: either defer to the parent as a decision, or carry the estimate to the reservation path.

2. **LOW, scope**: `internal/shuttleengine/claudeengine/forecast.go:235`. `fitRefusal` returns "" when pacing is off, so no room check runs. G2 says "admit … only when the account's window has room". The goal does not carve out the pacing-off case, and the doc states "With pacing off every account has room". This narrows G2 without a stated decision. Treat it as a recorded deviation: confirm with the parent.

**Tool calls:** none. My context already held everything the lens needed.

**Throwaway repositories created:** none.
