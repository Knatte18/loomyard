```yaml
lens: code-scope
outcome: reported
```

Task: code-scope lens, tracing each diff change to the board entry's goal points and each goal point to the changes that build it.

**Goal points** (the record has no `Added after Discussion` entries)
- **G1:** before every spawned agent's launch, estimate its usage from earlier runs of that row, recipe and profile.
- **G2:** admit it on an account only when the window has room for that estimate before its limit.
- **G3:** with no room anywhere, the launch waits as a refused launch does, so no agent starts work it cannot finish.
- **G4:** a row with too few earlier runs falls back to today's forecast.

**Per change**

| Change | Traces to |
|---|---|
| Session history store (`usagehistory.go` and its test, `shedrun/doc.go`, `hubgeom/usagegeom.go` and `doc.go`, `lymdirs` comment, `PATTERN-lym-files.md`) | G1 (the path, comment and pattern edits are forced) |
| Span recording in `UsageRecorder`, and its test | G1 |
| `LaunchEstimator`, `SetLaunchEstimate`, new `ReserveLaunchRoom` signature, wiring in loomcli, battencli and gatecli, tests | G1 |
| `fitRefusal`, `fitOrder`, the `expected` argument to `admitAndReserve`, tests | G2, G3 |
| `usageLimitPercentage` constant used in `weekSpent` | Forced by G2 |
| `claude-accounts.md`, `shuttleengine` and `claudeengine` `doc.go` | Forced |

No hunk is unrequested scope.

**Per decision**

| Decision | Built by |
|---|---|
| G1 | History, recorder, estimator and wiring, with gaps (findings 1–3) |
| G2 | Fit check, with a gap (finding 2) |
| G3 | Fit check plus the existing wait loop, with a gap (finding 2) |
| G4 | The three-span minimum in `ExpectedSessionTime` |

**Findings**

1. **MEDIUM, scope.** `internal/webstercli/wiring.go:200-215`
   - The webster runner sets neither `SetSessionEnd` nor `SetLaunchEstimate`.
   - `recover-batch`, `fix-verify` and `fix-plan` spawn cold agents from it (`internal/webstercli/cli.go:19`), with `RowName: st.MasterRow` (`websterengine/recoverbatch.go:365`, `planfixer.go:167`, `verifyfixer.go:244`).
   - Those row agents still ask for account room, but always with an expected time of 0, so they are never judged by an estimate (G1, G2).
   - Their sessions also never enter the history.
   - The commit message's "Every runner that records session usage also sets the estimate" leaves this runner out.

2. **MEDIUM, scope.** `internal/shuttleengine/claudeengine/accountreserve.go:54` and `launchroom.go` (`holdsPending`)
   - The first agent of a dobby-started run is never judged by its estimate. `ReserveAccount` passes `expected` 0, and `ReserveLaunchRoom` then admits on the pending reservation without a fit check.
   - That agent can start late in a window and hit the limit partway through, against "Judge every spawned agent, not each task" and "no agent starts work it cannot finish".
   - The commit message states this as "unjudged by its expected time, as before". No ruling in the record accepts it.

3. **LOW, scope.** `internal/shedadapters/sessionusage.go` (`recordSessionSpan`, `LaunchEstimator`)
   - G1 asks for the estimate "from the usage records of earlier runs". The diff reads none of them and builds a new per-hub `.lym` history that starts empty.
   - Runs recorded before this change, or on another machine, therefore count for nothing. Every row falls back to the forecast until three new sessions have ended done on that hub.

**Tool calls**
1. Grep for runner construction and hook setters in webstercli, weavercli, burlercli, shuttlecli and websterengine: the manifest listed the `NewRunner` sites but not which of them spawn row agents.
2. Read `webstercli/wiring.go:185-235` and grepped its cold-spawn verbs: the wiring and the verbs that reach it were not in the manifest.
