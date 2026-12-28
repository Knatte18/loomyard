# What lym can learn from how Claude Code's creator works today

```yaml
date: 2026-12-26
commit: 3410eeaf0
by: cherny-workflow-study, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  items 1 and 4 are recurring board notes: `flaky-tests-weekly`, `docs-check-monthly` and `open-studies-monthly`;
  item 2 is taken into the project `goal-driven-projects`;
  item 3 is `docs/security.md` (`security-threat-model-page`);
  of item 5 only the first part is taken over, passages rendered only where they apply (`darn-prompt-fitting-passages`):
  the darn writer's prompt leaves out the .NET and test rules where they cannot apply,
  and the measurement rule stays, because labels cannot rule it out;
  the bench of a shorter prompt is turned down for now.
```

Boris Cherny, who created Claude Code, described in December 2026 how he works with it now.
Which of his habits does lym have, which does it reject for a good reason, and which should it take over?

## Answer

Five things are worth taking over, the best first:

1. [A weekly job that fixes flaky tests](#1-a-weekly-job-that-fixes-flaky-tests), from failures lym already records and never reads back.
2. [A written way to start and try the program](#2-a-written-way-to-start-and-try-the-program), kept in the repository, for the evaluation of goal projects.
3. [One page that states the threat model](#3-one-page-that-states-the-threat-model).
4. [A monthly check of docs and open studies](#4-a-monthly-check-of-docs-and-open-studies).
5. [A trial of a shorter writer prompt](#5-a-trial-of-a-shorter-writer-prompt), before anything is cut.

The first and the fourth need no code: a recurring board note does it, and the board holds none today.
Most of the rest of what he describes lym has already, often in a stricter form.

## Sources, and how far to trust them

- **The thread.** Cherny posted [12 tips on X][thread] on 2026-12-23.
  X refused the read, so the text was read in [a copy][mirror]; a second copy agreed with it.
- **The article.** [The Decoder's retelling][decoder] was read whole.
  Its account of the habits matches the thread.
  It adds one claim the thread copy lacks: that Anthropic says auto mode makes better security decisions than human developers.
- **lym** was read in the code and in this hub's resolved config, at the commit above.

The thread is one person's account of his employer's product, and it gives no figure for any result.
This is what else speaks for or against his claims:

| Claim | Other support |
|---|---|
| Reviews by Claude raise quality | [Anthropic][review-blog]: pull requests with substantive review comments went from 16 % to 54 %. That is the vendor's own count, and it shows more comments, not fewer bugs. lym's own [count](review-catch-count.md) found 242 review findings fixed before landing in 40 runs. |
| Claude does most pull request approvals | None found. Anthropic's post of March 2026 said that its review does not approve, "that's still a human call". |
| Auto mode allows and blocks the right calls | [Anthropic][auto-blog]: 0.4 % of 10,000 real calls wrongly blocked, but 17 % of 52 real overeager actions let through. No independent figure was read. |
| A goal works better than steps | Partly, from lym: a separate plan cost 82 % and 105 % of a whole `darn` run on two tasks, and the blind review split one each ([bench](lean-arras-vs-darn-bench.md)). |
| Checking its own work gives better results | The published game benchmarks in [goal-driven-research](goal-driven-research.md) point the same way: a loop that plays and repairs scored higher in the same time. |
| Routines, principle files, videos, the cloud | None found. |

## Worth taking over

Costs in dollars build on `lym report cost` as [goal-driven-research](goal-driven-research.md#what-runs-cost-here) quotes it:
a landed `darn` run on `light` cost $7.35 on average.
What each item would cost is an estimate.

### 1. A weekly job that fixes flaky tests

**His habit:** "fix the root causes for all our flakies. use the data from ci to find flakes. be exhaustive. do it weekly."

**lym today:** the landing gate runs a failure once more on the same head.
When that passes, `flakySection` in `internal/landingshed/finalize.go` lists the tests in the landing commit under `## Flaky test failures`.
No code reads those lists back, and no agent text asks anyone to.

- 41 of the 493 landings on `main` since 2026-12-12 carry such a list, which is 8 %.
- The same tests return.
  `TestRun/DevServeKeepsItsOwnPortAndTheDevMarks` stood in 8 lists from 12-16 to 12-24 before it was fixed on 12-25.
  The Ctrl-C test in `internal/reedcli` stood in 8 lists before its fix on 12-19.

**What it gives:** fewer second gate runs, which hold the parent lock, and fewer failures that hide a real race.

**What it costs:** a recurring note with `"recur": "weekly"`, and about one `light` run a week.
The brief can be close to his: read the lists since the last run, take the tests that appear most, fix the causes, and loosen no check.

**Where it belongs:** the board.
If the job proves its worth, a `lym report` verb that ranks the tests can replace the search through git.

### 2. A written way to start and try the program

**His habit:** a skill named `verify` under `.claude/skills/` says how to build the program, drive it and look for faults.
He calls this the tip that is as relevant now as a year ago.

**lym today:**

- It is strong on tests: tiers, `red-first`, a gate on the merged tree, and tests that run a built `lym`.
- No ordinary writer or reviewer is asked to start the program the repository builds.
  The hardener does drive modules, but only in a campaign of its own.
- Drift can compare behaviour before and after a change, but `drift.enabled` is `false` on this hub.
- `goal-evaluation`, a planned part of the project `goal-driven-projects`, has an agent try the built program for real.
  Its entry does not say where that agent learns how to start, steer and read the program.

**What it gives:** each evaluation starts from the same tested steps, and does not spend its time finding out how to start the program.
It also makes answers comparable from one evaluation to the next.

**What it costs:** little code.
The first task that makes the program runnable also writes the steps, and the evaluation's brief names the file.

**Where it belongs:** in `goal-evaluation`, with the file in the goal project's own repository.
A `verify` skill is a natural form, since the engine finds it by itself.
Claude Code's bundled skills are switched off in hub worktrees (`disableBundledSkills`), so its own `/verify` is not there to write one.
For lym's own repository the tests on a built `lym` already do most of this job.

### 3. One page that states the threat model

**His habit:** he is "experimenting" with `docs/PRODUCT.md`, `docs/DESIGN.md` and `docs/SECURITY.md`,
and finds threat models the most useful, since without them Claude "can assume the worst and be overly conservative".

**lym today:** the parts exist, but no page joins them.

- `internal/shellguard/doc.go` says that the guards are guardrails and no barrier.
- `docs/guides/hub-view.md` has a section on its trust boundary.
- The peer and farm rules lie in `pattern/PATTERN-peer-join.md` and `pattern/PATTERN-gate-farm.md`.
- A search of `docs/`, `pattern/`, `contracts/` and the package docs for "threat", "attacker" and "trust boundary"
  finds only the hub view's section outside `docs/research/`.

The page is most useful now.
The tent around sessions was removed on 2026-12-22 (`60beb0e38`),
so an agent, and what it builds, runs with the user's own rights.
[llm-code-run-unconfined](llm-code-run-unconfined.md) is still open and describes the time before that.

**What it gives:** designers and reviewers get one answer to what lym defends against,
such as mistakes by its own agents, strangers' text and other machines, and what it accepts.
Whether lym's reviewers are too cautious today was not measured, so this gain rests on Cherny's word.

**What it costs:** one `docs` run, and the operator's yes to each accepted risk.
The page must stay short and link to the rules, or it becomes one more copy that goes out of date.

**Where it belongs:** `docs/security.md`, linked from `PATTERN.md`'s network entries and named in the design and review prompts.

### 4. A monthly check of docs and open studies

**His habit:** weekly routines keep docs up to date and fold finished experiments into the code.

**lym today:** each run updates the docs its own change makes stale, and tests guard some of them.
Nothing checks the whole on a schedule.

- One sweep on 2026-12-25 checked 209 claims that docs disagree with the code, and 169 led to a correction (`c2fcc0054`).
- 66 of the 270 reports with a status under `docs/research/` stood as `open` before this one.
  They are lym's unfinished experiments: a result was paid for, and nobody has said yes or no to all of it.

**What it gives:** wrong docs mislead every agent that reads them, and open studies hide good proposals.

**What it costs:** two recurring notes with `"recur": "monthly"`.
The docs check is one run on `docs`.
The studies check only proposes a status for each open report; the operator's time to answer is the real cost, so cap it at the ten oldest.

**Where it belongs:** the board.

### 5. A trial of a shorter writer prompt

**His habit:** "just give Claude a high level prompt the way you would a coworker".

**lym today:** the board entry already states a goal, and `darn`, the default recipe, goes from it straight to the change.
The rules around the goal are long, however:

- The prompt for this study was 7,501 words, for a run that writes one report.
- About 550 of them cover test measurements and .NET test projects, and about 380 cover how to write tests.
  Neither applies here.
- The stencils grew from 55,559 words on 2026-11-01 to 88,665 today.
  Growth stopped in December, when shared rules were stated once.

**Why not cut at once:** many of the rules are no steps for a weaker model.
They are limits that code also enforces, or answers to faults that happened, and a bigger model does not guess them.
The [one-shot comparison](one-shot-comparison.md) had a blind review rank lym's result above a bare agent's on all three tasks,
but it changed prompt, gates and review together, so it does not say what the prompt was worth.

**What to do:**

1. Render a passage only for a run it can apply to.
   Candidates are the measurement rules, the .NET lines on a Go hub and the test rules in a run that only writes a report.
2. Bench a short prompt, with the goal, the limits and the way to hand off, against today's on three landed tasks.
   Keep the gates and the review the same.
3. Repeat the bench when a new model family arrives, as he advises for tasks that failed.

**What it costs:** the first part is small.
A write on Opus 5.6 cost $3.78 in [the model bench](model-bench-opus-5-6.md), so six writes are about $23, plus the judging.
The prompt is a small part of a run's cost, so expect better focus and less upkeep of texts, not a large saving.

**Where it belongs:** `contracts/stencils/darn/` and `internal/darnengine`.

## What lym does already

| His habit | In lym |
|---|---|
| Give bigger assignments | `goal-driven-projects` is this idea with checks and a budget. `raddle` was changed to file fewer, larger parts. |
| Run many agents without tending them | The dobby starts released tasks, each in its own worktree, and the autonomy module settles stops. |
| Routines on a schedule | `"recur"` files a released task daily, weekly or monthly (`internal/boardengine/recur.go`). It is built and unused. |
| Delete dead code | The board tidy runs the `upkeep` gate key after every fifth landing here, and files a note per function no `main` reaches. |
| Speed up test runs | The gate holds each package to a time budget and a cost baseline, and `docs/research/speed/` holds the studies. |
| Ground rules in the repository | `PATTERN.md` and `pattern/`, many of them held by a test. |
| Review by the agent | A separate reviewer, fixer and judge, with rounds set by the profile. |
| A chosen review depth | The profiles `speed`, `light`, `solid` and `wide`. A `darn` run on `light` gets one round on `opus[medium]`. |
| Stewarding: fix tests and builds until the change can land | Cold gate fixers, and the merge fixer at landing. |
| Approval without a person | `beam.pull_request` is `off` on this hub, so a gated and reviewed run lands by itself. |
| Work from Slack | `lym slack` relays channels to the orchs. |

Cherny does not say which review depth he picks himself.
`/code-review medium` is an example in his text; he says only that his own reviews run in CI.

## Turned down

- **Auto mode's second model on each tool call:** a miss rate of 17 % is no fence, and repeated blocks can stop a session nobody watches.
  lym's guards are fixed rules with a way forward in each refusal.
  The gap it would fill is real, but a fence around the process is the answer to it, not a second opinion.
- **Work in Claude's cloud:** his reasons were an open laptop, old checkouts and crashes from too many processes.
  lym answers them with machines that stay on, managed worktrees, the farm and memory caps.
- **Claude Code's own routines:** they start fresh cloud sessions outside the board, the gates and the landing; `recur` does the same job inside them.
- **Fuzzing on a schedule:** the repository has no fuzz test, and the [run engine bug hunt](bug-hunt-runs.md) found mostly torn files, which fuzzing a parser does not find.
  One try on `lymnet/farmwire`, which decodes what another machine sends, would be the place to start.
- **`docs/PRODUCT.md` and `docs/DESIGN.md`:** `README.md`, `docs/overview.md` and `PATTERN.md` hold this, and a second copy would drift.
- **Answering pull request comments and CI failures unasked:** the review wait reads only the pull request's status, and this hub opens none.
  Look again when a hub with `beam.pull_request: review` is in daily use.
- **Interactive pages and videos as a standing output:** no figure shows a gain, and hub sessions are denied the `Artifact` tool, which publishes outside the machine.
  The operator can ask the orch for one local page when a design is hard to follow.
- **Connectors to outside tools in every session:** they cost context in each session, and lym's agents get what they need from `lym` verbs and `gh`.
- **Smaller bundles:** lym ships one binary, and its size troubles nobody.

## Limits of the study

- The thread was read in a copy, not on X.
- Nothing was built or tried, and no session ran with a changed prompt.
- The flaky lists count only failures at the landing gate, so the true number is higher.
- The word counts are of the text as stored, comments for maintainers included, except the prompt of this study, which was counted as sent.

[thread]: https://x.com/bcherny/status/2135821781680509089
[mirror]: https://threadreaderapp.com/thread/2135821781680509089.html
[decoder]: https://the-decoder.com/how-claude-codes-creator-boris-cherny-changed-the-way-he-works-with-his-own-tool/
[review-blog]: https://claude.com/blog/code-review
[auto-blog]: https://www.anthropic.com/engineering/claude-code-auto-mode
