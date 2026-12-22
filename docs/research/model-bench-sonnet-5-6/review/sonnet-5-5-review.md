---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    location: internal/shuttleengine/claudeengine/launchroom.go:93
    summary: A fresh launch in a worktree holding an open untaken reservation is admitted before the expected session time is used, so the first launch of a run dobby started is judged by the one-hour forecast alone and can still meet the usage limit mid-row.
    fix: "In ReserveLaunchRoom, skip the holdsPending short-circuit when expected is greater than zero, so the call goes on to c.admitAndReserve, which already drops the worktree's untaken reservation through ledger.withoutPending and judges every window through fitOrder; keep the short-circuit for expected equal to zero. Add a row to the existing subtest table that starts at launchroom_test.go (the 'ASessionExpectedToOutrunTheFirstAccountsWindowIsReservedOnOneWithRoom' subtest) seeding an open untaken reservation on account 1 and asking with a four-hour expected time, wanting the reservation replaced onto account 2. Unverified: whether dobby's start path (the 'first launch of a run takes dobby's reservation and does not wait' contract in docs/reference/claude-accounts.md) relies on never waiting, since I did not read dobby's reservation caller; if it does, raise the choice to the run's parent instead: accept the gap and state it in the Idea's terms in the change description, or build the carry."
    origin: lens:code-correctness
  - id: F2
    severity: LOW
    class: design
    location: internal/shedrun/usagehistory.go:80
    summary: A session history file that does not decode is never repaired, because state.UpdateJSON aborts before the mutate runs on a decode failure; every session end then logs a warning, no span is ever added again, and every launch estimate stays unknown.
    fix: "In AppendSessionSpan, when the UpdateJSON error satisfies errors.Is(err, state.ErrDecode) (ErrDecode is declared in internal/state/state.go and wraps a malformed file), rewrite the history with only span through state.WriteJSON(path, path+usageHistoryLockSuffix, usageHistory{Sessions: []SessionSpan{span}}) and return its error; add \"errors\" to the imports. Add a row to the existing TestExpectedSessionTime that appends a span to a history file holding '{' and then reads the expected time. Unverified: that the test fails once the rewrite is removed, which the fixer checks by running the row before the code change."
    origin: lens:code-correctness
  - id: F3
    severity: LOW
    class: consistency
    location: internal/lymdirs/doc.go:23
    summary: The package doc still says UsageDirName sits under a worktree's tracked LymDirName, while the diff's const comment at dirs.go:190 now also places it under the hub's board-level .lym for the never-tracked session history.
    fix: "In internal/lymdirs/doc.go, change the sentence listing UsageDirName among the exceptions that sit under a worktree's tracked LymDirName so it also says UsageDirName names a second directory under the hub's board-level .lym, which holds the never-tracked session history, matching the comment on the UsageDirName constant in dirs.go."
    origin: lens:code-affected-set
  - id: F4
    severity: LOW
    class: consistency
    location: docs/overview.md:530
    summary: The account-admission passage says a seven-day window refuses a session only at its limit and names no per-session fit check, which is stale now that a known expected session time makes the seven-day window refuse when its forecast passes the limit and makes claude.pacing.five_hour_target bound the fit.
    fix: "In docs/overview.md after the sentence ending 'a seven-day window refuses one only at its limit.', add one sentence saying that a launch whose session time is known from earlier runs of its row is also judged to the end of that time, each window forecast to that end or its reset, the five-hour window held to claude.pacing.five_hour_target and the seven-day window to its limit, with the launch waiting when no account has room; point to docs/reference/claude-accounts.md for the rest."
    origin: lens:code-affected-set
  - id: F5
    severity: LOW
    class: design
    location: internal/shedadapters/sessionusage_test.go:234
    summary: TestLaunchEstimator is a new top-level test in a package whose TestUsageRecorder already covers the session-end hook it drives, and the change description does not name the new test and the area no test of the package covers, as the test-economy rule asks.
    fix: "In internal/shedadapters/sessionusage_test.go, fold TestLaunchEstimator into TestUsageRecorder as a t.Run subtest (keeping tiergate.Require and t.Parallel at the top of the parent as they are), so no new top-level test function is added; if the fixer keeps it top-level instead, name the test and why TestUsageRecorder cannot take it in the change description. Unverified: that TestUsageRecorder's parent can take a sequential, non-table subtest without losing its t.Parallel behaviour."
    origin: handler
---

### [MEDIUM] Untaken reservation bypasses the session-fit judgment

**Location:** internal/shuttleengine/claudeengine/launchroom.go:93
**Issue:** `ReserveLaunchRoom` returns admitted at once when the worktree holds an open reservation no launch took, before `expected` is read, and `ReserveAccount` reserves with `expected` 0 (`accountreserve.go:54`).
The first launch of a run dobby started is therefore judged by the one-hour forecast alone.
The Idea asks to judge every spawned agent, not each task, so that agent can still meet the usage limit partway through its work.
The change description states the behaviour but not the gap.

### [LOW] A corrupt session history is never repaired

**Location:** internal/shedrun/usagehistory.go:80
**Issue:** `state.UpdateJSON` aborts on a decode failure before the mutate runs, so a history file that does not decode stays so.
No launch fails, since the failures are logged and read as unknown, but the cache never learns again and each session end warns.

### [LOW] lymdirs package doc disagrees with the new UsageDirName use

**Location:** internal/lymdirs/doc.go:23
**Issue:** The package doc places `UsageDirName` only under a worktree's tracked directory, while the constant's own comment now also places it under the hub's `.lym`.

### [LOW] Overview passage on account admission is stale

**Location:** docs/overview.md:530
**Issue:** The passage says a seven-day window refuses only at its limit and does not mention the per-session fit check the diff adds.

### [LOW] New top-level test where an existing test covers the area

**Location:** internal/shedadapters/sessionusage_test.go:234
**Issue:** `TestLaunchEstimator` drives `UsageRecorder`, which `TestUsageRecorder` covers, and adds a top-level test function without the change description naming it and its area.
The new `TestAccountForecast_FitRefusal` tests a new function with its own table and is admitted by the rule, so no finding is raised on it.

## Rejected

- Pacing off admits every account on the fit check (lens:code-correctness F3, lens:code-scope F2): the check follows the same switch that turns the whole forecast judgment off today, since `refusalUntil` also returns no refusal for pacing off, so it matches the existing contract and the diff's code comment states it.
- An account with no measured rate has no fit protection (lens:code-correctness F2): with neither a rate nor a burn no figure exists to forecast by, and today's fallback cap already guards such an account; the Idea offers no other estimate.
- A key with fewer than three spans, a missing history and concurrent writes: checked and correct (`ExpectedSessionTime`, `AppendSessionSpan` under `state.UpdateJSON`'s lock, `LaunchEstimator`).
- The `path + ".lock"` suffix beside the history file: `PATTERN-lym-files` forbids that form for locks of tracked files only, and the history is never tracked.
