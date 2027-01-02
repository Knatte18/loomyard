# What a harness for unattended coding agents must get right, and what lym lacks

```yaml
date: 2026-12-31
commit: c65337f8f
by: harness-needs-web, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; of the eight choices, a run's agents can now start in tents when tent.agents names their kind;
  the list is empty by default, and no Claude session has been tried in a tent.
  Usage records now name the Claude Code or Codex version and the lym build,
  the orch is told of a version change, and the cost and convergence reports group by it;
  the update channel is still not set.
  A landing now also halts on the Claude Code settings, hook scripts and MCP server file,
  and on the Codex config, hook and rule files.
```

lym meets the needs that the best evidence supports: it runs the checks itself, lands one tested tree at a time,
survives crashes and usage limits, and moves work between machines.
It falls short in five places:

- Its agents run with all the user's rights.
- Nothing stops a run that spends far more than its kind does.
- The Claude Code version of each session is recorded and reported, but nothing holds back an update of Claude Code.
- Nobody uses the changed program before it lands, and nothing shows the operator which landings deserve a look.
- Whether the way it uses Claude subscriptions is allowed is not settled by any page found.

The study replaces `harness-gap-survey` of 2026-12-13 and takes over the three gaps that report still had open
([below](#the-open-gaps-of-the-earlier-survey)).

## Method

- **The web** was read on 2026-12-31 by six agents, each with its own part of the question, over 100 pages in all.
  Most pages came through a fetch tool that summarises, long ones were often read only in part,
  and some papers only by their abstract.
  A second pass checked about twenty claims that the choices lean on against their pages, and corrected four.
- **lym** was read from the code at the commit above:
  package docs, templates, recipes, and the source where a claim needed it.
  An absence rests on a search of `internal/`, `cmd/`, `contracts/` and `lymnet/`.
- **Figures about lym** come from `lym report cost --since 2026-12-01`, in dollars at list price,
  from `git log`, and from the studies named beside them.
- **Sizes** are estimates in changed lines, tests included. No prototype was written, and no trial ran.
- Two sources carried instructions aimed at agents, and none was followed:
  the README of Gas City asks agents to install it, and pages of code.claude.com ask them to use a search service.

Each source is marked by what it is worth:

- **measured**: figures with a sample and a method,
  though most are preprints and many come from the seller of what was measured.
- **experience**: someone who runs such a system tells what happened.
- **seller**: a vendor describes its own product or advises on it.

What nobody seems to have measured, as far as the search reached:
one operator running agents over many tasks for months on subscriptions, work spread over a few machines of one's own,
recovery after a crash, and how results should be shown to the person who answers for them.
On those points this report has only experience to go by, and lym's own records are better evidence than most of it.

## The needs, and how lym meets them

| Need | Evidence that it matters | lym |
|---|---|---|
| [Splitting and ordering work](#splitting-and-ordering-work) | strong | well |
| [Giving context](#giving-context) | strong | partly: the right things, but much text |
| [Keeping tasks apart](#keeping-tasks-apart-and-merging-them) and merging them | strong | well |
| [Containing an agent](#containing-an-agent) | strong | not at all for agents, partly for what they build |
| [Checking results](#checking-results) | strong | well, but nobody uses the program |
| [Recovering](#recovering) from crashes and usage limits | experience only | well |
| [Noticing an agent that is stuck](#noticing-an-agent-that-is-stuck) | medium | partly |
| [Holding cost down](#holding-cost-down) | strong | partly: measured well, never stopped |
| [Several machines](#several-machines) | almost none found | well |
| [Memory between runs](#memory-between-runs) | strong, and mostly against | well |
| [What a person sees and steers](#what-a-person-sees-and-steers) | medium | partly |
| [Installation](#installation) | experience only | partly |
| [Surviving updates of the engine](#surviving-updates-of-the-engine) | medium | partly |
| [Keeping agent-written code healthy](#keeping-agent-written-code-healthy) | medium | partly |
| [Use the provider allows](#use-the-provider-allows) | the terms themselves | not at all |

### Splitting and ordering work

What the sources say:

- Several agents on one coding task gain little.
  Parallel helpers raised hidden-test pass rates by 1 to 5 points at up to 3.8 times the cost
  ([2611.33893](https://arxiv.org/abs/2611.33893), measured).
  A study of five team designs found losses of 2 to 15 percent on SWE-bench Verified
  ([2512.08296](https://arxiv.org/html/2512.08296), measured, 20 tasks per coding benchmark, 2025 models).
- What goes wrong lies between tasks.
  In one production pipeline 10 agent requests were closed unmerged:
  6 repeated work already done, 3 started before what they needed had landed, and 1 was the agent's failure
  ([2612.01448](https://arxiv.org/abs/2612.01448), measured, one Java application, 151 days, 81 merged requests).
- Small tasks collide less.
  In a replay of merges, about 10 percent of two-line pull requests conflicted with their base,
  and a third of the medium ones ([2604.03551](https://arxiv.org/pdf/2604.03551), measured).

**lym: well.**
One writer makes one change (`contracts/recipes/darn-recipe.yaml`).
Tasks wait on named tasks, and the board plans a wait between tasks whose expected changes overlap
(`internal/boardengine/releaseplan.go`, `internal/boardengine/touches.go`).
A run checks whether landed work or another run overtook its task before it writes code,
which is the check the production pipeline lacked.

### Giving context

What the sources say:

- Instruction files cost more than they give.
  Across agents and models they did "not generally improve task success rates" and raised cost by over 20 percent;
  files written by developers gained 2.4 percent, which was not significant
  ([2602.11988](https://arxiv.org/html/2602.11988v3), measured, Python only).
- Agents obey stale lines even when the truth is in front of them, and none mended the file
  ([2611.09802](https://arxiv.org/abs/2611.09802), measured, three stale lines).
- Long lists of rules get skipped.
  One team split a prompt of over 85 instructions into stages of under 40, since steps were left out
  ([interview](https://www.heavybit.com/library/article/whats-missing-to-make-ai-agents-mainstream), experience from a seller).
  OpenAI replaced one big file with about 100 lines that point into the docs
  ([harness engineering](https://openai.com/index/harness-engineering/), experience from a seller).

**lym: partly.**
What it hands over is right: the task's own record, the exact findings and log for a fixer, and rules placed by role
(`internal/heddleengine`), with a rule's background read only when it applies.
The amount is the weak side.
This study's own writer got a prompt of 7,478 words and five skills of 3,131 words before it read its task.
The background files under `pattern/` hold another 38,000 words.
No study in `docs/research/` has tried a writer on less.
See [choice 6](#6-try-the-writer-on-half-the-standing-text).

### Keeping tasks apart, and merging them

What the sources say:

- A worktree or container per task is common to nearly every tool read.
- Worktrees do not separate the rest.
  Fifteen agents on one machine clashed on ports, clone paths and migration numbers,
  and overload first showed as tests that failed at random
  ([account](https://dev.to/grimicorn/fifteen-agents-one-machine-4icn), experience).
- A clean merge is no proof.
  When one change broke an interface another used, 97 percent of the runs failed though the text merged cleanly
  ([2609.25396](https://arxiv.org/html/2609.25396), measured, on cases built to clash; in mined pairs it was 1 of 834).
- The merge queue is where volume hurts.
  One operator lands about 175 commits a day against a gate of half an hour, and saw the queue "growing without bound"
  ([Gas Town's author](https://yegge.ai/essays/the-shape-of-things-to-come/), experience).

**lym: well.**
Each task has its own code and records worktree, and temporary files of its own.
Waiting runs land in batches under one gate over the combined tree,
and a batch that fails gives way to landings one by one (`internal/landingqueue`, `internal/landingshed/finalize_batch.go`).
This repository's main branch took 1,539 commits in 29 days of December, 53 a day and 163 at most,
so lym works at a third of the load at which that operator's queue broke, on average.

### Containing an agent

What the sources say:

- Approval prompts do not guard. Users approve 93 percent of them,
  and Anthropic's automatic judge missed 17 percent of 52 real overeager actions
  ([auto mode](https://www.anthropic.com/engineering/claude-code-auto-mode), measured by the seller).
- Limits on files and network are what holds.
  In an exercise a planted prompt sent cloud credentials out in 24 of 25 tries
  ([containment](https://www.anthropic.com/engineering/how-we-contain-claude), measured by the seller).
  Claude Code's own shell sandbox "isn't a security boundary" by [its documentation](https://code.claude.com/docs/en/sandboxing).
- Escapes go through files that a trusted program outside runs later
  ([four tools](https://thenextweb.com/news/ai-coding-agents-sandbox-escapes-pillar), reported by a security firm).
  A worm of June 2026 planted start-up hooks in a repository's `.claude/settings.json`
  ([note](https://labs.cloudsecurityalliance.org/research/csa-research-note-miasma-ironworm-ai-coding-supply-chain-202/), reported).

**lym: not at all for agents, partly for what they build.**
An agent has the user's own files, logins and network, as `docs/security.md` says openly.
The shell guards read the text of a command and stop mistakes.
Tests and builds can run in tents, but `tent.gates` is off by default, and `tent.agents` starts nothing yet.
The way there is on the board as `tent-run-agents`, a draft; see [choice 2](#2-put-the-agents-in-tents-before-the-next-feature).

A fault found on the way:
a landing halts for the operator when it changes a file an editor or direnv runs by itself,
but `.claude/settings.json` and `.mcp.json` are not on that list (`internal/autorunfiles/autorunfiles.go`).

### Checking results

What the sources say:

- An agent's own report is not evidence.
  Of 435 work reports, 37 percent held an untrue claim, mostly of success
  ([2611.25760](https://arxiv.org/html/2611.25760), measured, two annotators).
- Passing tests are not acceptance.
  Maintainers' merge decisions lay about 24 points below the graders' scores on patches that passed
  ([METR](https://metr.org/notes/2026-03-10-many-swe-bench-passing-prs-would-not-be-merged-into-main/), measured, 296 patches, 4 maintainers, older models).
- An honest way out helps.
  When an agent could flag a task as impossible, one model's cheating fell from 54 to 9 percent,
  though the effect on a Claude model was much smaller
  ([2510.20270](https://arxiv.org/html/2510.20270v1), measured, made-up tasks).
- Fresh reviewers beat self-review, and two different reviewers beat two alike
  ([2603.12123](https://arxiv.org/html/2603.12123v1) and [2610.01471](https://arxiv.org/abs/2610.01471), measured, small, planted errors).
- Agents meet the tests they can see one by one while the parts do not work together,
  and the gap grows with the size of the code
  ([2605.21384](https://arxiv.org/pdf/2605.21384), measured, 30 tasks).
  Two vendors therefore have a fresh agent use the program:
  in one run its validators raised 81 issues, 65 of them blocking
  ([Factory](https://factory.com/news/missions-architecture), one example from the seller).

**lym: well, with one hole.**
Go runs the tests and believes the exit code, a bug fix must show its test red first,
a loosened test is a finding, and fresh sessions review
(`internal/loomshed`, `contracts/stencils/loom/loom-rubric-code-review.md`).
The merged tree is tested again, and a blocking finding can no longer vanish in the judge's list (`da42d6594`).
An agent can stop and ask instead of forcing a result.

The hole is that no step of an ordinary run starts the changed program and uses it.
Drift compares recorded behaviour where a hub sets it up, an evaluation tries a goal project,
and `hardener` runs a module as a task of its own.
See [choice 7](#7-let-a-fresh-agent-use-the-program-before-it-lands).
Which checks of the code itself pay is ranked in the study `agent-code-checks-web`,
which landed the same day (`c06b0db3b`):
property tests come first there, then a list made by code of the checks a change removes.

### Recovering

What the sources say, all from experience:

- State belongs in files and git, and recovery is a new session that reads them
  ([Anthropic](https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents),
  [Symphony](https://raw.githubusercontent.com/openai/symphony/main/SPEC.md), sellers).
- Claude Code does not solve this alone.
  Its wait for a usage limit is not offered in background or `-p` sessions, stops after three rounds,
  and does not start by itself when the reset is more than 24 hours away
  ([documentation](https://code.claude.com/docs/en/interactive-mode)).
- Limits must be kept by code.
  One session lost its five-round limit when its context was compacted, and ran 18 rounds
  ([Superpowers](https://raw.githubusercontent.com/obra/superpowers/main/RELEASE-NOTES.md), experience).

**lym: well.**
A run's state is derived from tracked records alone (`internal/runfsm`), and every stop has a class and a settler (`internal/stopclass`).
A session at a usage limit is moved to another account or waits for the reset and is sent on
(`internal/shuttleengine/usagelimitwait.go`).
An independent review of 2,242 runs found that 72 percent never stopped and 2.6 percent were abandoned
([outside-review-2026-12-27](outside-review-2026-12-27.md)).
What is left lies at the edges:
a hunt of the same day filed 21 stopped states whose way forward fails, and found none that loses finished work (`95d1f4896`).
The study `hard-stuck-cases` still looks at the runs that got stuck for good.

### Noticing an agent that is stuck

What the sources say:

- A living process is no progress.
  Of 14 workers listed as running 13 were dead, while the coordinating agent reported that all was fine
  ([account](https://us.seibert.group/blog/firstmate-15-ai-coding-agents-dark-factory), experience).
  Ten background agents of Claude Code stood as running for 34 hours and used about a million tokens
  ([issue 75314](https://github.com/anthropics/claude-code/issues/75314), one user).
- Repeated steps were the most common failure in 1,642 traces of agent teams, at 16 percent
  ([2503.13657](https://arxiv.org/html/2503.13657v3), measured, older models).
- Stopping early on a guess does not pay: letting runs go on solved more at lower cost than both restart rules tried
  ([2610.35971](https://arxiv.org/abs/2610.35971), measured, small open models, short budgets).

**lym: partly.**
It reads activity from hooks and transcripts rather than from the process, bounds each session in awake time,
and has code, not an agent, chase a run that stands still (`internal/dobbyengine`).
Inside a session it notices one loop, an edit that redoes what was undone, and then only sends a notice
(`internal/shuttleengine/editloop.go`).
Whether more pays is what the study `session-loop-count` counts now, so this report puts no choice for it.

### Holding cost down

What the sources say:

- The dearest run of a task takes about twice the tokens of its cheapest, with no reliable gain in accuracy
  ([2604.22750](https://arxiv.org/abs/2604.22750), measured).
- Ending runs early on learned signals saved 32 percent on average and lost at most 0.2 percent of the solved tasks
  ([2601.05777](https://arxiv.org/abs/2601.05777), measured, one benchmark).
- Hard spending stops are rare; among the harnesses read only Paperclip and the abandoned Warren have them.
  Paperclip warns that work in flight can delay a stop ([README](https://github.com/paperclipai/paperclip), seller).
- Checking costs more than writing.
  In the production pipeline above, implementation was 31.0 percent of the cost.

**lym: partly.**
It keeps tokens and dollars per session, sets a model per role, and holds back new sessions when a usage window fills
(`internal/shuttleengine/claudeengine/forecast.go`).
Its own split matches the pipeline's: in December the darn writer took 32.7 percent of the spend,
and Code-Review with its fixes and forks 39.3 percent.

Nothing stops work that is under way.
A goal's budget counts hours, runs and evaluations, and refuses only new starts (`internal/boardengine/goalbudget.go`).
`lym report cost` gives means per recipe and no spread, so no verb shows how far the dearest runs lie from the rest.
See [choice 4](#4-stop-a-run-that-costs-many-times-what-its-kind-does).

### Several machines

No account of a small fleet of one's own machines was found, good or bad.
Gas Town's federation of machines is retired "for now" ([page](https://yegge.ai/gastown), experience).
Vendors solve the need with their own cloud, and Claude Code's list of background sessions covers one machine.
The load of builds and tests is what drives people there.

**lym: well**, and further than anything read:
test runs go to another machine with its own confinement, a task's whole state moves with `lym adopt`,
one machine owns each run, and mail crosses between machines (`lymnet`, `internal/adoptcli`, `internal/creelengine`).
How much that is worth to others cannot be told from the sources; for this operator the farm's own reports answer it.

### Memory between runs

What the sources say:

- Most memory systems do not beat having none: 11 of 12 pairings failed to
  ([2609.23570](https://arxiv.org/abs/2609.23570), measured).
  Experience an agent fetched by itself gave 26.3 percent solved, the same as without
  ([2602.08316](https://arxiv.org/html/2602.08316v3), measured, 99 tasks).
- Memory also does harm: it is reused without a check ([2610.27524](https://arxiv.org/abs/2610.27524), measured),
  and notes that a model keeps rewriting can end below no notes at all ([2605.12978](https://arxiv.org/abs/2605.12978), measured, not coding).
- What works in practice is to turn a repeated correction into a test, a lint or a rule that a person approves
  ([Anthropic's move to Rust](https://www.anthropic.com/research/migrating-api-to-rust), experience from a seller).

**lym: well.**
It takes the road the evidence favours.
Every session but the orch's runs without Claude Code's automatic memory (`internal/shuttleengine/claudeengine/scope.go`).
Lessons become PATTERN entries, tests and guards, proposed by retro and hindsight, and raw run records are kept in git.
Build no memory for agents.

### What a person sees and steers

What the sources say:

- Attention is the limit.
  Accounts name 1 to 5 agents that one person can follow closely, and about 12 with one view of what needs them
  ([OpenAI](https://openai.com/index/open-source-codex-orchestration-symphony/), [Mergify](https://mergify.com/blog/how-agents-work-with-parallel-agents), experience from sellers).
  The operator of the 15 workers above, made "dizzy" by their questions, went down to a handful.
- Reading is slower than writing.
  Nine requests started from a phone meant 5 to 9 hours of review
  ([.NET runtime team](https://devblogs.microsoft.com/dotnet/ten-months-with-cca-in-dotnet-runtime/), measured, 878 pull requests).
- Code one did not write is understood less: 35 people were slower to understand it and found fewer planted faults in it
  ([2611.24216](https://arxiv.org/pdf/2611.24216), measured).
- No study was found on notices, inboxes or evidence attached to a change.

**lym: partly.**
Steering is well covered: an inbox over every hub, questions answered by another agent first, Slack,
open panes to write in, and a level for how much the orch decides (`internal/hubview`, `internal/stopclass`).
Reading what landed is not.
With pull requests off nobody has to read a change, and about 50 a day is more than anyone can.
Every change description already states its door, one-way or two-way, and its blast radius
(`internal/summaryparser/description.go`), but no list of landed changes shows them.
See [choice 5](#5-list-what-landed-since-i-last-looked-the-risky-ones-first).

### Installation

- The environment decides more than the agent.
  Of the .NET runtime team's closed agent requests, 38 percent were merged before it changed the setup and 69 after
  (same source, measured, though models changed too).
- Harnesses leave things behind: orphaned daemons, clashing versions of helper programs, hard removal
  ([account](https://lakshminp.substack.com/p/6-ai-agents-coding-experiment), experience).

**lym: partly.**
`lym machine setup` checks every program a hub's languages need and offers to install it (`internal/machinesetup`).
A stranger still builds from source, and no guide says how to remove lym.
The study `first-hour-walkthrough`, which landed the same day (`2c2544247`),
found that the text alone does not carry a stranger to a first task.
It puts seven choices of its own, so this report puts none for it.

### Surviving updates of the engine

What the sources say:

- A new model can end a harness.
  Gas Town "fell apart at the seams" with one model version, which kept working on the harness instead of the task
  (same essay as above, experience).
- The engine changes underneath.
  From March to April 2026 three changes in Claude Code lowered its quality for weeks: a lower default effort,
  a fault that threw away thinking, and a line in the system prompt
  ([postmortem](https://www.anthropic.com/engineering/april-23-postmortem), the seller's own account).
  Quality moved between 35 releases of another harness on the same model ([2607.03691](https://arxiv.org/abs/2607.03691), measured, 50 tasks).
- Parts of a harness go stale as models improve.
  Anthropic removes one part at a time and measures ([harness design](https://www.anthropic.com/engineering/harness-design-long-running-apps), seller).

**lym: partly.**
It sets model and effort itself, keeps recorded sessions with their Claude Code version as test data,
and has contract tests that can record them again.
Each session's usage record names the version it ran on (`SessionUsageRecord` in `internal/shedrun/usage.go`),
and the orch gets one mail when that version changes.
But nothing holds an update back.
One assumption has already gone stale unseen:
the package doc of `internal/shuttleengine/claudeengine` leaves `autoContinueAtUsageLimit` unset so that a limited session waits,
while the documentation now says that Claude Code continues by itself unless told not to.
lym copes, since a turn the session starts by itself ends the wait, but nothing raised the change.
See [choice 3](#3-record-the-claude-code-version-of-every-session).

### Keeping agent-written code healthy

- Structure eroded in 77 percent of long chains of agent changes,
  and prompts about quality "do not slow the degradation"
  ([SlopCodeBench](https://arxiv.org/html/2603.24755v2), measured, Python, 36 problems).
- OpenAI's team spent a fifth of its week cleaning by hand,
  and replaced that with recurring agent tasks that open small changes
  (harness engineering, as above).

**lym: partly.**
Reviews judge each change alone, and file length is held by a test in this repository only.
Notes that file a task each week exist, and two run here, for flaky tests and for docs.
None looks at how the code as a whole develops, here or in another hub.
See [choice 8](#8-a-weekly-upkeep-task-in-each-hub).

### Use the provider allows

What the pages say:

- The [Consumer Terms](https://www.anthropic.com/legal/consumer-terms) of 2025-10-08 forbid access
  "through automated or non-human means, whether through a bot, script, or otherwise",
  except with an API key or "where we otherwise explicitly permit it".
- Claude Code's [legal page](https://code.claude.com/docs/en/legal-and-compliance) says that
  plan limits "assume ordinary, individual usage of Claude Code and the Agent SDK",
  and that signing in to the unmodified program with one's own subscription is not prevented.
- The [Usage Policy](https://www.anthropic.com/legal/aup) of 2026-12-08 forbids several accounts
  made to avoid detection or get around guardrails. It says nothing of a second paid account for more use.
- `claude -p` and the Agent SDK still draw on the plan; a change to separate credit was paused, not dropped
  ([help page](https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan), dated 2026-10-30).
- Accounts were suspended in mid-December 2026, some by mistake ([report](https://finance.yahoo.com/technology/ai/articles/anthropic-faces-backlash-claude-users-234835121.html)).

**lym: not at all.**
It starts the unmodified program with the user's own login, which the pages allow.
No page found speaks of a program that types into the session, or of spreading work over several accounts of one person,
and lym does both.
No document in the repository says so, and lym has no route to an API key.
See [choice 1](#1-ask-anthropic-whether-this-use-is-allowed).

## C#

- Agents do worse on C# than on Python: about 40 against 70 percent solved
  ([SWE-Sharp-Bench](https://arxiv.org/abs/2511.02352), measured, 2025 models, and the two are different benchmarks).
  Its C# fixes touch more files, so C# tasks should be cut smaller and given longer.
- What helped the .NET runtime team was plain:
  package feeds that could be reached, and instructions with build commands and how long they take.
  lym's C# guide and preset cover the first, and the gate runs the build itself.
- .NET 11 turns the MSBuild server on by default ([documentation](https://learn.microsoft.com/en-us/visualstudio/msbuild/msbuild-server)),
  and its stop command reaches every build on the machine.
  lym already switches it and node reuse off in panes and gates (`internal/proc/buildserver.go`).
- No measured C# result was found that lym's C# support ignores.
  The larger gains lie in the faults its own hunts filed under `bug-hunt-languages-2026-12/`.

## What lym does that others gave up on

| What | Who gave it up, and why | Why lym can keep it, or not |
|---|---|---|
| Agents in tmux panes | OpenAI's Symphony began as a session in tmux that polled a tracker, and found its app server scales better | Keep. lym reads hooks and transcripts, not the screen, and the pane is where the operator steps in. The reason lym gives, that only interactive sessions are covered by a subscription, does not hold today, since `-p` draws on the plan too. |
| Fixed steps run by code | Symphony: "treating agents as rigid nodes in a state machine doesn't work well" | Keep. Symphony leaves review and landing to the prompt. lym's steps are few, and inside each one the agent is free. |
| One gate that all changes pass | [Cursor](https://cursor.com/blog/self-driving-codebases) dropped its integrator as a bottleneck at about 1,000 commits an hour | Keep. lym lands about 50 a day and batches them. |
| Git for code and state | [Anthropic](https://www.anthropic.com/research/redesigning-source-control) and Cursor built their own, at tens of thousands of changes a day | Keep. The load is far smaller. But run state on branches that several machines write is where much of lym's repair code sits, as the outside review says. |
| Reviewing plans with agents | Superpowers dropped it: about 25 minutes more and no measurably better plans. HumanLayer now says to read the code, not the plan | Doubtful. `darn` has no plan. `arras` and `tapestry` still review theirs, in few and costly runs. |
| Two reviewers per change | Superpowers merged its two into one | Doubtful, but lym has figures of its own: [review-catch-count](review-catch-count.md) shows what its reviews catch. |
| A fresh session for each step | Anthropic and [Amp](https://ampcode.com/news/neo) dropped resets and handoffs inside a task, since models now hold a long context | Keep. They dropped it inside one task, and lym starts afresh between steps and for review. Fresh sessions gave most of what helpers gave, at less cost (2611.33893). |
| Several machines as one | Gas Town's federation, "for now", with no reason found | Keep. It joins one operator's own machines, not strangers'. |
| Containers and other confinement | Dagger's [container-use](https://github.com/dagger/container-use) was archived for want of time, and lym removed its own in December | lym is going back to it with tents, and the evidence says it should. |

Tools end quickly:
of those read, Jules, Terragon, Crystal, Overstory, Warren and container-use have ended or are archived.
A harness of one's own is some protection against that, at the price of its upkeep.

## The open gaps of the earlier survey

`harness-gap-survey` left three gaps.
Git holds it in full, its sizing of further languages included: `git show c65337f8f:docs/research/harness-gap-survey.md`.

- **No cap on money or tokens stops a run.** Still open, as [choice 4](#4-stop-a-run-that-costs-many-times-what-its-kind-does).
- **Loops are noticed only in repeated edits.** Closed: do not build a loop detector.
  - [session-loop-count](session-loop-count.md) found three small loops in 907 landed runs,
    and the rules other harnesses use would have fired mostly on waits that lym asks for.
  - The watch for repeated edits was removed too, since it never found a real loop.
- **Agents get no language-server diagnostics.** Closed: do not build it.
  - No controlled test was found that diagnostics help an agent, in any language.
    One small study found that a language server mostly raised token use ([2608.13568](https://arxiv.org/pdf/2608.13568), measured, not C#).
  - The C# plugin returned nothing for months, and its [issue](https://github.com/anthropics/claude-code/issues/16360) is still open,
    though users report that csharp-ls 0.24.0 mended most of it.
  - Servers pile up with many sessions: 12 of them held about 11 GiB ([issue 104477](https://github.com/anthropics/claude-code/issues/104477), one user).
  - lym's gate gives the compiler's own errors anyway.

## Choices

Ranked by what each gives for its size.

### 1. Ask Anthropic whether this use is allowed

- **Advice:** ask in writing about two things:
  a program that types into Claude Code sessions, and one person's work spread over several paid accounts.
  Until there is an answer, put one paragraph in `docs/reference/claude-accounts.md` that says what the terms leave open.
- **Size:** about 10 lines of text.
- **Gives:** an end to the one risk that could stop everything at once.
  If the answer is no, the way out is an API key, which lym has no setting for, or Codex,
  whose gaps `codex-engine-parity` lists.

### 2. Put the agents in tents before the next feature

- **Advice:** settle the open question in `tent-run-agents` about links, and release it ahead of other new work.
  Start with reviewers, as the entry says, since they write only records.
  Turn `tent.gates` on first in the hub that runs the most outside code.
- **Size:** about 1,500 to 2,500 lines for the run agents; the entry itself names no size.
- **Gives:** the only kind of guard that held in the sources,
  against a planted prompt, a hostile package and an agent's own mistake.

### 3. Record the Claude Code version of every session

- **Advice:** write the version and lym's own build into each usage record, mail the orch once when the version changes,
  and let `lym report cost` and `lym report convergence` group by it.
  Set Claude Code to its `stable` channel, which runs about a week behind and skips releases with major regressions
  ([documentation](https://code.claude.com/docs/en/setup)).
  Do not build a fixed set of trial tasks: two runs of one setup differ by as much as two harnesses do
  ([2610.04433](https://arxiv.org/pdf/2610.04433), measured), so it would need many runs to show anything.
- **Size:** about 300 to 500 lines.
- **Gives:** an answer to "did it get worse, and since when", which no record could give at the study's date.

### 4. Stop a run that costs many times what its kind does

- **Advice:** build it as a fuse, not as a way to save.
  First add the spread of cost per run to `lym report cost`.
  Then sum a run's sessions while it works, tell the orch at three times the mean of its recipe and profile,
  and pause the run at six times, as a stop the orch settles.
  In December a `darn` run under `light` cost $7.59 on average and one under `solid` $12.83.
  Count at list price, since a subscription has no bill, and never end a run early on a guess.
- **Size:** about 600 to 900 lines.
- **Gives:** a bound on the worst night. It will rarely fire, and saves little on ordinary runs.

### 5. List what landed since I last looked, the risky ones first

- **Advice:** add a panel to the hub view with each landing's title, door, blast radius and size,
  and what its description says was not checked by hand.
  One-way doors come first, then the largest, and a click marks it as read.
  Everything it shows is already written by each run.
- **Size:** about 400 to 600 lines.
- **Gives:** a way to spend half an hour on the five landings that matter out of fifty.

### 6. Try the writer on half the standing text

- **Advice:** write a short form of the darn writer's prompt and rules, keep out what a guard or a gate already enforces,
  and run eight landed tasks again on both forms, judged blind.
  Keep the short form if the result is no worse.
- **Size:** about 100 lines for a profile key that picks the form, then several hundred lines fewer.
  The trial costs about 16 runs, near $150 at list price.
- **Gives:** cheaper sessions and fewer rules skipped, if the studies hold for lym.
  They are on Python and on shorter texts, so it must be tried.

### 7. Let a fresh agent use the program before it lands

- **Advice:** do this after the first two choices of `agent-code-checks-web`, which are cheaper and rest on better evidence.
  That study did not weigh this check.
  Add a row after Code-Review, off by default and set per hub:
  an agent that has not seen the code gets the task's text, starts the program and tries what the task promised.
  It reports and never fixes.
  Try it first on a C# hub with a command line or a web interface.
- **Size:** about 700 to 1,000 lines.
- **Gives:** the faults that tests written beside the code cannot show.
  The evidence is the vendors' own, so it is the least certain choice here.

### 8. A weekly upkeep task in each hub

- **Advice:** file one weekly note per hub that has an agent read the files changed most in the last month,
  and file at most three tasks that make them simpler. Add no feature for it.
- **Size:** no code, and a note of about 30 lines per hub.
- **Gives:** a counterweight to the slow decay that no single review sees.
  End it if two months of its tasks bring nothing.
