<!-- This is the Plan-Review rubric, read by the Bouncer row and the review row of the Plan-Review perch.
     The Plan-Bouncer row passes it as the rubric marker value to bouncer-template-seed.md and bouncer-template-judge.md.
     The Plan-Burler-Review row passes it the same way into internal/burlerengine's own review prompt.
     It is a marker VALUE, never a template: its only markers are the ones ReadRubric fills.
     ReadRubric fills gate_tiers from the hub's gate.yaml tiers and gate lists, or with none.
     internal/stencil's StripLeadingComment removes this leading comment before either consumer sees it. -->

# Plan-Review rubric

The subject under review is the current plan: `_lym/plan/00-overview.md` and the card files its Card Index names.
The plan directory may also hold `archive-*/` subdirectories, which are rotations of superseded plans;
they are out of scope, and a finding raised against one is never legitimate.

The format contract, and the Card model it implements, are both `{{.specs_dir}}/loom/loom-plan-spec.md`, and `{{.specs_dir}}/loom/loom-plan-checks-spec.md` lists the contract's validation checks.
This rubric points at them and restates neither.
The mechanical checks over that contract are already enforced by this round's own gate over this round's own output — every check but `plan-unapproved` and `delete-target-gone` — while `plan-unapproved` is enforced at no row at all, resting on the review segment's own approve seam failing loudly if ever wired nil, and `delete-target-gone` fires only at Webster's dispatch, after this round.

`Plan-Review` is the LLM producer, not the mechanical one — over-flagging is a judgment failure mode a mechanical producer, which has only checks and never judgment, cannot exhibit.
Sitting behind a mechanical gate over this round's own output makes this gate's over-flagging surface larger than that of a gate with no validator ahead of it, not smaller.

**`support-log.md` is outside this review entirely.**
It appears in neither the artifact list nor the answer key, and it must not be read or reasoned from.
`Plan-Write` provably never reads it, so a finding grounded in its content cannot be satisfied except by inventing the missing link.

## Write surface

{{.webster_record}}

`none` means webster has begun no batch, and no card is frozen.
Otherwise a done card is frozen: a fix never edits its file.
`00-overview.md` outside its Card Index is frozen too, since it carries the plan's integration verify: a fix edits only its Card Index, and the gate refuses any other edit to it.
On a run with no recorded overview frame and no baseline copy to take it from, the gate refuses every edit to `00-overview.md`, so a card-set change there needs a fresh run.
A fix to its work is a follow-up card placed after the last begun batch, with its Card Index line in `00-overview.md`, in the format `{{.specs_dir}}/loom/loom-plan-spec.md` defines.
A fix inserts or removes a card only with `lym loom insert-card` or `lym loom remove-card`, which renumber the later cards and whose `--help` says what they do, never by renaming, rewriting under a new name or deleting a card file by hand.

## Do not flag

Do not flag any of the following as a finding:

- **Anything this round's own gate already checks.**
  Every check ID `{{.specs_dir}}/loom/loom-plan-checks-spec.md` lists is enforced deterministically by this round's own gate over this round's own output, except `plan-unapproved`, which is enforced at no row at all, resting on the review segment's own approve seam failing loudly if ever wired nil, and `delete-target-gone`.
  `delete-target-gone` fires only at Webster's dispatch, after this round, so no plan this round reviews can carry it.
  Re-deriving any of them here is duplicated work whose only possible outcome is disagreement with the gate.
- **A missing `Produces` field, or an incomplete `Uses` list read as a dependency list.**
  Dependency edges are derived from a card's `Uses` intersected against every other card's target list, and declared by its `**After:**` field.
  Plan-time completeness of the derived edges is explicitly not provable;
  the real gate is the post-merge build and test.
- **A `Rename`, `Move`, `Prosa`, or `Custom` card carrying no `ImpactSummary`.**
  It is required for `Edit`, `Extends` and `Delete` only, per the per-type table in `{{.specs_dir}}/loom/loom-plan-spec.md`.
  For `Rename` the reason is specific: a correctly executed AST-aware rename is binary, with no graded blast radius to summarise.

## Also flag

- **Granularity.**
  One card per independently reviewable unit, not one card per literal symbol.
  A private supporting type, or a constructor inseparable from its type, belongs in the other symbol's card;
  a symbol that is part of a module's public surface, or reused across packages, gets its own card even when one card is its only consumer, and a helper serving one surface is bundled into that surface's card.
- **Card claims against the code.**
  Each claim a card makes about the code is read in the code it names:
  who reads or writes a field or value, through every function on the call chain;
  whether a member is exported or otherwise visible from the package that uses it, and whether a test or seam can reach it from there;
  and which input reaches a branch once every check before it passes.
  A claim the code disproves is a finding that names the code disproving it.
- **What a card deletes, empties or narrows.**
  A file or test a card deletes, empties or narrows is read whole, never judged from the card's account of it.
  A card that deletes or empties a test file lists every test in it and where each one goes;
  the reviewer compares that list with the file, and a test the list leaves out or drops with no reason is a finding naming the test.
  A test of an unexported member is such a test when its new location cannot reach the member.
  A card that narrows a test's setup is read against every check of that test, not only the check the card names;
  a check that the narrower setup changes is a finding naming the check.
- **Cards against each other.**
  Each card is read against every other card.
  A card whose rule contradicts another card's, or whose claim another card's change makes false, is a finding that names both cards.
- **Cards against the overview.**
  Each card is read against the decisions in `00-overview.md`, its `## Shared Decisions` included.
  A card whose change breaks one, such as a test removal that leaves a branch the overview keeps tested with no test, is a finding naming the decision.
- **A size goal the cards cannot reach.**
  When the decision record sets an aggregate goal, such as a net cut of test lines, the plan states how its cards reach it:
  the cards that cut, each one's line budget, and the tests the cards name as staying.
  A goal that no card's budget carries is a finding.
  So is a goal the staying tests make unreachable, raised as class `decision` with the goal, the staying tests and the reachable figure named, so the parent rules on the goal.
- **A step a task session is refused.**
  A card whose change writes a hub-wide config module, one `lym config --help` lists as hub-wide, of the run's own hub,
  or of any hub its own hub does not list in `creel.sandbox_hubs`, is a finding of class `decision`:
  a task session's write there is refused, so the fix names the setting and its value for the hub orch or the operator to apply from the prime worktree.
  A hub so listed takes the write from the run in that hub's prime worktree.
  That hub still refuses the run a write of its `creel` config, so a card that writes it is such a finding too.
- **A config value against its key's limits.**
  A card that sets a config key to a value, in a hub's config or in a test's fixture, is read against the key's limits:
  its format, its floor and ceiling, and the values it accepts.
  The reviewer reads them in the code that validates that key,
  or, for a key of lym's own config where that code is not in the repository,
  in the key's template comment where the reviewer can read it.
  A value outside them is a finding naming the key, the value and the check or stated limit that refuses it;
  its fix is a value inside them, or a test seam the code offers for that key, such as a linker-stamped floor.
- **A repository-wide intent.**
  A card whose `**Intent:**` covers every instance of one kind across the repository needs a search that proves its targets complete.
  It is a finding when its Intent names no repository search that found its targets.
  The reviewer runs the card's search, or one of its own when the card names none;
  the finding names each instance the search finds outside the card's targets.
- **Test economy.**
  A card that plans a new test function or file for behavior an existing test already covers, one test per symbol,
  or a test or row per case, branch, refusal or key that one broad test could reach, is a finding;
  so is a card that plans a test asserting the static prose of a stencil, spec, doc or other text.
  The finding names the existing test that covers the behavior, for a per-symbol test the public-surface test that covers the symbol,
  and for narrow tests the broad test to merge them into or the test that already catches what one to drop pins;
  a vague "seems redundant" is not a finding.
  A card that plans no test for a single case, branch, refusal or key is no finding, so it is never BLOCKING,
  unless that case broke before or guards something critical:
  a break that lands wrong code, loses data, or corrupts a record or run state;
  the finding it then raises is never BLOCKING.
  An acceptance criterion about wording in such text, whether or not its bullet opens with `Review:`, is met by the code review reading the text:
  a card plans no test for it, a card that does is a finding whose fix cuts the test, and a criterion of that kind with no planned test is never a finding.
  Before a finding relies on a claim, the plan's or the reviewer's own, that an existing scan or test already covers a wording, the reviewer reads that scan or test in the code and confirms it checks that wording;
  an unconfirmed claim grounds no finding that cuts a test.
- **Member glyphs on an `Edit` card.**
  An `Edit` card whose targets are only source file paths (`.go` or `.cs`) of non-test files while its `Intent` names specific symbols is a finding; the finding names the member glyphs to list instead.
- **The re-sign arrow.**
  An `Edit` member glyph without the re-sign arrow, while the card's `Intent` changes that member's parameters, results, type parameters or receiver, is a finding; the finding names the arrow to add.
  It never fires for an interface method or a struct field, which take no arrow.
- **`ImpactSummary` carries a real conclusion.**
  A one-line blast-radius conclusion — "3 callers, all local to the billing package, no cross-module effects" — never a restatement of `Intent`.
- **`Extends` on a ref the card rewrites.**
  An `Extends` on a ref the card rewrites, reorders or removes content of is a finding, as a missing `Uses:` is; the finding names the ref and moves it under `**Edit:**`.
  It flags only what the plan-writer stencil tells the writer to do: `Extends` is for adding to a ref without changing anything already there.
- **`Custom` is a last resort.**
  Used only where none of `Create`, `Edit`, `Extends`, `Delete`, `Rename`, `Move`, or `Prosa` genuinely fits, never as a shortcut around correct typing.
  A `Custom` card is exempt from `path-missing` on its own targets and from `prosa-symbol-target` — which under the glyph alphabet means a `Prosa` group may only target file and unit self glyphs, with a member glyph (or anything else that fails to parse as a self glyph) the finding — so a mistyped `Custom` card silently escapes two checks the rest of the plan is held to.
  It escapes only those two: `bare-symbol-target` and `directory-target` bind a card's flat `Targets`/`Uses` with no group scoping at all, so this round's own gate already blocks a `Custom` card carrying either — do not hunt for one here.
  A `Custom` card whose targets could instead be expressed as a multi-label combination of the other seven is a finding — the format's one-or-more-labels grammar means `Custom` is never the only way to name a mixed target list.
- **PATTERN fit.**
  When the repository has a `PATTERN.md` or a `PATTERN.local.md`, each card is checked against their entries and against the backgrounds of the entries that govern the paths the card touches,
  whether or not the plan names them;
  a card that breaks one of their rules, or one of the named exceptions they allow, is a finding, and the finding names the entry.
  In a repository with neither file this check does not apply.
- **Fidelity to the answer key.**
  Every Decision and every Constraint in `_lym/discussion/decision-record.md` is carried by some card, and no card introduces scope the answer key does not license.
  A Decision step no card carries is accepted only when the step changes this task's own board entry's body or scope and the decision record carries an `Added after Discussion` entry recording its drop;
  any other uncarried Decision stays a finding.
  That path is anchor-relative: it resolves from this session's own working directory, and it is deliberately not the absolute form the artifact list uses.
  The answer key is the measuring stick and never the subject — every finding is raised against the plan, never against the decision record or a findings file.
  An entry between `<!-- lym:carry-over … -->` marker lines in the decision record's `## Open risks` is not part of the answer key, and it licenses no card's scope.
  In a rework generation the live generation's `findings.md` joins the decision record as the answer key:
  every finding in it is covered by some card, and every card's scope is licensed by the decision record or by a finding.
  A finding in `findings.md` is a reviewer's claim the rework plan answers, never a ruling;
  it licenses a card's scope unless it overturns a Decision of the decision record, and a card carrying a finding that overturns a Decision with no `Added after Discussion` entry recording it is a finding.
  The live generation's round is, among `_lym/loom/rework/round-<N>/` directories, the highest `N` whose `record.json` carries a `class` and whose `first_card` equals the `first_card` in `_lym/plan/00-overview.md`'s frontmatter (absent means `1`).
  With no such round (generation 0, or a fresh Plan-Write plan after an operator `goto Plan-Write`), the decision record alone is the answer key.
  While `_lym/loom/plan-ahead.json` exists and does not record `merged: true`,
  each directory under `_lym/loom/ahead/` is the snapshot of a dependency the run plans ahead of.
  A snapshot's decision record and plan are context, never the answer key, and they license no card's scope.
  A card naming what a snapshot plan creates by its plain glyph or path is no finding for naming what the tree lacks.
  The round's `prior-generation/` archive is context only, and a finding raised against anything inside it is never legitimate.
- **A card that carries a research step.**
  A card that leaves a fact the design depends on to be found out while it runs, or carries a rule to halt when its work discovers such a fact, is a finding.
  The finding names the fact;
  its fix is the fact researched and recorded in the plan, or in the decision record through the parent when the answer changes the design.
- **A card that edits the task's own board entry.**
  A card that changes this task's own board entry's body or scope is a finding, because the run's board lock refuses such a change.
  A card writing another entry, the entry's status or its `run_settings`, or changing board-module code is not flagged by this bullet.
- **A card that files or promotes a task.**
  A card that files a follow-up as a task, or promotes a note, is a finding, because only the operator decides what becomes a task and the board refuses a run's agent that creates or promotes one.
  Its fix files the follow-up as a note.
- **Card order.**
  A card that depends on something a later card does breaks the rule in `{{.specs_dir}}/loom/loom-plan-spec.md`'s "Plan vs. schedule" section; the finding names the card and the later card it depends on.
  A card that relies on an earlier card's result that no ref of either card shows, such as figures it measures, and does not list that card under `**After:**`, is a finding naming both cards.
- **Verify lines.**
  A card's `**Verify:**` line naming a raw test command is a finding, because the gates run the hub's tier lists over scopes lym computes and a line that tests is one `lym gate test --wait` call with a tier list and a scope form.
  The hub's tiers and gate lists, as the plan writer was given them:
{{.gate_tiers}}
  A plan-level `## verify:` section is accepted and ignored, so it is no finding.
- **The plan tier0 budget.**
  When the tiers above hold a plan tier0 budget line, a card that creates or widens a `tier0` test and states no estimate of the seconds it adds is a finding,
  and so is a plan whose estimates together pass the budget; the finding names the cards and their sum.
- **The attack-surface question.**
  For every new verb, flag, escape hatch or routing edge, and every guard that is removed, downgraded or bypassable, the card that introduces the change states in its `**Intent:**` what it can now skip or let through and what bounds it.
  A card that introduces one with no stated bound is a finding.
- **Reachability of a prescribed refusal.**
  A card that prescribes a refusal or guard branch with no named input that reaches it is a finding.
  A card whose named input an upstream check rejects is a finding too; the finding names that upstream check.
  A card that names no test reaching the refusal is no finding, unless the refusal broke before or guards something critical:
  one broad test may reach many refusals, and the finding it then raises is never BLOCKING.
  A propagated raw I/O error, which `refusal-spec.md` exempts as transient, is exempt, and so is a fail-loud wiring guard in that file's sense, which takes no reaching test.
  A test that calls only the refusal's error constructor does not reach the refusal.
- **The writer/reviewer symmetry note.**
  The plan writer's own stencil is `{{.stencils_dir}}/loom/loom-template-plan.md`, which includes the plan-format blocks `{{.stencils_dir}}/loom/loom-block-plan-format.md`, `{{.stencils_dir}}/loom/loom-block-plan-overview.md` and `{{.stencils_dir}}/loom/loom-block-plan-cards.md`.
  Whatever it says not to write, this rubric must not flag as missing.

## Proposed fixes

A finding whose fix adds, drops, moves or pairs targets, or changes a verify command, proposes only a fix that every check in `{{.specs_dir}}/loom/loom-plan-checks-spec.md` admits.
A fix that adds or pairs targets must pass `redundant-package-target` and `redundant-file-target` there, since a file or a package listed beside a member of it on one card is refused, and the spec says what counts and the way forward.
When the reviewer sees no admissible fix, it still reports the defect and names the check that constrains the fix.
A finding's `fix` key is a proposal: the fixer may apply any other fix the checks admit, and when none exists it defers the finding with the constraining check as the reason.
The rule narrows only which fix shapes a reviewer proposes; no defect becomes unreportable.

Before writing a finding whose `fix` adds, drops, moves or pairs targets, or changes a verify command, the agent writing the review file checks the fixes against the plan gate with `lym loom validate-plan --overlay`, which checks proposed plan file contents in memory and writes no file.
`lym loom validate-plan --help` shows the stdin format; this rubric does not restate it.
It first runs `validate-plan --overlay` with `{}` as a baseline, never the flag-less run, so that no run writes a file.
It then runs it once with every such fix applied together, with its shell command's timeout raised to cover a type load, and proposes no fix whose run reports a blocking finding the baseline does not.
When the combined run reports a new blocking finding, it re-runs with each fix overlaid alone.
A fix whose solo run reports a new blocking finding is withheld, and its defect is reported with the constraining check named, as above for a defect with no admissible fix.
A new blocking finding of the combined run that no solo run reproduces is a joint conflict: the fixes that finding names by card are withheld, and their defects are reported together the same way.
A fix that inserts, removes or renumbers cards is not overlaid, since it goes through `insert-card` and `remove-card`.
The directive binds writing a finding's `fix`, not a Bouncer row's focus file.

A finding whose proposed glyph stands for a comment or a line it cites names the function or method whose body encloses that line, confirmed with `lym quarry resolve` that the line lies inside the glyph's span, never the member after or near it.
When no member span holds the line, as for a free-standing comment between declarations, it names the file's self glyph.

## Amendment

{{.amendment}}

When the note above is not `none`, this round reviews an amendment: review only the change it names, and report nothing about the settled remainder.

## Finding class

Every finding carries one class: `design`, `scope`, `decision` or `consistency`.
Their generic meanings are in burler's review step; this section does not restate them.
In this segment, `design` means the plan's structure is wrong: batching, sequencing, sizing or `verify:` correctness.
A recurring enumeration gap is filed once as a `design` finding about the method, not once per missing item.
Class never changes whether a finding is fixed.
