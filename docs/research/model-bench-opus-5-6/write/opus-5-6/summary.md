# Admit a session only where its expected run fits the account's window

Account admission forecast every fresh session one hour ahead, whatever the session was about to do.
A session admitted late in a five-hour or weekly window could meet the usage limit partway through its work.
A session that a recipe row spawns is now judged by how long that row's sessions ran in earlier runs,
and is admitted only on an account whose windows can hold it to its expected end.

## Behaviour

- The expected run comes from the usage records of the hub's archived runs of the same recipe and run profile.
  It is the upper quartile of the row's Claude sessions, over the newest 20 such runs among the newest 200 archive tags.
  The sessions of the launch's own role count alone when at least three runs hold one.
- The session's use is its measured points an hour times that time, counted at most to the window's reset.
- The five-hour forecast, held to `claude.pacing.five_hour_target`, is the window's use, the other sessions' burn over the horizon and the session's use.
- The seven-day window now refuses a session that would take it past 100 % before its expected end.
- An admitted session keeps its expected end in the session ledger, so later launches count it past the horizon too.
- When no account has room, the launch or the task start waits as a refused one did before.
  The refusal names the expected run.
- A row with fewer than three earlier runs, a session no row spawns and an account with no measured rate keep the forecast over the horizon.

At 8 points an hour, 70 % used and four hours to the reset, by calculation:

| expected run | before | after |
|---|---|---|
| four hours | 78 %, admitted | 102 %, waits |
| three hours | 78 %, admitted | 94 %, admitted |

## Design decisions

- The estimate is run time times measured rate, not tokens or dollars.
  The usage records name no account and no share of a window, so nothing recorded turns tokens or dollars into window points.
- The weekly points are the five-hour points times the weekly points a five-hour point has used on the account.
  The weekly percentage ticks too seldom to rate one session.
  An account whose samples show no weekly rise is not held to a weekly estimate.
- A session whose use would pass the bound even on an unused window is judged over the horizon, since otherwise it would wait forever.
  Such a session can still meet the limit.
- That exception weighs the session alone.
  One that fits an unused window only just, beside a session that never ends, can wait through several resets.
- A short session can be admitted where the hour's forecast refused it, since only its own expected time counts.
- The estimate also orders the accounts, through the `window_room` factor.
- A task start is judged before the run exists, so it reads the recipe and profile from the board entry and the default profiles.
  It knows the row but not the role, so it counts every session of the row.
- The engine is told the history through a new `EarlierSessions` function on `shuttleengine.Worktree`, and reads no git itself.
  `internal/hubgeom/earliersessions.go` reads the archive tags in process and keeps what it read per commit.
- A history that does not read is logged, and the launch is judged over the horizon.
- The minimum of three runs, the 20 runs and the 200 tags are constants, not config keys.

## To check by hand

- No test of this change has been run; the changed packages were only built and vetted.
  The added cases are in `TestAccountForecast_Refusal`, `TestClaude_ReserveLaunchRoom` and `TestEngineWorktree`.
- No added test covers `runIdentityOfTask` in `internal/battencli/accountpick.go`, which picks the recipe and profile for a task start.
- The time of the first read of 200 archive tags on a hub with a long history was not measured.
- The recorded run time includes time a session stood waiting or paused, which makes the estimate too high for such rows.

## Merge danger

**Door:** two-way
**Blast radius:** claudeengine
