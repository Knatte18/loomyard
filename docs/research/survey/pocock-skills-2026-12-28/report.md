# What is new in Matt Pocock's skills repository since 2026-11-19

```yaml
date: 2026-12-28
commit: cf7c60032
by: pocock-skills-resurvey, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; candidates 1 and 2, two rules for the scribe plugin, are left:
  a fake behaves only as the real thing is known to behave,
  and a handoff says when it was written and has its reader check the branches and issues it names.
  Candidate 3 is built (`pattern-entry-earns-place`).
```

The range holds much repair and little that is new.
Three small candidates are worth a decision: two rule changes for the scribe plugin and one review line for LoomYard.
None of the four "Adapt" candidates of the last survey, of 2026-11-19, is built;
one of them, the test for what deserves a recorded decision, has grown stronger and is among the three.
None of the ideas flagged unproven then has graduated.

## Method

One pass by one writer over the local clone, with no trial, bench or test of a skill:

- `main` from `5863806` to `a4351dd`, 72 commits: the log, the changeset files the range added,
  and the diff of the skills, the `docs/` pages and the repository's own instructions;
- every file of `.out-of-scope/`, and `SCOPE.md`;
- the unmerged branches with commits after 2026-11-19, and `origin/constrain-skill`.
  The large ones, `animatic-skill` and `wizard-harness`, were read by their logs and file lists only.

The lenses are those of the last survey.
**Structure over steering:** a candidate scores by whether it can become a verb, a gate, a guard or a review line.
**Has it held:** the git log gives each idea's age, and one younger than about two weeks,
so from after 2026-12-14, is flagged **unproven**, as is one that is still unmerged.
LoomYard was read at `cf7c60032`, and scribe at version 1.1.0.

## What changed

Most commits fix a failure a user reported, as `SCOPE.md` demands: an idea without an observed failure is closed.

- **New:** `perfect-docs` (2026-11-30, in progress), the target state for a library's docs site.
- **Renamed:** `chief-of-staff` is `ea` since 2026-12-15,
  after it was cut down to delegating and remembering on 2026-11-24.
- **Removed:** `setup-pre-commit` (2026-12-14), whose last step committed every changed file, unrelated work included.
- **Changed in substance:** `tdd`, `code-review`, `implement`, `implement-spec`,
  `grilling`, `wayfinder`, `domain-modeling` and `handoff`.
- **Fixes only:** `prototype`, `retro`, `wizard`, `teach`, `to-tickets`, `ask-matt`, `improve-codebase-architecture`,
  `setup-matt-pocock-skills`, `setup-ts-deep-modules` and `software-factory`.
- **Unchanged:** `pr`, `diagnosing-bugs`, `triage` and `writing-for-agents`, among others.

### Choices he has reversed

- `code-review` capped each sub-agent's report at 400 words from 2026-05-10.
  The cap silently dropped findings on large diffs, and went on 2026-12-14.
- `grilling` told the agent to keep asking while its sub-agents explored, from 2026-07-16.
  The early questions changed under the user, and the rule went on 2026-12-04.
- `implement` reviewed before it committed, so the review saw no diff. It commits first since 2026-11-30.
- `implement` called `tdd` "where possible, at pre-agreed seams", an agreement nothing made.
  Since 2026-12-27 it calls `tdd` before it changes behaviour.
- A decision record (ADR) had an optional status field, which went stale.
  Since 2026-11-30 a reversed decision gets a new record that names the dropped way, and the old record is deleted.
- Three choices did not last a week: committing an ADR with its code (added and reverted on 2026-12-10),
  a changed ending for `grilling` (added and reverted on 2026-12-27),
  and editing through a symlinked `CLAUDE.md` (2026-12-13 to 2026-12-16).

### What he turned down

`.out-of-scope/` gained three files in the range: when docs land relative to code,
impact or confidence tags on interview questions, and a fixed step before an interview's first round.
The reason is the same each time: a rule that suits one user's flow costs every other session.
One older entry bears on LoomYard:
he refuses guards against sub-agents that spawn sub-agents, since a limit belongs in the harness and not in a skill's prose.
That is the structure lens in his own words, and LoomYard is on the harness side of it.

## Candidates

| Change | What it does | Where it would land | Expected gain | Rough cost | Verdict |
| --- | --- | --- | --- | --- | --- |
| Mock drift (`tdd`, 2026-12-11) | Names a third bad test: a fake that answers as the real dependency never would. Its behaviour must come from a recording, the dependency's docs or types, or a contract test. | **scribe**, `testing`, under "Fakes". LoomYard has a stricter rule in `pattern/PATTERN-test-stand-ins.md`. | Other repositories that load scribe get the core of that rule. Today scribe asks for "a small working fake" and never says where its behaviour comes from. | One bullet. | **Adopt**, in scribe |
| Dated handoff (`handoff`, 2026-12-05) | The document opens with the date and time, and tells the next agent to check branches, pull requests and issues before acting on them. | **scribe**, `handoff`. LoomYard's own handoff, `contracts/stencils/orch/orch-template-note.md`, already leaves out all state `lym` can read. | A session that picks up an old handoff does not act on a merged branch or a closed issue. scribe asks for "work in flight, open pull requests" and gives no date. | One bullet. | **Adopt**, in scribe |
| A bar for recorded decisions (`domain-modeling`, bar since 2026-05-31, deletion rule since 2026-11-30) | Record a decision only when it is hard to reverse, surprising and a real trade-off; delete a record that fails the bar. | The Discussion-Review and Code-Review rubrics, for each entry a change adds to `PATTERN.md`. | See candidate 3 below. | One shared text and two rubric lines. | **Adapt** |
| Only cite what was opened (`teach`, 2026-12-14) | A lesson cites only URLs opened in the session, so dead pages and invented anchors stop. | `contracts/stencils/darn/darn-fragment-report.md`, for reports that cite the web. Links between our own docs are held by `internal/lymcwd/docslink_test.go`. | Small: no such fault is on record here. | One line. | Adapt, low priority |
| Decision store and `decision-review` (`origin/decisions-trial`, last commit 2026-12-27) | Every agent decision becomes an issue with its rejected alternatives, door and blast radius. The user catches up on all of them as one illustrated page and answers once: flagged ones are reverted or questioned, the rest count as reviewed. | `lym report digest`, which already lists the calls agents took, and why, over a span. New would be a mark for how far the operator has read, and the single reply. | One sitting settles what was decided while the operator was away. | Medium: a read mark, and a reply that maps to entries. | Skip for now: **unproven**, unmerged. Look again if it lands on `main` |
| Automated docs checks (`perfect-docs`, 2026-11-30) | Checks for compiled examples, one entry per export, links, and redirects for moved URLs; one home per fact. | Links are held by `internal/lymcwd/docslink_test.go`, and one home per instruction by `pattern/PATTERN-one-job-text.md`. | Little: LoomYard publishes no library reference. | n/a | Skip. In progress and unrevised since its first day: **unproven** |
| Reports without a word cap (`code-review`, 2026-12-14) | See the reversals above. | Already so: no stencil under `contracts/stencils/` caps a review by words or findings, and `contracts/stencils/fan/fan-fragment-run.md` saves each lens report word for word. | None. It is a warning against ever adding a cap. | n/a | Skip |
| Big diffs in slices (`origin/code-review-slices`, 2026-12-03) | Splits a large diff between several reviewers per axis. | Already so in part: `contracts/stencils/burler/burler-diff-pieces.md` cuts the diff into pieces small enough to read whole. | None now. | n/a | Skip: **unproven**, unmerged |
| Trust the green (`origin/diagnosing-bugs-trust-the-green`, 2026-11-25) | Show each command's exit status beside the verdict, so a failed command does not pass for a clean one. | Already so: `lym gate test` reports when no test ran, and scribe forbids piping a check into `grep`, `head` or `tail`. | None. | n/a | Skip: **unproven**, unmerged |
| Findings go to a discussion (`wayfinder`, 2026-12-17) | A research ticket always blocks one where its findings are discussed, so a finding never passes for the user's decision. | Already so: `contracts/stencils/darn/darn-fragment-report.md` files the findings that need a decision as a note for the operator. | None. | n/a | Skip: **unproven**, but built here on our own grounds |
| Every fact looked up (`grilling`, 2026-12-09) | An interview is not done while a fact is parked as "not verified". | Already so: Step 2 of `contracts/stencils/loom/loom-template-discussion.md` settles each such fact and never defers it. | None. | n/a | Skip |
| Qualify a generic noun (`domain-modeling`, 2026-12-23) | "Message Action", not "Action", when the bare word would mean two things. | **scribe**, `code-quality`, under "Names", which asks that a reader can tell from the name alone. | Little beyond that rule. | One bullet. | Skip: **unproven** |
| Built-in skills off (`docs/`, 2026-12-07) | Recommends `disableBundledSkills`, so that a name points at one skill. | Already so: `internal/heddleengine/shipped.json`. | None. | n/a | Skip |

The other changes repair his own trackers, scripts and wording, and have no counterpart in LoomYard.
The other unmerged branches package the skills for more tools,
build a wizard pane or narrated videos, or make small repairs;
`remove-loop-me` would delete one more skill.

## The four "Adapt" candidates of the last survey

| Candidate | Built? | What he has done since | Verdict now |
| --- | --- | --- | --- |
| Expand, migrate, contract for wide changes | No: nothing under `contracts/`, `pattern/` or `plugins/` names it. | Nothing; the text stands since 2026-07-07. | **Skip.** scribe's `code-quality` asks for the opposite inside one repository: change the call sites in the same change and keep no old version beside the new. Records that another build reads are covered by `pattern/PATTERN-tolerant-records.md`. |
| The three-part test for a recorded decision | No: neither review rubric asks whether a new `PATTERN.md` entry is worth having. A size line in `internal/pattern/headroom.go` slows the growth, and judges no entry. | Strengthened: a record that fails the bar is now deleted. | **Adapt**, up from the middle of the list: candidate 3. |
| Memory of rejected requests | No: `lym board` compares no new entry with a dropped one, `lym board remove` takes a reason only as an option, and no entry stays behind. | Kept in steady use: three new files in the range, each listing the requests it answers. | Adapt, still low priority. No case is on record here of a dropped idea that came back and cost time. |
| State the positive, not the ban | No: no lint looks for it, and 512 lines of the stencils hold the word "never". | Nothing; the text stands since 2026-08-19. | **Skip.** The gain is still unmeasured, a lint would flag hundreds of deliberate guardrails, and `lym retro` already asks which instruction had no effect. |

## The candidates flagged unproven

- **`constrain`** has not held so far.
  Its branch stands where it stood, with no commit since 2026-11-18 and no merge in nearly six weeks.
  The verdict stays skip.
- **`software-factory`** has stood still.
  Its only change on `main` in the range quotes its description so that installers can read it, and it is still in progress.
  The verdict stays skip.
- **`ea`**, formerly `chief-of-staff`, was rewritten rather than confirmed.
  Its schedules, its tactical and strategic framing and its habit of improving the environment first are gone,
  and changes to its own setup are now offers to the user.
  The dated wiki, which it has had since 2026-10-19, is the part that held.
  LoomYard has that in its dated reports, so the verdict stays skip.

## The best candidates

Each is written so that it can become a board note.

### 1. scribe: a fake behaves only as the real thing is known to

In scribe's `testing` skill, the section "Fakes" gains one rule:
what a fake returns, raises or writes comes from a source other than the test's author,
such as a recorded answer, the dependency's docs or types, or a contract test against the real thing.
The rule applies where the real dependency cannot run on the test machine,
so it does not weaken the rule beside it that a runnable tool is never replaced by recorded output.
Without it, a test passes against behaviour that does not exist.
The source is `tdd`'s mock drift, 17 days old and unchanged since;
LoomYard reached the same rule on its own on 2026-11-26, which is the better evidence that it holds.
The work belongs to the scribe repository.

### 2. scribe: a handoff says when it was written

In scribe's `handoff` skill, the section "Content" gains one rule:
the document states the date and time it was written,
and tells the next agent to check each branch, pull request and issue it names before acting on it.
The skill asks for work in flight and open pull requests, which are the facts that change first,
and today nothing in the document tells the reader how old they are.
The source is `handoff`, changed on 2026-12-05 after two users' reports and unchanged since.
The work belongs to the scribe repository.

### 3. LoomYard: a new PATTERN entry must earn its place

`PATTERN.md` held 34 entries and 9,524 bytes on 2026-11-19, and holds 53 entries and 13,962 bytes now,
counted from the file at `13cebe3d2` and at `cf7c60032`.
Every role that writes or judges code gets the overview in its prompt, so each entry is paid for in every such session.
The size line only makes writers shorten entries; nothing asks whether an entry should be there.

One shared text states the bar, and an entry a change adds must pass all three parts:

- breaking the rule would be costly to undo;
- a careful writer who had not read the entry could plausibly break it;
- there was a real alternative that the rule turns down.

An entry that fails is a finding whose fix moves the text to the package's doc or to the enforcing test's failure message.
Discussion-Review applies the bar to the entries a decision record declares,
and Code-Review to an entry a writer adds that no record declares.
An entry the operator asked for is exempt.
The cost is one text and two rubric lines, with a risk of over-flagging that a few runs would show.
The gain in tokens and in rule-following is unmeasured.
The source is `domain-modeling`'s bar, held since 2026-05-31, and its deletion rule of 2026-11-30.
