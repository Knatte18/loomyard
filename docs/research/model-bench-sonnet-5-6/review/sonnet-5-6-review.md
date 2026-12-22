---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: internal/shuttleengine/claudeengine/forecast.go#fitRefusal
    summary: A launch can wait forever, because the fit check refuses an unused, idle account when the session's rate over its expected time exceeds the bound by itself.
    fix: "In `fitRefusal`, never refuse a window that nothing has used and nothing burns: add `window.used > 0 || window.burn > 0` to the refusing condition, and state in its doc comment that such a window admits because no wait could give more room. Add a row to the table of `TestAccountForecast_FitRefusal` with an unused window, no active launch, the `eightAnHour` samples on a window that resets after their reading, and an expected time long enough to forecast over 95%, wanting no refusal; keep the existing refusal rows, whose windows are used. Unverified: that the new row fails without the condition."
    origin: lens:code-correctness
  - id: F2
    severity: MEDIUM
    class: scope
    location: internal/shuttleengine/claudeengine/launchroom.go#ReserveLaunchRoom
    summary: The first agent of a dobby-started run is never judged by its expected time, because a pending reservation made with no expected time admits it at once.
    fix: "In `ReserveLaunchRoom`, when `expected > 0`, do not return early on `ledger.holdsPending`: judge the launch through `admitAndReserve` over `ledger.withoutPending(hub, name)` with `expected`, as every other launch is, so a reserved account that lacks room is passed over or the launch waits. Keep the early admit for `expected == 0`. A refusal must leave the old reservation in the ledger or drop it deliberately, and the doc comment of `ReserveLaunchRoom`, `claudeengine/doc.go` and the two sentences in `docs/reference/claude-accounts.md` about the first launch of a dobby-started run must say what the code then does. Add a case to `TestClaude_ReserveLaunchRoom` under `AReservationNoLaunchTookIsTheLaunchsRoom` for a known time the reserved account cannot hold. Update the change description's sentence about the first launch."
    origin: lens:code-scope
  - id: F3
    severity: MEDIUM
    class: scope
    location: internal/webstercli/wiring.go#wireHub
    summary: The webster runner sets no launch estimate and no session-end recorder, so the row agents it spawns (recover-batch, fix-verify, fix-plan) are never judged by an estimate and add no span.
    fix: "In `wireHub`, after `runner.SetPause(pauseGeom)`, set `runner.SetSessionEnd(shedadapters.UsageRecorder(loc, hubgeom.UsageHistoryPath(loc), shuttleengines.RecordReaders(fabricengine.ConfigDirs(loc))))` and `runner.SetLaunchEstimate(shedadapters.LaunchEstimator(loc, hubgeom.UsageHistoryPath(loc)))`, as `internal/loomcli/wiring.go` does; leave `wireStandalone` alone. This also makes those sessions write usage records. Unverified: that importing `internal/shedadapters` into `internal/webstercli` creates no import cycle and passes the package's import rules; check with `go build ./internal/webstercli`."
    origin: lens:code-scope
  - id: F4
    severity: MEDIUM
    class: design
    location: internal/shedadapters/sessionusage.go#recordSessionSpan
    summary: A resumed session that ends done adds only its resumed segment as a full session span, which lowers the median and lets an agent start with too little room.
    fix: "A resume starts a new run record, so its `StartedAt` is the resume's time. Carry a `Resumed bool` on `shuttleengine.SessionEnd`, set where the run's session was started by a resume, and make `recordSessionSpan` add no span for it. Resumes come from `resumeInterrupted` in `internal/shuttleengine/crashresume.go`, the PR-Review session in `internal/landingshed/prsession.go` and the sampler in `internal/loomshed/samplersession.go`; check `relaunch.go` and `accountrelaunch.go` too, and whether they keep the run's `CreatedAt`, in which case their span is whole and stays. The flag must be persisted in `RunState`, so an attached or stopped run still has it. Add a row to `TestLaunchEstimator` for a resumed session. Unverified: which of those resume paths create a new run record; I did not read the start path that writes `CreatedAt` for a resume."
    origin: handler
  - id: F5
    severity: MEDIUM
    class: consistency
    location: docs/reference/claude-accounts.md:136
    summary: Older text still says the five-hour target bounds the forecast over the horizon only, so a fresh window is spent from its start, which no longer holds for a launch with a known expected time.
    fix: "At each of these sites, say the statement holds for a launch whose expected time is unknown, and that a known time also holds the five-hour target to the session's expected end or the reset: `docs/reference/claude-accounts.md` lines 136-137 and 142-150; the comments of `five_hour_target` and `horizon` in `internal/shuttleengine/claudeengine/template.yaml` (lines 24 and 28); the `FiveHourTarget` and `Horizon` comments in `internal/shuttleengine/claudeengine/pacing.go`; the horizon sentences in `internal/shuttleengine/claudeengine/doc.go` near lines 139-143; `docs/overview.md` lines 533-534."
    origin: lens:code-affected-set
  - id: F6
    severity: MEDIUM
    class: consistency
    location: _lym/landing/summary.md
    summary: The change description says a session shorter than the horizon is judged as before, but the fit check can refuse it on the seven-day window, which the horizon forecast never refuses below its limit.
    fix: "In the `## Design decisions` bullet on the fit check, replace the sentence `A session shorter than the horizon is judged as today, so the change never admits a launch today's forecast refuses.` with: `The change never admits a launch the horizon forecast refuses. For a session shorter than the horizon the five-hour judgment is unchanged, but the seven-day window can now refuse it when it would pass its limit before the session ends.` Keep the surrounding lines."
    origin: handler
  - id: F7
    severity: LOW
    class: consistency
    location: internal/lymdirs/doc.go:23
    summary: The package doc says `UsageDirName` sits under a worktree's tracked `LymDirName`, but it now also sits under the hub's board-level `.lym`.
    fix: "After the sentence ending `they sit under a worktree's tracked LymDirName.`, add the line `UsageDirName also sits under the hub's board-level .lym.`"
    origin: lens:code-affected-set
  - id: F8
    severity: NIT
    class: design
    location: internal/shedadapters/sessionusage.go#currentRunRow
    summary: An unreadable status file at launch time logs that the session usage row is recorded empty, although the launch estimate records nothing.
    fix: "Change the warning in `currentRunRow` to one true for both callers, such as `shedadapters: read the run status failed; taking the run's row as unknown`."
    origin: lens:code-correctness
---

The history and estimate wiring and the fit arithmetic read correctly for the ordinary cases.
The fit check has no floor, so a long or fast-burning key can block its own launches permanently, and several agent launches escape the check or skew its input.
I ran no build or test, as the focus directive forbids gate calls and `go test`.

### [BLOCKING] A launch can wait forever on idle accounts

**Location:** `internal/shuttleengine/claudeengine/forecast.go#fitRefusal`

**Issue:** An unused window forecasts `(burn + rate) × min(expected, window length)`.
At 25 points an hour and 4 expected hours that is 100 %, over the 95 % target, with nothing running.
No reset changes the state, the estimate is read once before the wait loop, and the key gains no new span while none of its sessions can start.

### [MEDIUM] The first agent of a dobby-started run is never judged

**Location:** `internal/shuttleengine/claudeengine/launchroom.go#ReserveLaunchRoom`

**Issue:** `ReserveAccount` passes an expected time of 0, and `ReserveLaunchRoom` admits on the pending reservation without a fit check.
The answer key says to judge every spawned agent.

### [MEDIUM] Webster's own spawns are never estimated or recorded

**Location:** `internal/webstercli/wiring.go#wireHub`

**Issue:** The runner sets neither hook, while its recovery and fixer agents carry the Master row's name and ask for account room.

### [MEDIUM] Resumed segments enter the history as whole sessions

**Location:** `internal/shedadapters/sessionusage.go#recordSessionSpan`

**Issue:** `waitForAccountRoom` skips a resume, but `recordSessionSpan` records any session that ended done.
A short resumed tail pulls the median of its recipe, profile, row and role down.

### [MEDIUM] Pacing text is stale for a launch with a known time

**Location:** `docs/reference/claude-accounts.md:136`

**Issue:** The doc, the shipped config template comments, `pacing.go`, the engine's package doc and `docs/overview.md` still describe the horizon as the only bound.

### [MEDIUM] The change description overstates what is unchanged

**Location:** `_lym/landing/summary.md`

**Issue:** With a seven-day window at 99.5 % and 5 points an hour of burn, a 30-minute session is refused by the fit check but admitted by the horizon forecast.

### [LOW] `lymdirs` package doc is incomplete

**Location:** `internal/lymdirs/doc.go:23`

**Issue:** It places `UsageDirName` only under a worktree's tracked directory.

### [NIT] Warning text names the wrong action

**Location:** `internal/shedadapters/sessionusage.go#currentRunRow`

**Issue:** The launch estimate reuses the recorder's warning.

## Rejected

- The history is a new store and does not read the earlier runs' usage records (code-scope, LOW): spans of earlier sessions are records of earlier runs, and an empty history falls back to today's forecast as the answer key asks.
