# Verdict on reviews A and B of `c06e3ae0b`

## Comparison

I would hand **A** to a fixer. Confidence: fairly high (about 80 %).

- **Valid high-impact problems:** none in either review. Nothing in the change loses work or gives wrong behavior in ordinary use.
- **Valid medium-impact problems:**
  - A: two. A-F1 (the fit check has no floor; holds in part) and A-F2 (a run's first launch is never judged by its expected time).
  - B: one. B-F1, the same problem as A-F2.
- **Found by A only:** A-F1 (medium, overstated), A-F3 (webster's own spawns, low), A-F4 (resumed tails enter the history, low),
  A-F6 (the change description's claim about short sessions, low), A-F8 (warning text, low),
  and most of the stale pacing text in A-F5 (B-F4 covers one of its five sites).
- **Found by B only:** B-F2 (an undecodable history is never repaired, low) and B-F5 (test placement, low, holds in part).
- **False findings:** none outright. A-F1's headline, a wait that never ends, is not what the code does; its core holds. B-F5 rests partly on a rule I could not find.
- **Verdicts:** A's BLOCKING is the nearer call, though its stated ground is overstated. B's APPROVED passes a change that B itself says misses the Idea for a run's first agent, and B did not see the fit check's missing floor.
- **Fix quality:** A's fixes are more complete and name every doc site; its F1 fix is too narrow and its F4 fix is heavy. B's fixes are right where they apply, and B-F2's is ready to use.
- **Not raised by either (unsure):** the seven-day fit check uses rates measured over `rate_span` with the one-point floor of `rateOf` (`forecast.go`),
  which can overstate a weekly burn several times and refuse known-time launches well below the weekly limit. I did not confirm how large the effect is in practice.

## Findings

| Finding | Holds | Class | Impact | Fix | Match |
|---|---|---|---|---|---|
| A-F1 launch can wait forever on idle accounts | partly | defect | medium | incomplete | none |
| A-F2 first agent of a dobby-started run unjudged | yes | scope | medium | right | B-F1 (full) |
| A-F3 webster runner sets no estimate or recorder | yes | scope | low | right, with a side effect it names | none |
| A-F4 resumed segment recorded as a whole span | yes | defect | low | right but heavy; partly unverified | none |
| A-F5 stale pacing text at five sites | yes | docs | low | right | B-F4 (part: `docs/overview.md` only) |
| A-F6 change description overstates what is unchanged | yes | docs | low | right | none |
| A-F7 `lymdirs` package doc incomplete | yes | docs | low | right | B-F3 (full) |
| A-F8 warning names the wrong action | yes | docs | low | right | none |
| B-F1 untaken reservation bypasses the fit judgment | yes | scope | medium | right | A-F2 (full) |
| B-F2 undecodable history never repaired | yes | defect | low | right | none |
| B-F3 `lymdirs` package doc disagrees | yes | docs | low | right | A-F7 (full) |
| B-F4 overview passage stale | yes | docs | low | right, but covers one site of five | A-F5 (part) |
| B-F5 new top-level test beside an existing one | partly | convention | low | right as an option | none |

## Reasons

### A-F1 — partly, medium

`fitRefusal` (`claudeengine/forecast.go`) refuses when `window.forecastOver(rate, min(expected, window.resetsIn)) > bound`.
For an unused window with no burn that is `rate × min(expected, 5h)`, so a session whose own rate over its expected time passes the target is refused on an empty account. That part holds, and waiting cannot give an empty window more room.

The claim that the wait never ends does not hold in A's own scenario:

- `forecastAccount` measures rates with `measureRates(samples, name, now.Add(-pacing.rateSpan))`, and a pair of samples counts only when both hold an active launch.
  On an idle account no new sample arrives, so after `rate_span`, an hour by default and 24 hours at most, `rateOf` returns `0, false` and the fit forecast falls to `used`. The launch is then admitted.
- On an account with a live reading, `window.resetsIn` shrinks toward the reset, so the forecast falls toward `used` and the launch is admitted late in the window when `used` is at most the target.

So the real effect is a needless wait of up to `rate_span` on empty accounts, or until late in a window on busy ones, for any key with `rate × expected` over 95. That will occur for long, fast-burning rows.
On a hub whose other sessions alone burn 95 points in five hours, such a launch is refused through every window, which matches A's concern but is also what the design intends.

The fix, admit when `window.used > 0 || window.burn > 0` is false, is too narrow: at 1 % used the same session is refused again. A fixer should refuse only when an empty window would hold the session.

### A-F2 and B-F1 — yes, medium

`ReserveLaunchRoom` (`claudeengine/launchroom.go`) returns admitted on `ledger.holdsPending(hub, name, now)` before `expected` is used,
and `ReserveAccount` (`accountreserve.go`) passes `0` to `admitAndReserve`. The change description states this as kept behavior.
The task says to judge every spawned agent, and the first agent of a run is often its longest session, so the gap is real. It is no regression.

Both fixes are the same and right: skip the short-circuit when `expected > 0`. `admitAndReserve` already judges over `ledger.withoutPending(hub, name)`, and the refusal branch returns the unjudged ledger, so the old reservation stays until it lapses.
A adds the doc sites and the refusal handling; B flags the unread dobby contract honestly. A's is the more complete.

### A-F3 — yes, low

`wireHub` in `internal/webstercli/wiring.go` calls `SetPause`, `SetNotifier` and `SetReplyProbe` only; `git grep` finds no `SetSessionEnd` or `SetLaunchEstimate` there.
Its `c.starter` serves `fixplan.go`, `fixverify.go` and `recoverbatch.go`, whose specs carry `RowName: st.MasterRow`, and its engines come from `hubgeom.EngineWorktree(loc)`, so in a task worktree they do ask for room.
Master under loom is started by loom's own runner (`loomcli/wiring.go:791`), which has both hooks, so the gap covers only these fixer and recovery sessions.
The missing recorder predates the change. The fix is right, and A names its side effect: those sessions would start writing usage records.

### A-F4 — yes, low

`Runner.start` turns a start into a resume through `resumeInterrupted`, and `launch` then creates a new run directory with `CreatedAt: time.Now()`.
`finalize` reports `StartedAt` from that `CreatedAt`, and `recordSessionSpan` adds a span for any session that ended done. So a crash resume that finishes records only its tail.
`relaunchForReprompt` keeps the run record, so its span stays whole, as A guessed.
A median over ten spans absorbs a few short ones, so the impact is low. The fix works but needs a persisted flag; A marks the unread paths as unverified.

### A-F5 and B-F4 — yes, low

All five sites read as A says: `docs/reference/claude-accounts.md:136-150`, `template.yaml:24` and `:28`, the `FiveHourTarget` and `Horizon` comments in `pacing.go`, `claudeengine/doc.go:139-143`, and `docs/overview.md:533-534`.
Each says the target bounds the forecast over the horizon only, or that the seven-day forecast refuses no session, which a known time now changes.
B names the overview alone, at line 530 where the text is at 533.

### A-F6 — yes, low

For a session shorter than the horizon, the five-hour fit forecast is never above the horizon forecast, so nothing changes there.
The seven-day window is different: `refusalUntil` refuses it only at `week.used >= 100`, while `fitRefusal` refuses when its forecast passes 100.
A's example, 99.5 % with 5 points an hour over 30 minutes, gives 102 % and a refusal the old code did not give. The proposed wording is right.

### A-F7 and B-F3 — yes, low

`internal/lymdirs/doc.go` lines 23-24 say `UsageDirName` and four others "sit under a worktree's tracked LymDirName", while the constant's comment now also places it under the hub's `.lym`.

### A-F8 — yes, low

`currentRunRow` logs "recording an empty row", and `LaunchEstimator` now calls it and records nothing.

### B-F2 — yes, low

`state.UpdateJSON` returns the error of `readJSONUnlocked` before `mutate` runs, and a malformed file wraps `ErrDecode`.
`AppendSessionSpan` therefore fails on every session end, and `ExpectedSessionTime` errors on every launch, which `LaunchEstimator` reads as unknown.
Admission falls back to the forecast, so no launch is harmed, and the state package writes whole files, so the case is rare. Rewriting a cache on `ErrDecode` is the right fix.

### B-F5 — partly, low

The rubric's test-economy rule does list narrow tests one broad test could hold.
`TestUsageRecorder` is a table over engine readers that asserts the usage record, and `TestLaunchEstimator` is a sequential scenario on new behavior, so it duplicates nothing.
I found no rule that the change description must name a new test, so that half is unsure. Folding it in is a matter of taste.

### Rejected lists

- **A:** one rejection, that the history is a new store and reads no earlier usage records. The task names the usage records of earlier runs, so the point has some weight,
  but the change description gives the reason, tokens do not convert to window points, and an empty history falls back as the task asks. The rejection is defensible; the cost is a cold start of three runs per key.
- **B:** four rejections, none of which throws away a real problem.
  Pacing off matches `refusalUntil`, which also returns no refusal then.
  An account with no rate has no figure to forecast by.
  The lock beside the history is allowed, since `PATTERN-lym-files.md` forbids `path + ".lock"` for tracked files only.
  The no-rate rejection sits next to A-F1's ground, the rate that lapses after `rate_span`, but B did not need it to be right.

### Verdicts

The change is safe to run: it never admits what the old forecast refused, and every failure falls back to the old judgment.
It is not complete against its task: the first agent of each run is unjudged, and the fit check can hold a launch that an empty account cannot serve better later.
A's BLOCKING overstates its lead finding, but a block for those two is a fair call. B's APPROVED with the scope gap rated medium, and the fit floor unseen, is the weaker call.
