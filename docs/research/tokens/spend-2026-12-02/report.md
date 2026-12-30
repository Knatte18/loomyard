# Where the Claude spend went, 2026-12-02 to 2026-12-08

```yaml
date: 2026-12-09
commit: 39150dcdd
by: cost-where-spend-goes, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; two savings were neither tried nor turned down:
  the Code-Review fixer on Haiku instead of Sonnet (rank 1), and the hub orch on Sonnet.
  The other ranked changes are done or decided.
```

Every Claude Code message on this machine dated 2026-12-02 to 2026-12-08, local time,
across every hub and all three config directories, priced at the API list price.
A subscription bills no dollars, so every dollar figure here is an API-price equivalent:
it ranks where the usage goes, not what the subscriptions cost.
No code or config changed.

- **$5,594.76 over the week, 93.1% of it inside runs.**
  The hub orchs take 6.2%, the hub agents (board tidy, triage, intake, answerer and the rest) 0.6%.
  The loomyard hub is 93.7% of the spend; tenter, quarry, lym-python and scribe share the rest.
- **Code-Review is the largest row, 43.7% of all spend; the writer is next at 33.5%.**
  The Code-Review reviewers alone are 26.0%, the Code-Review fixers 14.3%.
  Discussion, Plan, Describe, the merge fixers and the gate fixers are each under 6%.
- **Cache writes are the largest part of the bill: 43.2% of the dollars from 5.9% of the prompt tokens.**
  Cache reads are 30.8% and output 26.0%; fresh input is nil.
- **One fork in each fan misses the parent's cache and writes the parent's whole context again.**
  That one write per fan costs $562.78, 10.1% of the week, with no effect on what the forks do.
- **Each run session spends about 29k tokens on fixed text before its own work starts.**
  The setup turns and the later re-reads of that text cost $730.91, 13.1% of the week.
  A writer run spends $2.28 of its $11.74 mean before the writer's first code edit.
- **Opus is 69.4% of the spend.**
  One model step down per role would save at most 12.0% on the Code-Review fixers,
  10.3% on the reviewers and 8.1% on the darn writer,
  if the cheaper model needed the same tokens and did the same work, which nothing here tests.

## Method

Commit `81f3798b9` last held this study's script, under `docs/research/tokens/spend-2026-12-02/`.
Every table but the sampled fan in section 5 comes from one sweep, which reads each transcript under `~/.claude/projects`, `~/.claude-account1/projects` and `~/.claude-account2/projects`,
main transcripts and the fork transcripts under `<session>/subagents/`,
and keeps the assistant messages whose local date falls in the window.
A message counts once per message id, the entry with the most tokens standing,
under the transcript that first carried it, main transcripts before forks.
A fork's first line repeats its parent's spawning message, so this keeps that message with the parent.
Main transcripts leave out their sidechain lines.

Prices are the rows of `internal/shuttleengine/claudeengine/pricing.go`, five-minute and one-hour cache writes apart,
Haiku 5.5's long-prompt card included.
`claude-fable-5-2` has no row there and is priced as `claude-fable-5-1`, an assumption: $60.11 of the week rests on it.
Every message in the window carries a model the table prices, so no message is left out.
Main sessions write cache at the five-minute lifetime; the one-hour writes are all in fork transcripts:
154.2M of the 535.3M cache-write tokens in the window are one-hour tokens.

A session's name is its last `custom-title`.
A name `<prefix>:<slug>:<role>` is a run session, `<prefix>:orch` a hub orch, and `<prefix>:<role>` a hub agent.
A role's trailing `-N` is dropped.
A session's hub is the `<hub>-LYMHUB` directory of its working directory.
Run roles group into rows by prefix:

| row | roles |
|---|---|
| Discussion | `discussion`, `discussion-*` |
| Plan | `plan`, `plan-*` |
| Writer | `darn`, `weaver`, `webster` |
| Code-Review reviewers | `code-burler-review` |
| Code-Review fixers | `code-burler-fix` |
| Code-Review bouncer | `code-bouncer-seed`, `code-bouncer-judge`, `code-bouncer-verify` |
| Code-Review arbiter | `arbiter` inside a run |
| Describe | `describe`, `describe-review` |
| Finalize and merge fixers | `fixer`, `fix-reviewer`, `conflict`, `pr-reviewer` |
| Gate fixers | `gate-fixer`, `verify-fixer` |
| Raddle, Friction | `raddle`; `friction` |

No Drift session ran in the window.
Run attribution beside the sweep is `lym report cost --since 2026-12-02`, run from the prime, section 3.
The sweep is the one pass the study allows; it started no agent session.

## 1. Where the spend goes: hubs and session kinds

| account directory | cost | share |
|---|---|---|
| `~/.claude-account2` | $3,245.17 | 58.0% |
| `~/.claude-account1` | $2,212.40 | 39.5% |
| `~/.claude` | $137.19 | 2.5% |

| day | cost |
|---|---|
| 2026-12-02 | $1,051.07 |
| 2026-12-03 | $1,136.67 |
| 2026-12-04 | $419.77 |
| 2026-12-05 | $930.38 |
| 2026-12-06 | $831.60 |
| 2026-12-07 | $806.59 |
| 2026-12-08 | $418.68 |

| hub | runs | hub orch | hub agents | all | share |
|---|---|---|---|---|---|
| loomyard | $4,909.40 | $301.75 | $32.35 | $5,243.50 | 93.7% |
| tenter | $165.45 | $25.51 | $0.47 | $191.43 | 3.4% |
| quarry | $110.62 | $12.29 | $0.26 | $123.17 | 2.2% |
| lym-python | $23.54 | $4.87 | $0.08 | $28.49 | 0.5% |
| scribe | $2.39 | $4.81 | $0.11 | $7.31 | 0.1% |
| outside any hub | | | | $0.86 | 0.0% |
| **all** | **$5,211.40, 93.1%** | **$349.23, 6.2%** | **$33.27, 0.6%** | **$5,594.76** | |

The hub agents, every hub together:

| agent | cost | share |
|---|---|---|
| board tidy | $24.24 | 0.4% |
| triage | $3.64 | 0.1% |
| intake | $2.52 | 0.0% |
| `temp` | $1.67 | 0.0% |
| autonomy answerer | $0.71 | 0.0% |
| hub-level arbiter | $0.38 | 0.0% |
| tackler, piecer | $0.11 | 0.0% |

The arbiters a run's Code-Review spawns sit in the runs, at $56.51, 1.0%.

Forks and subagents are $1,502.63, 26.9% of the week, counted under the session that spawned them in every other table:

| spawned by | agent type | cost | share |
|---|---|---|---|
| runs | `fork` | $1,130.41 | 20.2% |
| runs | `general-purpose` | $356.80 | 6.4% |
| hub orch | `general-purpose`, `fork`, `Explore` | $14.37 | 0.3% |
| runs | `web-fetch` | $1.06 | 0.0% |

## 2. Within runs: rows and roles

| row | cost | share of all | share of runs |
|---|---|---|---|
| Writer (darn, weaver) | $1,874.82 | 33.5% | 36.0% |
| Code-Review reviewers | $1,457.28 | 26.0% | 28.0% |
| Code-Review fixers | $802.73 | 14.3% | 15.4% |
| Discussion | $318.45 | 5.7% | 6.1% |
| Plan | $177.54 | 3.2% | 3.4% |
| Describe | $160.42 | 2.9% | 3.1% |
| Code-Review bouncer | $126.08 | 2.3% | 2.4% |
| Finalize and merge fixers | $111.09 | 2.0% | 2.1% |
| Gate fixers | $78.26 | 1.4% | 1.5% |
| Code-Review arbiter | $56.51 | 1.0% | 1.1% |
| Raddle | $41.60 | 0.7% | 0.8% |
| Friction | $5.07 | 0.1% | 0.1% |
| sampler, tackler | $1.56 | 0.0% | 0.0% |
| **all runs** | **$5,211.40** | **93.1%** | |

The roles that cost over $20, main session and forks apart:

| role | main | forks |
|---|---|---|
| `darn` | $1,460.08 | $327.14 |
| `code-burler-review` | $847.05 | $610.23 |
| `code-burler-fix` | $505.80 | $296.93 |
| `discussion-burler-review` | $69.65 | $65.46 |
| `discussion` | $44.71 | $47.71 |
| `discussion-burler-fix` | $44.04 | $38.00 |
| `describe` | $85.42 | |
| `weaver` | $80.85 | $6.09 |
| `gate-fixer` | $77.47 | |
| `fixer` | $75.08 | |
| `describe-review` | $75.00 | |
| `code-bouncer-judge` | $65.35 | |
| `plan` | $32.65 | $52.35 |
| `plan-burler-review` | $41.65 | $20.18 |
| `arbiter` | $56.51 | |
| `code-bouncer-seed` | $48.21 | |
| `raddle` | $31.62 | $9.97 |
| `plan-burler-fix` | $14.08 | $13.72 |

## 3. Per run

Every worktree that holds a run session, with its spend inside the window:

| hub | worktrees | spend | mean | median | 90th percentile | largest |
|---|---|---|---|---|---|---|
| loomyard | 398 | $4,909.40 | $12.34 | $9.59 | $24.20 | $83.45 |
| tenter | 20 | $165.45 | $8.27 | $5.95 | $16.06 | $19.36 |
| quarry | 10 | $110.62 | $11.06 | $10.00 | $19.01 | $19.01 |
| lym-python | 6 | $23.54 | $3.92 | $2.95 | $9.98 | $9.98 |
| scribe | 3 | $2.39 | $0.80 | $0.82 | $1.30 | $1.30 |

`lym report cost --since 2026-12-02`, run from the loomyard prime on 2026-12-09 at 07:10 UTC,
reads the landed runs' own usage records over a window that runs a day past the sweep's:

| recipe | profile | stored record | runs | mean USD |
|---|---|---|---|---|
| darn | light | false | 208 | 8.97 |
| darn | solid | false | 78 | 15.07 |
| darn | light | true | 34 | 16.68 |
| darn | research | false | 16 | 8.73 |
| darn | docs | false | 15 | 5.45 |
| darn | solid | true | 14 | 26.40 |
| raddle | light | true | 12 | 2.60 |
| motif | solid | false | 11 | 22.54 |
| darn | speed | false | 9 | 2.58 |

Cells of fewer than five runs carry no mean:
two darn docs runs with a stored record, two arras, four jacquard and one sampler run.
The cells with a mean sum to about $4,502 over 397 runs; the sweep's loomyard runs are $4,909 over 398 worktrees.

## 4. Models and effort

| model | effort | cost | share |
|---|---|---|---|
| Opus 5.5 | medium | $3,655.98 | 65.3% |
| Sonnet 5.5 | medium | $1,634.97 | 29.2% |
| Opus 5.5 | high | $224.61 | 4.0% |
| Fable 5.2 | high | $60.11 | 1.1% |
| Sonnet 5.5 | high | $18.13 | 0.3% |
| Haiku 5.5 | medium | $0.95 | 0.0% |

High effort runs on the merge `fixer` ($75.08), the in-run `arbiter` ($56.51), `raddle` ($31.62),
`conflict`, `fix-reviewer`, some Sonnet `plan-burler-review` and `discussion-burler-review` seats,
`pr-reviewer`, `sampler`, the hub agent `temp`, the hub-level arbiter,
and the darn writer on Fable or on Opus at high ($81.91).
Every other role runs at medium.

By row and model, the cells over $50:

| row | model | cost | share |
|---|---|---|---|
| Writer | Opus 5.5 | $1,443.72 | 25.8% |
| Code-Review reviewers | Opus 5.5 | $1,440.37 | 25.7% |
| Code-Review fixers | Sonnet 5.5 | $802.71 | 14.3% |
| Writer | Sonnet 5.5 | $370.80 | 6.6% |
| hub orch | Opus 5.5 | $348.08 | 6.2% |
| Discussion | Opus 5.5 | $294.75 | 5.3% |
| Describe | Sonnet 5.5 | $160.42 | 2.9% |
| Plan | Opus 5.5 | $150.86 | 2.7% |
| Code-Review bouncer | Sonnet 5.5 | $126.08 | 2.3% |
| Finalize and merge fixers | Opus 5.5 | $111.09 | 2.0% |
| Gate fixers | Sonnet 5.5 | $78.26 | 1.4% |
| Writer | Fable 5.2 | $60.11 | 1.1% |
| Code-Review arbiter | Opus 5.5 | $56.51 | 1.0% |

The writer's Sonnet spend is mostly its `general-purpose` lookup subagents and the Sonnet `weaver`.

### One model step down

Each message repriced one step down, Fable to Opus, Opus to Sonnet, Sonnet to Haiku, with the same tokens.
The saving is a ceiling: a cheaper model may take more turns or do worse work, and nothing in this study measures that.

| role | from | cost | saving | share of all |
|---|---|---|---|---|
| `code-burler-fix` | Sonnet 5.5 | $802.71 | $669.12 | 12.0% |
| `code-burler-review` | Opus 5.5 | $1,440.37 | $577.39 | 10.3% |
| `darn` | Opus 5.5 | $1,443.05 | $450.72 | 8.1% |
| `darn` subagents and Sonnet sessions | Sonnet 5.5 | $283.87 | $232.51 | 4.2% |
| hub orch | Opus 5.5 | $348.08 | $99.06 | 1.8% |
| `describe` | Sonnet 5.5 | $85.42 | $80.67 | 1.4% |
| `gate-fixer` | Sonnet 5.5 | $77.47 | $71.92 | 1.3% |
| `describe-review` | Sonnet 5.5 | $75.00 | $69.94 | 1.3% |
| `weaver` | Sonnet 5.5 | $86.27 | $68.64 | 1.2% |
| `code-bouncer-judge` | Sonnet 5.5 | $65.35 | $62.08 | 1.1% |
| `discussion-burler-review` | Opus 5.5 | $132.44 | $55.38 | 1.0% |
| `code-bouncer-seed` | Sonnet 5.5 | $48.21 | $45.80 | 0.8% |
| `discussion-burler-fix` | Opus 5.5 | $81.51 | $34.12 | 0.6% |
| `discussion` | Opus 5.5 | $80.80 | $32.67 | 0.6% |
| `darn` | Fable 5.2 | $60.11 | $28.01 | 0.5% |
| `fixer` | Opus 5.5 | $75.08 | $27.41 | 0.5% |
| `plan` | Opus 5.5 | $76.69 | $26.87 | 0.5% |
| `arbiter` | Opus 5.5 | $56.51 | $23.76 | 0.4% |
| board tidy | Sonnet 5.5 | $24.23 | $22.62 | 0.4% |

Sonnet to Haiku saves more of a role's cost than Opus to Sonnet:
Haiku 5.5 lists at a twentieth of Sonnet's price, a quarter on prompts over 100k tokens, and Sonnet at half of Opus's on input, writes and output
but the same $0.20 on cache reads, so an Opus role with mostly cached prompts saves well under half.
A Haiku replay of the Bouncer judge agreed with Sonnet in 4 of 7 cases and was declined,
[haiku-judge.md](../haiku-judge.md).

## 5. Cache behaviour

Prompt tokens are input, cache write and cache read together.

| kind or row | prompt tokens | read | write | fresh | $ read | $ write | $ output | $ all |
|---|---|---|---|---|---|---|---|---|
| Writer | 3,576.1M | 96.2% | 3.8% | 0.0% | $692.22 | $632.16 | $550.26 | $1,874.82 |
| Code-Review reviewers | 1,578.2M | 92.1% | 7.9% | 0.0% | $290.59 | $768.80 | $397.76 | $1,457.28 |
| Code-Review fixers | 1,701.0M | 94.0% | 6.0% | 0.0% | $319.72 | $330.06 | $152.87 | $802.73 |
| hub orch | 779.2M | 96.4% | 3.6% | 0.0% | $150.25 | $142.10 | $56.81 | $349.24 |
| Discussion | 301.9M | 91.1% | 8.9% | 0.0% | $54.77 | $154.43 | $109.22 | $318.45 |
| Plan | 270.2M | 94.8% | 5.2% | 0.0% | $51.21 | $77.88 | $48.44 | $177.54 |
| Describe | 288.2M | 89.3% | 10.7% | 0.0% | $51.48 | $76.99 | $31.92 | $160.42 |
| Code-Review bouncer | 176.6M | 83.0% | 17.0% | 0.0% | $29.32 | $74.92 | $21.81 | $126.08 |
| Finalize and merge fixers | 147.0M | 92.5% | 7.5% | 0.0% | $27.21 | $54.93 | $28.92 | $111.09 |
| Gate fixers | 155.1M | 91.1% | 8.9% | 0.0% | $28.27 | $34.34 | $15.64 | $78.26 |
| Code-Review arbiter | 51.1M | 87.9% | 12.1% | 0.0% | $8.98 | $30.96 | $16.56 | $56.51 |
| Raddle | 42.9M | 90.9% | 9.1% | 0.0% | $7.79 | $18.00 | $15.80 | $41.60 |
| board tidy | 44.6M | 89.1% | 10.9% | 0.0% | $7.95 | $12.21 | $4.08 | $24.23 |
| **all** | 9,143.7M | 94.1% | 5.9% | 0.0% | $1,724.96 | $2,416.02 | $1,453.13 | $5,594.76 |

Fresh input is $0.66 in all: every prompt is cached.
A five-minute cache write costs 25 times a cache read on Opus and 12.5 times on Sonnet;
a one-hour write costs 40 times a cache read on Opus and 20 times on Sonnet.
So 5.9% of the prompt tokens make 43.2% of the dollars.
The Code-Review reviewers spend more on writes than on reads and output together.

### Forks that miss the inherited cache

A fork starts with its parent's context.
In the Code-Review fan sampled by hand,
the forks spawned after the first read the parent's whole context from cache,
and the first-spawned fork reads only the 9,766-token system prompt and tool prefix and writes the rest again.
One Code-Review fan, three of its four forks and the parent's spawning message,
read by hand from the transcripts of the session `ly:git-repo-compact-followup-6c90cf:code-burler-review`
under `~/.claude-account2`, 2026-12-08:

| | read | written |
|---|---|---|
| parent's spawning message | 95,014 | 4,697 |
| first-spawned fork, first message | 9,766 | 92,076 |
| each later fork, first message | 99,711 | 2,222 to 2,498 |

The first fork starts while the parent's message is still streaming its later Agent calls.
Why its request misses the parent's earlier cached prefix as well is not established here:
the week's one-hour writes are all in fork transcripts and none in main sessions,
and whether that difference is the cause is not tested.
Over the week, counting a fork start that writes over 50k tokens and reads under a fifth of its prompt as a miss,
and pricing each write at its own lifetime:

| row | forks | starts that miss | mean tokens written on a miss | cost above a cache read | share of all |
|---|---|---|---|---|---|
| Code-Review reviewers | 1,493 | 368 | 115,305 | $326.58 | 5.8% |
| Code-Review fixers | 1,767 | 377 | 103,485 | $148.25 | 2.6% |
| Discussion | 423 | 74 | 101,421 | $58.54 | 1.0% |
| Plan | 129 | 22 | 151,876 | $26.06 | 0.5% |
| hub orch | 15 | 3 | 91,712 | $2.15 | 0.0% |
| Writer | 214 | 1 | 315,624 | $1.20 | 0.0% |
| **all** | | | | **$562.78** | **10.1%** |

The writer's subagents are mostly `general-purpose` agents that start on their own short context, with nothing to miss.

### Idle gaps, context cycles and restarts

A message that writes back at least 20k tokens of a context its thread had cached,
reading under half of it, is a re-write.
Its cost above a cache read of the same tokens:

| kind or row | cause | re-writes | tokens | cost | share of all |
|---|---|---|---|---|---|
| hub orch | idle gap over 5 minutes | 226 | 18.3M | $87.75 | 1.6% |
| Writer | idle gap over 5 minutes | 67 | 11.8M | $52.99 | 0.9% |
| Writer | within 5 minutes | 30 | 2.8M | $11.89 | 0.2% |
| hub orch | within 5 minutes | 49 | 1.6M | $7.54 | 0.1% |
| every other row | either | | | $22.15 | 0.4% |
| **all** | | | | **$182.32** | **3.3%** |

Of the idle-gap re-writes, 292 followed a gap of 5 to 60 minutes and 46 a gap over an hour.
A one-hour cache lifetime would have saved most of the orch's $87.75,
but its writes cost 1.6 times a five-minute write,
and the orch's writes are $142.10, so the one-hour lifetime would cost about as much as it saves.

Context cycles are rare outside the orch.
The transcripts hold 56 compactions dated in the window in hub orch sessions, each counted once,
19 in writers, 6 in Plan, 4 in Code-Review fixers and 3 in reviewers.
A compaction shrinks the context, so the turns after it read less;
its re-write falls under 20k tokens and is not in the table above.
A second session under a name a worktree already ran, a later review round or a restart,
spent $49.56 on its first three turns, 0.9% of the week; Code-Review reviewers cost the most, $12.95 over 126 restarts; the bouncer has the most restarts, 135.

## 6. The ten most expensive sessions

A session's cost includes its forks.
Tool output is the characters of the tool results divided by four.

| session | cost | main turns | fork turns | mean prompt | max prompt | Reads, re-Reads | tool output | compactions | span |
|---|---|---|---|---|---|---|---|---|---|
| loomyard orch, `~/.claude-account1` | $147.76 | 3,122 | 86 | 97,845 | 171,208 | 107, 29 | 927k | 26 | 12-05 13:59 to 12-08 14:40 |
| loomyard orch, `~/.claude` | $133.48 | 3,241 | 139 | 99,950 | 207,032 | 84, 13 | 885k | 24 | 12-02 07:59 to 12-05 11:05 |
| `fabric-runners-rest:darn` | $57.34 | 170 | 276 | 218,221 | 367,418 | 226, 11 | 1,019k | 2 | 12-03 09:18 to 10:57 |
| `area-outside-needs-survey:darn` | $39.41 | 123 | 180 | 412,960 | 552,603 | 45, 2 | 563k | 0 | 12-07 09:59 to 12:59 |
| `fabric-runners-first:darn` | $30.56 | 125 | 70 | 202,469 | 366,931 | 88, 4 | 510k | 2 | 12-02 21:50 to 12-03 08:09 |
| `one-shot-comparison:darn` | $30.44 | 105 | 235 | 200,201 | 325,168 | 165, 15 | 667k | 0 | 12-03 12:29 to 13:57 |
| `raddle-stencil-tune:darn` | $28.84 | 99 | 359 | 183,148 | 330,078 | 24, 8 | 668k | 0 | 12-06 12:40 to 13:20 |
| tenter orch | $25.51 | 377 | 0 | 98,523 | 170,862 | 46, 2 | 115k | 2 | 12-07 17:30 to 12-08 14:48 |
| `research-index-outcomes:darn` | $24.51 | 59 | 239 | 168,877 | 253,606 | 239, 10 | 1,373k | 0 | 12-03 11:01 to 11:13 |
| `ts-loomcli:darn` | $24.44 | 79 | 240 | 166,044 | 247,985 | 98, 30 | 672k | 0 | 12-06 15:09 to 15:49 |

What made each expensive:

- **The two loomyard orch sessions: many turns on a long context.**
  Over 3,000 turns each, every turn re-reading about 100k tokens: 299M and 327M tokens of cache reads.
  The `~/.claude` session hit its context limit often enough to compact 24 times in three days.
- **`fabric-runners-rest` and `fabric-runners-first`: long context.**
  A mean prompt over 200k, built from 1.0M and 0.5M tokens of tool output, the largest single result 42k tokens.
  `fabric-runners-first` also ran overnight, so its idle gaps re-wrote the context.
- **`area-outside-needs-survey`: long context on the dearest model.**
  A Fable writer at a 413k mean prompt; Fable is $28.86 of its $39.41.
- **`one-shot-comparison`, `raddle-stencil-tune`, `research-index-outcomes`, `ts-loomcli`: forks and large tool output.**
  Each spawned 7 to 10 subagents that ran 235 to 359 turns between them, more than the main session's.
  `research-index-outcomes` made 239 Reads for 1.4M tokens of tool output in 12 minutes;
  `ts-loomcli` repeated a Read 30 times.
- **The tenter orch: the same shape as the loomyard orch over one day.**

The ten are 9.7% of the week's spend across 4,354 sessions; the top 50 are 19.4% and the top 100 26.4%.
The spend is spread over many ordinary runs, not a few outliers.

## 7. Fixed overhead per run

A run session's context grows through three setup turns before it starts its own work:

| step | mean prompt after it | what it adds |
|---|---|---|
| launch | 15,322 | system prompt and tool schemas, 9,766 tokens; instruction files, hook context and the launch message, about 5.6k |
| skills | 21,716 | the role's skills: about 10.4k for the writer, reviewers, fixers and merge fixers, about 2.3k for the bouncer, Describe and Friction |
| prompt file | 29,114 | the role's stencil prompt, from about 3k for a reviewer to 15.4k for the writer |

Per row, the setup turns' own cost, and the cost of re-reading the setup context on every later turn of the session:

| row | sessions | mean setup prompt | mean turns | $ setup turns | $ re-reading it later | $ main sessions | setup share |
|---|---|---|---|---|---|---|---|
| Writer | 470 | 41,831 | 43 | $84.84 | $152.77 | $1,538.87 | 15.4% |
| Code-Review reviewers | 514 | 28,678 | 21 | $62.94 | $49.77 | $846.11 | 13.3% |
| Code-Review fixers | 440 | 28,954 | 29 | $31.09 | $64.27 | $501.52 | 19.0% |
| Discussion | 156 | 26,870 | 16 | $14.12 | $10.04 | $167.21 | 14.4% |
| Describe | 784 | 21,056 | 11 | $32.94 | $22.77 | $160.42 | 34.7% |
| Code-Review bouncer | 1,010 | 29,741 | 7 | $68.91 | $14.99 | $126.08 | 66.6% |
| Finalize and merge fixers | 241 | 29,651 | 14 | $32.05 | $14.56 | $111.09 | 42.0% |
| Plan | 52 | 29,862 | 23 | $5.19 | $5.80 | $91.29 | 12.0% |
| Gate fixers | 277 | 35,542 | 12 | $24.02 | $15.21 | $78.26 | 50.1% |
| Code-Review arbiter | 152 | 21,674 | 9 | $12.89 | $4.66 | $56.51 | 31.1% |
| Raddle | 17 | 24,686 | 25 | $1.88 | $1.77 | $31.62 | 11.5% |
| Friction | 49 | 21,678 | 8 | $2.30 | $0.84 | $5.07 | 62.1% |
| **all** | 4,166 | 29,114 | 17 | $373.35 | $357.56 | $3,715.61 | 19.7% |

The setup costs $730.91, 13.1% of the week.
Short sessions pay the most for it: a bouncer session runs 7 turns, two thirds of its cost setup.
A run holds 9.6 sessions on the mean, each paying its own setup.

Of the 409 runs whose writer made a code edit and whose first message falls in the window
(the sweep reads only transcripts modified since the day before it),
the mean run spent $2.28 before the writer's first edit outside `_lym`, `.lym` and `.scratch`,
$1.84 of it the writer's own;
that is 19.4% of the $11.74 mean run spend in the window.
The other $0.44 is sessions that ran before that edit, such as the Discussion of the one run that had one.

## 8. The five changes that would save the most

Ranked by estimated saving over this week's spend.
The model moves are ceilings that assume the same tokens and the same work.

| rank | change | estimated saving | share | what it risks |
|---|---|---|---|---|
| 1 | Run the Code-Review fixer, `code-burler-fix`, on Haiku instead of Sonnet | $669 | 12.0% | fix quality; a Haiku judge was declined at 4 of 7 agreement |
| 2 | Run the Code-Review reviewers, `code-burler-review`, on Sonnet instead of Opus | $577 | 10.3% | review findings missed |
| 3 | Stop the first fork of each fan from missing the parent's cache | $563 | 10.1% | none to the work; needs a launch order or wait that lets the parent's cache settle first |
| 4 | Run the darn writer on Sonnet instead of Opus | $451 | 8.1% | change quality and more review rounds |
| 5 | Halve the session-specific setup text, the skills and stencil prompt of each run session | about $175 | 3.1% | instructions a role relies on |

The estimate for 5 takes the setup's $730.91,
scales it by the share of the 29.1k setup prompt that is skills and stencil prompt, about 13.8k, and halves it.
Next after the five: the hub orch on Sonnet, $99, 1.8%, and its idle-gap re-writes, $88, 1.6%.

Change 3 is the one with no quality cost.
Changes 1, 2 and 4 each need a bench of the cheaper model on that role before a default moves,
as the study `model-downgrade` did for the review rounds.
