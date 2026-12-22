# Admit a run's agent by what its row spent on earlier runs

Until now, account admission judged a fresh launch by the account's forecast burn over the pacing horizon: the used percentage plus every running session's measured rate, the new one's included, over the next hour.
That forecast says nothing about how much the agent being admitted will use before it finishes.
An agent admitted late in a five-hour or weekly window could hit the usage limit partway through its row.

Each spawned agent of a run is now judged on its own, by what earlier agents of the same row spent:

- Every status line sample shares the five-hour window's rise among the sessions active on the account, as the measured rates already do.
  Each share is added to the session's entry in a new machine-wide agent usage log (`agent-usage.json` beside the session ledger).
  The entry records the session's account, kind (its row name), run recipe and run profile, and is kept for 30 days.
- To get the recipe and profile to the status line, the engine is told the worktree's run identity through a new `shuttleengine.Worktree.Run`.
  `hubgeom.EngineWorktree` reads it from the run's `_lym/usage/run.json`.
  A launch of a run passes it to `lym claude statusline` as `--recipe` and `--profile`, and the session ledger entry carries both.
- Before a launch, each candidate account looks up the ended earlier sessions of the same row that ran on it in runs of the same recipe and profile.
  If there are at least `claude.pacing.estimate_minimum_runs` of them (default 3), the estimate is the mean points and mean duration of the newest of them, at least ten.
  The new session then adds that estimate in place of its rate.
  If the session is estimated to run past a window's reset, only the share it spends before the reset counts.
- With an estimate, the five-hour forecast must stay within `claude.pacing.five_hour_target`.
  The seven-day forecast must also stay within its limit, after converting the estimate at the account's measured seven-day points per five-hour point.
  The refusal names the estimate, such as `five_hour forecasts 100% with the session estimated at 50 points from 3 earlier runs, over the target of 95%`.
- A row with fewer earlier sessions, a session of no run and a run with no identity record yet fall back to the old rate forecast.
  A launch refused on every account waits for room exactly as a refused launch did before, through the existing launch-room wait.

## Design decisions

- **Points are kept per account.** One agent spends a different share of each plan's window, so an account's estimate counts only sessions that ran on that account.
  This means each account has to build up its own history before estimates apply there.
- **The estimate is a mean, not a maximum.** A maximum over the newest runs would let one outlier refuse a row for a month.
  The five-hour target's margin under the limit absorbs ordinary spread.
- **The share is measured from the existing samples.** It is not converted from the run usage records' token counts or cost.
  The window's limit is in percentage points, and no measured conversion from tokens or dollars to points exists.
  The sample log already attributes points to active sessions, so the log reuses that sharing rule.
- **A session counts as ended once its newest sample is older than the ten-minute active span.**
  So a running session never counts toward its own row's estimate.
- **The pick order's `window_room` factor still scores by rate.** The estimate decides admission and the shown forecast; it does not reorder admitting accounts.
- Dobby's reservation at a run's start usually comes before the run's identity record is written, so that first judgment uses the rate.
  Every later launch in the run is judged by its row's estimate.

## Not run

No test of this change has been run.
The new and changed cases are rows or assertions in existing tests:

- `TestAccountForecast_Refusal`: estimate refuses, estimate admits, too few runs of the kind, share before the reset, seven-day limit.
- `TestClaude_RecordStatusLineStampsTheLedger`: the agent usage log's points, first and last sample, and the ledger entry's recipe and profile.
- `TestClaude_ReserveLaunchRoom`: a new subtest where an account with no room for the row's estimate is passed over, and another profile's runs estimate nothing.
- `TestLoadConfig`: the template value.

To check by hand:

- After deploying, look at `agent-usage.json` under `claude-accounts` in the per-user lym state directory once a run has worked for a few minutes.
  Its entries should carry the run's recipe and profile.
- A session launched by this build passes `--recipe` and `--profile` to its status line.
  An older binary taking over a running session's status line after a revert rejects those flags until the session is relaunched.

## Merge danger

**Door:** two-way
**Blast radius:** claudeengine
