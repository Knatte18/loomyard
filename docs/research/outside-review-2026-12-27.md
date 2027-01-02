# LoomYard: an independent review

```yaml
date: 2026-12-27
commit: 968c8c38b
by: Claude Opus 5.6
status: open
outcome: >-
  open; left are F5, a spending limit that pauses running work; F13, a supported container or VM setup and a warning about rights in the README;
  F16, public CI and race-detector runs; F17, a statement of which systems are supported;
  F18, the account registration step in Getting started;
  F21, state files that are not forced to disk and an unreadable pause record that counts as no pause;
  and F23, the copyright line of `LICENSE`.
  F1 to F4, F6 to F12, F19 and F22 are fixed; whether F14, F15 and F20 still hold was not settled.
```

Note on this copy: the reviewer's text stands unchanged from section 1 on, also where it is wrong, and no private content had to be taken out.
Only the preamble was changed to the form this folder uses, which has no field for the scope the reviewer gave there:
"the project's repository, its private run records, its public GitHub page, and public pages of comparable systems".

## 1. Verdict

LoomYard runs AI coding agents on a list of tasks, tests and reviews their work, and merges it without a person.
It works: it has built most of itself this way, and 96 % of its recent building runs ended in a merge.
Its central idea is right: a program, not an agent, decides what happens next and whether the work passed.
It is not safe to hand to others yet.
I confirmed four serious bugs: two let unchecked or rejected work through, one can lose work, one kills all agents.
By default it also lets an agent post public bug reports from the user's machine, with no person approving them.
Its agents run with all of the user's rights, and no setting stops them at a sum of money.
At 640,000 lines of program code it is far too large for its task, and about half of all changes are upkeep of itself.
Publish it as source to read, clearly marked as such.
Do not offer it as a tool until the list in section 2.7 is done.

## 2. Answers

How each claim was checked is marked like this:

- **[ran]**: reproduced in a test on real files or processes, and I read the code behind it.
- **[read]**: I followed it in the code myself, but did not reproduce it.
- **[reader]**: found by one of the twelve agents that read areas for me; I did not check it again.

### 2.1 Is it a good orchestration system?

It is good at checking results and at carrying on after a failure.
It is average at dividing work, and weak at confinement, at cost control and at being understood.

#### Dividing work

- **What it does.** A board holds tasks with dependencies, priorities and projects.
  A daemon starts those that are ready.
  A short recipe (`darn`) uses one writer and a review.
  Longer ones (`arras`, `tapestry`) add a plan and batches, and `tapestry` a discussion before them.
- **How well.** The short recipe carries the system. In 2,000 costed runs, 1,716 used it and 95 used a planned recipe.
- **The planning machinery has not earned its size.** It is about 48,000 lines [reader].
  For landed changes of 3,000 to 6,000 lines, `arras` had a median of $53 and 3.2 hours, `darn` $22 and 1.0 hour.
  Harder tasks may have been given to `arras`, and only 11 of its runs are in that class, so this is weak evidence.
- **Small tasks pay a fixed price.** Changes under 50 lines cost a median of $3, and 62 % of that is review.
- **A merge of two tasks drops waits** (F6), so a task can start before the work it depends on.
- **Overlap is only advised.** Nothing checks at start whether two tasks will touch the same code [reader].

#### Giving agents the right context

- **What it does.** Each role gets a prompt built from templates, the task's recorded decisions, a list of rules and,
  for a fixer, the exact findings and the log.
  Agents hand results back as files in a fixed format, which Go code parses.
- **How well.** This is careful work, and 90 % of December's writers passed the tests at their first try.
  The price is volume: the project's rules for agents alone are about 38,000 words.
- **A silent gap.** The prompts rely on a companion plugin with skills.
  When it is missing, only a log line says so (`internal/shuttleengine/firstprompt.go`, `settleLoadTurn`) [read].

#### Keeping agents from harming each other and the repository

- **From each other: good.** Each task has its own code worktree and records worktree.
  Merges to a parent wait in line.
  Every forced push found carries an expected old value, and deletions pass one gate that demands proof of ownership.
- **From harm to the user: absent.** Claude sessions start with `--dangerously-skip-permissions`
  (`internal/shuttleengine/claudeengine/command.go:419`) and no operating system sandbox [read].
  The shell guards match command text, and `timeout 60 git push` or `X=1 git push` passes them [read].
- **It is stated openly.** `docs/security.md` says that an agent has the user's own rights.
  A sandbox around sessions existed and was removed on 22 and 23 December (`60beb0e38`, `00123295c`).

#### Checking the result

This is the strongest part, and also where the most serious faults are.

- **What it does.** Go code runs the project's tests and believes the exit code, never the agent.
  A separate reviewer writes findings, a fixer answers them, and a judge settles the round.
  The merged result is tested again before it lands.
- **How well.** Batched landings are sound: they test the combined tree and push it only if the parent has not moved.
  Single landings are not: the tested tree and the landed tree can differ (F1).
- **The judge can drop a blocking finding** and the change is approved (F2).
- **Most fixes get no second look.** Code review has one round by default.
  A verifier reads the fixes only for findings marked blocking (`internal/shedadapters/bouncerverify.go`) [reader].
  In 29 % of landed runs since 30 November, the last full review said blocking and the change landed after the fix.
- **Review finds real things**, about one blocking finding for every two runs.
  Nobody outside the system has measured how many findings are true.
  Fixers accepted 99 % of them, which says more about fixers than about findings.

#### Noticing and recovering from failure

- **What it does.** It watches process identity, activity and time limits, resumes sessions, waits out usage limits,
  and hands hard cases first to an arbiter agent and then to a person.
- **How well.** Of 2,242 building runs since mid-October, 72 % never stopped.
  The median stop moved on within about a minute.
  About 2.6 % of ordinary runs were abandoned.
- **The weak spot is death in the middle of a sequence**: a replay of commits (F3), a resume after a pause (F9),
  or the moment between opening an agent's window and recording it, which can start a second agent [reader].
- **The watchers are many.** Eight or more mechanisms look for stalls [reader].
  Still, a dead scheduler for a branch project can stay down with nobody told
  (`internal/orchcli/dobbywatch.go`, `primeDobbyWatch`) [read].

#### Controlling cost

- **What it does.** It records tokens for every session, sets a model per role and caps review rounds.
  By default it drives 3 runs at once per project branch and 8 per machine.
  New starts wait when a usage window nears its limit.
- **How well.** The accounting is good. The control is not: no setting stops running work at a sum (F5).
- **What it costs.** 2,000 runs since early November come to $23,190 at list price, lately about $4,000 a week.
  That leaves out the orchestrator's own sessions, and what was paid is unknown.
  A project study from November put all use outside the finished building runs at 22.5 % of the total.
- **Half goes to review and its fixes**, 37 % to writing code.

#### Letting a human understand and steer it

- **What it does.** Sessions run in visible terminal panes, a local web page shows board, runs and questions,
  and every halt names a cause. The web page's access checks are sound [read].
- **How well.** Someone who knows it can see and steer nearly everything.
  Someone who does not meets 62 glossary words, about 34 command groups, 37 configuration modules
  and about 100,000 words of documentation [reader].

#### Compared with a plain coding agent

[Claude Code](https://code.claude.com/docs/en/workflows) now offers much of this alone:
[separate worktrees](https://code.claude.com/docs/en/worktrees), parallel subagents,
scripted workflows with agents that check each other, and waiting for a usage limit to reset.
LoomYard adds four things that matter:

- state that outlives the session and the machine's restart
- tests that a program runs and judges
- a merge queue
- a task board that feeds itself

The project's own small trials put a price on it: 3.6 to 4.7 times the cost of one plain session,
with a result a blind reviewer preferred on three of three tasks.
Section 2.8 says how far I trust that.
For one person with a few tasks a day, plain sessions with worktrees and a review pass are the better choice.
LoomYard starts to pay when many tasks must land unattended in one repository with a strong test suite.

#### Compared with other public systems

Sizes are Go or Elixir lines without and with tests, counted by me on today's copies.
I ran none of these systems, and read their documentation and parts of their source.

| System | Size, code + tests | Better than LoomYard | Weaker than LoomYard |
| --- | --- | --- | --- |
| [Gas Town](https://github.com/gastownhall/gastown) | 249,000 + 226,000 | Public CI, packaged install, a Docker sandbox image, many users | Agents drive the flow by design, the merge queue included, and Go code only carries messages and sessions; review is an optional recipe; the batch-splitting merge its README describes is called only by tests in the copy I read; it also skips permission prompts |
| [Symphony](https://github.com/openai/symphony) | 13,000 + 15,000 | A written specification first, small enough to read, clear retry rules | Leaves review and merging to the workflow prompt; calls itself a preview for trusted environments |
| [Agent Orchestrator](https://github.com/OrchestratorInc/agent-orchestrator) | not counted | Installers for three systems, many agents, sends CI failures and review comments back to the worker | Ends at a pull request, with a person or CI as the judge |
| [Claude Squad](https://github.com/smtg-ai/claude-squad) | 7,300 + 2,100 | Installs in a minute, does one thing | Only manages sessions and worktrees: no board, tests or review |
| [Vibe Kanban](https://github.com/BloopAI/vibe-kanban) | not counted | A board that is easy to understand | Being wound down by its makers |
| LoomYard | 640,000 + 643,000 | | |

LoomYard goes furthest in not believing the agent, and in landing work with no person present.
From the documentation it is also the hardest to install and to understand, and I found real use on only two projects.

### 2.2 Is it correct and robust?

The core is careful: file locks, process identity by pid and start time, archive tags before deletion.
The faults sit where two correct mechanisms meet, or where a sequence of git commands is interrupted.
Several lie right beside a test that covers the neighbouring case.
All paths are under `internal/` unless they say otherwise; section 3 has the remedies.

**Confirmed, serious**

- **F1. Untested code can land** [ran].
  `landingshed/finalize.go` brings the parent up to date once (:540), runs the tests (:583), and then merges (:640).
  That merge fetches the parent again and moves it forward (`fabricengine/merge.go`), and only a conflict stops it.
  *Trigger:* someone pushes to the parent during the tests of a single landing, and the two changes merge cleanly.
  *Damage:* a combination nobody tested is on the main branch, while the doc comment promises the opposite.
  A second way in: a late commit on the local task branch lands too.
  `verifytree/verify.go:625` sees that the branch moved and still answers "passed".
- **F2. The judge can lose a blocking finding** [ran].
  `shedadapters/bouncer.go` reads the review itself only when the judge says the review has converged (:1046).
  The check for open blocking findings (:1428) reads only the judge's own list.
  *Trigger:* the judge omits, downgrades or wrongly closes the finding and answers "continue", with the round budget spent.
  With the default of one round it is spent at once.
  *Damage:* the change is approved with an empty list of open findings.
  The configuration text promises that an open blocking finding is never accepted this way.
- **F3. A killed process can lose commits without a word** [ran].
  `fabricengine/destroy.go:2225` (`cherryPickOnto`) resets a branch to the remote's version.
  It then reapplies the local commits one by one.
  The old position exists only in the program's memory.
  *Trigger:* local and remote have both moved, and the process dies in between, by a kill or a restart.
  *Damage:* the commits are on no branch, and the next pull and push report success.
  Git's reflog still holds them for a time, for someone who knows to look.
- **F4. Starting a session can kill every agent of the hub** [ran].
  `reedengine/lifecycle.go:725` takes a failed question to tmux as "no sessions", and :320 then kills the server.
  *Trigger:* the socket file was cleaned away, or the command runs with another `TMUX_TMPDIR`.
  *Damage:* all running agents in the hub end, and the command reports no error.
  The same fault was fixed for shutdown, but not here.

**Confirmed, moderate**

- **F6. Merging two tasks drops waits** [read].
  `boardengine/store.go:805` removes the merged task from the dependency lists of others.
  It does not point them to the task that took over the work.
  A test pins this, and the command's help does not mention it.
- **F7. A changed test command is not run** [read].
  `verifytree/verify.go` skips a run when the command text and the code are unchanged.
  The file that defines what the command does lives outside that code, so a stricter gate reports "passed" unrun.
- **F8. Cleanup can delete work** [ran, by a reader].
  Without any force flag, `lym fabric remove` deleted unpushed work inside a submodule:
  `gitexec/confine.go:29` hides submodules from the check, and the fallback deletes the folder after git itself refused.
  Commits on a detached HEAD go the same way, a gap plain git has too.
- **F9. A resume can be lost** [read].
  `tenderengine/resume.go:232` records sessions as resumed before it tells them to go on.
  A kill in between leaves them idle, and a second resume finds nothing to do.
- **F10. A test machine is trusted too much** [read].
  A linked machine can name any path in the worktree to write, except through `.git` (`gatecli/farmresults.go:242`).
  It also keeps the first compiler it was sent for a version, without comparing a digest
  (`lymnet/farmserve/provision.go:432`, outside `internal/`).
- **F11. A dirty result blocks its own retry** [read].
  `weaverengine/record.go:153` writes down unfinished edits only after a check that there are none,
  so a retry refuses the run's own edits as someone else's.

**Confirmed, minor** [read]

- State files are replaced without being forced to disk (`fsx/fsx.go`).
- An unreadable pause record counts as no pause (`pauserecord/hold.go`).
- A test failure in a log that also mentions a resource shortage is rerun and may be recorded as passed
  (`gatecli/tierrun.go:699`).
- Tests are skipped by name alone (`gatecli/scope.go:922`),
  so a test with the same name in another folder is skipped too.

**Reported or suspected, not confirmed by me**

- A message waiting for an agent is lost when the message daemon restarts cleanly
  (`creelengine/deliver.go:807`; a reader reproduced it).
- One malformed marker file stops scheduling for the whole hub [reader].
- Test selection misses C# extension methods (a reader reproduced it).
- A write of run status during a replay has no shared lock with it (`shedengine/persist.go:85`; suspected).
- A hung scheduler pass keeps its place for good (`beamcli/dobbypass.go:58` has no time limit; suspected).

**Security**

- The absence of confinement, described above, outweighs everything else.
- A process that belongs to no pane can claim to be one of the system's programs and speak with the user's authority
  (`creelengine/identity.go:92`) [read]. `docs/security.md` accepts this risk.
- The scheduler's intake of public issues is well guarded, but its agent can read more of an issue on its own [reader].
- The network layer between machines has a sound handshake and a real sandbox for test runs [reader].

### 2.3 Is the architecture sound?

The core ideas are sound. The whole is not, because of its size and its many copies of the same facts.

**Sound**

- Decisions are kept in packages without side effects, such as `fabriccore` and `gatecore`.
- Each kind of agent program sits behind one interface.
- Agents hand over files, not claims.

**Not sound**

- **Boundaries hold in the names more than in the imports.**
  253 packages have about 2,770 imports between them. `loomcli` imports 122 of them directly.
  Command packages import each other: `beamcli` uses ten others.
- **State is in too many places.**
  One run is spread over a status file, a records branch, the board, a push ledger, marks, tags and session files.
  Non-test code names 231 different data or configuration files.
- **Mechanisms are duplicated.**
  There are four ways to land with different guarantees, four or five memories of "this already passed",
  and eight or more stall detectors [reader].
- **Parts exist to repair other parts.**
  Live run state is kept on git branches that several machines may write.
  Replay, realignment, set-aside tags, rescue branches and takeover entries largely serve that one choice,
  and F3 is a fault in that repair code.

**What could go with little loss**

| Part | Lines, about | Why |
| --- | --- | --- |
| Network of test machines (`lymnet` and its callers) | 57,000 and up | Useful to one person with idle machines; it brings most of the network attack surface |
| Planned recipes, or all but one of them | up to 48,000 | About 5 % of runs, dearer, benefit unproven |
| Desktop parts: KDE windows, launchers, hibernation | not counted | The author's own desktop, built into the main program |
| Budgets on test time, cost and count as a reason to halt | small | They cause 37 % of recent hard stops |
| Several writers for one run's records | much of the 50,000 in `fabricengine` and `fabriccore` | One writing machine per run would remove most replay code; this is my judgement, not a tested design |

**Does the size fit the task?** No.
It is 2.6 times Gas Town and almost 50 times Symphony's reference program.
It covers more than they do, but not that much more.
I would expect the parts that carry the value to need less than a quarter of the present code; that is an estimate.

### 2.4 Do the tests give real safety?

Yes, mostly. This is not padding.

- **A random sample of 129 tests**, sorted by one reader: 21 % guard costly behaviour and 65 % ordinary behaviour.
  About 9 % restate the code, 5 % check text or source, and 1 % are redundant.
- **Five faults planted in a copy** were each caught by the test meant for it.
  A sixth, in the rule that protects the branch a task lands on, was not caught by that rule's own test [reader].
- **Real tools are preferred.** Tests of deletion, landing and locks use real git repositories.

The gaps match the faults I found:

- **Death in the middle of an operation** is mostly simulated by state on disk.
  The readers found no test that kills a replay or a landing.
- **Production code asks whether it is being tested** in 38 places [read].
  Under test, the real child process that finishes a removal is never started (`fabricengine/remoteteardown.go:516`).
- **A failure that passes on one rerun lands** (`landingshed/verifygate.go`).
  Of 1,325 landings since 28 November, 149 list such failures. They are recorded, not ignored.
- **No race detector** in any gate or script, in a program with about 130 places that start parallel work.
- **No public checks.** The GitHub page has no automatic runs, so an outsider has only the author's word.
- **A plain `go test ./...` skips 594 of 5,310 tests** and still says "ok" [reader].

### 2.5 Could a stranger install it, understand it and use it?

On Linux, with patience, perhaps. On macOS, no. As a daily tool, hardly.

- **Building works.** The main program built for me on Linux without trouble. It is 105 MB.
- **macOS does not compile.** I tried `internal/proc`, and platform functions are missing [ran].
  Native Windows is unproven by the project's own notes.
  The README and the getting-started guide do not say which systems are supported.
- **The guide misses a required step.** An ordinary Claude login is not enough.
  An account must be registered with LoomYard.
  Only a reference page says how [reader].
- **The guide does not mention the companion plugin**, and the setup command does not check for it [reader].
- **The command help is good.** 441 documented commands matched the program, and setup asks before it installs [reader].
- **One page describes something that is not built** (`docs/skills.md`, since deleted), though it says so itself.
- **Nothing tells how to upgrade or remove it** [reader].
- **It posts in public by default** (F12).
  Notes from the user's runs go to an agent that files issues on LoomYard's public page, with the user's own token.
  Task names go along as the source. Only prompt text keeps private content out, and no person approves.
  One README line says that it files issues; the guide and `docs/security.md` do not.

### 2.6 What do its history and records show?

- **It builds itself.** Since 30 November nearly every commit comes from one of its own runs.
- **Stops are common but short.** The last five weeks had 46 to 81 stops per 100 runs, two weeks in November 3 to 9.
  Part of the rise is intended, as reviews now hand decisions to an arbiter agent.
- **Its own rules stop it more than its work does.** Of 194 hard stops since 30 November, 37 % had passing tests
  but broke a limit the project sets for test time, cost or number. Another 10 % came from an outdated build.
- **About half of the work is upkeep.** In a random sample of 180 commits, 48 % repaired or tended the project itself
  (95 % margin 41 to 55 %), and 16 % added something new.

| Period | Upkeep | Repairs alone |
| --- | --- | --- |
| May to September | 26 % | 16 % |
| October | 35 % | 27 % |
| November | 47 % | 38 % |
| December | 68 % | 49 % |

- **The fault rate is not clearly falling.**
  Repairs per 1,000 lines were about 0.8, 0.8 and 1.1 in the last three months.
  Public issues per 100 commits fell from 47 to 21, but faults can also go to a private board, so that is weak evidence.
- **It grows faster than anyone can read.**
  Program code went from 103,000 lines on 1 October to 640,000, and 46 % of all lines ever added are gone again.
  The log points to one person. The system's own checks are therefore the only check most lines get.
- **There is no sign of outside users.**
  All of the roughly 575 public issues are closed, and they come from two accounts.
  They show real use on one other project. There are no stars, forks or releases.

One reader sorted the sample. With every borderline case moved the other way, total upkeep is between 37 and 56 %.
A project that is its own main user also finds more of its own faults, so some of the upkeep is ordinary testing.

### 2.7 Is it ready to be published for others to use?

As source to read, yes, with a label that says so. As a tool, no.
The shortest list that must be done first:

1. Turn off the public filing of issues by default, and let a person approve each one (F12).
2. Fix F1 and F2, so that what lands is what was tested and reviewed.
3. Fix F3 and F4, so that work and running agents are not lost.
4. Say on the first page that agents have all the user's rights.
   Give one supported way to run it in a container or VM (F13).
5. Add a hard spending limit that pauses running work (F5).
6. Say that only Linux is supported, and correct the guide: account, companion plugin, first run, removal.
7. Run the tests in public on every change, with the race detector on some of them, and publish one versioned release.

The macOS build, the moderate faults and the size can wait, as long as the first page is honest.

### 2.8 Where the project's own studies changed my mind

I wrote down my conclusions before I opened `docs/research`.
The studies are made by the project's own agents, on few tasks, and mostly judged by the same family of models.

- **Value of review: I now think better of it.** I had written that nobody had measured it.
  One study read 40 ordinary runs: 22 had at least one defect of medium or high impact, at about $5 per defect.
  In another, two plain sessions left in 8 of 12 defects that LoomYard's review had caught.
- **Price of the whole: I now have a figure.**
  Plain sessions cost 4.7 times less on three tasks and were 13.5 times faster.
  LoomYard's result was ranked better on all three, but on the largest "not by much".
- **Planned recipes: I am more certain.**
  On two tasks a lean planned run cost 1.5 and 2.0 times as much as the short recipe, with one win each on quality.
  A second plan review did find serious faults in changes to security boundaries, so keep it there.
- **Confinement: I had read it as a blind spot, and it is not.** It was studied, built and removed on purpose.
  One study's summary still describes it as in use, which will mislead a reader.
- **Recovery: I think a little better of it.** In a trial with processes ended on purpose, runs recovered by themselves.
- **Unchanged:** the studies' own count of stops per run also did not fall.
  The bug hunts filed at least 35 faults, and searches of the folder showed me no mention of F1 or F3.
  Part of F2 was known: a study of 10 October notes that a finding the judge wrongly closes is lost silently.
  The bug hunts found the relative of F4, and it was fixed in one of its two places.

## 3. Findings, ranked

| # | Severity | Finding | Evidence | Remedy |
| --- | --- | --- | --- | --- |
| F1 | High | A single landing can put an untested tree on the main branch | `landingshed/finalize.go:540,583,640`; `verifytree/verify.go:625`; reproduced | Remember the parent and task commits that were tested and refuse to land others, or land every run as a batch of one |
| F2 | High | A blocking review finding can vanish in the judge's list | `shedadapters/bouncer.go:1046,1428`; reproduced | Compare the judge's list with the review in code, for every verdict |
| F3 | High | A kill during a replay leaves commits on no branch | `fabricengine/destroy.go:2225`; reproduced | Put a tag on the old position before the reset, and look for it at the next pull |
| F4 | High | Starting a session can kill all agents in the hub | `reedengine/lifecycle.go:320,438,725`; reproduced | Treat a failed answer as unknown, never as empty, and refuse with a message |
| F12 | High for others | Public issues are filed by default with no approval | `loomengine/template.yaml:32`; `dobbyengine/reflect.go`; `selfreportengine/selfreport.go:23` | Off by default; show the text to the user before it is sent |
| F13 | High for others | Agents run with all the user's rights | `claudeengine/command.go:419`; `docs/security.md` | A supported container or VM setup, and a warning on the first page |
| F5 | High for others | No hard limit on spending | `boardengine/goalbudget.go` stops new starts only | A cap per run and per day that pauses running sessions |
| F6 | Medium | Merging tasks drops the waits of others | `boardengine/store.go:805`; `store_test.go:248` pins it | Point the waits at the merged task |
| F7 | Medium | A changed test definition is skipped as already passed | `verifytree/verify.go:493` | Put the content of the gate configuration in the key |
| F8 | Medium | Unforced removal deletes submodule work and detached commits | `gitexec/confine.go:29`; `fabricengine/remove.go`; reproduced by a reader | Check submodules and commits on no branch; never delete by hand after git refused |
| F9 | Medium | A resume can be lost between record and message | `tenderengine/resume.go:232` | Send first, then record; or keep a "sending" state |
| F10 | Medium | A linked test machine can write any file in the worktree | `gatecli/farmresults.go:242`; `lymnet/farmserve/provision.go:432` | Accept only paths the call declared; compare compiler digests |
| F14 | Medium | Too large, with the same facts in many places | Section 2.3 | Remove the parts listed there before adding any |
| F15 | Medium | Upkeep is about half of the work and seems to grow | Section 2.6 | Stop new features until repairs per change fall for a month |
| F16 | Medium | No public tests, no race detector, flaky failures land | No `.github` folder; `landingshed/verifygate.go` | Public runs; a nightly race run; hold back a landing whose flaky test covers the changed code |
| F17 | Medium | macOS does not compile, and no page says so | Build of `internal/proc` failed | State "Linux only", or add a build check for each system |
| F18 | Medium | The guide lacks the account step and the companion plugin | `docs/guides/getting-started.md` | Follow the guide on a clean machine and fix what stops you |
| F11 | Medium to low | A dirty result makes a retry refuse its own edits | `weaverengine/record.go:153`; `weaverengine/reset.go:137` | Record the edits before the clean check |
| F19 | Medium to low | A dead scheduler of a branch project goes unnoticed | `orchcli/dobbywatch.go:48` | Watch it like the hub's own |
| F20 | Low | Its own test budgets are the main cause of hard stops | 37 % of 194 stops | Warn and file a task instead of halting |
| F21 | Low | State files are not forced to disk; an unreadable pause counts as none | `fsx/fsx.go`; `pauserecord/hold.go` | Sync before the rename; treat unreadable as paused |
| F22 | Low | Tests are rerun or skipped on loose text matches | `gatecli/tierrun.go:699`; `gatecli/scope.go:922` | Exclude runs with failed tests; key skips by package and name |
| F23 | Low | The license's copyright line is not filled in | `LICENSE:189` | Fill it in |

## 4. What is good and should be kept

- **Go code owns the flow.** Agents cannot declare themselves finished; a file must exist, parse and pass.
- **The batch landing.** It tests the combined result and lands it only on the parent it was tested against.
- **The deletion gate.** A request that names no owner or no check for unsaved work is refused.
- **Archive tags before deletion**, and forced pushes only against an expected value.
- **Process identity by pid, start time and namespace**, not by name.
- **Usage limits are told apart from failures**, so a wait does not cost a retry.
- **Halts name their cause**, and "unknown" is often a result of its own. F4 is the place where that rule was forgotten.
- **The run records.** Two kinds of figures matched a second source in 60 of 60 samples each.
- **The core without side effects**, with table tests, and dangerous paths tested against real git.
- **The local web page's access checks**, and `docs/security.md`, which says plainly what is not protected.
- **The short recipe.** One writer, one review and one gate give most of the value.

## 5. What I did not read, and how sure I am

**How it was done.**
I mapped the repository and split it into twelve areas, each read by one agent with neutral questions.
I read the code behind every serious finding before I used it.
The tests that reproduced F1 to F4 and F8 were written by those agents and run on throwaway repositories and processes.
I read the output for F1 and F2, and for F3 the test itself; for its result, and for F4 and F8, I rely on their reports.
I built the main program and read its help. I ran nothing else of the project's.

**Not covered.**

- No real run was started, so behaviour with live agents comes from the records and the code alone.
- The full test suite was not run.
- I estimate that well under half of the 640,000 lines were opened.
  For many packages only the documentation was read.
- Large parts of `fabricengine`, `loomcli` and `boardengine`, and most of the web page's panels, were only searched.
- Windows behaviour and the guides for C#, Python, TypeScript and Rust were not checked beyond searches.
- The private board was not available, and the run records do not hold the orchestrator's own cost.
- Of `docs/research` I read about a dozen studies, some only in part, chosen because they bore on my conclusions.
- I left out the project's earlier outside reviews.
  A search for other studies printed one line that names such a review; I used nothing from it.

**How sure I am.**

| Claim | Confidence |
| --- | --- |
| F1 to F4 exist as described | Very high |
| How often they strike in practice | Low; I looked for no cases in the records |
| No confinement, no spending limit, public filing by default | Very high |
| Size, import and build facts | Very high; measured |
| Half of the work is upkeep | High for "about half", moderate for the monthly rise |
| Tests are mostly useful | Moderate to high; one reader's sample |
| Planned recipes are not worth their size | Moderate; the records are confounded and the trials small |
| Less than a quarter of the code would do | Low to moderate; a judgement from structure |
| Comparison with other systems | Moderate; I read about them and ran none |

More faults of the same kind as F1 to F4 are likely.
F1, F3 and F4 all answer badly to one question:
what if the world changes, or the process dies, between these two steps?
