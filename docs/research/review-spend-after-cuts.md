# What Code-Review costs per run after the cache and lens cuts, over 35 runs, 2026-12-11

```yaml
date: 2026-12-11
commit: 61479d0b2
by: review-spend-after-cuts, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

What does Code-Review cost per run once the fork cache fix `ae0bf43bf`, the setup-context cut `7606aaea2`
and the drop of the `code-tests` lens with one Code-Review round `9f3c9b021` have all landed?
[review-spend-2026-12-10](tokens/review-spend-2026-12-10/report.md) had two runs after the cuts, too few to say.
This study measures 35 runs, 27 of them on the loomyard hub, against that report's section 2.
Every dollar figure is an API-price equivalent, priced as in [spend-2026-12-02](tokens/spend-2026-12-02/report.md).
It read transcripts only: no model ran and nothing was replayed.

- **On the loomyard hub, Code-Review costs what it did before the cuts: $6.38 a run against $6.35.**
  Over every hub it fell from $6.09 to $5.63 a run,
  but that fall comes from the mix of hubs: the window holds more tenter runs and fewer loomyard runs,
  and a tenter run's Code-Review costs about half a loomyard run's.
- **The cuts moved the cost from the forks to the main sessions.**
  On loomyard the reviewers' lens forks fell from $1.54 to $0.91 a run and the fixers' check forks from $0.79 to $0.45;
  the reviewers' main sessions rose from $2.21 to $2.62 and the fixers' from $1.33 to $1.81.
- **One Code-Review round still runs as more than one on a third of loomyard runs.**
  Reviewer sessions per run rose from 1.33 to 1.44:
  10 of the 27 runs started a second reviewer session and two of them a third,
  $15.81 all told, $0.59 a loomyard run.
- **No fork start missed the cache**: none of the 234 Code-Review forks, against 618 misses in 2,724 forks before the cuts.
- **The bouncer's setup share fell by about a third:** the seed from 60.4% to 29.3%, the judge from 72.9% to 46.7%,
  verify from 48.8% to 30.0%.
  One bouncer session a run would still cost more than one a pass: $4.70 more over the 34 runs with a bouncer.

## Method

Both windows ran from the repository root with
[reviewspend.py](tokens/review-spend-2026-12-10/reviewspend.py), the earlier study's script,
whose rules and role list are described in that report's Method section:

```sh
python3 -I docs/research/tokens/review-spend-2026-12-10/reviewspend.py --after 2026-12-10T15:51:09+01:00 --before 2026-12-11T10:30:00+01:00
python3 -I docs/research/tokens/review-spend-2026-12-10/reviewspend.py --after 2026-12-03T00:00:00+01:00 --before 2026-12-08T23:59:59+01:00
```

This study added one table to the script's output, the Code-Review cost per run by role and thread kind over every hub and per hub,
which section 1 below shows for both windows.
The second command reproduces the earlier study's baseline: 332 runs with a Code-Review, $2,022.59, $6.09 a run, 1.30 reviewer sessions a run.

- **After the cuts:** runs that started from `9f3c9b021`'s landing, 2026-12-10 15:51:09, to 2026-12-11 10:30.
  Both hubs took the lens and round change at 15:59:40, before the first Code-Review of the window began.
  The last Code-Review message of the window's runs came at 10:54;
  the runs that started after 10:30 had not reached Code-Review by 11:00, when the script ran.
- **Before the cuts:** runs that started 2026-12-03 to 2026-12-08, the earlier study's baseline window.

The script counts the `arbiter` role as Code-Review whatever segment it arbitrates.
One tenter run of the window, `lym-agent-confinement`, ran no Code-Review and counts only for a Discussion arbiter;
it is one of the 35 runs and one of the 7 tenter runs.
The baseline counts arbiters the same way.

## 1. Code-Review per run, before the cuts and after

| role | before: every hub | before: loomyard | after: every hub | after: loomyard | after: tenter |
|---|---|---|---|---|---|
| reviewers, main session | $2.12 | $2.21 | $2.36 | $2.62 | $1.60 |
| reviewers' lens forks | $1.49 | $1.54 | $0.79 | $0.91 | $0.43 |
| fixers, main session | $1.26 | $1.33 | $1.55 | $1.81 | $0.75 |
| fixers' check forks | $0.76 | $0.79 | $0.39 | $0.45 | $0.21 |
| bouncer seed | $0.13 | $0.12 | $0.14 | $0.15 | $0.12 |
| bouncer judge | $0.17 | $0.17 | $0.12 | $0.13 | $0.08 |
| bouncer verify | $0.03 | $0.03 | $0.06 | $0.08 | $0.00 |
| arbiter | $0.15 | $0.16 | $0.21 | $0.23 | $0.17 |
| **all** | **$6.09** | **$6.35** | **$5.63** | **$6.38** | **$3.36** |
| runs with a Code-Review | 332 | 299 | 35 | 27 | 7 |
| reviewer sessions per run | 1.30 | 1.33 | 1.34 | 1.44 | 1.00 |

The after window's other hub, `lym-typescript`, holds one run at $1.30.
Before the cuts, tenter ran 18 of 332 runs with a Code-Review at $3.77 a run;
after them, 7 of 35 at $3.36.
Loomyard's share of the runs fell from 90% to 77%, which takes the all-hub figure down with no change on either hub.

After the cuts, by row, with the price split:

| row | cost | per run | of it forks | $ read | $ write | $ output |
|---|---|---|---|---|---|---|
| Code-Review reviewers | $110.27 | $3.15 | $27.63 | $29.95 | $42.06 | $38.24 |
| Code-Review fixers | $68.15 | $1.95 | $13.74 | $35.50 | $16.02 | $16.62 |
| Code-Review bouncer | $11.17 | $0.32 | $0.00 | $2.03 | $6.18 | $2.96 |
| Code-Review arbiter | $7.52 | $0.21 | $0.00 | $1.14 | $4.28 | $2.09 |
| **all** | $197.11 | $5.63 | | | | |

Against the baseline's split, cache writes fell from 53% of the reviewers' cost to 38% and from 42% of the fixers' to 24%,
as the forks no longer write their parent's context again;
the fixers' cache reads rose from 39% to 52%.
The reviewers ran on `claude-opus-5-5` and the fixers and bouncer on `claude-sonnet-5-5`, as before.

## 2. Reviewer sessions per run

The loomyard runs whose Code-Review started more than one reviewer session, with each session's main-session cost:

| run | first | second | third |
|---|---|---|---|
| gitexec-hardening | $2.95 | $1.26 | |
| reed-replay-rewr-followup-f23a98 | $1.90 | $0.75 | $0.55 |
| reed-replay-rewrap | $2.09 | $1.77 | $0.96 |
| tent-gate-family | $2.59 | $1.84 | |
| tent-policy-probe | $2.35 | $1.58 | |
| tenter-config-di-followup-606710 | $1.57 | $0.62 | |
| tenter-config-dir-in-bolt | $2.24 | $1.57 | |
| tenter-wraps-each-agent | $2.19 | $1.08 | |
| ts-loomcli-families | $4.50 | $1.97 | |
| worktree-config-no-exec | $2.10 | $1.86 | |

The later sessions cost $15.81 in their main sessions, $0.59 a loomyard run.
In `reed-replay-rewrap`, the one run whose transcripts were read for this,
the second session carries the bouncer's ruling on round 1 and the third its ruling on round 2,
so each later session started after a bouncer pass had sent the review on.
The other runs' later sessions were not read.
The tenter run `git-redirect-forbid` also ran two, the second at $1.45.

## 3. Fork starts

| window | Code-Review forks | misses | cost of the misses above a cache read |
|---|---|---|---|
| before the cuts | 2,724 | 618 | $389.20 |
| after the cuts | 234 | 0 | $0.00 |

The 234 are 100 reviewer lens forks and 134 fixer check forks.
A miss is a fork start that writes over 50k tokens and reads under a fifth of its prompt, as in the earlier study.

## 4. The bouncer

| role | before: sessions | before: setup prompt | before: setup share | after: sessions | after: setup prompt | after: setup share |
|---|---|---|---|---|---|---|
| `code-bouncer-seed` | 326 | 26,286 | 60.4% | 34 | 15,493 | 29.3% |
| `code-bouncer-judge` | 429 | 34,253 | 72.9% | 47 | 18,581 | 46.7% |
| `code-bouncer-verify` | 82 | 21,448 | 48.8% | 17 | 15,488 | 30.0% |
| `code-burler-review` | 433 | 28,640 | 13.5% | 47 | 26,005 | 12.0% |
| `code-burler-fix` | 369 | 28,931 | 18.9% | 45 | 26,203 | 16.3% |
| `arbiter` | 131 | 21,845 | 31.5% | 20 | 21,229 | 30.6% |

The setup share is the setup turns and the re-reading of the setup prompt on every later turn, against the main session's cost.
The judge ran 4.1 turns a session against 6.0 before, so its setup is still near half of it.

One bouncer session a run instead of one a pass:

| window | runs | bouncer sessions | bouncer cost | setup turns after the first session | re-write after a gap | reading the carried context | net saving |
|---|---|---|---|---|---|---|---|
| before the cuts | 326 | 837 | $106.80 | $37.62 | $32.69 | $27.12 | -$22.19 |
| after the cuts | 34 | 98 | $11.17 | $1.96 | $4.05 | $2.61 | -$4.70 |

Of the 64 gaps between passes after the cuts, 24 were under five minutes and 40 five minutes to an hour,
so most passes would still write the carried context to the cache again.

## What follows

The cuts took about $1.00 a run out of the forks on loomyard and put it back into the main sessions,
which now carry more of the review and the fix themselves.
The per-run cost stays where it was, and the earlier study's ranked cuts still stand as it gives them.
A second or third Code-Review round is the one cost in this window the earlier study did not measure:
$0.59 a loomyard run in the reviewers' main sessions alone, before the fixer and bouncer sessions each extra round brings.
