```yaml
lens: code-correctness
outcome: reported
```

Task: code-correctness lens. I ran each changed function and branch of the diff on concrete inputs.

**Functions and branches, the case run, verdict**

- `shedrun.AppendSessionSpan`
  - Absent file: `UpdateJSON` hands mutate the zero history, the span is appended, the file and lock directories are created. Correct.
  - Eleven spans of one key: sorted newest end first, and the eleventh is dropped by `DeleteFunc` counting per key. Correct.
  - Spans of two keys: each key keeps its own ten. Correct.
  - Corrupt file `{`: `readJSONUnlocked` returns `ErrDecode`, mutate never runs, and the error is wrapped and returned. Every later append fails the same way, so the cache never heals (finding 3).
  - Concurrent writers: the exclusive lock covers read, mutate and write. Correct.
- `shedrun.ExpectedSessionTime`
  - Absent file: returns 0, false, nil. Correct.
  - Two spans: false. Correct.
  - Three spans (10, 50, 20 minutes): median 20 minutes. Correct.
  - Four spans (10, 50, 20, 30 minutes): (20+30)/2 = 25 minutes. Correct.
  - Corrupt file: error naming the path. Correct.
  - Lock directory absent: reads without the lock. Correct.
- `recordSessionSpan`
  - Outcome stopped: returns early. Correct.
  - Empty row: returns. Correct.
  - Zero `StartedAt`: returns. Correct.
  - `EndedAt` equal to `StartedAt`: returns. Correct.
  - Run record absent: returns silently. Correct.
  - Run record unreadable: logged at Warn, no span. Correct.
  - Append fails: logged at Warn. Correct.
  - Spans are stored as UTC. Correct.
- `UsageRecorder`: the row is read once and shared by the usage record and the span. Correct, but the row comes from the run status, not the session's spec (finding 4).
- `LaunchEstimator`
  - `spec.RowName` empty: 0. Correct.
  - Status absent, so row empty: 0. Correct.
  - Run record absent: 0. Correct.
  - History read error: Warn, then 0. Correct.
  - Fewer than three spans: 0. Correct.
  - Known estimate: returns the median. Correct.
  - The key uses `currentRunRow(l)` and never `spec.RowName` (finding 4).
- `Runner.waitForAccountRoom`
  - nil estimator: expected is 0. Correct.
  - Resume: returns before the estimate is read. Correct.
  - Engine without the capability: returns early. Correct.
  - The estimate is taken once and carried by every ask. Correct.
  - An ask error refuses the start. Correct.
- `admitAndReserve`
  - expected 0: `fitOrder` is skipped and behaviour is unchanged. Correct.
  - expected above 0: `fitOrder` is applied.
  - No logged-in account: the `noLogin` refusal. Correct.
  - Chosen account fit-refused: returns its reason unadmitted, and the wait is recorded by `ReserveLaunchRoom`. Correct, but the forecast shown is the horizon forecast (finding 5).
- `fitOrder`
  - Every account fit-refused: all candidates now refuse.
    The formerly admitting ones lead the refusing group, and the originally refusing and blocked ones keep their place after them, so blocked accounts stay last. Correct.
  - One of two fits: that one sorts first. Correct.
  - `forecastsOf(...)[0]` always exists, since each candidate came from forecasts. Correct.
- `accountForecast.fitRefusal`
  - Pacing off: "". Correct.
  - Lacking window: skipped. Correct.
  - Window past its reset: `used` is 0 and `resetsIn` is the full length, so the forecast is rate times min(expected, length). It admits unless the rate is large. Correct.
  - Zero-usage account with no samples: rate 0 and burn 0, so the forecast is 0 and it admits.
    That is correct for zero usage, but the same vacuous pass admits any unrated account however full it is (finding 1).
  - 50% used, 4 h to reset, rate 8, one other launch running: 50 + 16 × 4 = 114 &gt; 95, refused. Correct.
  - Five-hour window at 80% resetting in 1 h, expected 4 h: forecast 88, admitted. Correct, but the reason text would misstate the reach had it refused (finding 2).
  - Seven-day window at 84 with rate 4 over 4 h: exactly 100 is not over 100, admitted. At 85: 101, refused. Correct.
  - The fallback cap of an unrated account is not consulted in the fit check (finding 1).
- `forecast` and `forecastOver`: the refactor keeps the old result for `horizon`. Correct.
- `weekSpent`: the constant 100 is now `usageLimitPercentage`, behaviour unchanged. Correct.
- `ReserveLaunchRoom`: `expected` is passed through. The `holdsPending` early admit skips the fit check; that is the dobby reservation path, scope rather than correctness. The agent-role and non-task early admits are unchanged. Correct.
- `ReserveAccount`: passes 0, unchanged. Correct.
- `hubgeom.UsageHistoryPath`: joins the Bolt `.lym`, `usage` and `session-history.json`. Correct.

**Findings**

1. **MEDIUM, design.** `internal/shuttleengine/claudeengine/forecast.go:246-247`: an account with no measured rate passes the fit check whatever its use.
   - `rateOf` returns 0 with rated false when the active time is short, and `fitRefusal` discards `rated` with `rate, _ :=`.
   - Burn is then 0 too, since every launch's rate is 0, so the forecast equals `used` for any expected time.
   - Result: an account at 94% five-hour use with no samples admits a session expected to run 4 hours.
   - The launch-room test relies on this: account 2 sits at 80% with no rate and is taken for the 4-hour session (`launchroom_test.go:296-299`).
   - This breaks the entry's "admit it only when the account's window has room for that estimate", so an agent can still start work it cannot finish.
   - Evidence: `forecast.go:124-127` (unrated returns 0) and `forecast.go:246`.

2. **LOW, design.** `internal/shuttleengine/claudeengine/forecast.go:247-249`: the refusal reason misstates how far the forecast reached.
   - The forecast runs to `min(expected, window.resetsIn)`, yet the reason always says "by the end of the session's expected &lt;expected&gt;".
   - When the reset comes first, the stated reach is wrong.
   - The overview and the stderr wait line show this text.

3. **LOW, design.** `internal/shedrun/usagehistory.go:80`: a corrupt history file is never recovered.
   - `UpdateJSON` aborts on `ErrDecode` (`internal/state/state.go:168-171`), so every later `AppendSessionSpan` fails.
   - Every `LaunchEstimator` call then warns and returns unknown, silently and permanently, until someone deletes the file by hand.
   - For a cache, PATTERN-lym-files says "An absent cache reads as empty and refuses nothing". A corrupt cache that disables the feature for good, and warns on every launch, contradicts that intent. Treating `ErrDecode` as an empty history in the append, and as unknown in the read, would heal it.

4. **LOW, design.** `internal/shedadapters/sessionusage.go:108-120`: the launch's key takes its row from the run status's `CurrentProducer`, not from `spec.RowName`.
   - `spec.RowName` is read only for emptiness.
   - A launch whose spec names a different row than the status shows at that moment gets another row's estimate.
   - Such launches: one made before the status advances, or one from a runner wired on another location, as with the gatecli card fixer.
   - The recorder keys the same way, so the history stays self-consistent. But using `spec.RowName` would key the launch by the row actually spawning it.

5. **LOW, design.** `internal/shuttleengine/claudeengine/accountreserve.go:93-97`: a launch waiting on a fit refusal shows a forecast that admits it.
   - `forecastText` renders the horizon forecast, such as `5h 66%`, beside a reason saying 114%.
   - The waiting line in `lym batten overview` therefore shows an admitting figure next to the refusal.

No throwaway repository was created.

Tool calls:
1. Read `durfmt.FormatMinutes`, `newPickRecord` and `forecastText`: the reason format and the pick-record and forecast-text paths of a fit-refused pick were not in my context.
