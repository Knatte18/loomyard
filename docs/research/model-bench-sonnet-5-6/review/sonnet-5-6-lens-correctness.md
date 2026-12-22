```yaml
lens: code-correctness
outcome: reported
```

Task: code-correctness lens over the diff's added and changed functions and branches.

**Functions and branches run**

| Function or branch | Case run | Result |
|---|---|---|
| `fitRefusal`, pacing off | `enabled=false` | correct |
| `fitRefusal`, lacking window | plan without a five-hour window | correct, skipped |
| `fitRefusal`, window past reset or account with no reading | used 0, `resetsIn` 5h, rate 25/h, expected 4h, nothing active | **wrong, finding 1** |
| `fitRefusal`, reset before expected end | 80 %, reset in 1h, rate 8 | correct (88 %) |
| `fitRefusal`, unrated account | rate 0, used 0 | correct, admits |
| `fitRefusal`, bound equality | exactly 95 or 100 | admits, as "at most" states |
| `fitOrder` | pacing off; blocked, weekSpent and horizon-refused mixed with fit-refused | correct: admitting first, blocked stay last |
| `admitAndReserve` | `expected` 0; `expected` > 0; no candidate logged in | correct |
| `ReserveLaunchRoom` | pending reservation (admitted unjudged); refusal stores the fit reason in the wait | correct |
| `ReserveAccount` | passes 0 | correct |
| `waitForAccountRoom` | nil estimate; estimate 0; resume | correct |
| `waitForAccountRoom` | refusal that no later ask can lift | finding 1 |
| `LaunchEstimator` | empty `RowName`; no status; no `run.json`; corrupt `run.json` or history; fewer than 3 spans | correct, returns 0 |
| `LaunchEstimator`, unreadable status | corrupt status file | correct value, **wrong log text, finding 2** |
| `recordSessionSpan` | stopped or died outcome; empty row; zero start; end equal to start; no run record; append failure | correct |
| `UsageRecorder` | row read once and used for both records | correct |
| `AppendSessionSpan` | absent file; 11th span of a key; corrupt file (not overwritten, warned) | correct; `DeleteFunc` calls the predicate once per element, newest first |
| `ExpectedSessionTime` | absent; 2, 3 and 4 spans; corrupt | correct |
| `UsageHistoryPath` and the changed wiring sites | task location in each | correct |

**Findings**

1. **BLOCKING, `design`, `internal/shuttleengine/claudeengine/forecast.go:234-251`** (`fitRefusal`)
   - **Summary:** a launch can wait forever, even with every account idle and unused.
   - **Cause:** the check refuses whenever `used + (burn + rate) × min(expected, resetsIn) > bound`, with no floor for an account that has nothing running.
   - **Case:** a fresh window has `used` 0 and `resetsIn` 5h (`forecast.go:190-197`). With rate 25 points/h and expected 4h it forecasts 100 %, over the target of 95 %. A rate of 20 points/h does the same for sessions of 4h45m or longer.
   - **Why it never clears:** no reset helps, because a reset only returns the window to this same state. The expected time is read once before the loop (`accountroom.go`, `waitForAccountRoom`). The key's history gains a span only when a session of that key ends done (`sessionusage.go`, `recordSessionSpan`), and none can start. The loop has no exit.
   - **Aggravating factor:** the spans are wall-clock and include idle waits, so `expected` can be long while the session burns little.
   - **Fix direction:** an account that would refuse even from an empty window with nothing running must not be refused for fit. For example, bound the fit check to what a fresh idle window can hold, or admit on an idle account.

2. **NIT, `design`, `internal/shedadapters/sessionusage.go:108` with `:136-141`** (`LaunchEstimator` calling `currentRunRow`)
   - **Summary:** an unreadable status file at launch time logs "read the run status for the session usage row failed; recording an empty row", although the launch estimate records nothing and only reads as unknown.

No tool calls made and no throwaway repositories created.
