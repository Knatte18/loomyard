# Where the Claude tokens went, 2026-12-27 to 2027-01-02, and what would cut them

```yaml
date: 2027-01-02
commit: 0018772e8
by: spend-week-study, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the savings of the fixer on Haiku and the orch on Sonnet are declined,
  and the others are not yet acted on.
```

Every dollar figure is the API list price of the tokens, as `lym report cost` uses it.
A subscription bills no dollars, so the figures rank where the usage goes.

- **The hub used $5,396 in the window: 93.6 % in runs, 4.9 % in the orchs, 1.5 % in the helper agents.**
  The writers with their subagents are 43.0 %, Code-Review 40.5 %, and Describe with its review 4.0 %.
- **New reading is the largest part of what the writers and the reviewers cost.**
  It is 40 % of a writer's cost and 48 % of a reviewer's.
  Rereading the context each turn is 19 % and 17 %, and the fixed text at the start about 5 %.
- **The largest single saving is a model change: the reviewer on Sonnet, 14.0 %, untested.**
  The largest without a model change is to drop Code-Review for changes under 100 lines, 3.7 %.
- **Small changes do pay for steps they hardly need.**
  Under 100 lines, Code-Review is 64 % of what the runs cost, over twice the writer.
  In nine such runs it changed files in five, and five of its six findings were about text.
- **The second review round of `solid` is worth keeping for large changes and for a first round that blocked.**
  It cost $330, 6.1 %, and fixed 54 high or medium defects in 43 of 157 runs.
  Without it for the other runs the saving is 0.9 %, and four runs would have lost a fix.
- **An orch context cycle costs $3.46 on the mean, about 48 minutes of work.**

## Method

One pass read every transcript of this hub under `~/.claude-account1/projects` and `~/.claude-account2/projects`,
main sessions and their forks and subagents,
and kept the requests from 2026-12-27 00:00 to 2027-01-02 07:24, local time.
A request counts once per message id, at the prices of `internal/shuttleengine/claudeengine/pricing.go`.
For 4,606 run and helper sessions the sum was held against the cost Claude Code itself stores at the end of a session.
In sessions that never compacted the two differ by $26 in all.

To see what a token was spent on, each piece of context was followed through its session.
What a request adds to the prompt is divided over the tool results, messages and own output that came before it, by length.
Each later request then charges every piece its share of the cache read.

**What the sum leaves out.**
The request that writes a compact summary is in no transcript, and so in no figure here or in `lym report cost`.
The stored session costs put it at $148 for 370 compactions in runs and helpers, about $0.40 each.
At that price the orch's 70 add about $28, so the real spend is about 3 % higher.

Questions 2 and 3 use 60 landed runs, 20 each of `light`, `solid` and `research`, evenly spaced by landing time.
Their shares were scaled to the week with each role's own cost.
Forty of them had a Code-Review; no `research` run did.
The cost per change size uses all 449 landed runs with a known size outside `research`, since the first pass already held it.
Size is the lines added and removed by the landing commit.
The question on the second round uses every landed `solid` run, not a sample.

## 1. Where the spend goes

| Part | Cost | Share |
|---|---|---|
| Runs | $5,050 | 93.6 % |
| Hub orch, with its subagents | $245 | 4.5 % |
| Beam orchs | $18 | 0.3 % |
| Helper agents | $83 | 1.5 % |

The helpers are triage $34.81, board tidy $34.69, the answerer $8.86, intake $3.32 and friction $1.02.

| Role | Cost | Share |
|---|---|---|
| Writer, main session | $1,940 | 35.9 % |
| Writer's subagents, in 43 sessions | $372 | 6.9 % |
| Code-Review reviewer, main session | $1,210 | 22.4 % |
| Reviewer's lens forks | $303 | 5.6 % |
| Code-Review fixer, main session | $413 | 7.7 % |
| Fixer's check forks | $100 | 1.8 % |
| Bouncer: seed, judge and verify | $115 | 2.1 % |
| Arbiter | $44 | 0.8 % |
| Describe | $102 | 1.9 % |
| Describe-Review | $116 | 2.1 % |
| Merge conflict resolver | $62 | 1.1 % |
| Gate fixer | $38 | 0.7 % |

Opus is 74 % of the spend, Sonnet 26 %, Fable 0.5 % and Haiku nil.
The tokens are 7,933M read from the cache, 688M written to it or fresh, and 87M of output;
they cost $1,216, $2,799 and $1,381.

Each large role, split by what the money bought:

| Role | Fixed text, first time | New reading | Own output | Rereading the context | Other |
|---|---|---|---|---|---|
| Writer | 5.5 % | 39.5 % | 32.4 % | 19.3 % | 3.3 % |
| Writer's subagents | 1.6 % | 44.4 % | 26.4 % | 27.2 % | 0.4 % |
| Reviewer | 4.1 % | 48.1 % | 28.7 % | 17.3 % | 1.8 % |
| Reviewer's forks | 0 % | 15.1 % | 41.7 % | 37.9 % | 5.3 % |
| Fixer | 4.7 % | 24.3 % | 37.4 % | 32.2 % | 1.4 % |
| Describe | 14.5 % | 40.4 % | 24.3 % | 20.0 % | 0.8 % |
| Describe-Review | 8.2 % | 45.5 % | 27.9 % | 18.1 % | 0.3 % |
| Hub orch | 3.5 % | 25.5 % | 27.1 % | 38.9 % | 5.0 % |

Own output holds its later write to the cache.
Of the writer's rereading, $259 is text it has read, $75 fixed text and $30 its own output.

Two things changed since `spend-2026-12-02`, a deleted report that `72ef1d38d` holds:

- **Writers now compact.** 273 compactions in 153 of 549 writer sessions, against 19 in that week.
  They come at about 365k tokens, and the median writer reaches 265k.
- **Forks start from their parent's cache.** A reviewer's fork adds 2.6k tokens on the mean when it starts.
  In that week one fork in each fan wrote the whole context again, 10.1 % of the spend.

## 2. What the large roles read and do not use

A file counts as unused when no later call or text of the session names it.
A session's thinking is not recorded, so a file that only informed a judgement looks unused: read each figure as an upper bound.
The kinds overlap little, and the first is counted only for the part of the file that was not edited.

| # | Kind | Cost | Share | Example |
|---|---|---|---|---|
| 1 | A whole file read for edits to under a tenth of its lines, by writer and fixer | $233 | 4.3 % | `accepted-fix-lost-on-merge` read the 1,066 lines of `finalize.go`, 21.9k tokens, and changed 2 |
| 2 | Earlier messages a compaction keeps and writes to the cache again | $167 | 3.1 % | `cuts-llm-driver` compacted 11 times in 130 turns |
| 3 | PATTERN backgrounds, by writer and reviewer | $138 | 2.6 % | `timing-misses-failed-outer-rows` read two line spans of `PATTERN.local.md`, 10.9k tokens; 8 of 51 reviews name a PATTERN entry |
| 4 | Files the writer never names again | $134 | 2.5 % | `timing-misses-failed-outer-rows` read `fake_test.go`, 13.1k tokens |
| 5 | The reviewer's instruction files | $126 | 2.3 % | the first one is about 15k tokens in every review, with checks for plan cards that a darn run does not have |
| 6 | Files the reviewer never names again | $124 | 2.3 % | `farm-sends-data-directories` read `farmroute.go`, 17.2k tokens |
| 7 | The diff read again by the Bouncer's seed, Describe and Describe-Review | $97 | 1.8 % | `cuts-ownership-check`: 51.9k tokens in Describe and 43.6k in its review |
| 8 | Search hits in files that are never named again | $80 | 1.5 % | `one-read-of-the-board`: one search hit 122 files, 33 of them named later |
| 9 | The writer's prompt file | $74 | 1.4 % | about 17k tokens in every session, with rules for measurements, `tier3` tests and stop reports that few tasks meet |
| 10 | The whole board and the other runs, at the start of a run | $58 | 1.1 % | `cuts-orch-instructions` printed the whole `lym board list`, 11.6k tokens |

Reading the same span twice with no edit between was rare: almost all of it came after a compaction, about $41.

## 3. What small changes pay for

| Lines changed | Runs | Cost of the runs | Writer | Code-Review | Describe | Describe-Review |
|---|---|---|---|---|---|---|
| under 50 | 48 | $143 | $37 | $92 | $6 | $7 |
| 50 to 99 | 42 | $166 | $47 | $105 | $6 | $7 |
| 100 to 299 | 128 | $785 | $264 | $460 | $22 | $25 |
| 300 to 999 | 135 | $1,316 | $459 | $757 | $33 | $36 |
| 1,000 and over | 96 | $1,712 | $817 | $734 | $34 | $38 |

What the steps changed in the 40 sampled runs that had them:

| Lines changed | Runs | Review's fixer edited files | Runs with a BLOCKING or MEDIUM finding | Findings fixed | Describe-Review found a fault |
|---|---|---|---|---|---|
| under 100 | 9 | 5 | 1 | 6 | 0 |
| 100 to 299 | 12 | 12 | 7 | 43 | 11 |
| 300 to 999 | 10 | 10 | 6 | 49 | 7 |
| 1,000 and over | 9 | 9 | 6 | 66 | 8 |

- **Under 100 lines the review found text, not code.**
  The one BLOCKING finding was a study's preamble left stale.
  Of the five LOW and NIT findings, four were about the wording of a comment, a doc or a message.
  One was a fault in behavior: a held message whose sender got the wrong reason.
  Nine runs are few, so a rare serious defect could be missing here.
- **From 100 lines up the review earns its place:** the fixer edited files in all 31 runs.
- **The lens forks carry the review.**
  Of the 159 findings whose origin is recorded, 138 came from a lens, all 10 BLOCKING ones among them.
  The `code-scope` lens raised 12, three of them BLOCKING or MEDIUM.
- **Describe changes no code.**
  It rewrites the writer's own description from the whole diff.
  Describe-Review then still found a fault in 26 of 40 descriptions, none of them in a change under 100 lines.

### The second round of `solid`

Of 255 landed `solid` runs, 157 had a second Code-Review round and four of those a third.
The rounds after the first cost $246 for the review, $62 for the fixing and $23 for the Bouncer and arbiter:
$330, 15 % of what those runs cost and 6.1 % of the whole spend.
The second review approved in 129 of the 156 runs with a record of it.

A later round may raise a new finding only when it is BLOCKING and sits on a line changed since the round before.
So it finds what the fixing brought in or left, and never looks again for what the first round missed elsewhere.

| Found in a later round, BLOCKING or MEDIUM | Count |
|---|---|
| New and fixed | 28 |
| … a fault in behavior | 7 |
| … a failing test that the gate would have stopped, such as a help text over its byte cap | 7 |
| … a broken repository rule, such as a hand-written stand-in | 14 |
| Carried from the round before, since the fix was incomplete, and fixed | 26 |
| Carried and left to the parent | 7 |

"Valid" here means that the fixer fixed it; nobody judged the findings again.
All seven faults in behavior sit in a file the first fixer had edited.
The records call two of them regressions against an earlier state of the code:
`markerless-conflict-resolved`, where a merge could land with its conflict markers, and `worktree-autonomy-rewrite-twice`.
For the other five the records do not say whether the fixing brought them in or the first round overlooked them.

**Would one Opus round have been enough?** For 114 of the 157 runs, yes: the later rounds fixed nothing of high or medium impact.
For these it would not:

| Change and first round | Runs | Cost of later rounds | Runs with a fix | … to behavior |
|---|---|---|---|---|
| under 600 lines, nothing BLOCKING | 39 | $51 | 4 | 2 |
| under 600 lines, something BLOCKING | 26 | $42 | 8 | 4 |
| 600 lines and over, nothing BLOCKING | 45 | $93 | 10 | 5 |
| 600 lines and over, something BLOCKING | 47 | $144 | 21 | 14 |

`solid` does not pay for a stronger reviewer than `light`: both use Opus at medium effort, and only the number of rounds differs.

## 4. The orch

The hub orch ran 70 context cycles in the window, for $242 in its main session.

| Per cycle | |
|---|---|
| Cost | mean $3.46, median $3.31, 90th percentile $4.92 |
| Length | median 48 minutes and 47 requests |
| Prompt | from 43k tokens at the start to 191k at the end |
| Cost by kind | cache writes $1.44, cache reads $1.34, output $0.67 |

What fills a cycle, with the later rereading included:

| Filling | Tokens | Cost |
|---|---|---|
| Its own output | 33.8k | $0.44 |
| System prompt, tools and instruction files | 18.9k | $0.30 |
| Files printed with `cat` | 18.0k | $0.26 |
| The compact summary | 12.4k | $0.20 |
| The role file | 9.0k | $0.16 |
| `lym board get` and `lym board list` | 11.5k | $0.16 |
| Messages kept by the compact | 5.6k | $0.09 |

A shorter summary, handoff and role file are under way in `orch-cycle-smaller`.
Halving the summary and the role file would save about $12 in such a week, 0.2 %.

The orch's one-hour cache lifetime is right.
Its window holds 225 gaps of over five minutes, 8 of them over an hour,
and a five-minute lifetime would write the context again after each.
Its writes would then cost about $190, against $101 now.

## 5. What would cut the spend most

The savings are shares of the $5,396, and they overlap: 1, 2, 3, 8 and 9 cut the same review, so they do not add up.
A model change assumes the same number of tokens and the same work, which nothing here tests.

| # | Change | Saving | What it may cost in quality | Size |
|---|---|---|---|---|
| 1 | Run the Code-Review reviewer and its forks on Sonnet. **Untested.** | 14.0 %, $756 | Serious defects missed | Config, after a bench |
| 2 | Run the Code-Review fixer and its forks on Haiku. **Untested.** | 7.3 %, $392 | Wrong or incomplete fixes, which then cost a second round | Config, after a bench |
| 3 | Skip Code-Review when the change is under 100 lines | 3.7 %, $197 | Stale comments and docs land; one small fault in behavior in nine runs | Small: the Bouncer settles by diff size |
| 4 | Run the writer on Sonnet under `light`. **Untested.** | 3.0 %, $160 | Weaker changes, and more for the review to find | Config, after a bench |
| 5 | Start half as many bug hunts | 2.7 %, $144 | Fewer faults found before they are met | None: a choice of what to release |
| 6 | Run the hub orch on Sonnet. **Untested.** | 2.3 %, $122 | Worse calls on stops and the board | Config, after a trial |
| 7 | Have writer and fixer read the span they will edit, not the whole file | about 2.2 %, $117, if half of kind 1 goes | Context missed, and some more turns | Small: one rule in the instructions |
| 8 | Halve the reviewer's instruction files, leaving out what a darn run cannot meet | 1.2 %, $63 | A check that is dropped by mistake | Medium: the rubric must know the recipe |
| 9 | Give `solid` a second round only after a BLOCKING finding or from 600 lines | 0.9 %, $51 | In 39 runs, a fix lost in 4, two of them to behavior | Small: a rule in the Bouncer |
| 10 | Have Describe start from the writer's text and read only what the fixer changed | about 0.7 %, $38 | An old claim left standing; Describe-Review still reads the whole diff | Small: the Describe prompt |

On the single rows:

- **1.** An earlier bench declined Sonnet as reviewer because it missed the most serious defect.
  That was Sonnet 5.5; the reviews now run on the 5.6 models, and nothing has compared those two.
  The price table also lists Sonnet's cache reads at $0.10 a million tokens where the December study used $0.20,
  so Sonnet now costs exactly half of Opus.
  The bench `sonnet-5-6-review-bench` is set up to answer this.
- **2.** Named in both December reports, and neither tried nor turned down.
  The saving is smaller than the 12.0 % stated then, since Sonnet's cache reads are cheaper and prompts over 100k tokens put Haiku on its dearer rate.
- **3.** A milder form keeps the reviewer and the fixer and drops the forks and the Bouncer under 100 lines.
  It saves 0.9 %.
- **4.** An earlier bench of a Sonnet writer with an Opus advisor left the writer on Opus.
  The model and the price have changed since, as for 1, and `sonnet-5-6-writer-bench` is set up to test it.
  For every writer the ceiling is 17.9 %, but large changes are where a weaker writer would cost most.
- **5.** Twenty studies named `hunt-` or `weak-` cost $289 in the window, and many of them used about ten subagents.
- **9.** Dropping every later round would save 6.1 %, and lose 54 fixes.

Already under way, and so not ranked:
`orch-cycle-smaller`, and `pattern-one-file-per-rule`, which lets an agent read one PATTERN background without searching the 254 KB file for it (kind 3).
