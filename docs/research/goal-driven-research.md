# What goal-driven agent work needs, and what lym lacks for it

```yaml
date: 2026-12-25
commit: 0b7a5fca5
by: goal-driven-research, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; gap 9 is acted on (`run-note-default-project`):
  a run agent's note that names no project now goes into the project of the run's entry,
  and the sampler's prompt follows that rule; the study's other gaps stand as written.
```

What does it take for a set of agents to work by itself, for hours, from one prompt to a stated goal such as a small game?
What of that does lym have, and what is missing?

## Result

- **lym has the hard middle.**
  Isolated worktrees, gated landings, separate reviewers, resumed sessions and usage-limit waits
  cover what most published experiments had to build or did without.
- **lym lacks both ends.**
  Nothing holds a goal with checks, nothing judges a whole project against one,
  no role starts and uses the built program, and no total limit stops the work.
- **The seam for the evaluator exists.**
  A beam already notices that its work is done and posts `[beam drained]` to its orch.
  Today the orch answers that line by preparing the landing.
- **Four things stop a goal project today even with auto on for its beam:**
  a new beam runs no autonomy module of its own,
  a `feature` task always waits for the operator,
  a bug note filed with no project falls outside the beam,
  and a beam counts as drained while bug notes stand open in it.
- **An independent evaluator is worth having, but its opinion is weak evidence.**
  Published judges were lenient, missed real faults, or never agreed to stop.
  The verdict should rest on checks that run, with the agent's own use of the program on top.
- **The first version can be tried with almost no code:**
  a goal written by hand in the beam's record, an evaluation task per round, and fixed limits.
  See [the smallest first version](#the-smallest-first-version).

## How the study was made

- The code was read at the commit above, and docs only pointed the reading.
  An absence was established by a search of `internal/` and `contracts/`.
- Sources were read on 2026-12-25, whole unless a gap is named under [Limits of the study](#limits-of-the-study).
- "Measured" means that the source reports a figure from its own runs.
  Hardly any of them was repeated or checked by others.
  "Claimed" means that the source gives no figure or method.
- lym's own costs come from `lym report cost --since 2026-12-11`.
- Nothing was built or tried.

## How others do it

### The sources

| Short name | What it is | Scale it reports | Interest |
|---|---|---|---|
| [App harness][app] | Anthropic: planner, generator and evaluator build web apps from a short prompt | A game maker in 6 h for $200; a music editor in 3 h 50 min for $124.70 | Vendor |
| [Session harness][session] | Anthropic: one coding agent over many sessions, driven by a feature list | No figures | Vendor |
| [C compiler][compiler] | Anthropic: 16 agents in endless loops, no orchestrator | Two weeks, nearly 2,000 sessions, just under $20,000 | Vendor |
| [Cursor 1][cursor1], [Cursor 2][cursor2] | Cursor: planners and workers build a browser | About a week, over 1M lines; no cost | Vendor |
| [Codex run][codexrun] | OpenAI: one agent builds a design tool | About 25 h, 13M tokens, 30k lines | Vendor |
| [Agent fleet][vgv] | Very Good Ventures: 161 agents build a Flutter app overnight | 8 h 10 min, 17.2M subagent tokens | Sells consulting |
| [Swarm diaries][swarm] | Microsoft: planner, parallel coders, judge and fixer | Small apps in minutes | Vendor |
| [Ralph][ralph], [night loop][night], [loop downsides][downsides], [product loop][amplitude] | First-hand accounts of one prompt in a loop | 8 h for $23.14; 71 issues in 9 h; 102 features in a week | Mixed |
| [CEGame-Bench][cegame], [3D GameDev Arena][arena], [SWE-Game][swegame] | Papers: agents build games that a program then plays | 50, 108 and 247 tasks | Academic |
| [OneDayAgent][oneday], [ImpossibleBench][impossible] | Papers: a long-run harness; how often agents cheat tests | 104 tasks; edited benchmarks | Academic |
| [`/goal`][goal], [workflows][workflows], [agent teams][teams], [`/loop`][loop] | Claude Code's own features | Documentation | Vendor |

### The goal, and how it is made checkable

- **App harness:** a planner turns one to four sentences into a spec.
  Before each sprint, generator and evaluator agreed on a contract of what "done" means; one sprint had 27 criteria.
  Without the planner, the generator did too little (claimed).
- **Session harness:** a list of over 200 features in JSON, each with steps and `"passes": false`.
  An agent may change that one field only.
- **Codex run:** a spec with goals, non-goals, hard limits and a "done when" that names checks and a demo flow,
  and a plan whose milestones each hold a validation command.
- **CEGame-Bench:** a design document of 15 sections doubles as the contract.
  Each requirement becomes hidden checks, 47.2 per game on average.
- **Cursor 2:** vague goals did harm,
  and limits such as "No TODOs, no partial implementations" worked better than tasks (claimed).
- **Night loop:** the first, vague prompt "ran for 30 iterations and produced garbage".

The common shape is an end state, checks that run, and bounds, with checks the builders may not change.
ImpossibleBench measures why the last part matters.
Its tests contradict the spec, so every pass is a cheat, and GPT-5 passed 76 % of one variant.
A way to give up took GPT-5 from 54 % to 9 % on another variant, but helped Opus 4.1 much less.
Read-only tests stopped edits of the tests, but not code written to fit them.

### The split, and who makes the next round

- **A planner that writes no code:** Cursor's final design has a root planner that owns the whole scope,
  sub-planners for slices, and workers that each send one report back.
  An earlier version gave one agent planning, work, merging and judging.
  It slept, did the work itself and claimed to be done too early, which Cursor blames on too many roles.
- **No planner:** the C compiler's agents and Ralph each pick the most obvious next thing.
  That held while failures were independent.
  On the Linux kernel all 16 agents hit the same fault and overwrote each other's fixes.
- **Contracts first:** the agent fleet froze the interfaces, then ran 15 builders in two waves.
- **The evaluator's report is the next round:** in the app harness, a failed evaluation goes back to the generator.

### Who decides that the goal is reached

| Source | Judge | What was seen |
|---|---|---|
| App harness | A separate agent that uses the app | It found real faults, then would "talk itself into deciding they weren't a big deal"; several rounds of prompt tuning were needed |
| Cursor 1 | A judge agent at the end of each cycle, then a fresh start | Removed in Cursor 2 "to keep the system simple"; the version after it claimed to be done too early |
| Agent fleet | 7 reviewers and a visual judge | The exit rule, two rounds with no new blocker, never fired; findings ran 37, 19, 16, 18, 16, 20 and used about 10M tokens |
| Agent fleet, afterwards | A separate reviewer | Said no three times to code whose tests were green |
| OneDayAgent | One check of the result against the original request | Quality rose from 0.804 to 0.821 with it, on top of planning; it passed 95 of 104 results the first time |
| Session harness, Codex run, Ralph, night loop | The builder itself, or its tests | The session harness names declaring the job done early as a failure mode |
| `/goal` | A small model that reads the conversation | It "does not call tools", so it judges only what the agent has shown |

Three rules follow:

- Whoever built the thing does not judge it, and starts of the judge share no context.
- The judge needs a fixed list to answer.
  An open question such as "are there more faults?" has no end.
- A check that runs outranks the judge's opinion.
  In SWE-Game, checks against the engine's state agreed with people in 92.59 % of cases,
  and a model that watched video in about 78 %.

### State across a full context and a restart

Every long run kept its state in files and git, never in a session:
a progress file and the feature list, a plan and a status log, or a scratchpad that is rewritten and never appended to.
Fresh starts were used on purpose.
Cursor needs "periodic fresh starts to combat drift and tunnel vision".
The app harness dropped them once a newer model no longer hurried towards the end of its context.
Little is published about a restart of the machine.
Only the swarm diaries claim a replay from a checkpoint.

### Agents that work at once

- One worktree, clone or container each is universal among the parallel systems.
- Locks failed at Cursor: 20 agents ran at the speed of two or three.
- One owner per path and one writer to `main` gave the agent fleet 15 merged streams with no conflict (measured, one run).
- Plain `git merge` first, and an agent only on a real conflict,
  took a merge from 7 minutes to under 30 seconds in the swarm diaries.
- Cursor accepts a small, constant error rate, since demanding a perfect commit each time made the work serial.
  An [outside check][critique] of its browser found builds and CI failing on `main`.
- With three uncoordinated agents the same feature broke three times,
  since "nothing verifies _coherence_" (loop downsides).

### Trying the result for real

This is where the published game work is clearest, and the results are poor.

- **Built is not playable.**
  In CEGame-Bench, 16 % of the runs gave a game that reached its end, and 4 % solved their task in full.
  Putting the parts together scored 8.9 to 9.7 of 10, while three in four groups earned under half the points for play.
- **Agents stop too early.**
  About 90 % of those runs delivered before the time limit.
  Playing and looking took at most 13.3 % of an agent's steps, and 2.4 % in Claude Code.
- **A loop that plays and repairs helps, under the same time budget:**
  scores went from 50.6 to 71.6, from 27.0 to 41.1 and from 9.7 to 34.0 of 90 for three models.
- **The game must be made to be tested.**
  CEGame-Bench has each game expose its state, load a named state and restart.
  It then sends real input and compares state, logs and frames.
  SWE-Game also runs with no input, and gives nothing for a result that comes anyway.
- **Screenshots alone fall short.**
  The app harness clicked through the page with Playwright.
  It still missed layout faults, unclear controls and deeply nested features.
  In its game, the author found by hand a wall that could not be jumped.
- **Automatic play does not measure fun.**
  In 3D GameDev Arena, people ranked two of the models in the opposite order to the automatic playtest.

### Circles, and limits on time and usage

- Several sources describe no limit at all: the C compiler, Ralph, and both Cursor posts.
  Cursor admits that agents "occasionally run for far too long".
- The limits that are described are simple counts:
  100 iterations (night loop), two retries and then a stronger model, plus a deadline (agent fleet),
  three repairs and 7,200 seconds (OneDayAgent).
- `/goal` has no limit of its own.
  A clause such as "or stop after 20 turns" goes into the condition, and a resume resets the count.
- A rule that waits for the reviewers to find nothing may never fire, as the agent fleet showed.

### What people still did, what it cost and what went wrong

- **People** wrote the spec, the tests and the judge's prompt, and read logs to change them.
  In the app harness and at Cursor this tuning was the main work.
  Several also merged, deployed or reviewed by hand.
- **Cost against one agent:** in the app harness one agent took 20 minutes and $9 and gave a game that ignored input;
  the full harness took 6 hours and $200 and gave one that worked.
  That is one run of each.
- **Common faults:** early claims of success, placeholder code, duplicated code, new features that break old ones,
  and tests that pass on a poor product.
- **One accident each:** an agent ended its own loop with `pkill -9 bash`;
  a worktree cleanup deleted ignored build output and cost two hours.

### What Claude Code offers

| Feature | What it gives | Why it does not carry a goal project alone |
|---|---|---|
| `/goal` | Keeps one session working until a small model finds a condition met, or impossible | The judge runs no command and reads no file; one goal per session; no usage limit |
| Workflows | A script that holds the loop and starts up to 1,000 agents, 16 at once by default | Resumes in the same session only, and takes no input on the way |
| Agent teams | A few sessions that message each other | Experimental; two agents on one file overwrite each other; helpers stop when the session is resumed |
| `/loop` | A prompt on a timer | Fires only while the session is open and idle |

They fit inside one session's work, such as an evaluator that tries several things at once.
lym's board, worktrees and dobby already cover the rest, and outlive a session.

## What lym has

Each fact is from the code unless it says "text", which marks a rule that only an agent's instructions hold.

### Goal

- A project is a board entry with a free `body`.
  `Task` in `internal/boardengine/task.go` has no field for a goal, a check, a limit or a budget.
- **A beam's goal already has a home.**
  Each beam keeps a project record, and its `## Goal` holds the project's board entry.
  `loom-directive-project-record.md` has every run under the beam read it and treat its goal and bounds as limits (text).
- The beam's orch may amend that record with `lym loom decision add <beam>`.
  So the party that drives the work can also change what counts as done.

### Split and next round

- The dobby starts released tasks in order, up to `beam.max_runs`, 3 by default, and `beam.hub_max_runs`, 8.
- The `motif` recipe makes a reviewed design from an entry, and `raddle` splits such a design into ordered board entries.
  `loom.raddle.auto_approve` lets the split be filed with no approval; it is off by default.
- With auto on, a cold triage agent makes tasks from `bug` and `enhancement` notes
  (`covered` in `internal/dobbyengine/triage.go`).
- **Two signals say that work has run out:**
  - `noticeDryLanes` in `internal/dobbyengine/starts.go` posts "propose the next task to the operator".
    It covers only projects on the fast lane, fires while a last task still runs, and reads the same with auto on.
  - `noticeDrain` in `internal/pawlengine/beamawait.go` posts `[beam drained]` when a beam holds commits
    and no member task and no child worktree is left.
    It covers every beam, and it posts again after new work has come and gone.
    `role-beams.md` then has the orch write the description and open a pull request (text).
- `beamMembers` in `internal/battencli/beamland.go` counts tasks and beams, never notes.
  A beam with ten open bug notes therefore reads as drained.

### Judge

- Review, fix and verdict are three separate fresh sessions,
  and an arbiter takes the stops they cannot settle (`internal/burlerengine`, `internal/shedarbiter`).
- All of them judge one task's change against that task's record.
  Drift compares behaviour before and after a change, to find regressions.
- **Nothing judges a project against its aim.**
  `Beam-Await` starts no agent, and checks only members, owners and the ready record.

### State and restart

- Run state is tracked in git and pushed, and an interrupted agent session is resumed
  (`internal/runfsm`, `internal/shuttleengine/crashresume.go`).
- The orch writes a handoff and compacts at 150,000 tokens when idle, and at 200,000 at the latest
  (`internal/orchengine/template.yaml`).
  The handoff lies in `.lym`, on that machine only.
- After a reboot, `lym beam start` resumes the orch.
  No code that runs it by itself was found.

### Work at once

- Each task has its own worktree, and landings into one parent take turns behind a lock (`internal/parentlock`).
- `mergeAndGate` in `internal/landingshed/finalize.go` merges the parent first and runs the gate on the merged tree.
  A conflict gets a fresh session of its own.
- No source above describes a stricter rule.

### Trying the result

- **No role starts the program a repository builds.**
  A search for `screenshot`, `playwright` and `Xvfb` finds no such code,
  and the browser and computer-use skills are on the off list in `claudeengine/template.yaml`.
- The hardener is the closest relative.
  A fresh reviewer drives the modules itself, logs each probe, and answers every point of a list OK, WARN or FAIL.
  `hardener.substrate: harness` with `hardener.harness` points it at another repository's own command.
  It looks for faults against documented behaviour, not for distance to a goal, and its rounds also fix.
- The run profile `driver` gives a task that runs things and commits a report.

### Limits

- Attempts, review rounds and idle time are capped per run,
  and `internal/stopclass` sends a stop that repeats to the orch.
- A usage limit moves the session to another account or waits, for at most seven days.
- **No limit on total time, tokens, cost or rounds exists for a run, a project or a hub.**
- Usage is recorded per session (`SessionUsageRecord` in `internal/shedrun/usage.go`).
  `lym report cost` shows it for landed runs only, from the prime only, and not per project.
  Over the two weeks read, 152 sessions had no known cost, so a sum in dollars can come out too low.

### Autonomy

- Each beam can have its own level, and `beam.autonomy_cells` changes single rows (`internal/hubgeom/autonomy.go`).
- **The module runs by the level of the dobby's own worktree** (`moduleRuns` in `internal/dobbyengine/module.go`).
  `lym beam create` makes a root-driven beam, which has no dobby and no orch (`internal/beamcli/create.go`).
  With auto on for that beam alone, the dobby above it drives it, and that dobby's level is off, so no module acts.
  `lym adopt <beam>` and then `lym beam start <beam>` give the beam its own pair.
- With auto on, these rows stay the operator's, and no override opens them:
  `feature-note`, `profile-or-project`, `set-autonomy`, `set-action-script`, `end-review` and `vet-issue`
  (`actionTable` in `internal/stopclass/actions.go`).
  `end-review` includes landing a beam.
- A new beam gets `beam.pull_request: off`, and then `lym beam ready` lands it at once.
  Only the orch's instructions make it wait for the operator's yes (text).

### Bugs found on the way

- `loom-run-calls-spec.md` has a run's agent file other work in the task's project (text).
  `sampler-template-agent.md` names no project.
- `stampFiledBy` in `internal/boardengine/taskguard.go` records which run filed a note, but sets no project.
- A note with no project takes the prime's level.
  With auto off there, nobody makes a task of it.

### Sandbox hubs

- `creel.sandbox_hubs` lists hubs that a hub's runs may drive through `lym sandbox`.
  A new hub comes from `lym fabric clone`.
- C# has a full language row, but no preset, so its `gate.yaml` is written by hand after `docs/languages/dotnet-hub.md`.
- **A sandbox hub is no fence.**
  Claude sessions start with permissions skipped, and the tent around them was removed in `60beb0e38`.
  A program they build runs with the user's own rights.

### What runs cost here

`lym report cost` prices at API list prices, over runs landed from 2026-12-11 to 2026-12-25:

| Recipe and profile | Runs | Mean cost | Mean time |
|---|---|---|---|
| darn, speed | 10 | $1.26 | 0.17 h |
| darn, light | 284 | $7.35 | 1.56 h |
| darn, solid | 160 | $12.28 | 2.75 h |
| motif, solid | 19 | $23.34 | 1.43 h |

The darn rows leave out runs that started from a stored design, which cost more.
A round of five light tasks is then about $37, and at three at once about three hours.
This repository is large and its gates are slow, so a small game may cost less; that is a guess.

## What is missing

Sizes are estimates in Go lines without tests, set against code that exists; nothing was prototyped.
For scale, the triage agent is 614 lines in its package and 669 in the dobby, and the intake agent 540 and 285.
**Small** is under 150 lines, **medium** 150 to 500, and **large** above 500.

| Needed | lym has | Missing | Size |
|---|---|---|---|
| A goal with checks that run | A project record every run in the beam reads | A form for end state, checks and bounds, and a guard on who changes them | Medium |
| Work split into tasks | Dobby, `motif`, `raddle`, triage | A yes from the goal to `feature` work | Small |
| A next round without a person | `[beam drained]` to the orch | The evaluation in place of the landing, and open notes counted as work | Small |
| An independent judge of the whole | Separate reviewers per task; the hardener's method | The evaluating agent | Large |
| Use of the real program | Agents with a shell that can read image files | A way to start, steer and read the program, per repository | Small in lym; the rest is in the game |
| State outside the sessions | Board, records, git, handoffs | The evaluations and the round count, in tracked files | Small |
| Agents that do not collide | Worktrees, one landing at a time, gate on the merged tree | Nothing | None |
| A stop for circles and usage | Caps per run; usage per session | Limits per project on rounds, time and runs, and a rule for no progress | Medium |
| Auto for this project alone | Level per beam | One step that gives a beam its own pair and the level | Small |
| Faults filed in the project | `FiledBy` on each note | The project set in code | Small |
| A person's yes at the end | `beam.pull_request: review` | That setting for a goal beam | Small |
| Safety while nobody watches | Shell guards against mistakes | A fence around agents and what they build | Large, and not only for this |

## The gaps, with options

### 1. The goal and its checks

- **A. Text in the project's body, with fixed headings**, which reaches every run through the project record.
- B. New typed fields on the board entry for all of it.
- C. A file in the repository.

**Recommended: A for the goal and the checks, and typed fields for the limits only**, since code must read those.
Each check gets an id and is either a command with an expected result, or something to do in the program and see.
Only the operator changes a check.
The orch may add tasks and note choices, but not lower the bar, which code should hold.

### 2. The evaluating agent

- **A. A new cold role that the dobby starts when the beam drains**, built like the triage agent.
- B. An ordinary task per round on the `driver` profile, whose body holds a fixed brief.
- C. The hardener with a harness.
- D. `/goal` in the orch's session.

**Recommended: B for the trial, then A.**
B needs no code, but the orch writes the task, so the judge is less independent.
C mixes judge and fixer, and D cannot look at the program.

Rules for the agent, from the findings:

- It reads the goal, the checks and the built program first, and the earlier reports only afterwards.
- It answers each check PASS, FAIL or NOT TRIED, each with a command, a state reading or a screenshot.
- Go, not the agent, works out the verdict: the goal is reached when every check reads PASS.
- What it finds beside the checks becomes notes in the project, and does not hold the goal back.
- It changes no source file.

### 3. The start of a round

- **A. The drained signal** starts the evaluation.
- B. The dry-lane notice starts it.

**Recommended: A.**
The dry-lane notice fires while a task still runs, and only on the fast lane.
The drained signal must also count open `bug` and `enhancement` notes in the project, or each round ends with known bugs.
A beam with no commits never drains, so the first tasks must come from the approved goal and not from this signal.

### 4. The next tasks

- **A. The orch files tasks from the failed checks**, and uses `motif` and `raddle` only for a large part.
- B. Every round runs `motif` and `raddle`.

**Recommended: A.**
A motif run costs about three light tasks.
The first round is the likely exception, since shared interfaces should be settled before tasks run side by side.

### 5. `feature` work

- **A. A goal project's approval counts as the yes** for tasks its goal needs, as a condition in the `feature-note` row.
- B. Let `beam.autonomy_cells` open the row.
- C. Label the tasks `enhancement`.

**Recommended: A.**
B is less code, but opens the row for work outside the goal too.
C goes around a rule of the operator's, so use it in the trial only with their word.

### 6. Limits and circles

- **A. Counted limits: rounds, hours since approval and runs started.**
- B. A limit in tokens or dollars.

**Recommended: A first, with the known cost shown in each report, and B later.**
Counts are exact, while the recorded cost has holes.
No progress means that no check went from FAIL to PASS in two rounds in a row.
A check that goes from PASS back to FAIL should be the next round's first task.
At a limit, the dobby starts no new task, running ones land, and the orch reports.

### 7. Trying the program

- **A. The first task builds a test entry into the program:** start in a named state, take a script of input,
  print the state and save a screenshot.
- B. The evaluator uses the screen, through a virtual display or a browser.

**Recommended: A as a rule for the goal project, with B as an extra.**
It is the shape that the game papers use, and it needs no lym code.
How a C# game draws without a screen depends on the library and was not tried.
Godot's `--headless` mode, for one, [renders nothing][godot].
The operator, not the agent, judges whether the game is fun.

### 8. Auto for the beam alone

`auto-button-inherit` covers the level.
It does not give a new beam its own dobby and orch.
**Recommended:** one step, taken on the operator's approval of the goal, that adopts the beam, starts it, sets the level
and sets `beam.pull_request: review`, so that only the operator's approval lands it.

### 9. Notes in the project

**Recommended:** set the project in code when a run's agent files a note without one, beside `stampFiledBy`.
This is worth doing whatever becomes of the goal.

### 10. A fence

- A. Accept the risk for the trial.
- B. Run goal hubs under a separate user, in a container or on a machine of their own.

**Recommended: A for one watched trial, B before nights.**
Hours of unwatched work that downloads packages and runs what it builds is a larger risk than one task.

## The decided points against the findings

| Decided | What the findings say |
|---|---|
| The goal belongs to a project | Supported; the project record already carries it to every run |
| The beam's orch drives the whole | Supported, if it neither codes nor judges; Cursor's all-in-one agent failed |
| An independent agent decides | Supported in part: independence helps, but judges are lenient, so checks that run should decide. Cursor removed its judge, and does not say what replaced it |
| The agent starts when the project runs dry | Right moment, wrong signal in two ways: the request to the operator covers fast-lane projects only, and the drained line ignores open notes |
| Bugs are filed in the project | Not held by code, and with auto off in the root a stray note is never made a task |
| It runs while auto is off elsewhere | Works only once the beam has its own dobby and orch, which a new beam does not |

Of the proposed points, "one ordinary task may be enough" does not hold.
The trial needs almost no code, but the full version is about four to six tasks, with the evaluating agent the largest.
The proposed stop rules, the cold start and the state on the board all have support.

## Decisions for the operator

1. May the approved goal count as your yes to `feature` tasks the goal needs?
2. Who may change a check after approval: only you, or the orch with a report to you?
3. Is the goal reached when every check passes, even if the evaluating agent has other complaints?
4. Which limits apply to the first trial?
   Proposed: 4 rounds, 8 hours and 20 runs.
5. At a limit, should work stop at once, or may running tasks land first?
6. Is it acceptable that agents run what they build with your user's rights, in the trial and later at night?
7. Should the evaluation come from an ordinary task first, or should the new role be built before any trial?
8. Does the end always wait for your approval of the beam's pull request?

## The smallest first version

A small C# game in a new sandbox hub, with lym as it is:

1. The operator makes the hub with `lym fabric clone`, on a GitHub repository so that the end can be a pull request,
   and writes its gate config.
2. The operator and the orch write one project: the end state, 8 to 12 checks, the bounds and the limits.
   At least half the checks are commands.
   One is that a scripted game reaches its end, and one that the same run without input does not.
3. The project becomes a beam with its own dobby and orch, with auto on and `beam.pull_request: review`.
4. The first task builds the skeleton and the test entry; the next ones run side by side.
5. When the beam drains, the orch files one evaluation task with a brief fixed beforehand and never edited.
   Its report goes into the repository.
6. The orch files the next round from the failed checks, and keeps the count of rounds and hours in the project record.
7. The work ends when all checks pass or a limit is reached, and the operator plays the game.

The operator gives the first round's tasks their yes by hand, and says beforehand whether later ones may be `enhancement`.
The orch must be told in the project to evaluate on `[beam drained]`,
since its standing instructions say to prepare the landing.

At the prices above, 20 light runs and four evaluations are roughly $150 to $200.
That is close to what the app harness paid for its game.

What the trial should show:

| Question | Measure |
|---|---|
| Does it run by itself? | Each time a person had to step in, with its cause |
| Is the judge any good? | Faults the operator finds in 15 minutes of play that the last report lacks |
| Do rounds converge? | Checks passed after each round |
| Do the checks measure the goal? | Whether the operator calls a game with all checks passed finished |
| What does it cost? | Hours, runs and dollars, per round |
| Was the split worth it? | The same goal given to a single session with `/goal`, as a comparison |

Each step in by a person is a fault to fix.
If the operator finds much that the evaluator missed, better checks come before more automation.

## Limits of the study

- Most sources are vendors who describe their own product, with one run and no comparison.
- Not read: The Register's article on the C compiler, which turned automated readers away;
  the rates per model in ImpossibleBench, which stand only in figures; parts of the long appendices of the game papers.
- Parts of the swarm diaries were read through a summary; the merge times above are among the figures the page shows.
- Whether a C# game can be drawn, steered and captured on this machine was not tried.
- That nothing starts a beam after a reboot rests on a search, not on a reboot.

[app]: https://www.anthropic.com/engineering/harness-design-long-running-apps
[session]: https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents
[compiler]: https://www.anthropic.com/engineering/building-c-compiler
[cursor1]: https://cursor.com/blog/scaling-agents
[cursor2]: https://cursor.com/blog/self-driving-codebases
[critique]: https://emsh.cat/en/cursor-implied-success-without-evidence/
[codexrun]: https://developers.openai.com/blog/run-long-horizon-tasks-with-codex
[vgv]: https://verygood.ventures/blog/building-with-an-agent-fleet/
[swarm]: https://techcommunity.microsoft.com/blog/appsonazureblog/the-swarm-diaries-what-happens-when-you-let-ai-agents-loose-on-a-codebase/4501393
[ralph]: https://ghuntley.com/ralph/
[night]: https://dev.to/intelligenttools_tomic_85/i-let-claude-code-run-unsupervised-for-8-hours-heres-what-it-built-5gp3
[downsides]: https://h0bb3.github.io/log/ai/development/automation/2026/01/25/ralph-wiggum-loops-downsides.html
[amplitude]: https://www.amplitude.com/blog/ralph-loop
[cegame]: https://arxiv.org/html/2610.26098v1
[arena]: https://arxiv.org/html/2611.24073
[swegame]: https://arxiv.org/html/2609.33678v3
[oneday]: https://arxiv.org/html/2608.05013v2
[impossible]: https://arxiv.org/html/2510.20270v1
[goal]: https://code.claude.com/docs/en/goal
[workflows]: https://code.claude.com/docs/en/workflows
[teams]: https://code.claude.com/docs/en/agent-teams
[loop]: https://code.claude.com/docs/en/scheduled-tasks
[godot]: https://ask.godotengine.org/150510/godot-headless-not-same-godot-window-cant-render-the-backend
