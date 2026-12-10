# Where a prompt-cache lifetime costs without need, 2026-12-03 to 2026-12-09

```yaml
date: 2026-12-10
commit: 0db4cff39
by: cache-ttl-audit, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  each launch's settings file sets the role's lifetime for the main conversation and subagents in its env block,
  over the user settings, so the orch and webster run on one hour and every other role stays on five minutes
  (`role-cache-ttl-at-launch`).
```

A one-hour cache write costs 1.6 times a five-minute one,
and a request that asks for one hour does not read an entry written at five minutes.
This study finds every place a session or fork asked for one hour without need over one week,
every place a session switched lifetime, and what each cost at the API list price.
It tests one view: only interactive sessions such as the orch need one hour,
and every run role and fork needs five minutes, since a slow wait keeps its cache warm through `lym shuttle await`.
No code or config changed, and no session was started.

- **Every main conversation asked for five minutes, the orch's included.**
  The template puts `orch` and `webster` on one hour, and their launch lines set `CLAUDE_CODE_PROMPT_CACHE_TTL=1h`,
  but the user settings file shared by the three config directories sets the same variable to `5m` in its `env` block,
  and Claude Code takes that over the launch line.
  The orch has asked for five minutes since 2026-11-07.
- **The orch loses money on five minutes: one hour would save $52.23 a week.**
  After a gap of five minutes to an hour it rewrote its context 202 times, $80.91,
  nearly all of them waiting on mail or the operator.
  One hour would cost $28.67 more on its other writes.
- **Every other role is right on five minutes.**
  One hour would cost every role but the orch $687.64 more in writes to save $41.74 of rewrites,
  a loss of $645.90 a week.
- **The forks' switch to one hour under a five-minute parent cost $553.20 in the week, and is fixed.**
  First forks missed their parent's cache 702 times, $455.61, and other subagent writes paid $97.59 of one-hour premium,
  against $1.38 of reads one hour kept.
  `ae0bf43bf` gave forks their role's lifetime on 2026-12-09;
  on 2026-12-10 no run-role fork asks for one hour and none misses.
- **The orch and `webster` still switch.**
  Their subagents ask for one hour, as their role's entry says,
  while the user settings hold their main conversation at five minutes:
  $2.15 of first-fork misses and $1.69 of premium in the week.
  The change that puts the orch on one hour removes the switch too.
- **Gate calls keep their cache warm; the run roles' $41.74 of rewrites come from other waits.**
  Two gate calls in the week let a five-minute cache expire, $0.32.
  The rest are a writer re-prompted after the verify gate ran, $12.77,
  background subagents and monitors a session ended its turn on, $12.11, and long foreground shell commands, $6.31.

## Method

`ttlaudit.py` beside this report produces every count and price: `python3 -I ttlaudit.py`,
with `--from` and `--to` for another window,
and `--list <role>,...` to print each rewrite under one hour of those roles.
It reads each main transcript and each subagent transcript under `<session>/subagents/`
in the three config directories' `projects/`,
and keeps the assistant messages whose UTC day falls in the window.
A message counts once per message id, main transcripts before subagent transcripts.
Each transcript line of a request carries `promptCacheRequested`, the lifetime the request asked for,
and its usage splits cache writes into five-minute and one-hour tokens.
A session's role is the last segment of its last `custom-title`, its trailing number dropped;
a subagent takes its session's role.

- **A first-fork miss** keeps the rule of `../fork-cache-miss-2026-12-09/forkcache.py`'s cost mode,
  a first request that writes over 50k tokens at one hour and reads under a fifth of its prompt,
  priced above a cache read.
  Its counts and prices match that script's cost mode over the same window to the cent.
- **A rewrite** is a main-conversation request that comes over five minutes after the one before it in the same session
  and writes over 20k tokens and over half its prompt.
  A request right after a compaction writes a new prompt whatever the lifetime and is left out.
  A rewrite is priced above a cache read, which is what one hour would have made it when the gap was under an hour.
- **The wait behind a rewrite** is the tool call of the request before it,
  or, when that request ended its turn, what started the next one: a re-prompt with gate findings, creel mail,
  a background subagent's or command's notice, a monitor event, an operator's interrupt or another typed message.
- **One hour for a role** saves its rewrites after gaps under an hour,
  and costs the one-hour premium on every other main-conversation write of the role.
- **One-hour subagent writes** are priced at their premium over a five-minute write,
  against the reads one hour kept:
  a later request of the same subagent that came five minutes to an hour after the one before
  and read over half its prompt from cache.

Prices are the rows of `internal/shuttleengine/claudeengine/pricing.go`;
`claude-fable-5-2` has no row there and is priced as `claude-fable-5-1`, as the
[spend study](../spend-2026-12-02/report.md) did.
Dates are UTC days, as in the [fork-cache study](../fork-cache-miss-2026-12-09/report.md).

## 1. Where a lifetime is set

| place | main conversation | subagents and forks |
|---|---|---|
| launch and resume line of a run or orch strand, `buildLaunchCmd` and `buildResumeCmd` | `CLAUDE_CODE_PROMPT_CACHE_TTL` at the role's lifetime | `CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL` at the same value since `ae0bf43bf`, `1h` from `eb8ad64c5` until then |
| opened session, `lym shuttle open` through `OpenLaunch` | the same variable, exported at the role's lifetime | the same, at the same value |
| the role's lifetime, `claude.prompt_cache_ttl_roles`, else `claude.prompt_cache_ttl` | template: `orch` and `webster` `1h`, `driver` `5m`, every other role `5m`; the hub sets neither key | |
| user settings `~/.claude/settings.json`, linked from both account directories | `env` sets `CLAUDE_CODE_PROMPT_CACHE_TTL` to `5m`, over the launch line | not set |

The orch strand on the quarry hub shows the override:
its process environment holds `CLAUDE_CODE_PROMPT_CACHE_TTL=1h`, from its launch line,
while every request of its session asks for `5m` and writes five-minute tokens only.
The orch's main conversation asked for `1h` until 2026-11-06 and for `5m` on every day from 2026-11-07.
`webster`, the other role on one hour, ran one session in the week.

The role's lifetime also decides two things beside the variables.
A role under one hour gets the rule that keeps gate calls out of its subagents and forks,
since Claude Code moves a subagent's foreground Bash call to the background after 180 seconds
unless the subagent's cache is one hour.
`claude.keep_warm_cap` must stay under the role's lifetime.
Both read the configured lifetime,
so the orch and `webster` hold the one-hour form of each though their main conversation runs at five minutes.

## 2. What the week's requests asked for

| request kind | lifetime asked | requests | five-minute write tokens | one-hour write tokens |
|---|---|---|---|---|
| main conversation | 5m | 69,890 | 330.8M | 0 |
| main conversation | 1h | 0 | | |
| fork | 1h | 7,406 | 0 | 94.5M |
| fork | 5m | 159 | 0.3M | 0 |
| other subagent | 1h | 4,498 | 0 | 32.9M |
| other subagent | 5m | 70 | 0.4M | 0 |

No main conversation changed lifetime within the week.
Every one-hour write was a fork's or another subagent's.

## 3. The forks' switch

A fork asking for one hour under a five-minute parent cannot read the parent's entries,
so the first fork of each fan writes the parent's whole context again,
the cause the [fork-cache study](../fork-cache-miss-2026-12-09/report.md) found.
Every miss of the week is in a session launched before `ae0bf43bf`:

| role | first-fork misses | tokens written | cost above a read |
|---|---|---|---|
| `code-burler-review` | 308 | 35.0M | $270.26 |
| `code-burler-fix` | 323 | 33.3M | $126.67 |
| `discussion-burler-review` | 19 | 2.2M | $17.00 |
| `discussion-burler-fix` | 22 | 1.7M | $13.24 |
| `discussion` | 12 | 1.4M | $11.07 |
| `plan-burler-review` | 5 | 0.8M | $6.11 |
| `plan` | 4 | 0.7M | $5.47 |
| `plan-burler-fix` | 6 | 0.5M | $3.64 |
| `orch` | 3 | 0.3M | $2.15 |
| **all** | **702** | **75.9M** | **$455.61** |

On 2026-12-10, after the fix, every fork and subagent of a run role asked for five minutes and no first fork missed.
The orch's subagents and `webster`'s forks still asked for one hour under a five-minute main conversation,
since their role's entry is one hour and the user settings do not touch the subagent variable.
`webster`'s master holds a small context, so its forks' first requests stayed under the miss rule's 50k floor.

## 4. One-hour subagent writes past the misses

The forks' later requests and the other subagents wrote at one hour too.
Their gaps stayed under five minutes, so one hour kept almost nothing:

| role | one-hour tokens | premium over five minutes | reads one hour kept | their saving |
|---|---|---|---|---|
| `darn` | 28.0M | $48.70 | 1 | $0.07 |
| `code-burler-review` | 6.9M | $20.49 | 1 | $1.31 |
| `code-burler-fix` | 9.0M | $13.37 | 0 | |
| `discussion` | 2.1M | $3.44 | 0 | |
| `plan` | 1.6M | $3.40 | 0 | |
| `discussion-burler-review` | 0.7M | $2.01 | 0 | |
| `discussion-burler-fix` | 1.0M | $1.69 | 0 | |
| `raddle` | 1.1M | $1.62 | 0 | |
| `orch` | 0.6M | $1.59 | 0 | |
| `plan-burler-fix` | 0.2M | $0.71 | 0 | |
| `plan-burler-review` | 0.2M | $0.47 | 0 | |
| `webster` | 0.1M | $0.10 | 0 | |
| **all** | **59.5M** | **$97.59** | **2** | **$1.38** |

`ae0bf43bf` removed this for every run role.
The orch's one-hour subagents remain: about $1.60 a week,
which buys the one-hour Bash exemption for the gate calls an orch fork makes.

## 5. The orch on five minutes

The orch waits between turns on creel mail and on the operator, and those waits often run past five minutes.
Its rewrites in the week, by the wait before them:

| wait | gap | rewrites | tokens | cost above a read |
|---|---|---|---|---|
| creel mail | 5 minutes to 1 hour | 132 | 11.1M | $53.39 |
| an operator's typed message | 5 minutes to 1 hour | 69 | 5.7M | $27.17 |
| a long shell command | 5 minutes to 1 hour | 1 | 0.1M | $0.34 |
| creel mail | over 1 hour | 14 | 1.2M | $5.88 |
| an operator's typed message | over 1 hour | 5 | 0.5M | $2.58 |
| a long shell command | over 1 hour | 1 | 0.1M | $0.50 |

On one hour the 202 rewrites under an hour, $80.91, become reads,
and every other main-conversation write of the orch costs $28.67 more: a net saving of $52.23 a week.
The gaps over an hour rewrite under either lifetime.
This bears out the view for the orch, but the orch never got its one hour.

## 6. The run roles on five minutes

One hour for a role's main conversation, from the week's writes and rewrites, every role with a write above $10:

| role | main-conversation writes | rewrites one hour saves | one-hour premium | net |
|---|---|---|---|---|
| `darn` | $400.26 | $36.11 | $217.51 | −$181.39 |
| `code-burler-review` | $316.73 | $0.00 | $190.04 | −$190.04 |
| `code-burler-fix` | $114.63 | $0.70 | $68.32 | −$67.62 |
| `code-bouncer-judge` | $35.01 | $0.00 | $21.00 | −$21.00 |
| `describe-review` | $34.49 | $0.05 | $20.66 | −$20.61 |
| `describe` | $33.88 | $0.06 | $20.29 | −$20.23 |
| `fixer` | $28.09 | $1.71 | $15.78 | −$14.07 |
| `arbiter` | $27.41 | $0.00 | $16.45 | −$16.45 |
| `gate-fixer` | $27.10 | $0.00 | $16.26 | −$16.26 |
| `code-bouncer-seed` | $25.25 | $0.00 | $15.15 | −$15.15 |
| `weaver` | $22.16 | $0.20 | $13.16 | −$12.96 |
| `discussion-burler-review` | $20.68 | $0.30 | $12.22 | −$11.93 |
| `discussion` | $12.98 | $0.72 | $7.34 | −$6.63 |
| `discussion-burler-fix` | $12.49 | $0.00 | $7.49 | −$7.49 |
| `board-tidy` | $11.14 | $0.67 | $6.25 | −$5.58 |
| every role but the orch | $1,189.78 | $41.74 | $687.64 | −$645.90 |

Every role but the orch loses on one hour, the hub agents such as `board-tidy`, `triage` and `answerer` included.
`webster` ran one session in the week, $0.10 of writes, too little to judge either way.

The run roles' $41.74 of rewrites under an hour, by the wait before them:

| wait | rewrites | cost above a read | goes through `lym shuttle await` |
|---|---|---|---|
| re-prompt with gate findings after a hand-off | 21 | $12.77 | no: the session has ended its turn, and the verify gate and its fixer run between turns |
| a background subagent or command the session ended its turn on | 11 | $9.46 | no |
| a long foreground shell command, mostly a study's measurement script | 19 | $6.31 | no |
| a typed message, such as an operator's in a pane | 7 | $4.01 | no |
| a `Monitor` event the session ended its turn on | 4 | $2.65 | no |
| one message of many edits that took over five minutes to write | 2 | $2.66 | no wait |
| creel mail the session waited on | 6 | $1.58 | no: the session ends its turn on `--expect-reply` |
| a foreground subagent | 1 | $1.26 | no |
| an operator's interrupt | 1 | $0.72 | no |
| a gate call | 2 | $0.32 | no: a `fixer`'s `lym gate test --wait`, and a `board-tidy` call its session next acted on twelve minutes later |

Gate calls keep their cache warm:
a gate call detaches at the role's keep-warm cap, so only two of the week let a five-minute cache expire,
one of them run with `--wait`, which keeps the call in the foreground past the cap.
The other waits are not gate waits, and none of them is worth one hour, section 6's table.
The largest, the writer re-prompted after the verify gate, is paid once per hand-off whose gate runs past five minutes.

## 7. Changes

Ranked by the week's saving.

1. **Put the orch on the one hour its role asks for: about $52 a week, and its switch goes too.**
   Claude Code takes the user settings' `env` over the launch line.
   The role's lifetime so reaches a session only when no settings file it reads sets `CLAUDE_CODE_PROMPT_CACHE_TTL`.
   Two ways:
   - Carry both lifetime variables in the `env` block of the settings file lym writes for each launch,
     which the launch passes with `--settings`.
     Claude Code ranks `--settings` above the user settings,
     so the role's lifetime wins whatever the operator's own file holds.
     One orch launch, read back from its transcript's `promptCacheRequested`, confirms it before the change lands.
   - Or the operator drops `CLAUDE_CODE_PROMPT_CACHE_TTL` from `~/.claude/settings.json`.
     Every lym launch then gets its line's lifetime,
     and the operator's own sessions outside lym get Claude Code's default, which this study does not read.

   The first keeps working when the operator's file changes; the second needs no code.
   Either brings the orch's main conversation to one hour, matching its one-hour subagents,
   so its forks read its cache again and its $2.15 of misses go.
   `webster`'s master goes to one hour as well, matching the one-hour forks its gate calls need.
2. **Keep every other role on five minutes.**
   The view holds for them: one hour would add $645.90 a week, section 6.
   No change.
3. **The forks' switch: done.**
   `ae0bf43bf` removed what one-hour forks and subagents under five-minute parents cost: $553.20 a week, sections 3 and 4.
4. **The waits outside `lym shuttle await`: no change.**
   They cost $41.74 a week across all run roles, against the $687.64 one hour would add,
   and the largest of them falls between turns, where no wait verb runs.
   A study could run a long measurement in the background and wait on its output with `lym shuttle await`.
   That saves at most $6.31 a week.
