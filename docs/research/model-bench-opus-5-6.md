# Opus 5.6 against Opus 5.5 as darn writer and Code-Review reviewer

```yaml
date: 2026-12-22
commit: 528af50ab
by: model-bench-5-6, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

`claude-opus-5-6` came out on 2026-12-21, and the alias `opus` follows the newest model.
This bench compares it with `claude-opus-5-5`, both at `medium`, on one landed task:
each model wrote the change from the task's base commit, then each reviewed one and the same change with a lens fan.
A sibling bench does the same for Sonnet; the two families are not compared.

Every result rests on one session per model and round.
This report was written by a session on Opus 5.6, one of the two models under test;
the quality calls are the blind judges'.

## Answers

- **Speed: 5.6 is faster.**
  It wrote 129 output tokens a second against 105 in the write round, and 130 against 117 as reviewer.
  The write took 442 s from prompt to finish against 626 s, 29% less.
  The review took 308 s against 320 s, 4% less, which one sample cannot tell from noise.
- **Quality: 5.6 did better in both rounds.**
  The write judge found no medium-impact defect in the 5.6 change and two in the 5.5 change.
  It would land 5.6's, about two in three sure.
  The review judge preferred the 5.6 review, about four in five sure.
  Both reviews found the two high-impact problems, and neither had a finding that was false.
  5.6 alone found two more of medium impact, and it blocked the change where 5.5 approved it.
- **Fan-out: both models ran the fan as asked.**
  Each started one fork per lens, had all three running at once, waited for all of them and used findings from each.
  No fork audit failed.
- **Cost: 5.6 costs a little more.**
  The write cost $3.78 against $3.62, and the review $3.04 against $2.51.
  The prices are equal; 5.6 reads more into its context.

## Recommendations

No setting has to change for a role on `opus`:
the alias already resolves to 5.6, and nothing here argues for a pin to 5.5.

| Role | Recommendation | Rests on |
| --- | --- | --- |
| darn writer | Take 5.6 at `medium`. | One write each: faster, no medium-impact defect against two, 4% dearer. |
| Code-Review reviewer | Take 5.6 at `medium`. | One fan review each: more valid findings and a fitting verdict, 21% dearer. |
| Implementer, where it runs on Opus | Take 5.6. | Not measured; carried over from the write round. |
| Fixer, where it runs on Opus | Take 5.6. | Not measured; carried over from both rounds. The Code-Review fixer runs on Sonnet, which the sibling bench covers. |
| orch | Take 5.6, and watch its context size. | Not measured. 5.6 filled its context faster in both rounds, and an orch session is long. |

## Round 1: write

The task is `spawn-fits-window`, landed on 2026-12-05 as `f37ab6ea3`:
admit an agent on an account only when its expected use fits the account's window.
Both sessions started at 14:26:11 with the same prompt, load average 2.8 at the start and 1.9 at the end.

| Measure | Opus 5.5 | Opus 5.6 |
| --- | --- | --- |
| Prompt to finish | 626 s | 442 s |
| Time to the first tool call | 2.1 s | 1.8 s |
| Model time | 587 s | 420 s |
| Output tokens a second | 105 | 129 |
| Model calls | 58 | 18 |
| Tool calls | 115 | 131 |
| Output tokens, thinking in them | 61,559 / 23,439 | 54,276 / 16,509 |
| Cache write tokens | 199,968 | 342,461 |
| Cache read tokens | 6,952,637 | 3,095,315 |
| Uncached input tokens | 118 | 38 |
| Largest context | 199,969 | 352,716 |
| Dollars as billed | 3.62 | 3.78 |
| Dollars with cache writes at the 1-hour price | 4.22 | 4.80 |
| Change, lines added / removed | 481 / 47 | 604 / 19 |

Most of the time saved comes from fewer model calls: 5.6 put about seven tool calls in each, 5.5 two.
5.6 read widely before its first edit, which made its context larger and its cache writes 71% higher.

The 5.6 dollars hold $0.36 for a background call outside the turn:
near 345,000 tokens of context Claude Code summarized the session ahead of a compaction, which never came.
Its tokens are left out of the token rows.

### Quality of the change

| Judge's count | Opus 5.5 | Opus 5.6 |
| --- | --- | --- |
| High impact | 0 | 0 |
| Medium impact | 2 | 0 |
| Low impact | 2 | 3, one unsure |

- **5.5** measures the points a row's agent spent, which is what the task names, in a small and self-contained change.
  The first agent of every run dobby starts escapes the estimate; its description says so.
  A session already admitted counts for later launches only over the one-hour horizon,
  so runs started close together overcommit the window.
- **5.6** takes the run time from the archived runs' usage records and multiplies it by the rate measured now.
  It judges the start of a run too, counts an admitted session to its expected end,
  and has a way out for a session no window can hold.
  Its estimate is coarser, since the time includes waiting, and it lists every archive tag at every ask.

The judge found no rule break and nothing that would fail to build in either.
Both changes build and pass `go vet` on the packages their writers named.
**No test of either change has been run.**
Both are kept as diffs against `0312ee037`, so their tests can run later.

## Round 2: review with a lens fan

Both sessions reviewed the same change, the task's code as it stood at its first review, with the `review-code` fan.
Both started at 14:39:47, load average 3.3 at the start and 2.2 at the end.

| Measure | Opus 5.5 | Opus 5.6 |
| --- | --- | --- |
| Prompt to finish | 320 s | 308 s |
| Time to the first tool call | 2.2 s | 1.8 s |
| Model time, reviewer | 306 s | 280 s |
| Output tokens a second, reviewer | 117 | 130 |
| Model calls, reviewer / forks | 16 / 13 | 15 / 10 |
| Output tokens, forks included | 50,289 | 50,642 |
| Cache write tokens, forks included | 186,761 | 284,026 |
| Cache read tokens, forks included | 2,828,318 | 3,055,841 |
| Uncached input tokens, forks included | 60 | 52 |
| Largest context | 173,524 | 253,093 |
| Dollars as billed | 2.51 | 3.04 |
| Dollars with cache writes at the 1-hour price | 3.07 | 3.90 |

### The fan

| Measure | Opus 5.5 | Opus 5.6 |
| --- | --- | --- |
| Lenses asked for | 3 | 3 |
| Forks started | 3 | 3 |
| Start of the first to start of the last | 20 s | 19 s |
| Most running at once | 3 | 3 |
| Fork run times | 40 to 56 s | 31 to 61 s |
| Reviewer waited for all | yes | yes |
| Forks whose findings the review never used | 0 | 0 |
| Fork audit failures | 0 | 0 |
| Findings from a lens / from the reviewer itself | 6 / 2 | 12 / 2 |

Neither model started its forks in one step: each fork came about ten seconds after the one before it.

This bench ran no review without a fan, so it cannot say what the fan finds beyond a single reviewer.
The findings' own origin marks credit the lenses with most of them, both high-impact ones included,
but a reviewer without a fan might have raised those itself.

### Quality of the review

| Judge's count | Opus 5.5 | Opus 5.6 |
| --- | --- | --- |
| Findings | 8 | 14 |
| Hold, high impact | 2 | 2 |
| Hold, medium impact | 1 | 3 |
| Hold, low impact | 4 | 6 |
| Do not hold | 0 | 0 |
| Unsure | 1 | 3 |
| The review's verdict | APPROVED | BLOCKING |

- **Found by both:** an account with no measured rate has room for any session,
  a run's first agent is never judged by its expected time, and no test reaches the refusal when no account has room.
- **5.6 alone, medium impact:** the runner behind webster's own verbs never judges the agents it starts,
  and a resumed session records only the time since its resume.
- **5.5 alone:** the refusal's text misstates how far the forecast reaches, a nit.
- **5.5 underrated its findings:** it called both high-impact problems medium and approved the change.
  In a live run an approval sends the change on with them open.
- **5.6 overrated one:** it blocked on a missing entry in a rule's list, a duty the rule's text does not settle.

An earlier study of this change, `sonnet-fan-bench`, knew eight problems.
The judge saw them only after its verdict.

| Known problem | Opus 5.5 | Opus 5.6 |
| --- | --- | --- |
| A session too large for a fresh window never fits | missed | found |
| A run's first launch is not judged | found | found |
| An undecodable history is never repaired | found | found |
| Docs still state the old admission rule | part | part |
| The `lymdirs` package doc misses the new place | missed | found |
| A test row that pins nothing new | missed | missed |
| No test of the refusal when no account has room | found | found |
| The account order listing ignores the fit check | missed | missed |

The first row is the defect that study counts as the most serious here.
5.6 rated it medium, since the wait ends today when the account's samples age out.

## Method

- **Write.** Each session ran in its own pair at `0312ee037` with the task's records at its writer's start.
  The [prompt](model-bench-opus-5-6/round-1-prompt.md) is the current darn writer's text.
  It is cut to one session with no gate, no test run and no subagent.
  Its paths are relative, so every session got the same bytes.
- **Review.** Each session was the real Code-Review row, driven once with `lym loom step`, ending before any fixer,
  on commit `c06e3ae0b`: the base with `sonnet-fan-bench`'s `round-1.diff` applied.
  The records are that study's, with one line added to the round's focus: run no gate and no test.
- **What the pairs held.** `docs/research` was absent from both trees.
  The transcripts show no read of the landed change, a later commit, another worktree or `docs/research`.
- **Models.** Every session and fork ran the model it was meant to, by its transcript.
  Claude Code itself made one small Haiku call in each review session, under a tenth of a cent.
- **Judges.** One `claude-fable-5-2[medium]` session per round, 299 s and 228 s, read its two inputs as A and B.
  The letters were drawn at random.
  The [key](model-bench-opus-5-6/key.md) maps them.
  The write judge also read the landed change, as one valid solution.
- **Measures.** [measure.jq](model-bench-opus-5-6/measure.jq) reads a transcript, one count per message id.
  The time runs from the task prompt, after the skills are loaded, to the last output.
  Output tokens a second is output, thinking included, over the time spent in model calls.
  Fork tokens and the review dollars come from Claude Code's own cost record at the session's end,
  which agrees with the script on the 5.5 write to the cent.
- **Prices.** Dollars per million tokens for both models: input 4, cache read 0.20, output 20,
  and cache write 5 for five minutes or 8 for one hour.
  These sessions wrote the five-minute cache only, so "as billed" uses 5.
- **Sessions.** Six in all: two writes, two reviews, two judges, with no rerun.
  Account B went from 86% to 87% of its week, with the sibling bench running on it at the same time.

## Limits

- One session per model and round: a rerun of either model could land elsewhere.
- One task, in one package family, and one judge per round, with no second judge.
- The two judges could tell the designs apart but had nothing that named a model.
- Four bench sessions ran at once on one account, so the token rates may be lower than a lone session's.
  Both models met the same load.
- Whole darn runs with their verify gates were not measured.
- Effort was held at `medium`; whether `low` on 5.6 matches `medium` on 5.5 is open.

## Follow-ups

- **Test both written changes**: once the farm is up, apply each diff to `0312ee037`
  and run the tests of the packages it touches.
- **Trial whole darn runs**: two or three tasks per model from entry to landing.
  Count verify attempts, fixer sessions, review rounds, defects found after landing, total dollars and total time,
  since a faster first write is worth little if its gate fails more often.
- **Add 5.6 to the price table**: `internal/shuttleengine/claudeengine/pricing.go` has no row for `claude-opus-5-6`.
  Its Sonnet 5.5 row gives the cache-read price as 0.20, and the price list says 0.10.
- **Watch context size on long sessions**: 5.6 reached 353,000 tokens in seven minutes of writing,
  and Claude Code prepared a compaction.
- **Fix two faults still on `main` at `528af50ab`**, both found by 5.6's review and confirmed by the judge:
  the runner in `internal/webstercli/wiring.go` sets no launch estimate and records no span,
  and a resumed session's span starts at its resume, since `internal/shuttleengine/run.go` stamps `CreatedAt` anew.

## Files

[model-bench-opus-5-6/](model-bench-opus-5-6/) holds the three prompts, `measure.jq` and `key.md`;
`write/`, with each model's `change.diff` and `summary.md` and the judge's `verdict.md`;
and `review/`, with each model's review, lens reports and `usage.yaml`,
the judge's `verdict.md` and `known-check.md`, and `known.md`.
