# Admit a launch on an account by its agent's expected use

## What changes

A fresh launch that waits for account room was judged by the account's forecast burn alone.
An agent admitted late in a five-hour or weekly window could meet the usage limit partway through its row.

Each such launch now carries an estimate of how long its agent stays active.
The estimate is the median, over the newest archived runs of the same recipe, profile and row,
of the time that run's sessions of the row were active.
An account admits the launch only when both windows have room for the session burning at its measured rate for that time,
capped at each window's reset:
the five-hour forecast may not pass `claude.pacing.five_hour_target`, and the seven-day forecast may not pass 100 %.
When no account has room, the launch waits as a refused launch does.

A row with fewer than three earlier runs, a launch no row spawns, and a window where the session has no measured rate
are judged as before.

## Design decisions

- The estimate is set on the launch's spec (`Spec.ExpectedActiveTime`) by an estimator the runner is told,
  so the Claude engine judges it without reading run records.
  `reportcli.ActiveTimeEstimator` builds the estimator and is wired where loom and batten build their runner.
  `reportengine.ExpectedRowActiveTime` computes the median from the usage records of the archive tags.
- The estimate is the row's active time, not tokens or cost,
  because the account windows are percentages that the forecast already converts from time through measured rates.
- Matching ignores whether the earlier run landed, since the median absorbs a short cancelled run.
  The newest 20 matching runs among the newest 200 archive tags are read.
  The minimum of three runs and both caps are constants in `reportengine`, not config keys.
- The seven-day window refuses a session only when the launch carries an estimate;
  without one it still refuses only a window at its limit.
- The account order and the pick factors are unchanged; only which accounts admit the session changes.
  The first launch of a run dobby starts is reserved with no estimate, as before.
- Docs updated: `docs/reference/claude-accounts.md`, the `claudeengine`, `shuttleengine`, `reportengine` and `reportcli` package docs,
  and the `pacing.five_hour_target` text of `claude.yaml`'s template.

## To check by hand

No test of the change has been run: this change was made without a test run, and `go build` and `go vet` of the touched packages passed.

- New tests: `TestExpectedRowActiveTime` in `internal/reportengine/sessiontime_test.go`, a new file for the new estimate, which no existing test covers.
  Three rows were added to the table of `TestAccountForecast_Refusal` in `internal/shuttleengine/claudeengine/forecast_test.go`, in the existing admission test; they assume the fixtures' five-hour reset is at least three hours away.
- Nothing tests the wiring: that the runner's estimator is called in `waitForAccountRoom` and that loom and batten set it.
- Estimates read git history once per launch's first ask, under a records repository the hub may hold large;
  check the cost on a hub with many archive tags.

## Merge danger

**Door:** two-way
**Blast radius:** shuttle
