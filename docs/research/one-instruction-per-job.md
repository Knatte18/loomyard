# Instructions lym states more than once, and one shared text for each

```yaml
date: 2026-12-17
commit: f3a30d6b2
by: one-instruction-per-job, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  job 4, test economy, landed as the shipped fragment `loom-fragment-test-economy`; rows 1, 2, 3, 7 and 11 of the first table are settled in place, and `PATTERN-one-job-text` with its repeated-line list and phrase table holds off new copies; rubrics, the Bouncer's stencils and the arbiter's now include fragments, and a fragment may include one more; the rules writers and reviewers share, jobs 1 to 3 on the stencil side, 5, 6, 20 and 21 with row 10, each stand in one text, `loom-fragment-run-limits`, the final-summary spec printed by `lym loom description-rules`, `loom-fragment-card-claims`, `loom-fragment-rename-mechanic`, `loom-fragment-design-write-limits` and the raddle proposal spec, with their phrase rows; the rules for changing code, jobs 7 to 13 with rows 4 to 6, each stand in one text (`stencil-shared-code-rules`): `loom-fragment-external-tools` with the detached-process ban in the edit directive, the gate fixers' fix, what-to-leave and commit fragments, `implementer-fragment-card` and `implementer-fragment-report-fields`, the darn writer's measurement and docs-and-commits fragments, the shell guard's gate rule, `fan-fragment-run`, `fan-fragment-dispositions` and the `await-ready` engine block; Weaver still reports OK only when every gate passed, against decision 2's recommendation; the calls on a run, jobs 14 to 17 with the orch's side of job 3 and rows 8 and 9, stand in the run-calls spec printed by `lym loom call-rules` and in one orch file for the three review requests, `role-review-request.md`: the run's parent settles every call itself, following a recorded operator decision where one answers it, and the orch files a lym bug where `role-findings.md` sends it, as decision 3 recommends; the board texts, jobs 18, 19 and 22, each stand in one text (`skills-only-load-sources`): the intake rule set printed by `lym board intake rules`, the board policy's topic printed by `lym board policy operator-word`, one of the topic specs the `board-policy` skill now only indexes, and heddle's shipped `lym-build-places` entry, which every agent's instruction file carries.
```

## Result

Twenty-two jobs are written in more than one of lym's shipped agent texts.
In eleven places the copies have drifted apart or contradict each other;
[the first table](#where-the-copies-disagree-today) lists them.

Most of the copies can become one fragment that each stencil includes.
The jobs the orch also does need a printed spec, as the triage and entry-type rules got in `f3a30d6b2`.
The loader needs a small change first:
review rubrics, the Bouncer's stencils and the arbiter's are read in a way that cannot include a fragment.

A guard can hold the rule in two halves:

- One fails on a line that stands word for word in two texts.
  At this commit 159 lines of twelve words or more do, in 64 sets of files.
- The other fails on a job's telling phrase outside the text that owns the job.
  The scan of the edit rule already works that way.

The fixes split into [six tasks](#the-tasks), and five points ask for [a decision](#decisions-asked-for).

## What was read, and what was left out

Read at `f3a30d6b2`:

- every file under `contracts/stencils/`, `contracts/orchrole/` and `contracts/specs/`, compared by script;
- heddle's shipped layer and its markdown files in `internal/heddleengine/`;
- the shipped skills in `plugins/ly/skills/`.

Two throwaway scripts compared the texts with their leading comments removed.
One clustered lines that share most of their word pairs; the other counted lines that stand word for word in two files.
The passages of each larger cluster were then read in their files, since likeness in words is no proof of one job.
A job told in wholly different words in two places can have been missed.

A reference such as `orch-role:215` gives the file's name and its line at this commit.
`SKILL` is `plugins/ly/skills/board/SKILL.md`.
Codex's engine blocks are left out of every count, since each engine's copy of a block is meant to exist.

Left out, as work of their own:

- **Triage and entry types.**
  `f3a30d6b2` already made each one spec, `beam-triage-spec.md` and `board-entry-types-spec.md`,
  printed by `lym beam triage-rules` and `lym board entry-types`.
- **The autonomy texts** under `contracts/stencils/autonomy/`, which `autonomy-full-module` redesigns.
  They repeat the orch role on knock-offs, held runs, chases and a motif landing,
  and other texts on the tmux tier, a bug to report and an issue's vetting.
  The redesign can point at the shared texts below in place of its own wording.
- **Instruction text held in Go strings**, such as the fix-scope rules in `internal/burlerengine/prompt.go`.
  It was read only where a stencil led to it.

## How a text is shared today

| Way | Who can use it | Limits |
|---|---|---|
| Fragment: `{{template "<name>"}}` names another stencil | a stencil read through `stencilstore.ReadForEngine` or `ReadSet` | one level deep: a fragment may include engine blocks, but no other fragment |
| Directive: a Go package fills a marker, such as `parent_directive` | every spawned role | needs Go code for each directive |
| Printed spec: `internal/specverb` builds a verb that prints a file of `contracts/specs` | any reader that can run `lym`, the orch and a skill included | costs the reader one call; the text takes no markers |
| Spec by path: `{{.specs_dir}}/loom/...` | a spawned role whose stencil has the marker | costs the reader one read; the text takes no markers |
| Heddle's `agents-file` target | every agent, all the time | only for rules every agent needs at every step |

Two limits shape the proposals:

- `shedadapters.ReadRubric`, the Bouncer and `internal/shedarbiter` read stencils with the plain `stencilstore.Read`.
  None of them resolves an include, so a rubric cannot share a fragment with the writer it checks.
- The orch role is embedded and resolves no include either, so it can only point at a verb.

The home of a text follows from its readers.
When only stencils need it, it is a fragment, which every reader holds without a call.
When the orch, a skill or a heddle file needs it too, it is a spec with a verb.
It is never a skill body.

## Where the copies disagree today

These are worth settling whatever is done about the copies.

| # | Job | The disagreement |
|---|---|---|
| 1 | [Follow-up work](#2-the-runs-own-board-entry-and-its-follow-ups) | The Discussion writer and its rubric allow a task on the board of a hub in `creel.sandbox_hubs`, as `internal/boardengine`'s package doc does. The plan writer, the plan rubric, the darn writer and the sampler are told a run never files one. |
| 2 | [Hub-wide config](#1-a-hub-wide-config-write) | The Discussion and plan writers are told that a run's hub-wide config write is refused. The darn writer, which makes the changes, is not. |
| 3 | [Making a change](#10-making-a-change-in-one-session) | Only the ungated darn writer is told to measure a quoted figure again when its case changes. The code rubric raises it against both. |
| 4 | [Implementing a card](#9-implementing-a-plans-card) | A card's `**Commit:**` line pins the commit subject for a Webster fork. Weaver's prompt states only `N: <name>` and never mentions the line. |
| 5 | [Implementing a card](#9-implementing-a-plans-card) | A Webster fork sweeps the worktree for every name a card retires. Weaver is not told to. |
| 6 | [Implementing a card](#9-implementing-a-plans-card) | A Webster fork reports `OK` over a batch gate failure its cards did not cause. Weaver reports `FAILED` when any gate still fails. |
| 7 | [External tools](#7-external-tools-and-processes) | The cold gate fixer is told to learn a tool's behaviour from a test, but not how to run that one test, nor to check that it ran. |
| 8 | [Review escalations](#14-settling-a-review-escalation) | The escalation brief settles only on a recorded operator decision, and otherwise says the parent "asks the operator". The role text has the parent settle every run-level call itself. |
| 9 | [A lym bug](#17-reporting-a-bug-in-lym) | `orch-role:215` files a repeating stop's bug with `lym selfreport create`. `role-findings:7` puts lym's own bugs on the board when the hub works on LoomYard. |
| 10 | [The change description](#5-the-change-description) | Two texts cap the title at 72 characters. The spec every writer follows, the darn writer and the beam description agent state no cap. |
| 11 | [A design agent's limits](#20-what-a-design-agent-may-write) | The Discussion writer is told to write three files, and then twice that it has two. |

## The jobs

Each section gives the copies, how they differ, who reads them, and the one text proposed.

### Rules a writer follows and a reviewer checks

A rubric restates its writer's rule as a finding.
One text serves both when it states the rule alone, as "a run's change never ...".
The rubric then includes it under one sentence of its own: a breach is a finding, of this class.

#### 1. A hub-wide config write

- **Copies:**
  - writers: `loom-template-discussion:124-129`, `loom-template-plan:57-63`;
  - reviewers: `loom-rubric-discussion-review:78-83`, `loom-rubric-plan-review:82-87`, `burler-review-format:58-64`;
  - `ly:board` states the same limit at `SKILL:154-156`.
- **Differences:** the five stencils share the rule and its exception.
  Each adds what its reader does with a refused write.
  The plan writer asks its parent to record who applies it, and the Discussion writer names that person in the decision.
  `burler-review-format` and the plan rubric make it a `decision` finding, while the Discussion rubric names no class.
  The darn writer holds none of it.
- **Readers:** the Discussion and plan writers, and every reviewer.
- **One text:** `loom-fragment-run-limits`, holding what a run's session is refused, and who does it instead.
  It also takes jobs 2 and 3.
  The four loom texts and the darn writer include it, and `burler-review-format` includes it in place of its rule.

#### 2. The run's own board entry, and its follow-ups

- **Copies:**
  - writers: `loom-template-discussion:120-122`, `loom-template-plan:69-72`, `darn-template-write:101-112`,
    `sampler-template-agent:39-40`;
  - reviewers: `loom-rubric-discussion-review:71-77`, `loom-rubric-plan-review:158-163`,
    `loom-rubric-code-review:153-160`;
  - `ly:board` at `SKILL:246-249`.
- **Differences:** the sandbox-hub exception stands in the two Discussion texts alone, row 1 of the table above.
  `loom-template-plan:52-55` and `darn-template-write:104-111` both say how to leave out a step the board refuses.
  Only the darn text says what happens to it once the scope is closed.
- **Readers:** every writer of a design, a plan or code, and the reviewer of each.
- **One text:** `loom-fragment-run-limits`, with the exception and the route each stated once.

#### 3. A whole run of the tmux tier

- **Copies:** `loom-template-arbiter:78-81`, `loom-rubric-code-review:63-68`, `loom-rubric-code-review-brief:49`,
  `role-run-calls:21-22` and `autonomy-kind-run-post:8-9`.
- **Differences:** each reader is told another next step when the record itself asks for such a run.
  The arbiter hands on, the rubric raises a `decision` finding, the orch asks the operator,
  and the autonomy text forbids asking.
  Only the arbiter and the rubric say why: `lym gate test` refuses the call.
- **Readers:** the arbiter, the Code-Review reviewer, the orch.
- **One text:** for the stencils, the refusal and its way forward go in `loom-fragment-run-limits`.
  The orch gets the rule from the run-calls spec of job 14, with its own next step.
  That leaves one sentence in two places.
  The alternative is a spec alone, which costs each reviewer a call for one sentence.

#### 4. Test economy

- **Copies:**
  - `refusal-spec:43-52` and the plan writer's `loom-block-plan-cards:49-54`;
  - `loom-rubric-discussion-review:26-31` and `67-70`;
  - `loom-rubric-plan-review:101-115` and `178-184`;
  - `loom-rubric-code-review:167-186`;
  - `burler-fix-check-rubric:22-26`, and `harden-rubric-review:114-118` in words of its own.
- **Differences:** all but the hardener's agree that a case gets its own test only when it broke before
  or guards something critical.
  Five texts spell out what critical means, and the plan writer's leaves it open.
  The plan rubric's reachability rules repeat the plan block's almost line for line.
- **Readers:** the plan writer, all reviewers, and the forks that check a fix.
- **One text:** `loom-fragment-test-economy`.
  It holds four rules: few broad tests, when a case earns its own, what critical means, and that prose gets no test.
  Each rubric keeps only its list of findings and their severity.
  `refusal-spec.md` keeps its classes and points at the fragment.

#### 5. The change description

- **Copies:**
  - writers: `landing-template-describe:47-68`, `beam-template-describe:32-47`,
    `darn-template-write:81-90`, `role-beams:41-48`;
  - reviewers: `landing-template-describe-review:40-47`, `loom-rubric-code-review:117-119` and `134-147`.
- **Differences:**
  - The tooling's names to avoid are listed in full in the Describe session's, its reviewer's and the beam agent's texts.
    The darn writer's and the code rubric's lists leave out the scoper and the perch.
    `landing-template-conflict:46` and `loom-fragment-arbiter-fix:10` give three examples.
    `loom-fragment-tooling-names` holds the same rule for repository files, and thirteen stencils include it.
  - The title's cap stands in `landing-template-describe:51` and `role-beams:43` only.
  - The rule on before and after figures is missing from both beam texts.
- **Readers:** the Describe session, the beam description agent, the darn writer, a beam's orch, and the two reviewers.
- **One text:** `loom-final-summary-spec.md` owns the format already, and takes the content rules too:
  the reader, the title's cap, the names to avoid, the figures rule and the merge-danger call.
  A verb `lym loom description-rules` prints it for the orch, and the stencils read it by path.
  A beam's two rules, the end result only and every member listed, become a section of the same spec.
  The conflict and arbiter texts include `loom-fragment-tooling-names`.

#### 6. How a design and a plan are written

- **Copies:** `loom-plan-spec.md`, the blocks `loom-block-plan-cards` and `loom-block-plan-format`,
  and `loom-rubric-plan-review`.
- **Differences:** three layers hold one set of rules.
  - The rename mechanic stands in full in `loom-plan-spec:248-258` and `loom-block-plan-cards:99-109`.
  - "What a card is" stands in `loom-plan-spec:25-34` and `loom-block-plan-format:9-19`.
    The block adds the search for reworded messages, and the spec adds when a stencil card carries a test.
    Neither holds both.
  - The plan block and the rubric repeat each other on four rules:
    claims about code (`59-64` and `58-63`), deleted test files (`66-70` and `64-70`),
    size goals (`72-73` and `77-81`) and refusals (`49-54` and `178-184`).
- **Readers:** the plan writer, the part writers and the plan reviewer.
  The implementers read the rename mechanic from the plan.
- **One text:** the blocks stay the prompt's text, since the writer needs them without a read.
  - `loom-plan-spec.md` keeps the grammar and the checks, and points at the block for what a card is.
  - The rename mechanic becomes `loom-fragment-rename-mechanic`, which the block includes and the spec names.
  - The four shared rules become `loom-fragment-card-claims`, which the block and the rubric include.

  That puts a fragment inside a block, so it needs includes two levels deep.

The Discussion pair is a smaller case of the same.
`loom-discussion-spec:139-152` holds what a bug entry's record states.
`loom-template-discussion:106-111` and `loom-rubric-discussion-review:53-57` retell it.
Both already point at the spec, so each retelling can go.

### Rules for a session that changes code

#### 7. External tools and processes

- **Copies:** the same three sentences stand in five stencils:
  - `burler-template-fixer:41-43` and `landing-template-fixer:52-54`;
  - `webster-body-implementer:115-117` and `webster-prefix-verify-fix-fork:24-26`;
  - `weaver-template-batch:145-147`.

  Parts of them stand in `gatefix-frame-cold:39-40`, `darn-fragment-make-change:21-25`,
  `darn-fragment-make-change-gated:35-49`, `loom-fragment-arbiter-fix:17` and `landing-template-conflict:48`.
- **Differences:** the cold frame leaves out the call, and the check that the test ran.
  The gated darn text replaces the call, since that writer runs no gate, and adds the case of a hub with no tiers.
  The conflict and arbiter texts hold only the ban on detached processes.
- **Readers:** every session that edits code.
- **One text:** `loom-fragment-external-tools`, with the three sentences.
  The five stencils, the cold frame and the ungated darn text include it; the gated darn text keeps its own.
  The ban on detached processes moves to the edit directive, which every spawned role's opening stencil renders.
  A fork inherits that directive from its parent session.

#### 8. Fixing a failed gate

- **Copies:** the five `gatefix-body-*` stencils, `webster-body-verify-fix` and `weaver-body-verify-fix`.
- **Differences:**
  - All seven say never to weaken a test, the Discussion body included, whose files hold no test.
  - All five `gatefix` bodies say which failures to leave, those whose fix would change a decision.
    They end on different lists of what does not settle the fix: the record, the plan or the card.
    The two verify bodies leave the rule out.
  - The four texts that commit share the rule for the subject.
    Three share the rule on failures the report does not list.
    Weaver's body lacks it, as its prompt names no check to run before it ends.
  - Webster's fixer is told to follow a parent's decision notice, and Weaver's is not.
- **Readers:** the cold gate fixer, Webster's fixer fork, Weaver's verify fixer.
- **One text:** two fragments.
  `gatefix-fragment-fix-rules` holds what every code fixer does: tests, scope, what to leave and the working directory.
  `gatefix-fragment-commit-rules` holds the rules for those that commit.
  Each body keeps its failure's description, its check command and its exceptions.
  The Discussion and plan bodies keep only the line on what to leave.

#### 9. Implementing a plan's card

- **Copies:** `webster-body-implementer` and `weaver-template-batch`.
- **Differences:** the two agree on reading a card's spans, captured values, planned names, the `(fix)` commit,
  `lym gate card-verify`, and the report's `renames` and `signature_changes`.
  Weaver's copy is shorter and differs in three rules, rows 4 to 6 of the table above.
  Webster alone names the three deviations its scope guard accepts.
- **Readers:** a Webster fork, Webster's recovery strand, a Weaver batch session.
- **One text:** two fragments that both stencils include.
  `implementer-fragment-card` holds the steps from reading a card to its commit.
  `implementer-fragment-report-fields` holds the report fields both share.
  What each implementer adds stays in its own stencil: the batch gate's bound, the journal, the prior digest.
  `implementer-spec.md` already says what both deliver, and can name the fragments.

#### 10. Making a change in one session

- **Copies:** `darn-fragment-make-change` and `darn-fragment-make-change-gated`.
- **Differences:** 35 lines of twelve words or more are the same, the largest repeat found.
  Most sit in the measurement rules and in the items on docs, PATTERN entries and commits.
  The test item differs by design.
  The figure rule of `darn-fragment-make-change:61` is missing from the gated text.
- **Readers:** the darn writer, which gets one or the other by whether its row has a gate key.
- **One text:** `darn-fragment-measurements` and `darn-fragment-docs-and-commits`, with two short test items beside them.
  `makeChangeList` in `internal/darnengine` can join them in order, so it needs no include inside a fragment.

#### 11. What a gate call's answer means

- **Copies:**
  - exit code 75 and `done: false`: `darn-fragment-make-change:16`, `weaver-template-batch:140`,
    `webster-body-implementer:145-146`;
  - a tree that changed during the run: those three stencils and `beam-fragment-board-tidy-upkeep:8`;
  - a project that skipped its own tests: `darn-fragment-make-change:18-20`, `webster-body-implementer:150-152`.

  The system prompt carries the gate rule of `internal/shellguard/rows.go`, which already says to run the call again.
- **Differences:** only Webster says that such an exit costs no fix attempt.
  Weaver's text says nothing of skipped tests, so a C# card's tests can go unrun there with no word on what to do.
- **Readers:** every session that runs a gate.
- **One text:** the gate rule in `internal/shellguard`, for all three facts.
  The stencils drop theirs, and Webster keeps its line on fix attempts.

#### 12. Checking work with lens forks

- **Copies:** `twill-directive`, `twill-judge-critical`, `burler-fix-self-check`, `burler-step-fix`,
  `burler-cluster-fan` and `burler-assist-cluster-fan`.
  The pair `twill-writer-fork` and `twill-writer-fork-gated` is a second case.
- **Differences:**
  - Four of the texts give the same steps for spawning, waiting, writing nothing meanwhile and saving each report.
  - `burler-step-fix:32-47` and `twill-judge-critical:8-21` both hold the three dispositions and the grounds for a dispute.
    Only Burler's defers a finding that leaves the write surface.
    Only Twill's says that a kept waiver is a dispute.
  - A Burler fork may try git in a throwaway repository, under the rules of `burler-fix-self-check:49-73`.
    A Twill fork runs no git; that difference is by design.
  - The writer-fork pair shares 17 lines of twelve words or more.
    It differs only in whether the writer runs the validator.
- **Readers:** the Discussion and plan writers, the review fixer, the fanned reviewers.
- **One text:** `fan-fragment-run` for spawning, waiting and saving, and `fan-fragment-dispositions` for the judgment.
  One `twill-writer-fork`, with a marker for the validator's steps, replaces the pair.
  The word for a fork is a marker too, since the assistant's fan runs fresh subagents.

#### 13. Waiting for another session's answer

- **Copies:** `seat-directive-assistant-chair:17-18`, `burler-parent-consolidation:11-12`,
  `bouncer-fragment-parent-review:9-10`, `landing-template-describe-review:24-26`, and the engine block `fork-wait`.
- **Differences:** the sentence on running the call again is the same in the first four.
  The Bouncer's says "a shell command timeout above its cap" where the others use the engine block `foreground-timeout`.
  `fork-wait` gives up after five answers, by design.
- **Readers:** the Describe session and its reviewer, the Burler reviewer, the Bouncer judge.
- **One text:** an engine block `await-ready` with the timeout and the loop; each stencil names its command before it.

### Calls on a run

#### 14. Settling a review escalation

- **Copies:** `role-run-calls:43-103`, `loom-template-arbiter:189-220`, `bouncer-template-escalation:42-68`,
  `bouncer-fragment-decision` and the three `bouncer-fragment-decide-*` stencils.
- **Differences:**
  - The brief defines each cause at `bouncer-template-escalation:13-23`.
    The arbiter's text and the orch's each define `stalemate` again.
  - The brief has its reader settle nothing without a recorded operator decision.
    The role has the orch settle every run-level call, and `bouncer-fragment-decision:9`, inside the same brief, agrees.
  - `loom-template-arbiter:91-95` lists which parts of the brief do not bind the arbiter.
    That paragraph exists because the brief is written for another reader.
- **Readers:** the orch and its fork, the arbiter.
- **One text:** `contracts/specs/run-calls-spec.md`, printed by a verb `lym loom call-rules`.
  It defines each cause once, with a section for the arbiter and one for the run's parent on what each may do about it.
  The brief keeps the round's facts and names the verb.
  `autonomy-full-module` decides who settles what, so this waits for its landing.

#### 15. A closed scope, and recording a call

- **Copies:**
  - the caller's side: `role-run-calls:25-41` and `140-151`, `parent-directive-run-parent:6-17`,
    `loom-template-arbiter:85-89`, `orch-role:281-290`;
  - the writer's side: `darn-template-write:92-99`, `sampler-template-agent:41-43`, `parent-directive-parent:27-29`.
- **Differences:** the texts agree on when the scope closes and on the two titles still accepted.
  `parent-directive-run-parent` alone tells of folding added entries with `lym loom decision replace`,
  and of recording them again before a send-back.
  The orch's own file, whose reader makes these calls most, does not.
- **Readers:** the orch, a run's agent that is itself a parent, the arbiter, the writers.
- **One text:** a section of the run-calls spec of job 14.
  `parent-directive-run-parent` shrinks to a line naming the verb.

#### 16. Answering a request to review

- **Copies:** `role-record-review`, `role-code-review`, `role-drift-judge`.
- **Differences:** the steps are the same: hand it to a fork, one answer verb, the findings file, the deadline.
  The keys and the things to read differ, and the Discussion request alone lets the fork record a decision.
- **Readers:** the orch, at one kind of mail each.
- **One text:** one file, `role-review-request.md`, with the shared steps and a short table of the three mails.
  Only the orch reads it, so it stays in `contracts/orchrole` and needs no verb.

#### 17. Reporting a bug in lym

- **Copies:** `role-findings:5-23`, `orch-role:215-217`, `friction-template-reflection:64-75`,
  `autonomy-kind-run-notice:22-25`.
- **Differences:** row 9 of the table above.
  In a hub that works on LoomYard, the orch's main file sends a bug to GitHub that its findings file puts on the board.
- **Readers:** the orch, the reflection agent.
- **One text:** the orch's main file points at `role-findings.md` and states no rule of its own.
  All four say what to do when `lym selfreport create` refuses inside a tent.
  The refusal names that way forward itself, so the restatements can go.

#### 18. Intake and vetting

- **Copies:** `role-intake`, `SKILL:251-298`, `beam-template-intake`, `autonomy-kind-intake`.
- **Differences:** the vetting rule stands in all four.
  Only the skill says that lym's own pointer comments count in the number the operator gives,
  while `list --full` leaves them out.
  The orch, which asks the operator for that number, is told only never to count them itself.
- **Readers:** the orch, the intake agent, any session with the board skill.
- **One text:** `contracts/specs/board-intake-spec.md`, printed by a verb `lym board intake rules`.
  It has a section for every reader, one for the orch and one for the agent.
  The skill keeps the verbs' payloads.

### Smaller repeats

#### 19. An operator's word and the board

`orch-role:298-303` and `board-policy:42-49` both say what counts as the operator's go-ahead.
`orch-role:281-290` and `board-policy:36` both say that a decision made in chat is written down in the same turn.
The role's sentence leaves out merging and removing notes, which the policy's covers.
`skills-only-load-sources` splits the board policy into topic files.
It can take this rule as one of them, which the role then points at.

#### 20. What a design agent may write

`loom-template-discussion:163-190` and `raddle-template-agent:166-182` hold one list of what is read-only.
The Discussion text speaks of "your two files" and "those two files" after naming three.
One `design-fragment-write-limits`, with the output files as a marker, serves both.

Three stencils include the engine block `subagent-lookups` and then explain how to brief the explore subagents:
`loom-template-discussion:76-79`, `loom-template-plan:80-81` and `raddle-template-agent:48-49`.
That explanation belongs in the block.

#### 21. A raddle split's bounds

`raddle-template-agent:65-94` and `raddle-proposal-spec.md` both state the recipe, the profile,
the boundary exception and the cost line's form.
They agree today.
The stencil should keep how to weigh a split, and leave each field's rule to the spec it already calls authoritative.

#### 22. Where a build may not run

`orch-role:363` repeats the edit directive's ban on building under `.scratch`, `.lym` and `_lym`.
It lacks the exception for a throwaway repository, and the orch does not render the directive.
Since every agent needs the rule, it fits heddle's `agents-file` target, and both copies go.

## Alike, and better left apart

- **The PATTERN and friction directives.**
  Each family has one file per role, sharing a frame around lines for that role.
  The friction family could be one stencil with the role's words as markers, for a small gain, and its copies agree.
  The PATTERN family differs in what its reader does with a breach, which is why there are several.
- **The four Burler reviewer openings.**
  They differ in who else reviews and share a handful of lines.
  A fragment for those lines is worth making when the files are next changed, not on its own.
- **`loom-rubric-code-review-brief`.**
  It is a summary of the rubric; a guard could check its headings against the rubric's.
- **The driver's two notify fragments.**
  Go picks one of them, and they differ in when they speak.
- **The glossary.**
  `glossary-core.md` repeats lines of `glossary.md` by design.
  A test that each core term's line stands in the full glossary would hold it.
- **A sentence of identity or place**, such as "You start cold", is no rule.

## A PATTERN entry

`PATTERN-stencil-ownership` already holds a rule for jobs several roles share, held by review alone.
It is a clause at the end of an entry about reading stencils, and it names only the printed spec.
An entry of its own can name both homes and carry the scan:

```markdown
- `PATTERN-one-job-text` — Writing an instruction to agents: each job's rules stand in one shipped text, a fragment where only stencils need it, else a `specverb`-printed spec, never a skill body; every other text includes or names it. (test) — [background](pattern/PATTERN-one-job-text.md)
```

Its background takes over the section "Shared job texts", and the last clause of `PATTERN-stencil-ownership` goes.
`placement-rules.md` gains the fragment as a carrier beside the spec;
its third section already says that a rule stands in one place.

The background states three things:

- A rubric includes the rule its writer follows, and adds only the class and severity of a breach.
- A text may say what its own reader does about a rule, never the rule again.
- A pointer names the fragment, the verb or the spec, so a search for a renamed one finds it.

## The scan

Both checks are `tier0` guards in `contracts/stencils`.
`TestStencils_NoEditRuleRestatement` there is the model for the second.
They read the registered stencils, the specs, the orch role with its files, the board policy and the shipped skills,
each with its leading comment removed.

### A repeated line

The check fails when a line of twelve words or more stands word for word in two texts, list markers and case aside.
It leaves out Codex's engine blocks.

| Shortest line counted | Repeated lines | Copies | Sets of files |
|---|---|---|---|
| 8 words | 224 | 518 | 85 |
| 10 words | 194 | 448 | 74 |
| 12 words | 159 | 368 | 64 |
| 15 words | 117 | 275 | 51 |

Twelve is a choice, not a measured optimum:
it keeps most of the repeats and spares short sentences two texts may share by chance.
The check starts with a list of today's 64 sets, each with its count of lines.
The list may only shrink, as the file-length ratchet's does.
The darn pair of job 10 and the writer-fork pair of job 12 alone take 52 of the 159 lines off it.

### A job's telling phrase

A table in the test names each job, the text that owns it, and one or two phrases that only its rule uses.
A phrase found in any other text fails, and the failure names the owner.
The task that merges a job adds its row.
Phrases tried on this tree, with the number of texts each stands in:

| Job | Phrase | Texts |
|---|---|---|
| 7 | `background or detached process` | 10 |
| 8 | `never delete, skip or weaken` | 7 |
| 1 | `creel.sandbox_hubs` | 6 |
| 2 | `only the operator decides what becomes a task` | 6 |
| 4 | `guards something critical` | 6 |
| 3 | `whole run of the tmux tier` | 5 |
| 13 | ``while it answers `ready: false` `` | 5 |

### What the scan cannot see

- A rule retold in new words that avoid the phrase passes both checks.
  The Code-Review rubric therefore needs one line:
  a text that states a rule another shipped text owns is a finding that names the owner.
- Instruction text in a Go string is not read.
- A hub's own edited copy of a stencil is not read; the scan holds only what lym ships.

## The tasks

Tasks 1 to 5 change `contracts/stencils`, so they run in series, in this order.

1. **Settle the plain disagreements and add the guards.**
   Fix rows 1, 2, 3, 7 and 11 of the first table in place.
   Add the PATTERN entry and the repeated-line check with its shrinking list.
   Add the phrase table, with the edit rule as its first row.
   It comes first, so that no new copy lands while the others run.
2. **Let every stencil include a fragment.**
   `ReadRubric`, the Bouncer and `internal/shedarbiter` read through `stencilstore.ReadForEngine`,
   each given the engine of the seat it renders for.
   A fragment may include one more level.
3. **The rules writers and reviewers share:** jobs 1 to 6, 20 and 21, with row 10.
   It waits on task 2.
4. **The rules for changing code:** jobs 7 to 13, with rows 4 to 6.
   It waits on task 2 for the arbiter's and the Bouncer's copies.
5. **Calls on a run:** jobs 14 to 17 and the orch's side of job 3, with rows 8 and 9.
   It waits on `autonomy-full-module`, which rewrites the same rules.
6. **The board texts:** jobs 18, 19 and 22.
   They fit in `skills-only-load-sources`, which is already filed and waits on this study.

## Decisions asked for

1. **May the tmux-tier rule stand in two places** (job 3), one for the stencils and one for the orch?
   Recommended: yes, since the alternative costs every reviewer a call for one sentence.
2. **Does Weaver report `OK` over a batch gate failure its cards did not cause,** as Webster does (row 6)?
   Recommended: yes, with each such failure listed, since the plan-level verify runs after the last batch either way.
3. **Where does the orch file a lym bug in LoomYard's own hub** (row 9)?
   Recommended: on the board, as its findings file says.
4. **Does the 72-character title cap hold for every change description** (row 10)?
   Recommended: yes, stated in the spec and checked by `lym loom validate-description`.
5. **Does the scan start with a list of today's repeats,** or wait until the jobs are merged?
   Recommended: start with the list, so no new copy lands meanwhile.
