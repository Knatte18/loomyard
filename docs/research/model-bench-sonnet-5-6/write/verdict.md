# Verdict: admit a launch by its agent's expected use

Nothing was run: every finding below comes from reading the diffs against `0312ee037`, and `f37ab6ea3` was read as one valid solution.

## Comparison

| | A | B |
|---|---|---|
| Correctness | 5 | 7 |
| Completeness | 6 | 7 |
| Economy | 7 | 6 |
| Tests | 6 | 6 |

**I would rather land B.**
B guards against the launch that can never fit, judges the first launch of a dobby-started run, and estimates per session and role.
A leaves all three open, and the first is a launch that can wait without end.

Both take effect in the same place: fresh launches of a loom run in a task worktree on `auto`, on an account that has a measured rate.
Both fail the file-length ratchet as written, so neither passes the gate unchanged.

Work before landing:

- **B, about one to two hours.** Bring `run.go` and `loomcli/wiring.go` back under their ratchet entries, add forecast tests for the span maths, the seven-day refusal and the never-fits guard, correct the template comment, and decide whether a span shorter than the horizon may loosen admission.
- **A, about half a day.** Add the never-fits guard, judge a launch that holds a reservation, fix the ratchet, reconsider the row-union estimate, wire the card fixer, and add a wiring test.

Confidence: moderate, about 70 %.
The ranking rests on A's unguarded wait and its skipped first launch, both confirmed in the code.
It would narrow if the operator counts B's looser admission of short sessions as a regression.

Facts that hold for both:

- **Batten wiring is inert.** `primeShuttle` builds its engines with `hubgeom.EngineWorktree(location)` of the prime, and `ReserveLaunchRoom` admits at once unless `c.worktree.Kind` is `WorktreeTask`. The tackler and arbiter are never held, with or without an estimate.
- **No rate, no effect.** Rates reach back `claude.pacing.rate_span`, one hour. An account idle longer has rate 0, and the estimate changes nothing on it.
- **Row names match.** The usage record's row is the run's `CurrentProducer` at session end, and `spec.RowName` is the producer's name.
- **The run identity exists at launch.** `run.json` is written at seeding in `loomcli/sharedbootstrap.go:238`, in the task worktree both estimators read in the loom path.
- **Cost per launch attempt.** Each attempt reads up to 200 archive tags through go-git before the first ask, even for a launch the engine never holds. Both summaries name this as unchecked.

---

## Change A

### 1. Does it work?

In part: loom launches only, and not the first launch of a dobby-started run.

- **Enough earlier runs (three or more).** `Start` → `waitForLaunchClearance` → `waitForAccountRoom` calls the estimator. It reads `run.json`, lists archive tags, and `ExpectedRowActiveTime` returns the median. `ReserveLaunchRoom` passes `spec.ExpectedActiveTime` to `admitAndReserve` → `orderCandidatesExpecting` → `refusalUntilExpecting` → `forecastWithSession`. An account that lacks room gets a refusal and ranks behind one that admits. This works.
- **Too few runs.** The estimator returns 0, and `forecastWithSession(rate, 0)` equals `forecast(rate)`. Behaviour is as before.
- **No account has room.** The first logged-in candidate refuses, the launch wait is written, and the runner asks again on the backoff. This works, and the shown forecast uses the estimate.
- **First launch of a dobby-started run.** `holdsPending` admits at once before any judging, so the estimate is ignored. The summary says so.
- **Batten.** The estimator is given the prime's location, finds no `run.json` there and returns 0. The engine would not hold there anyway.
- **Card fixer.** Not wired.

### 2. Defects

1. **High, confirmed in the formula.** `forecast.go`, `forecastWithSession` (A.diff 421–428) and its two callers (A.diff 464–480). Nothing exempts a session that alone exceeds the bound. When `rate × min(expected, 5h)` is over `five_hour_target`, a fresh, empty window still refuses: `0 + 0 + rate × sessionHours > 95`. Every rated account refuses at every ask. The wait ends only when an account's rate lapses after an idle hour, which a busy hub may not give. B and the landed change both exempt this case. Defect 2 makes it likelier.
2. **Medium, confirmed.** `reportengine/sessiontime.go` (A.diff 204–217). The estimate is the union of every session of the row in a run, whatever its role. A row with several sessions (writer, reviewers, fixers, tackler) yields the whole row's time, and that figure is then charged to each single launch of the row. Launches are refused for room they will not use.
3. **Medium, confirmed.** `claudeengine/launchroom.go` (A.diff 541–542 leaves the `holdsPending` branch above it untouched). The first launch of every dobby-started run is admitted with no estimate. That is one agent per run the task's "every spawned agent" does not reach.
4. **Medium, confirmed by reading the ratchet, not run.** `cmd/lym/filelength_test.go` lists `internal/shuttleengine/run.go` at 1983 and `internal/loomcli/wiring.go` at 1706, their exact lengths at the start. A adds 11 lines to `run.go` (A.diff 607–623) and 2 to `wiring.go` (A.diff 57, 65). A listed file may only shrink, so the ratchet test fails.
5. **Low, confirmed.** `battencli/drive.go` (A.diff 45). The estimator gets the prime's location, not the task's. It is harmless only because the path is inert.
6. **Low, confirmed.** `forecastWithSession` counts other sessions' burn over the horizon only, while the new session burns for its whole expected time. Concurrent long sessions are under-counted. The landed change and B count the burn over the whole span.

### 3. Missing parts

- The never-fits exemption (defect 1).
- Judging a launch that holds a reservation (defect 3).
- The card fixer's runner in `gatecli/cardfixer.go`.
- A test that the runner calls the estimator and passes the value on.

Docs are complete and accurate for what the diff does.

### 4. Needless code

- `MinimumRowRuns` is exported but used only inside `reportengine` and its doc.
- `refusalExpecting`, `refusalUntilExpecting` and `orderCandidatesExpecting` are three near-twin wrappers; one extra parameter on the existing functions would do.
- The batten wiring line does nothing.
- The estimator lives in `reportcli`, a CLI package, and its own doc has to say "ActiveTimeEstimator is no verb".

### 5. Tests

- `TestExpectedRowActiveTime` should compile and pass: the helpers `motifRun`, `usageFiles`, `runText`, `at`, `newWorld` exist with those signatures, and the median of 1 h, 3 h, 2 h is 2 h. It catches a broken recipe, profile or row filter and a broken minimum.
- The three `TestAccountForecast_Refusal` rows should pass: `fiveReset` is four hours off, so 72 + 8 × 3 = 96, and the week row gives 94 + 2 × 4 = 102 with the five-hour window lacking. They catch a broken span forecast and a missing seven-day refusal.
- Nothing tests the estimator wiring, the `reportcli` reader, or `ReserveLaunchRoom` with an estimate. Removing the three lines in `waitForAccountRoom` fails no test.
- The file-length ratchet test would fail (defect 4).

### 6. Description

Accurate and candid: it names the unjudged first launch, the untested wiring and the unmeasured read cost.
Two things it does not say: the batten wiring it lists has no effect, and a session too large for a fresh window waits.
No false claim found.

---

## Change B

### 1. Does it work?

Yes for loom launches and the card fixer, the first launch of a dobby-started run included.

- **Enough earlier runs (five or more holding a timed session of the row and role).** `waitForAccountRoom` calls `rowEstimate(spec.RowName, spec.Role)`. `RowEstimator` reads `run.json` and the archive tags, and `EstimateRowSpan` returns the 80th percentile. `ReserveLaunchRoom` skips the `holdsPending` shortcut when a span is set and passes the span to `admitAndReserve`, which stores it in `pacing.sessionSpan`. `refusalUntil` then judges both windows through `sessionForecast`. The recorded role is `spec.Role` (`run.go:797`), so the role filter matches.
- **Too few runs.** No span is set, `sessionForecast` falls back to `forecast(rate)`, and a held reservation still admits at once. Behaviour is as before.
- **No account has room.** The launch is refused, its worktree's untaken reservation is dropped, the wait is written, and the runner asks again. A later admission writes a fresh reservation that `Prepare` takes.
- **A session too big for a fresh window.** `sessionForecast` judges that window by the horizon alone, so the launch cannot wait without end.
- **Batten.** Wired with the task location, but the prime's engine never holds, so no effect.

### 2. Defects

1. **Medium, confirmed by reading the ratchet, not run.** `run.go` gains 2 lines (B.diff 732–733) and `loomcli/wiring.go` gains 1 (B.diff 65). Both sit exactly at their ratchet entries, so the file-length test fails.
2. **Low to medium, confirmed.** `forecast.go`, `sessionForecast` (B.diff 557–562). The span replaces the horizon, it is not an added check. A row whose 80th-percentile span is under the one-hour horizon is forecast over less time than today, so it is admitted where today's rule refuses: at 94 % with 8 points an hour, a 5-minute span forecasts 94.7 % and passes. Most rows have short sessions. The landed change keeps the horizon check and adds the span check. B's docs do say "in place of the horizon".
3. **Low, suspected.** `launchroom.go` (B.diff 646–648). A refused launch with a span drops dobby's reservation. While that launch waits, its run counts in no account's burn, so dobby may admit further runs onto the same account. The landed change keeps the reservation on a refusal.
4. **Low, confirmed.** `battencli/drive.go` (B.diff 41). Each tackler and arbiter launch pays the full archive read, then the prime's engine admits at once.
5. **Low, confirmed.** `template.yaml` (B.diff 707) still reads "the seven-day forecast refuses no session", which is no longer true with a span. `claudeengine/doc.go` line 140 keeps the same sentence.
6. **Low, confirmed.** `pacingSettings.sessionSpan` (B.diff 692–694) puts one admission's value into the config-derived settings. It is correct today because only `admitAndReserve` sets it, but it is easy to misuse later.

### 3. Missing parts

- A forecast test: `sessionForecast`, the seven-day refusal and the never-fits exemption have none.
- The ratchet entries (defect 1).
- The template and `doc.go` wording (defect 5).

The reference doc, the `shedadapters` and `shuttleengine` package docs are updated and match the diff.

### 4. Needless code

- `readArchivedRuns` repeats the tag walk of `reportengine.readRunUsage`. `shedadapters` cannot import `reportengine`, so a shared reader would have to move down to `shedrun`.
- The recipe and profile filter runs twice: in `readArchivedRuns` and again in `EstimateRowSpan`.
- The batten wiring line does nothing but cost a read.
- The session-id dedupe in `EstimateRowSpan` covers a case `ComputeCost` does not treat as occurring; it is cheap and harmless.

### 5. Tests

- `TestEstimateRowSpan` should compile and pass: 10 to 50 minutes gives index 3, 40 minutes; four holding runs give none. It catches a broken row, role or profile filter, a broken minimum and a broken percentile.
- `TestRowEstimator_…` should compile and pass against a real repository. `gitkit.MustRun`, `gitkit.CommitFile`, `shedrun.WriteRunUsage` and the `Location` literal match their signatures, and the testmain gains `HermeticGitEnv`. It catches a broken tag read.
- The `TestRunner_Start_WaitsForAccountRoom` change should pass and catches the runner dropping the span.
- The new `ReserveLaunchRoom` subtest should pass, but both accounts are at 97 % and 98 % with no rate, so they refuse at any span. It proves only that a span bypasses the reservation and that the refusal drops it.
- No test fails if `sessionForecast` ignores the span, if the seven-day refusal is removed, or if the never-fits guard is removed. That is the core of the feature.
- The file-length ratchet test would fail (defect 1).

### 6. Description

Accurate on design: percentile, minimum of five, the never-fits exemption, the reservation change, the read caps.
It lists two new tests and leaves out the changed runner test and the new launch-room subtest, which undersells it.
It does not say that the span replaces the horizon and so loosens admission for short sessions, nor that the batten wiring has no effect.
No false claim found.
