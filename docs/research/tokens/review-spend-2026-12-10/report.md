# What Code-Review costs per run after the cache and lens cuts, and where the fixer spends, 2026-12-10

```yaml
date: 2026-12-10
commit: 1fd1e5753
by: review-spend-remeasure, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; each check fork writing its own lens-report file instead of the fixer copying it (rank 2) is neither built nor turned down.
```

What do the Code-Review rows cost per run after three landings:
the fork cache fix `ae0bf43bf`, the setup-context cut `7606aaea2`,
and the drop of the `code-tests` lens with one Code-Review round `9f3c9b021`?
And where does a Code-Review fixer session spend: would splitting it cost less?
Every dollar figure is an API-price equivalent, priced as in `spend-2026-12-02`, a deleted report that `72ef1d38d` holds.
No code or config changed, and no model ran.

- **After the three cuts, the sample is two runs, too thin to compare.**
  The runs that started after `9f3c9b021` landed, up to this study's start, hold two Code-Reviews, both on the tenter hub.
  Their Code-Review cost $3.97 and $2.91, $3.44 a run, against $6.09 a run for the runs started 2026-12-03 to 2026-12-08.
  Two small runs on another hub do not support a per-run comparison; section 1 gives them as they are.
- **The fork cache fix holds: no fixer fork missed the cache after it landed.**
  Of 1,503 fixer forks before it, 322 missed and cost $145.92; of 129 after it, none missed.
  The nine forks of the thin sample hit too.
- **The setup cut shrank every Code-Review setup.**
  The bouncer seed's setup prompt fell from 26,286 to about 15,600 tokens, the judge's from 34,253 to about 18,400,
  the reviewer's and the fixer's from about 28,700 to about 22,900.
  Setup is still 36% of a seed session and 51% of a judge session, against 60% and 73% before.
- **One bouncer session a run would cost more, not less: $22.19 more over the six days before the cuts.**
  Two passes out of three start more than five minutes after the last one ended,
  so one session would write its context to the cache again, which costs more than the setup it saves.
- **A fixer session's context is mostly setup and orientation, not fixing.**
  The median session reaches 72,942 tokens before its first code edit and 86,136 when it spawns its check forks:
  the fixing itself adds about 15k tokens on the mean.
  The check forks are 36.2% of fixer spend, the main session's turns after the spawn 25.5%.
- **Neither split of the fixer saves enough to build.**
  Forking the fixing work would save $6.87 over eight days, 0.9% of fixer spend;
  cold fixers taking two findings each would cost $861.97 more, as each pays setup, orientation and a check fan again.
  A cold checker in place of an inheriting fork breaks even at about 16k tokens of start context for the median fork,
  less than a checker needs to read the findings, the diff and the code.
- **The largest next cut is the fixer on Haiku, untested; the largest safe one is about $26 a week.**
  Section 5 ranks them.

## Method

Commit `81f3798b9` last held this study's table and scripts, under `docs/research/tokens/review-spend-2026-12-10/`.
Every table is priced with the 2026-12-02 study's script, which the same commit last held under `docs/research/tokens/spend-2026-12-02/`,
and so with that study's price table and rules:
a message counts once per message id, forks under the session that spawned them,
and the five-minute and one-hour cache writes at their own prices.
The tables read the transcripts under `~/.claude`, `~/.claude-account1` and `~/.claude-account2` and their fork transcripts.

The Code-Review figures take a window of run starts.
A run is a worktree that holds a run session, and its start is its earliest priced message;
every message of a run whose start falls in the window counts.
The Code-Review rows are the roles `code-burler-review` (the reviewers), `code-burler-fix` (the fixers),
`code-bouncer-seed`, `code-bouncer-judge` and `code-bouncer-verify` (the bouncer) and `arbiter`.
Two windows ran:

- **After the cuts:** runs that started from `9f3c9b021`'s landing, 2026-12-10 15:51:09, to this study's start, 16:55.
  Both hubs took the lens and round change in a config reconcile at 15:59:40, before either Code-Review run started.
- **Before the cuts:** runs that started 2026-12-03 to 2026-12-08, all before `ae0bf43bf` landed on 2026-12-09.
  The 2026-12-02 study gives the week's row totals but no per-run figure, so this window gives the per-run baseline.

The fixer figures read every `code-burler-fix` session whose first request falls on 2026-12-03 to 2026-12-10, on every hub.
The fixer has not changed in that time but for the fork cache fix and the setup cut, both priced as they ran.
A turn is one API request; its context is its input, cache-write and cache-read tokens.
A session's phases split at the first message after it reads its prompt file (the setup, as in the 2026-12-02 study),
its first edit outside `_lym`, `.lym` and `.scratch` (the end of orientation),
and its first fork spawn (the end of fixing).
Its findings are the `- id:` entries of the review file it read,
and its dispositions those of the fixer report it wrote.
Each session was recorded with its turns, findings, fixed findings, phase turns, costs, each fork's inherited context and turns,
and the context of every main turn.
A fork start that writes over 50k tokens and reads under a fifth of its prompt is a miss, as in the 2026-12-02 study.

## 1. After the cuts: the thin sample

| hub | run | first message | last message | sessions | review sessions | run cost | Code-Review cost |
|---|---|---|---|---|---|---|---|
| loomyard | cache-ttl-audit | 15:51 | 16:09 | 1 | 0 | $2.97 | $0.00 |
| loomyard | sonnet-fan-bench-b3 | 15:56 | 16:01 | 1 | 0 | $2.23 | $0.00 |
| loomyard | sonnet-fan-bench-b4 | 16:01 | 16:10 | 1 | 0 | $3.22 | $0.00 |
| tenter | tenter-claude-attacks-update | 16:08 | 16:28 | 7 | 1 | $7.00 | $3.97 |
| loomyard | sonnet-fan-bench-b5 | 16:10 | 16:16 | 1 | 0 | $2.40 | $0.00 |
| loomyard | sonnet-fan-bench-b6 | 16:16 | 16:25 | 1 | 0 | $5.34 | $0.00 |
| tenter | tenter-claude-attacks-run | 16:29 | 16:52 | 7 | 1 | $4.37 | $2.91 |
| loomyard | heddle-text-cut | 16:40 | 16:47 | 1 | 0 | $1.88 | $0.00 |

The `sonnet-fan-bench-b` worktrees are a bench's replayed review rounds, not runs, and ran no Code-Review.
`cache-ttl-audit` and `heddle-text-cut` ran their writer alone.

Per run and role, the two runs with a Code-Review:

| run | role | thread | threads | turns | cache read | cache write | output | cost |
|---|---|---|---|---|---|---|---|---|
| tenter-claude-attacks-run | code-bouncer-judge | main | 1 | 4 | 0.1M | 0.0M | 2,663 | $0.09 |
| tenter-claude-attacks-run | code-bouncer-seed | main | 1 | 6 | 0.1M | 0.0M | 2,383 | $0.13 |
| tenter-claude-attacks-run | code-burler-fix | fork | 3 | 5 | 0.5M | 0.0M | 5,923 | $0.19 |
| tenter-claude-attacks-run | code-burler-fix | main | 1 | 19 | 1.3M | 0.1M | 17,575 | $0.71 |
| tenter-claude-attacks-run | code-burler-review | main | 1 | 30 | 2.7M | 0.1M | 26,117 | $1.80 |
| tenter-claude-attacks-update | code-bouncer-judge | main | 1 | 4 | 0.1M | 0.0M | 2,788 | $0.09 |
| tenter-claude-attacks-update | code-bouncer-seed | main | 1 | 6 | 0.1M | 0.0M | 2,959 | $0.15 |
| tenter-claude-attacks-update | code-burler-fix | fork | 3 | 4 | 0.4M | 0.0M | 7,544 | $0.18 |
| tenter-claude-attacks-update | code-burler-fix | main | 1 | 20 | 1.4M | 0.1M | 24,646 | $0.81 |
| tenter-claude-attacks-update | code-burler-review | fork | 3 | 9 | 1.5M | 0.0M | 19,496 | $0.78 |
| tenter-claude-attacks-update | code-burler-review | main | 1 | 21 | 2.2M | 0.2M | 29,972 | $1.96 |

`tenter-claude-attacks-run` reviewed solo, with no lens forks; neither run spawned an arbiter or a verify pass.
Each fork read its parent's context from the cache at its start, 97,167 to 160,518 tokens,
and wrote 2,072 to 2,467.

## 2. Code-Review per run, before the cuts and in the thin sample

| role | before: per run | thin sample: per run |
|---|---|---|
| reviewers, main session | $2.12 | $1.88 |
| reviewers' lens forks | $1.49 | $0.39 |
| fixers, main session | $1.26 | $0.76 |
| fixers' check forks | $0.76 | $0.19 |
| bouncer seed | $0.13 | $0.14 |
| bouncer judge | $0.17 | $0.09 |
| bouncer verify | $0.03 | $0.00 |
| arbiter | $0.15 | $0.00 |
| **all** | **$6.09** | **$3.44** |
| runs with a Code-Review | 332 | 2 |
| reviewer sessions per run | 1.30 | 1.00 |

Before the cuts, by row, with the price split:

| row | cost | per run | of it forks | $ read | $ write | $ output |
|---|---|---|---|---|---|---|
| Code-Review reviewers | $1,197.97 | $3.61 | $494.64 | $239.33 | $629.03 | $329.51 |
| Code-Review fixers | $669.17 | $2.02 | $251.41 | $262.85 | $277.84 | $128.42 |
| Code-Review bouncer | $106.80 | $0.32 | $0.00 | $24.65 | $63.66 | $18.47 |
| Code-Review arbiter | $48.64 | $0.15 | $0.00 | $7.78 | $26.68 | $14.18 |
| **all** | $2,022.59 | $6.09 | | | | |

In the thin sample the reviewers cost $4.54, the fixers $1.89 and the bouncer $0.45.
Before the cuts, 301 of 1,241 reviewer forks and 317 of 1,483 fixer forks missed the cache,
$264.45 and $124.75 above a cache read: $389.20 of the $2,022.59, 19.2%, which the fork cache fix removes.
The 2026-12-02 study's week puts the four rows at $2,442.60, 43.7% of all spend.

## 3. The bouncer

### Setup per session

| role | before: sessions | before: setup prompt | before: setup share | thin sample: sessions | thin sample: setup prompt | thin sample: setup share |
|---|---|---|---|---|---|---|
| `code-bouncer-seed` | 326 | 26,286 | 60.4% | 2 | 15,617 | 36.2% |
| `code-bouncer-judge` | 429 | 34,253 | 72.9% | 2 | 18,404 | 51.1% |
| `code-bouncer-verify` | 82 | 21,448 | 48.8% | 0 | | |
| `code-burler-review` | 433 | 28,640 | 13.5% | 2 | 22,916 | 10.5% |
| `code-burler-fix` | 369 | 28,931 | 18.9% | 2 | 22,940 | 17.5% |
| `arbiter` | 131 | 21,845 | 31.5% | 0 | | |

The setup share is the setup turns and the re-reading of the setup prompt on every later turn, against the main session's cost.
A bouncer session runs 6 to 8 turns, so its setup is still most of it.

### One session a run instead of one a pass

A single bouncer session would pay the setup turns once a run.
It would also carry each pass's context into the next,
and a pass that starts more than five minutes after the last one ended would write that context to the cache again.

| window | runs | bouncer sessions | bouncer cost | setup turns after the first session | re-write after a gap | reading the carried context | net saving |
|---|---|---|---|---|---|---|---|
| before the cuts | 326 | 837 | $106.80 | $37.62 | $32.69 | $27.12 | -$22.19 |
| thin sample | 2 | 4 | $0.45 | $0.07 | $0.18 | $0.06 | -$0.17 |

Of the 511 gaps between passes before the cuts, 167 were under five minutes, 338 five minutes to an hour, and 6 over an hour.
The gaps are the reviewer's and the fixer's work, which a single bouncer session would wait through.

## 4. The fixer

416 fixer sessions over 340 runs, all on `claude-sonnet-5-5`, cost $462.28 in their main sessions and $262.54 in 1,632 forks.

### Context and work per session

| figure | n | mean | median | 90th percentile | largest |
|---|---|---|---|---|---|
| turns | 416 | 28 | 26 | 44 | 107 |
| setup context | 416 | 28,753 | 28,984 | 29,466 | 30,640 |
| context at the first code edit | 402 | 85,071 | 72,942 | 140,096 | 349,682 |
| context at the fork spawn | 416 | 99,724 | 86,136 | 170,965 | 315,120 |
| largest context | 416 | 123,256 | 107,482 | 208,885 | 366,270 |
| mean context over the turns | 416 | 85,607 | 75,119 | 144,962 | 258,260 |
| findings in the review | 416 | 6 | 6 | 11 | 21 |
| findings fixed | 416 | 3 | 3 | 7 | 16 |
| forks | 416 | 3 | 4 | 4 | 5 |
| context a fork inherits | 1,632 | 101,905 | 88,960 | 173,055 | 317,217 |
| fork turns | 1,632 | 2 | 2 | 3 | 8 |

The fixer reports gave 1,569 findings `fixed`, 328 `fixed-differently`, 15 `deferred` and 4 `disputed`.
Fourteen sessions made no code edit.
By findings in the review:

| findings | sessions | mean cost with forks | mean turns | mean context | mean largest context | mean context a fork inherits |
|---|---|---|---|---|---|---|
| 0 | 4 | $1.11 | 29 | 61,896 | 86,693 | 69,436 |
| 1 | 24 | $0.82 | 19 | 51,906 | 73,401 | 60,418 |
| 2-3 | 91 | $1.05 | 22 | 59,339 | 85,045 | 70,135 |
| 4-6 | 122 | $1.44 | 27 | 75,636 | 108,116 | 88,826 |
| 7+ | 175 | $2.45 | 35 | 111,381 | 161,354 | 133,891 |

### Where a session spends

| phase | cost | share |
|---|---|---|
| setup | $29.39 | 4.1% |
| orientation, to the first code edit | $95.08 | 13.1% |
| fixing, to the fork spawn | $153.11 | 21.1% |
| after the spawn: the main session | $184.69 | 25.5% |
| check forks | $262.54 | 36.2% |

The context grows most in orientation, reading the review and the code it names: from about 29k to 73k on the median.
Fixing adds about 15k on the mean before the forks spawn.
So the check forks inherit mostly setup and orientation, which they would need in any form to check the fix.

The check forks' cost is $169.41 of cache writes, $63.50 of cache reads and $29.61 of output.
Before the fork cache fix, 322 of 1,503 fork starts missed and cost $145.92 all told; after it, 129 started and none missed,
at $0.07 a fork against $0.09 for the forks that hit before it.

The main session's turns after the spawn:

| turn after the spawn | turns | cost | of it output |
|---|---|---|---|
| runs a command | 964 | $37.49 | $3.54 |
| writes a lens report | 424 | $29.48 | $17.03 |
| edits code again | 567 | $28.99 | $7.03 |
| writes the fixer report | 431 | $19.24 | $5.92 |
| no tool: text or final reply | 512 | $17.90 | $2.32 |
| waits for the forks | 419 | $15.05 | $0.44 |
| reads | 286 | $11.60 | $1.25 |

The spawning turn itself, which writes the fork prompts, costs $24.82.
Writing the lens reports is the main session copying each fork's report into its file:
$17.03 of output for text the forks have already written.

### Two splits, against today

Each estimate keeps every turn's own work and changes only what the turns read and write.
A cache read costs $0.20 per million tokens on Sonnet and a five-minute cache write $2.50.

- **(b) One fixer that forks the fixing work.**
  The fix fork inherits the context just before the first code edit and does today's fixing turns unchanged;
  the main session takes back a summary of about 2k tokens.
  Every main turn after the spawn and every check-fork turn then reads the fix history less that summary:
  15,153 tokens on the mean, over 9.7 main turns and 8.2 fork turns a session.
  That saves $24.49 of reads over 400 sessions;
  the fix fork's start and one more main turn cost $17.62.
  **Net saving: $6.87 over eight days, 0.9% of fixer spend.**
- **(a) Cold fixers, each taking up to two findings.**
  The fixing turns are cut into one equal run of turns per cold fixer, 3.5 on the mean over 335 sessions with two or more findings.
  A later cold fixer reads none of the earlier fixers' history, saving $8.93 of reads.
  But it pays the setup turns again, writes its own orientation to the cache,
  and runs its own check fan, whose forks inherit that fixer's context: $870.90.
  **Net: $861.97 more, 1.2 times today's fixer spend of $724.82.**

A cold checker, a fresh session in place of each check fork, would write its start context instead of reading the parent's.
For each fork that hit the cache, the cold start at which both cost the same is 15,915 tokens on the median and 20,151 on the mean.
A cold checker's floor is about 15,600 tokens, the smallest setup measured, the bouncer seed's after the setup cut.
On that floor alone, 671 of the 1,310 forks would cost less, each by cents.
But a cold checker must also read the findings, the fixed diff and the code around it, which the floor leaves out
and which is most of what a fork inherits today;
with them its start passes the break-even of the median fork.

Neither split, and no cold checker, saves enough to build.
The suspicion that one fixer carries a large context into every turn and fork holds for size,
but the context is the review and code reading that any checker needs,
and on Sonnet re-reading 100k cached tokens costs $0.02 a turn.

## 5. The next cuts, ranked by saving

Savings are per week, taken from the windows above or from the 2026-12-02 study.

| rank | cut | saving a week | what it risks |
|---|---|---|---|
| 1 | Run the fixer, `code-burler-fix`, on Haiku instead of Sonnet | up to $669, the 2026-12-02 study's ceiling | fix quality; untested, and a Haiku judge agreed with Sonnet in 4 of 7 cases ([haiku-judge.md](../haiku-judge.md)) |
| 2 | Let each check fork write its own lens-report file, instead of the fixer copying it | about $26, from the lens-report turns' $29.48 over eight days | the report format the fork must follow |
| 3 | Fork the fixer's fixing work, split (b) | about $6 | a hand-over between the fix fork and the main session |

Measured and not worth building:

- **One bouncer session a run:** $22.19 more over six days, since most passes start after the cache has expired.
- **Cold fixers per group of findings, split (a):** about $860 more over eight days.
- **Cold checkers in place of the fixer's check forks:** the median fork breaks even at a 16k-token start,
  below what a checker must read.
- **The reviewers on Sonnet:** the 2026-12-02 study's ceiling was $577 a week,
  but `sonnet-fan-bench` found Sonnet missed the most serious defect on both Code-Review inputs
  and recommends Opus.

The cost after the cuts per run needs more runs than the two here, on the loomyard hub;
the same count over a later window of run starts measures it.
