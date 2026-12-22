```yaml
lens: code-affected-set
outcome: reported
```

Lens code-affected-set: for each signature, output, file and behaviour the diff changes, check everything that calls, reads, asserts or describes it.

**The affected set, per change**

- **`LaunchRoomKeeper.ReserveLaunchRoom(spec, expected)`, the new signature.** There are two implementers, `claudeengine.(*Claude).ReserveLaunchRoom` (launchroom.go:64) and the test fake `roomEngine` (accountroom_test.go:31), and one production caller, `waitForAccountRoom` (accountroom.go:114). The direct test calls are at launchroom_test.go:275 and :351. Covered. No other engine implements the interface.
- **`admitAndReserve(..., expected, ...)`.** Two callers: accountreserve.go:54, which passes 0, and launchroom.go:97. Covered.
- **`Runner.SetLaunchEstimate` and the `launchEstimate` field.** Set at every site that sets `SetSessionEnd` with `UsageRecorder`: battencli/drive.go:583, battencli/wire.go:1392, gatecli/cardfixer.go:146, loomcli/looparm.go:208 and loomcli/wiring.go:758. Covered. The doc in shuttleengine/doc.go:111 is updated.
- **`shedadapters.UsageRecorder(l, historyPath, readers)`, the new signature.** The same five production callers and sessionusage_test.go:209 are updated. Covered.
- **New history file `&lt;Bolt&gt;/.lym/usage/session-history.json`.**
  - Path: `hubgeom.UsageHistoryPath` builds it from `fabriclayout.HubScratchDir`, `lymdirs.UsageDirName` and `shedrun.UsageHistoryFileName`, so no `.lym` literal appears. The cache list in PATTERN-lym-files.md:28, the `lymdirs.UsageDirName` doc (dirs.go:192) and the hubgeom and shedrun doc.go files are all updated. Covered.
  - Lock: it is `path + ".lock"` beside the file. Judged no finding. The rule against that (PATTERN-lym-files "Tracked-file locks") governs tracked files, the history is never-tracked under `.lym`, and fabricengine/mergestate.go:55 does the same for a `.lym` cache.
  - PATTERN-sole-parsers: the history format is not added to its list. See finding 3.
- **Fit check, `fitRefusal` and `fitOrder`, which now refuses on the seven-day forecast and on the five-hour forecast to the session's end.**
  - New text: claudeengine/doc.go:165-168, the forecast.go header line 5 and docs/reference/claude-accounts.md:193-205.
  - Older statements of the same rule that the diff left unchanged: claude-accounts.md:136-139 in the Admission section, and claudeengine/doc.go:140. See finding 1.
- **`usageLimitPercentage` constant.** It replaces only the literal in `weekSpent`. Literal `100`s for the same limit remain at pickorder.go:72, :101 and :104. See finding 2.
- **New reason text, `"... by the end of the session's expected ..."`, carried in `LaunchRoom.Reason` and `launchWait.Reason`.** Read by the account overview's wait line, which claude-accounts.md:207-209 describes generically. The only assertion is forecast_test.go:194/207. Covered.
- **Declared PATTERN changes.** The directive declares none. Only the PATTERN-lym-files.md background is edited, and that edit is consistent with the code. Nothing to land.
- **Commit messages.** The range has one commit, c06e3ae, "Bench input: spawn-fits-window round-1 code". It has no `Pattern-Departure:` or `Loosened-Check:` trailer, and none is needed for this lens: no departure, and no loosened assertion in a pre-existing test. In TestRunner_Start_WaitsForAccountRoom the rename only adds an assertion. Stencil wording does not apply, since no stencil is changed.

**Findings**

1. **LOW, consistency: claude-accounts.md:136-139 and claudeengine/doc.go:140.**
   - Both places still say, unqualified, that "The seven-day forecast refuses no session" and that the target "bounds the forecast over the horizon only".
   - With a known expected time, the diff's fit check now refuses a seven-day window forecast past 100% at the session's end (forecast.go:242-249). It also bounds the five-hour window to the session's end, not just the horizon.
   - So the Admission section contradicts the paragraph the diff adds at claude-accounts.md:193-205, and the engine doc's line 140 contradicts its own new lines 165-168.
   - Fix: qualify both statements as holding for a launch whose expected time is unknown, or point to the expected-time rule.

2. **NIT, consistency: pickorder.go:72, 101, 104.**
   - The diff names the usage limit `usageLimitPercentage` (forecast.go:29) but swaps it in only at `weekSpent`. `weeklySpendScore` and `roomScore` still write the same limit as the literal `100`.
   - PATTERN-code-conventions says a name or value that can go stale is one named constant, referenced everywhere.
   - Fix: use `usageLimitPercentage` at those sites.

3. **LOW, consistency: internal/shedrun/usagehistory.go, against pattern/PATTERN-sole-parsers.md:27.**
   - The diff adds a new on-disk format, the hub's session history. Its one writer is `AppendSessionSpan` and its one reader is `ExpectedSessionTime`.
   - The background says "A format another task adds joins this list with its sole parser", and the list is not updated.
   - Caveat: many `internal/state` caches are not on that list, so the rule may mean only formats with more than one would-be reader. That is why this is LOW rather than BLOCKING.
   - Fix: add "The hub's session history: `internal/shedrun`, through `ExpectedSessionTime`, with `AppendSessionSpan` its one writer", or settle that the list does not cover `.lym` caches.

**Rejected**

- The `path + ".lock"` lock beside the history file is not a PATTERN-lym-files violation, for the reason under the history-file entry above.

I created no throwaway repositories.

**Tool calls**

1. Read internal/lock/tracked.go and grepped for `path + ".lock"` precedents, to judge the history lock against the lock-path rule. The context lacked the lock helpers.
2. Grepped docs/reference/claude-accounts.md for admission text and the docs and pattern files for usage-directory mentions, to find the affected docs. The context held only the diff hunk.
3. Read claude-accounts.md:130-170, PATTERN-run-records.md's usage lines and docs/overview.md's usage lines, to check them against the new behaviour.
4. Grepped claudeengine/doc.go for seven-day claims and docs/overview.md for a `.lym` layout table, to find stale engine-doc statements and any layout table to update.
5. Grepped docs/overview.md again for `.lym` table rows, since the previous grep's pattern found none. None exist.
