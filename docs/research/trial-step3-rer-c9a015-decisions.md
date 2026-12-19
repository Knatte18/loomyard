# Step 3 of the tenter trial, rerun on cs with local TCP allowed

```yaml
date: 2026-12-19
commit: 0bcba8d75
by: trial-step3-rer-c9a015-decisions, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; cs is green: its tented run committed, ran every .NET test inside the tent and landed as a751c9b;
  cs keeps tenting on, and the tented sessions still overran the session_bytes budget of 16384;
  the prime's dobby now names to the orch each key of a hub's approved policy that lags the shipped one,
  and no tented start prints a line for a missing worktree .claude (tent-policy-lag-claude-notice).
```

A third rerun of step 3 of [the third sandbox trial](area-trial-sandboxes-round-3.md) on `cs`,
after [the second rerun](trial-step3-rer-1b9c97-decisions.md) found that no .NET test ran in a tent
because the agent policy denied the loopback bind vstest needs.
`cs` (C#) is now **green**: no tented start was refused, and every test tier the run called passed inside the tent.

Times are UTC.

| hub | task | result | error text |
| --- | --- | --- | --- |
| `cs` | `cs-quantity-is-negative` | green: drift capture, writer, verify and landing ran tented, landed as `a751c9b` | none |

## Setup

- The run started under the installed `lym`, read then as built from `0bcba8d75` with a clean tree
  and holding tenter v0.13.1.
  The fix that allows local TCP, `e9d520791`, lies under that commit.
  The installed binary was replaced at 09:49:35, during drift verify, by a clean build of `ede59689a`,
  which also holds tenter v0.13.1 and has `e9d520791` under it.
  Code review, the fix round, describe and finalize began after the replacement.
- A tented start reads the hub's approved `_bolt/_tenter/grants.yaml`, not the policy `lym` ships.
  On `cs` that file still said `network.local_tcp: deny` when this run began.
  The hub's orch set it to `allow` in `cs`, `lyt` and `sbone`, and the operator approved each change,
  before any step below ran.
- The second rerun's task, `cs-quantity-isnegative`, still stood on the board with its pair and a tender pause.
  Its board entry was removed through `lym sandbox` between 09:46:42 and 09:47:04.
  No `lym sandbox` row removes a pair, so the hub's orch removed the pair, and its pause went with it.
- `shuttle.tenting` was set to `true` on `cs` at 09:46:42 with `lym config shuttle --layer default`,
  run in the hub's prime through `lym sandbox`.
- A new darn task, `cs-quantity-is-negative`, with the old task's title and body, was filed at 09:47:04 and released at 09:47:05.
  The new slug kept the run clear of the old pair while it still stood.
  One run, with no repeats.
- The hub's orch was already live and was not restarted.

## cs

The run's steps, as read from its status every 20 seconds:

| time | step |
| --- | --- |
| 09:47:05 to 09:47:29 | drift baseline capture |
| 09:47:29 to 09:48:10 | drift await and expect |
| 09:48:10 to 09:49:10 | writer |
| 09:49:10 to 09:50:11 | drift verify |
| 09:50:11 to 09:52:51 | code review and one fix round |
| 09:52:51 to 09:53:12 | describe |
| 09:53:12 to 09:53:32 | finalize; landed `a751c9b` at 09:53:20 |

The run's archived traces hold 34 checks of a tenter start, and each one ended.
The tenter event log holds no refusal in the run's window.
`dotnet build` and `dotnet test` ran inside the tent in each verify call:

| time | call | tests |
| --- | --- | --- |
| 09:48:58 | tier0, diff scope | 90 of 90 passed, in 5.8 s |
| 09:52:18 | tier0, diff scope | 90 of 90 passed, in 7.5 s |
| 09:53:14 | tier0, whole tree | 147 of 147 passed, in 2.3 s |
| 09:53:17 | tier1, whole tree | 3 of 3 passed, in 2.5 s |

No `SocketException` appears in any verify log.
The drift check passed with no changed cells.
`shuttle.tenting` is on.

Each tented gate call printed this notice:

```text
lym tenter: the read-only path worktree-claude names /home/knatte/Code/lym-csharp-LYMHUB/cs-quantity-is-negative/.claude, which matches no existing path; it is skipped, and nothing keeps it read-only
```

The task worktree holds no `.claude` directory, so the grant guards nothing there.

The tenter event log, which every hub's tented starts share, holds 14 `session_bytes` budget events
between 09:47:27 and 09:53:15, of 16396 to 17021 bytes against the limit of 16384, each marked `enforced`.
The log names no hub, so this report cannot tell which of them came from `cs`.
The run kept going through them.

## Load

`lym` records no load with a call.
These are the host's one, five and fifteen minute load averages on 12 CPUs,
read from `/proc/loadavg` around the calls and every 20 seconds during the run.

| time | call | load |
| --- | --- | --- |
| 09:46:34 | before any call | 5.35, 14.66, 20.62 |
| 09:46:42 | `tenting=true` on `cs` | 5.57, 14.40, 20.48 |
| 09:47:04 | task filed | 4.90, 13.67, 20.10 |
| 09:47:05 | release | 4.90, 13.67, 20.10 |
| 09:47:29 | drift baseline capture done | 5.73, 13.15, 19.76 |
| 09:48:10 | writer starts | 10.47, 13.33, 19.53 |
| 09:48:50 | writer, its tier0 call at 09:48:58 | 20.00, 15.44, 19.98 |
| 09:49:10 | drift verify starts | 20.24, 15.73, 19.98 |
| 09:50:11 | code review starts | 11.85, 14.33, 19.24 |
| 09:52:11 | fix round | 9.98, 12.39, 17.88 |
| 09:52:31 | review recheck, its tier0 call at 09:52:18 | 8.75, 11.97, 17.63 |
| 09:53:12 | finalize, its tier0 and tier1 calls at 09:53:14 | 6.66, 11.01, 17.06 |
| 09:53:32 | done | 5.94, 10.57, 16.79 |
| 09:57:03 | after the run | 1.60, 6.18, 13.79 |

The fifteen minute figure was still falling from earlier work on the host when the run began.

## Findings that ask for a decision

- **A hub's approved policy keeps the old value after a shipped policy change.**
  The fix landed and was deployed, yet `cs` kept `local_tcp: deny` until its file was edited and approved by hand.
  Whether a shipped policy change should tell each hub's orch, or the operator, which approved files lag it is a decision.
- **Tented sessions still overrun `session_bytes`.**
  This is `tent-session-bytes-overrun`, in flight.
- **A tented gate call names a read-only grant on a missing `.claude`.**
  The notice repeats on every call of a worktree without that directory.
- **`cs`, `sbone` and `lyt` are now all left with tenting on.**
  Whether they stay so is a decision.

## Not run or not shown

- `sbone` and `lyt`, which this rerun did not touch past the policy change the hub's orch made.
- A tented test run that an agent called itself.
- The repeat run.
- Which `session_bytes` events came from `cs`.
