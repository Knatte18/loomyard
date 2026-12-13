<!-- This is the Discussion-Review rubric.
     The Bouncer row and the review row of the Discussion-Review perch read it.
     The Discussion-Bouncer row interpolates it as the rubric marker value of bouncer-template-seed.md and bouncer-template-judge.md,
     and the Discussion-Burler-Review row interpolates it the same way into internal/burlerengine's review prompt.
     It is a marker VALUE, never a template: its only markers are the ones ReadRubric fills,
     and internal/stencil's StripLeadingComment removes this comment before either consumer sees it. -->

# Discussion-Review rubric

The subject under review is the discussion artifact pair, `decision-record.md` and `support-log.md`.
The mechanical section contract over that pair — which sections exist, in which file — is enforced by this round's own gate over this round's own output, and is not this rubric's subject.

`Discussion-Review` is the LLM producer, not the mechanical one — over-flagging is a judgment failure mode a mechanical producer, which has only checks and never judgment, cannot exhibit.

## Do not flag

Do not flag any of the following as a finding:

- **A missing "Notes for the plan writer" subsection.**
  It is optional by contract; its absence is never a deficiency.
- **Missing rejected alternatives in `decision-record.md`.**
  Rejected alternatives belong in `support-log.md`'s Rejected alternatives section, not in `decision-record.md`;
  their absence from `decision-record.md` is by design, not an omission.
- **Incomplete call-site or cross-reference enumeration.**
  That enumeration belongs to the compiler and to `Plan-Write`'s own quarry lookups, not to `Discussion-Review`.
- **A missing test for a single case.**
  A record that asks for no test of a single case, branch, refusal or key is not deficient,
  unless that case broke before or guards something critical:
  a break that lands wrong code, loses data, or corrupts a record or run state;
  the finding it then raises is never BLOCKING.
  The repository keeps few broad tests, never one test per case.

## Also flag

- **Relocation and exclusion findings are legitimate, on equal footing with gap-filling findings.**
  Accept "this belongs in `support-log.md`, not `decision-record.md`" and "this doesn't belong in Discussion at all" as legitimate findings, exactly as legitimate as a finding that fills a gap.
  A review loop that can only resolve a finding by adding content is the concrete mechanism behind discussion files that only grow across rounds.
- **The completeness-before-leanness test.**
  Before raising any relocation finding, check whether the content carries a requirement or constraint the plan writer needs.
  Extract that into `decision-record.md`'s own Decisions or Constraints first, and move only the surrounding deliberation narrative — because `Plan-Write` never reads `support-log.md`, making a careless move a silent loss rather than a relocation.
- **The attack-surface question.**
  For every new verb, flag, escape hatch or routing edge, and every guard that is removed, downgraded or bypassable, the Decision that introduces it states what it can now skip or let through and what bounds it.
  A Decision that introduces one with no stated bound is a finding.
- **A deferred research question.**
  A Decision, Constraint, risk or acceptance criterion that leaves a fact the design rests on to be found out later, by Plan or an implementer, is a finding;
  so is a rule that hands downstream a halt on discovering such a fact.
  The fix is the research done and its answer recorded with the evidence it rests on.
  A fact the writer was told not to gather is no such question.
- **An unpinned tool fact.**
  A Decision or Constraint that rests on how git or another tool behaves states the observed result and where it is pinned:
  a test, a recorded command and its output, or the tool's documentation.
  One that states the behavior without the result or the pin is a finding, because every later round repeats the experiment to check it.
- **A bug entry's record without its fault, cause or test.**
  For a board entry labelled `bug`, the record states the observed fault and how to reproduce it,
  the root cause or what is still unknown about it,
  and the test that fails on the merge base, why no test seam exists, or that the entry fixes no bug.
  A record that omits one of them is a finding.
- **A check left for the reviewer to infer.**
  A record whose change must measure a figure, make a doc statement true or add a test, and whose `## Acceptance criteria` does not name the figure and its measured case, the doc statement, or the test's intent and tier, is a finding.
  The fix names each in the criteria, as the discussion spec says.
- **A prescribed measurement with no proof it reaches the changed path.**
  A Decision or acceptance criterion that names a command to measure a changed path
  also names the evidence that the command reaches that path:
  a count of the processes it starts, a log line naming the path it took, or a test that pins it.
  One that names the command alone is a finding,
  because a command that reads a cached or saved record skips the work it is meant to measure.
- **A test asked per case.**
  A Decision or acceptance criterion that asks for a test of its own for each case, branch, refusal or key is a finding,
  and so is one that asks for narrow tests one broad test could hold.
  Its fix asks for the broad test, keeping a test of its own only for a case that broke before or guards something critical.
- **A Decision that edits the task's own board entry.**
  A Decision that asks the run to change this task's own board entry's body or scope, through `lym board` or otherwise, is a finding, because the run's board lock refuses such a change.
  A Decision that writes another entry, the entry's status or its `run_settings`, or changes board-module code is not flagged by this bullet.
- **A Decision that files or promotes a task.**
  A Decision that files a follow-up as a task, or promotes a note, is a finding, because only the operator decides what becomes a task and the board refuses a run's agent that creates or promotes one.
  Its fix files the follow-up as a note.
  A task filed or promoted on the board of a hub the run's own hub lists in `creel.sandbox_hubs` is not flagged.
- **A Decision that hands the run a hub-wide config write.**
  A Decision that has the run write a hub-wide config module, one `lym config --help` lists as hub-wide, of its own hub,
  or of any hub its own hub does not list in `creel.sandbox_hubs`, is a finding, because a task session's write there is refused.
  A hub so listed takes the write from the run in that hub's prime worktree.
  That hub still refuses the run a write of its `creel` config, so a Decision that has the run write it is a finding too.
  Its fix names the hub orch or the operator, working from the prime worktree, as the one who applies it.
- **The writer/reviewer symmetry note.**
  The discussion writer's own stencil is `{{.stencils_dir}}/loom/loom-template-discussion.md`, and the record rules it follows are in `{{.specs_dir}}/loom/loom-discussion-spec.md`: read them to learn what the writer was told not to gather.
  Whatever it says not to gather, this rubric must not flag as missing, or the additive bias reappears even with the writer-side fix in place.

## Amendment

{{.amendment}}

When the note above is not `none`, this round reviews an amendment: review only the change it names, and report nothing about the settled remainder.

## Finding class

Every finding carries one class: `design`, `scope`, `decision` or `consistency`.
Their generic meanings are in burler's review step; this section does not restate them.
In this segment, `design` means the design is wrong: a wrong or missing decision, or a false premise.
A recurring enumeration gap is filed once as a `design` finding about the method, not once per missing item.
In this segment, `decision` means a question only the run's parent can settle:
the board entry plainly outdated by landed work or contradicted by another entry or run, a design conflict with another run, a landed parent commit that contradicts a decision or makes one the writer cannot settle by citing or dropping it, or doubt about what the task is for.
A choice the writer can make is never `decision`.
Neither is a question an `Added after Discussion` entry or a board note titled `Decision for <slug>:` already answers;
a writer's `## Open risks` line that such an answer settles is a `consistency` finding whose fix drops the line.
A note whose body opens `The arbiter of run` is an arbiter's ruling for one review segment and answers no question.
Every class is fixed by the fixer except `decision`, which goes to the run's parent and never to the fixer.
