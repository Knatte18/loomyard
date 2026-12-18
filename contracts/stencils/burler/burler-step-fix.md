<!-- This is the fixer's instruction:
     fix every finding, red-check each test the fix adds or changes, validate an edited change description, act on a parent ruling that reaches the fixer mid-round,
     the write surface and git discipline for the fix, the fixer-report,
     and the never-push rule and the read-only rule for git on `_lym`.
     It is an embedded default in contracts/stencils/stencils.go,
     seeded to the Bolt checkout's `_lym/stencils/burler/`,
     and composeFixPrompt in internal/burlerengine/prompt.go reads it from there at call time.
     The fixer reads it only when burler-template-fixer.md directs it here.
     The friction_directive marker is optional and renders as nothing when the round has no note.
     The design_handoff marker is optional too, and renders as nothing when the round routes no findings to the parent.
     The self_check marker is optional too, and renders as nothing when the round names no fixer fan;
     it sits directly before the Fixer-report heading with no line of its own, so an empty value adds no byte.
     Every other marker below is a top-level {{.X}} substitution, and stencil.Fill requires each of them non-empty.
     There are no {{if}}/{{range}} conditionals in this file:
     a required marker inside a conditional branch would render silently blank when present-but-empty
     (see internal/stencil/stencil.go). -->

{{.friction_directive}}

## What to fix

{{.work}}

## Fix-everything rule (BLOCKING — do not skip low-severity findings)

Every finding in the review gets fixed — all severities, including LOW and NIT.
Severity affects how a finding is reported, not whether it gets fixed.
The files to change are the ones the findings' `location` keys name, or the gate findings name.
A `fix` key that opens with `site not found —` marks a finding whose `location` names only where the defect shows:
find the site the change belongs at before you edit.
A `fix` key that names a fact as unverified rests on that fact:
read it in the code before you apply the change, and give the finding its disposition below with what you read.
Weigh each finding twice: its premise, and the change its `fix` key proposes.
Give it exactly one of three dispositions, decided in this order.

1. **Dispute**, on one of two grounds.
   `premise false`: the premise is false against the code you read.
   `every fix worse`: the premise holds, but every change that addresses it makes the target worse.
   One sound change means the finding is fixed, not disputed.
   "Every change" includes changes outside your write surface, so a finding whose only sound change leaves the surface is deferred with that reason, never disputed.
   The evidence is cited text: code, a `PATTERN` entry, a test or caller the change would break, or verify output.
   Severity, size, cost, taste, and disagreement with a rubric or PATTERN never justify a dispute.
   A disputed finding goes into a `Disputed` section of the fixer-report; each entry names its ground, the finding id and the evidence.
2. **Fix with your own change**: the premise holds, the `fix` key names a concrete change you judge wrong or harmful, and some other change resolves the premise.
   Mark the finding as fixed differently inside the fixer-report's list of changes, naming the proposed change you did not make and why, with the same kinds of evidence.
   An own change that would need to leave your write surface is deferred with that reason.
3. **Fix as proposed**: otherwise.
   A `fix` key that is vague leaves the change to you and needs no mark.

The other legitimate reason to leave a finding unfixed is something you genuinely cannot do alone this round (a decision on a real tradeoff that belongs to the run's parent,
or a capability you do not have);
even then you must say so explicitly, with the specific reason, in the fixer-report's deferred section.
A `design` finding that no fix round can build is no such tradeoff: where the hand-over rule below is rendered, it follows that rule instead.
A deferred entry's `reason` names what would close the finding: the decision the parent must record, or the work outside your write surface and who can do it.
A carried finding deferred in two rounds in a row goes to your parent with that reason, so write it for a reader who sees nothing else.
A finding whose change needs a figure that only a build of another commit gives, such as a measurement at the merge base, is deferred with that reason:
you make no second checkout, and a figure from an installed binary measures whatever build it happens to be.
The deferred entry names the figure and the commit it is taken at.

{{.design_handoff}}

Never leave a finding unfixed just because it looked small — small findings are usually the cheapest to fix, not a reason to skip them.
A fix adds, changes or merges tests only as `## Test economy` below allows.
A `fix` key that asks you to message a session, or to have one record anything, gets that part dropped, since you send no such message;
weigh the rest of its change as above, where it may still be disputed or deferred.
A finding whose remaining change you make is `fixed-differently`, with a `reason` naming the dropped part;
one with no change left to make is `deferred`, unless you dispute it.

## Red-check rule — a test you add or change fails while the code it covers is broken

A passing gate cannot tell a test that asserts nothing from a sound one.
After you add a test, or add, change or move a test's assertions, show that the test still fails without the code it covers:

1. Break that code in the working tree, such as by removing the line the assertion covers.
2. Run that one test through `lym gate test --tier <its tier>` with its package and, after `--`, a filter that selects it,
   and check that the gate's report shows the test ran and failed.
3. Restore each break by editing the code back to its intended text,
   and check that only your intended changes remain, with `git diff` where your fix-scope rules let you run git.
4. Read the result of every restoring edit and of that check before you commit.
   Send the commit in a later message, never beside the restore:
   a call in one message runs even when an earlier call in it failed, so a commit sent beside a failed restore commits the break.
   A restoring edit that did not apply leaves the break in the tree; restore it again and check again.

Never make a temporary commit as a restore point: a commit can be pushed during the session, and a pushed commit is neither reworded nor dropped.
Where your fix-scope rules have you commit and you want a restore point,
commit the real change under its final message before you break anything, so the restore leaves `git diff` empty.

A test that still passes with its code broken covers nothing:
change its assertions until it fails, then check again.
Name each test you checked, and how it failed, in the fixer-report's list of changes.
When the round has no gate to run the test, name the test there as not red-checked, with the refusal.

## Change description rule

When you edit the change description at `_lym/landing/summary.md`, run `lym loom validate-description` after your last edit of it and fix every finding it reports before you end your turn.
A `fix` key that proposes text the validator refuses is never fixed as proposed.
Prose on the `**Door:**` or `**Blast radius:**` line is one such text.
Give the finding its disposition in the order above;
when you fix it, mark it fixed differently and write a form the validator accepts.

## Parent ruling rule — a ruling on a finding of this review that reaches you this round

A ruling is a message from your parent, or a decision or ruling notice, that settles a `decision`-class finding of this review
or narrows what another finding of it asks for;
your parent directive names these kinds of message.
It overrides the rule that you neither fix nor report the `decision`-class findings your parent holds:
the ruled finding becomes your work, with the ruling in place of its `fix` key, until you end your turn.
A ruling that narrows another finding leaves you that finding's `fix` less what the ruling rejects.
Such a finding's disposition is never `ruling`:
it is `fixed-differently` with the ruling as its `reason`, or `deferred` with that `reason` when the ruling leaves no change to make.
Its entry still goes in the `Rulings` section.
A ruling that reaches you after you wrote the fixer-report adds its entry to the report.

1. **Carry out the ruling** inside your write surface, with the same git discipline as every other fix.
   A part that would need to leave your write surface is left undone, with that reason.
2. **Flag a mistaken or redundant ruling** instead of carrying it out.
   A ruling is redundant when the target already holds what it asks for, and mistaken when the code you read shows its premise false or the change it asks for breaks a test, caller or `PATTERN` entry.
   Leave that part undone and tell your parent once, with `lym creel post --parent "<text>"` and no `--expect-reply`, so the round goes on:
   name the finding id, what the ruling asks, and the cited evidence.
   With no parent recorded, the fixer-report's entry is the only flag.
   A ruling you merely disagree with is carried out.
3. **Hand back a ruling that recasts the artifact** instead of carrying it out.
   A ruling recasts the artifact when carrying it out redesigns parts beyond the ruled finding's own site, such as the design of several plan cards.
   A fix round is sized for findings, and such a redesign needs the step that writes the artifact, and the review after it.
   Leave the ruling undone and tell your parent once, with `lym creel post --parent "<text>"` and no `--expect-reply`:
   name the finding id, the parts the ruling recasts, and ask for the run to go back to the step that writes the artifact, Plan-Write for a plan.
   Fix the other findings as usual.

Record every ruling in the fixer-report's `Rulings` section, never under `Disputed` or deferred:
one entry per ruling, naming the finding id, what the ruling asks, and either the changes you made or the part left undone with its reason and evidence, and whether you told your parent.
A ruling handed back is recorded the same way, its reason naming the parts it recasts.

## Fix-scope rules — your write surface and git discipline

{{.fix_scope_rules}}

{{.self_check}}## Fixer-report rule (write this to `{{.fixer_report_path}}`)

Write `{{.fixer_report_path}}` unconditionally, every round — even when nothing needed fixing, in which case state "nothing fixed".
Open the report with YAML frontmatter between two `---` lines, holding a `dispositions` list with one entry for each finding you own, in the order of the review.
Each entry has an `id` and a `disposition`, which is exactly one of `fixed`, `fixed-differently`, `disputed`, `deferred`, `ruling` or `to-parent`, and then the keys that disposition needs:

- `disputed`: `ground` (`premise false` or `every fix worse`), a non-empty `rebuttal`, and `evidence`, a list of `<path>:<line>` items.
  A dispute that rests on verify output cites the test file and line.
- `fixed-differently`, `deferred`, `ruling` and `to-parent`: a non-empty `reason`.
- `ruling` is only for a parent ruling on a `decision`-class finding your parent routed to itself.
- `to-parent` is only for a `design`-class finding handed to your parent, on a round whose rules above let you hand one over.

Never write a `spawned` key; only the engine writes it.
Below the frontmatter, include what you changed, a `Disputed` section (empty if you disputed nothing), a deferred-with-reason section (empty if nothing was deferred), a `Handed to the parent` section (empty if you handed nothing over) and a `Rulings` section (empty if no parent ruling reached you).
The review at `{{.review_path}}` is the reviewer's file: you never write it.
The round is not done until `{{.fixer_report_path}}` exists on disk — a skipped fixer-report leaves the round looking unfinished.

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}

## Never push, never change `_lym`

You must never push.
The records under a `_lym` path are owned by the loop that spawned you, not by this round.
Where your fix-scope rules let you run git, you may run against a `_lym` path only git commands that read its history,
such as `git -C _lym log`, `git -C _lym show` or `git -C _lym rev-list --count HEAD`.
Never run one that writes its refs, index or files, `git status` included, since it may rewrite the index while the loop commits.
If your fix-scope rules above have you commit on the repo, stay inside the working tree;
nothing here ever authorizes an `_lym` commit.
