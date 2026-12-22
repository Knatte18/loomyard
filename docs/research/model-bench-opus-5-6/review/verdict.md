# Verdict

I checked every finding by reading the code of the working directory.
I ran no test.
I did not read `_lym/landing/summary.md`, the change description, since it is not among the files I may read; a claim that rests on its wording is marked unsure for that part.

## Findings

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | high | yes | B F2, full | `fitRefusal` (`forecast.go:246`) drops `rateOf`'s rated flag. An account with no active time in `claude.pacing.rate_span` rates the session at 0 and has no burn, so it has room for any session at any use up to the target. `fitOrder` then ranks it before a measured account that lacks room, and the new launch-room subtest asserts that outcome. |
| A | F2 | BLOCKING | scope | high | yes | B F1, full | `ReserveAccount` passes `expected` 0 (`accountreserve.go:54`) and `ReserveLaunchRoom` admits on `holdsPending` before it looks at `expected` (`launchroom.go:93-96`), so the first agent of every run dobby starts is never judged by its expected time. |
| A | F4 | BLOCKING | rule | low | unsure: the list in `PATTERN-sole-parsers.md` does end with the sentence A quotes and the history is not on it, but the list leaves out other Go-written `internal/state` records, such as the pause record and shedrun's own usage records, so whether a one-reader cache must join is not settled by the text | none (B rejected it) | The session history is not added to the sole-parser list. |
| A | F3 | MEDIUM | defect | low | yes | none | A session whose rate times its expected time passes the target is refused on a fresh window with no other burn, where no wait brings more room. The wait ends only when the samples leave the rate span and F1's zero rate admits it. Rare today and bounded at about the rate span; it becomes a stall once F1 is fixed, which A says. |
| A | F5 | MEDIUM | test | medium | yes | B F3, full | No test drives `ReserveLaunchRoom` to a refusal by the fit check: not admitted, nothing reserved, the wait kept. The one expected-time subtest always ends admitted. |
| A | F6 | MEDIUM | scope | medium | yes | none | The runner of `internal/webstercli/wiring.go:200` sets neither hook, and `recover-batch`, `fix-plan` and `fix-verify` start sessions with a `RowName` through it (`websterengine/recoverbatch.go:365`, `planfixer.go:167`, `verifyfixer.go:244`). Those agents stay on the one-hour forecast and add no span. |
| A | F7 | MEDIUM | defect | medium | yes | none | `launch` writes a new `RunState` with `CreatedAt` now for a resume too (`run.go:789`), and `SessionEnd.StartedAt` is that time, so a resumed session that ends done adds only its tail as a span. Resumes after a usage limit or a pause occur in use, and the short spans pull the median down. |
| A | F8 | MEDIUM | defect | low | yes | B F5, full | `state.UpdateJSON` returns before `mutate` on a decode error (`state.go:168-171`), so a history that does not decode is never replaced; every append fails and every estimate reads unknown. `updateCacheRecord` in `accountstore.go` replaces such a file. A corrupt file is rare and the fallback is today's forecast. |
| A | F9 | MEDIUM | defect | low | yes; the part on what the change description claims is not checked | B F7, full on the problem, another fix | `AccountLines` (`overviewaccounts.go:49-54`) prints the wait's `Forecast` and never its `Reason`, and `forecastText` renders the horizon forecast, so a launch the fit check refuses at 114 % shows `forecast 5h 66%`. `lym beam status` draws the same lines (`beamcli/status.go:146`). |
| A | F10 | MEDIUM | docs | low | yes | B F4, partial | Four texts state the old rule as the whole rule: `docs/reference/claude-accounts.md:136-140`, `docs/overview.md:533`, the `five_hour_target` comment in `template.yaml`, and the `FiveHourTarget` comment in `pacing.go`. A misses `claudeengine/doc.go:140`, which B names. |
| A | F11 | LOW | test | low | unsure: the median and too-few cases are pinned twice, which holds; `fitRefusal` is a behavior no earlier test covers, so the test-economy text admits its own function; and the rule that the change description names a new test is not in `PATTERN-test-speed.md` | B F6, full | Redundant test rows, a new top-level test, and tests the change description does not name. |
| A | F12 | LOW | docs | low | unsure: the code fact holds, a seven-day forecast over 100 % refuses however short the session, where today only a window at its limit refuses; the sentence it contradicts is in a file I did not read | none | A sentence of the change description is false for the seven-day window. |
| A | F13 | LOW | docs | low | yes | none | `internal/lymdirs/doc.go:23-24` says `UsageDirName` sits under a worktree's tracked directory only. |
| A | F14 | NIT | scope | low | yes | none | `SetLaunchEstimate` is set on two runners that only stop: `stepStopRunner` (`looparm.go:208`) and the runner beside `stopDeadArbiterStrands` (`wire.go:1392`). No effect. |
| B | F1 | MEDIUM | scope | high | yes | A F2, full | The run's first launch is never judged by its expected time. |
| B | F2 | MEDIUM | defect | high | yes | A F1, full | An unrated account passes the fit check whatever its use. |
| B | F3 | MEDIUM | test | medium | yes | A F5, full | No test reaches the refusal and the wait the fit check causes. The example it gives, a sort that leaves a fit-refused candidate first with an empty refusal, would fail the existing row `AFourHourSessionTakesTheAccountWithRoom`; the gap itself is real. The location `launchroom_test.go:309` is past the file's 203 lines. |
| B | F4 | LOW | docs | low | yes | A F10, partial | `claude-accounts.md:136-140` and `claudeengine/doc.go:140` state the old rule unqualified. B misses `docs/overview.md`, the template comment and the `pacing.go` comment. |
| B | F5 | LOW | defect | low | yes | A F8, full | A history that does not decode never heals. The location `usagehistory.go:80` is the reader, not `AppendSessionSpan`. |
| B | F6 | LOW | test | low | unsure: as A F11; the location `usagehistory_test.go:144` is past the file's 107 lines | A F11, full | Test economy of the new tests. |
| B | F7 | LOW | defect | low | yes; one sentence is wrong: the overview line shows no reason at all, so the two figures stand side by side only on the stderr line of `waitForAccountRoom` and in the ledger's wait | A F9, full on the problem, another fix | The forecast kept for a fit-refused wait is the one-hour forecast, which admits the launch. |
| B | F8 | NIT | docs | low | yes | none | The refusal text says the forecast runs to the end of the session's expected time when it ran only to the window's reset (`forecast.go:247-249`). |

## A

A alone found the webster verbs' runner without the hooks (F6), the resumed session that records only its tail (F7), the wait on a fresh window that can never have more room (F3), the stale lymdirs package doc (F13) and the two runners that set an estimate they never use (F14).
F6 and F7 are real and will occur in use.
Nothing A states as fact about the code was wrong where I could check it.
Its one clear overrating is F4, BLOCKING for a list entry whose duty the rule text does not settle; it also rates F8, F9 and F10 a step above their effect.
Its fixes name the function, the field and the test to change, and each says what it left unverified, so a fixer can act on them directly.
The fix of F1 is large and adds a second set of rates; it is workable but is a design of its own.
The fix of F2, to skip the pending-reservation shortcut when the time is known, is small and fits the code as it is.

## B

B alone found that the refusal text misstates the forecast's reach when the reset comes first (F8), and it named `claudeengine/doc.go:140` among the stale texts, which A missed.
It found the two main problems, the first launch and the unrated account, but rated both MEDIUM and framed the second as a choice with an option to accept it.
Option (b) of that fix refuses a session on any unrated account whose window holds any use; a seven-day window almost always does, and an idle account stays unrated until a session runs on it, so with every account idle that fix would hold every launch with a known time.
One sentence of F7 is wrong about what the overview shows, and three of its line numbers point past or beside the code they mean.
Its other fixes are concrete, and its fix for the wait's forecast, to render the fit forecast, answers the problem better than adding the reason alone.

## Dismissals

- Both rejected the lens finding that the estimate reads a new history and not the usage records of earlier runs.
  The store itself is arguable, as both say.
  What neither says is that the task asks for an estimate of the agent's usage, and the change estimates only its time, then multiplies by the rate the account measured in the last hour.
  That is the root of A F1 and B F2: with no rate the estimated usage is zero.
  The history is also a per-hub cache that starts empty, so a row with many earlier runs in the tracked records still falls back until three new sessions end.
  The dismissal is too quick in both reviews, and equally so.
- B rejected the missing sole-parser entry; that is defensible, for the reason in the table.
- B rejected the row key read from the run status and not from `spec.RowName`.
  The recorder reads the status when the session ends and the estimator when it launches, and `SessionEnd` carries no row, so a mismatch is possible in principle; neither review shows one, and I found none without tracing the driver. Not wrong as dismissed.
- A rejected the median as a tuning choice.
  That is defensible, though half of all sessions outrun a median, which sits oddly with a task that wants no agent to start work it cannot finish; a fixer would want it stated.
- A rejected the forecast past a five-hour reset; right, the diff documents the cap at the reset.

## Verdict lines

A's BLOCKING fits: the first agent of every run is not judged, and no launch is judged on an account that was idle for the rate span, so the two main ways a run meets the task's case are left open.
B's APPROVED does not fit its own findings: it holds the same two problems and a missing test of the path the task exists for.

## Comparison

I would rather have A.
Both found the two problems that matter and the missing test, so on the core they are equal.
A adds two medium findings that hold and B has none of them, A's severities track the effect better on the main problems, and its verdict is the one the code supports.
B's extra value is one nit and one more stale text.
I am fairly sure, about four in five: the gap is in rating and breadth, not in the main substance, and A's one BLOCKING rule finding is overrated.

## Counts

| Review | High | Medium | Low | Does not hold | Unsure |
|---|---|---|---|---|---|
| A | 2 (F1, F2) | 3 (F5, F6, F7) | 6 (F3, F8, F9, F10, F13, F14) | 0 | 3 (F4, F11, F12) |
| B | 2 (F1, F2) | 1 (F3) | 4 (F4, F5, F7, F8) | 0 | 1 (F6) |
