```yaml
lens: code-correctness
outcome: reported
```

Task: lens code-correctness, running each function and branch the diff adds or changes on one concrete case.

**Per function and case**

- `fitRefusal`, a window past its reset (used 0, `resetsIn` = full length): correct. It is forecast to `min(expected, resetsIn)`, so a past-reset window counts as fresh.
- `fitRefusal`, a zero-usage account with no rate and no burn: correct. The forecast is 0 and it admits.
- `fitRefusal`, a window that resets before the session ends (reset in 1h, used 80, rate 8, expected 4h): correct. The forecast is 88 against the 95 target, so it admits.
- `fitRefusal`, a window the plan lacks: correct. It is skipped.
- `fitRefusal`, an account whose windows give no measured rate: it admits at once, because rate and burn are both 0. Nothing is wrong in the code, since no figure exists to judge by. Filed as finding 2 because it affects the wait guarantee.
- `fitRefusal`, `pacing.enabled == false`: it returns "", so with pacing off no account is ever refused for lack of room. Filed as finding 3.
- `fitOrder`, one admitting account with a fit refusal and one without: correct. The stable sort puts the account with room first, and the other keeps its relative order among the refusing ones.
- `fitOrder`, every account refusing: correct. `admitAndReserve` returns the first logged-in account with its refusal, nothing is reserved, and the launch waits.
- `fitOrder`, a blocked account: it stays behind the unblocked refusers. `refusalUntil` gives it a non-empty refusal, and the stable sort keeps the blocked-last order among refusers.
- `fitOrder`, ordering among refusers: an account that now refuses for lack of room moves ahead of accounts that refused by forecast (including week-spent ones). This is acceptable because the chosen account is only named in the wait message.
- `admitAndReserve`, `expected == 0`: unchanged. It skips `fitOrder`, so a key with fewer than three spans falls back to today's forecast.
- `waitForAccountRoom`, a nil `launchEstimate`: expected is 0, so the behaviour is as before. The estimate is read once per launch attempt and not refreshed while waiting. That is acceptable.
- `ReserveLaunchRoom`, an open untaken reservation: admitted at once through `holdsPending` before `expected` is read. Filed as finding 1.
- `recordSessionSpan`, a stopped session, an empty row, a zero start, an end not after the start, or no run record: each returns without writing. A failed read of the run record logs a warning and returns. All correct.
- `AppendSessionSpan`, 11 spans of one key: sorted by `Ended` descending, then trimmed to the 10 newest for that key. Other keys are untouched. Correct.
- `AppendSessionSpan` and `ExpectedSessionTime`, a corrupt history file: `state.UpdateJSON` aborts before `mutate` runs, so no span is ever added again. Each session end logs a warning, and every estimate reads as unknown. No launch fails, but the file never repairs itself. Filed as finding 4.
- `ExpectedSessionTime`, 2 spans: unknown. 3 spans: the middle one. 4 spans: the mean of the middle two. An absent file: unknown. A decode error: an error naming the path. All correct. A median of positive spans is never 0, so the "zero means unknown" convention holds.
- `LaunchEstimator`, a spec with no `RowName`, no current row, no run record, an unknown key, or a read error: each returns 0. Correct. It keys on `currentRunRow` rather than `spec.RowName`, but the recorder keys on the same value, so the two agree.
- `UsageRecorder`, `RecordSessionUsage` followed by `recordSessionSpan`: a span failure never blocks the usage record. Correct.
- `hubgeom.UsageHistoryPath`: it builds the path from the hub scratch directory, which every worktree of the hub reaches. Correct.

**Findings**

1. MEDIUM, design: a fresh launch in a worktree holding an open, untaken reservation skips the fit check.
   - Evidence: `launchroom.go:93-96` returns admitted before `expected` is used. `accountreserve.go:54` reserves with `expected` 0.
   - Effect: the first launch of a run that dobby started, and any launch served by an earlier reservation, is admitted by the one-hour forecast alone. The Idea says to judge every spawned agent, so such an agent can still meet the usage limit partway through its work.
2. LOW, design: an account with no measured rate has no fit protection.
   - Evidence: `forecast.go:246-247`. `rateOf` gives 0 and `burn` is 0, so the forecast equals `used` and the account admits.
   - Effect: a session with a long expected time is admitted on an account at 94% five-hour use with no samples. The room check can then admit a session that will hit the limit.
3. LOW, design: `fitRefusal` returns "" when pacing is off (`forecast.go:235-237`).
   - Effect: the Idea asks for admission only with room before the limit, and with pacing off the seven-day limit is not checked against the session's end either. `docs/reference/claude-accounts.md` does not say that pacing off disables the room check.
4. LOW, design: a corrupt session history never recovers.
   - Evidence: `usagehistory.go:80`, with `state.UpdateJSON` aborting on a decode failure (`state.go:168-171`).
   - Effect: every session end and every launch estimate warns forever, and the estimate stays unknown. It never fails a launch. The history is only a cache, so a fix would be to rewrite it empty on `ErrDecode`.

**Tool calls**

I made none. The inherited context already held every definition I needed.

I created no throwaway repositories.
