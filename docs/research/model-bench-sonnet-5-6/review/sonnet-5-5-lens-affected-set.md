```yaml
lens: code-affected-set
outcome: reported
```

**Lens: code-affected-set. Per change, the set I found and whether it is covered.**

1. **`LaunchRoomKeeper.ReserveLaunchRoom` gains `expected`** (covered).
   - Implementers: `claudeengine.Claude` and the `roomEngine` test fake.
   - Callers: `waitForAccountRoom` and `launchroom_test.go`.
   - `claudeengine/accountreserve.go` passes `0` for the run-start reservation.
   - `go vet` on the shuttleengine, claudeengine, battencli, gatecli, loomcli and shedadapters packages came back clean, tests included.
   - `internal/shuttleengine/doc.go` and `claudeengine/doc.go` carry the new text.

2. **`UsageRecorder` gains `historyPath`, and `LaunchEstimator` and `SetLaunchEstimate` are new** (covered).
   - Every `SetSessionEnd(...UsageRecorder` site is paired with `SetLaunchEstimate`: `battencli/drive.go`, `battencli/wire.go`, `gatecli/cardfixer.go`, `loomcli/looparm.go` and `loomcli/wiring.go`.
   - The other `SetSessionEnd` calls are in `shuttleengine` tests with local fakes and need no estimator.

3. **New history file and `hubgeom.UsageHistoryPath`** (partly covered).
   - `PATTERN-lym-files.md` lists the history among the `.lym` caches, `hubgeom/doc.go` names the new function, and the `UsageDirName` const comment is extended.
   - `hubgeom` already imported `shedrun` in `spawnorder.go`, so the new import adds no layering break.
   - The `path+".lock"` lock sits beside a never-tracked file. The rule against that form is in the tracked-file section, so it is no violation.
   - Gap: see finding 1.

4. **Fit judgement in `fitRefusal` and `fitOrder`** (partly covered).
   - `docs/reference/claude-accounts.md`, `claudeengine/doc.go`, the `forecast.go` header and the tests are updated.
   - Gap: see finding 2.

5. **Declared PATTERN changes and commit trailers** (covered).
   - The directive declares no PATTERN change, and the `PATTERN-lym-files.md` edit is consistent with the code.
   - The one commit in range has no `Pattern-Departure:`, `Loosened-Check:` or `Root-Cause:` trailer, and needs none.
   - No document the diff adds or changes names the tooling.

**Findings**

1. **LOW, consistency.** `internal/lymdirs/doc.go:23-24` still says `UsageDirName` is an exception that "sit[s] under a worktree's tracked LymDirName". The diff now also uses it under the hub's board-level `.lym`, for the never-tracked history. The diff added that second use to the const comment at `internal/lymdirs/dirs.go:190-193` and left the package doc unchanged. The package doc and the const comment now disagree.

2. **LOW, consistency.** `docs/overview.md:530-535` (the `beam.account` / `auto` passage) describes admission as the five-hour forecast refusing "a session close to its limit" and a seven-day window refusing "only at its limit". It does not mention the new per-session fit check. Under a known expected time, a seven-day window now refuses when its forecast passes the limit, not only when it is already at it. The same passage lists the `claude.pacing.*` tuning keys without noting that `claude.pacing.five_hour_target` now also bounds the fit. The diff only touched `docs/reference/claude-accounts.md`, so this overview passage is now stale.

**Tool calls (3 of 6)**
1. A grep for `ReserveLaunchRoom`/`LaunchRoomKeeper`, `UsageDirName`/`"usage"` and `session-history`/`UsageHistory` across the repo, to find every implementer, caller and doc that touches the changed signatures and file.
2. A grep of `PATTERN.md` and `pattern/*.md` for lock-path rules, and of `docs/` for usage-history and `five_hour_target` mentions, because my context had neither.
3. A read of `lymdirs/doc.go:15-30`, `docs/overview.md:522-545` and the history lines in `claude-accounts.md`, because my context lacked the text around those hits.
4. A grep for `shedrun` imports in `hubgeom` and for any import-enforcement test, to check that the new `hubgeom` → `shedrun` import is not a layering break.

I created no throwaway repositories.
