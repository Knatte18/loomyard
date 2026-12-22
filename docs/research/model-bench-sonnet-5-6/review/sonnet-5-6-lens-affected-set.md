```yaml
lens: code-affected-set
outcome: reported
```

Task: code-affected-set lens. I traced what the diff's changes force outside the lines it touches.

**Set per change** (no go build or test run)

| Change | Set found | Covered? |
|---|---|---|
| `ReserveLaunchRoom` gains `expected` | `LaunchRoomKeeper` interface, `*Claude`, `roomEngine` fake, `waitForAccountRoom`, `launchroom_test` | covered |
| `admitAndReserve` gains `expected` | `ReserveAccount` (passes 0), `ReserveLaunchRoom` | covered |
| `UsageRecorder` gains `historyPath` | two `battencli` sites, `gatecli`, two `loomcli` sites, `TestUsageRecorder` | covered |
| New `SetLaunchEstimate` | every runner that sets `SetSessionEnd` | covered. The other `NewRunner` sites record no usage, as before |
| New admission rule (five-hour target and seven-day limit held to the session's end) | `claude-accounts.md` new paragraph, `forecast.go` header, `claudeengine/doc.go` near `ReserveLaunchRoom` | covered |
| Same rule | the older statements that the target or horizon alone bounds admission | **not covered**, finding 1 |
| New `UsageDirName` location under the board `.lym` | `dirs.go` const comment | covered |
| Same location | `lymdirs/doc.go` | **not covered**, finding 2 |
| New never-tracked history file | `PATTERN-lym-files.md`, `shedrun/doc.go`, `hubgeom/doc.go` | covered. No declared PATTERN changes, and the background edit matches the code |
| New refusal reason text | launch wait, stderr line, pick record; it names no config key and no denied step | covered |
| Stencils | none changed | n/a |
| Commit message | no trailers, and none needed for a departure or loosened check | covered |

**Findings**

1. **MEDIUM, consistency.** Location: `docs/reference/claude-accounts.md:136`.
   - **Summary:** Older text still says the five-hour target bounds the forecast over the horizon only, so sessions can run a window to its limit. For a session with a known expected time, `fitRefusal` now holds the target to the session's end or the window's reset.
   - **Stale sites:**
     - `docs/reference/claude-accounts.md:136-137` and `:142-150`: the target "bounds the forecast over the horizon only", and the forecast "reaches the reset only in the last hour".
     - `internal/shuttleengine/claudeengine/template.yaml:24` (`five_hour_target`, "bounds the forecast over claude.pacing.horizon only") and `:28` (`horizon`, "each five-hour window is spent from its start"). Users see these comments in their config.
     - `internal/shuttleengine/claudeengine/pacing.go:37-38` and the `Horizon` comment at `:55-56`.
     - `internal/shuttleengine/claudeengine/doc.go:139-143`: a fresh window "admits sessions as fast as its limit allows".
     - `docs/overview.md:533-534`: "a fresh five-hour window is spent from its start".
   - **Fix:** At each site, say that this holds for a launch with unknown expected time, and that a known time also holds the target to the session's end.
   - **Evidence:** `forecast.go:234-252` (`fitRefusal`), `accountreserve.go` (`fitOrder` runs when `expected > 0`), and the lines above as read.

2. **LOW, consistency.** Location: `internal/lymdirs/doc.go:23`.
   - **Summary:** The package doc lists `UsageDirName` among the names that "sit under a worktree's tracked LymDirName". The diff also places it under the hub's board-level `.lym`, and updated only the constant's comment.
   - **Evidence:** `lymdirs/doc.go:23-24` and the `dirs.go` hunk in diff 006.

Outside my lens: the fit check gives `claude.pacing.five_hour_target` a wider effect. That may bear on the change description's `## Merge danger` call and on `PATTERN-config-layers`' reinterpretation rule. I read that rule and do not judge the existing value's meaning as changed enough to file it.

**Tool calls**
1. Read `claude-accounts.md:128-160` and the `template.yaml` pacing keys, and searched for target and horizon statements: the manifest held only the doc's edited area.
2. Read `lymdirs/doc.go`, `leftovers.go` and `handover.go` around hub-scratch ownership: to check whether a new directory under the board `.lym` breaks a listing or removal rule (it does not).
3. Read `pacing.go`, `claudeengine/doc.go`, `accountreserve.go`, `docs/overview.md` and `PATTERN-config-layers`: these sites came from call 1's search and were not in context.
