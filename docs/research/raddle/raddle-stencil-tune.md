# Raddle splits: their faults, the passages behind them and a tuned stencil

```yaml
date: 2026-12-06
commit: fefb80ffb
by: raddle-stencil-tune, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the six stencil changes were taken into `contracts/stencils/raddle/raddle-template-agent.md` (`raddle-stencil-tune`);
  the mechanical checks are built: the proposal checks `bullet-cut-short`, `cost-line-size`, `darn-too-large`, `depends-landed` and `depends-missing`,
  and the board-merge refusal, beside the earlier board-slug check `slug-invalid`;
  the second review seat it specifies is not built.
```

Every raddle split the hub's raddle store holds, read with how each filed part went after filing,
each fault tied to the stencil passage that led the writer wrong,
and the changes to `contracts/stencils/raddle/raddle-template-agent.md` that two or more splits call for.
It also sorts every fault by what would stop it, and states what a second review seat must check.
The earlier study `raddle-split-quality.md` covered what reviewers revised before filing in the first 37 splits;
this one adds what happened after filing, and the 18 splits since.

## Findings

- The store holds 55 splits, from 2026-11-05 to 2026-12-05, which filed 188 parts.
  157 parts are matched to a landing commit on `main`;
  the rest were merged, re-split, replaced, stopped or landed inside a beam merge.
- 116 faults were found in 43 splits; 12 splits show none.
  By what would stop them: 75 the stencil, 25 a mechanical check after the writer, 16 a second review seat.
- 49 of the faults are already closed by the stencil as it stands: the earlier study's changes (`9acc400f8`)
  and the rules for fewer, larger parts and for `solid` only on data risk (`8c2df4358`).
  Wrong profiles, superseded decisions and most missing edges to running work stop appearing after those commits.
- The largest open fault is size: stated sizes run low.
  Landed inserted lines are 1.29 times the stated size at the median (quartiles 0.98 and 1.65, 157 parts),
  and 20 faults in 18 splits are parts that landed at over twice or under half their stated size.
  Tests are 49% of the Go lines landings insert, and no sentence says whether a size counts them.
  The cost report sizes a run by its landed added and deleted lines, tests included,
  so the proposals' cost predictions run low too:
  2,549 USD spent against 2,038 USD predicted over the 32 splits with both figures.
- Planned parts have no size bound.
  Eight splits show a `tapestry`, `jacquard` or `arras` part too large for one run.
  The orch cut `language-as-config`'s one part 25 minutes after filing,
  as it had cut `claude-account-weights` before filing, in the earlier study.
- Six faults recur in two or more splits while the current stencil still allows them;
  the stencil now changes for each (see [Stencil changes](#stencil-changes)).
- Two trial calls of the tuned stencil, on `language-as-config` and `intake-under-full-autonomy`,
  stopped the faults the new rules aim at in those splits, estimated size closer to the landed size on one of them,
  and moved the second toward larger planned parts, which the operator has not preferred.

## Sources and method

- The raddle store on the board branch, `raddle/<slug>/` in the Bolt checkout: the decision record each split read,
  the first proposal that passed the format checks (`cold-proposal.yaml`) and the approved, filed one.
  Their difference is what reviewers changed before filing;
  for the first 37 splits the earlier study's account of who asked and why is reused.
- Each part's landing: the `Lym-Landing` trailer, the index rows `lym report landed` lists,
  or the title of the archived change description matched against `main`'s subjects.
  Sizes are the landing commit's inserted lines against the sum of the part's package sizes.
- Each part's archived records: `Added after Discussion` entries in its decision record (scope corrected after filing),
  the landing summary's design decisions, and halts.
- The board's history, sampled every eighth commit of `board.json` (35,596 commits),
  for merges, removals, renames and changes of status, profile, recipe, project and dependencies;
  and the hub's event record, which names actor and reason from 2026-12-03 on.
- `lym report raddle` for each split's predicted and actual cost.
- The stencil version each split ran under, from the time its proposal reached the board.

Each split was classified by one reader of a batch of seven to nine, from a shared rubric of twelve classes,
and checked here against the evidence it cites.
A fault needs evidence that the split cost something or would have: a revision, a merge, a re-cut, a halt,
a part landing far from its size, work no part built.
An outcome caused outside the split, such as the operator dropping or redesigning a feature,
is recorded and not counted.
Who changed a board entry before 2026-12-03 is not recorded, and classifying is a judgment.

## Faults by class

| Class | Faults | Splits | Closed by the current stencil | Still open |
|---|---|---|---|---|
| `size-off`: landed at over twice or under half the stated size | 20 | 18 | 0 | 20 |
| `dep-missing`: a needed `depends_on` left out | 17 | 17 | 11 | 6 |
| `wording`: a package list, cost line, slug or bullet wrong | 14 | 14 | 7 | 7 |
| `too-large`: a part cut before or after filing, or too large for one run | 11 | 11 | 3 | 8 |
| `recipe-profile`: wrong recipe or profile | 11 | 10 | 11 | 0 |
| `cut-line`: a part that does not land whole, or work in the wrong part | 11 | 8 | 5 | 6 |
| `dep-wrong`: an edge that should not be there, or a wrong chain head | 9 | 9 | 1 | 8 |
| `too-many-parts`: parts merged before or after filing | 7 | 7 | 6 | 1 |
| `work-missing`: a decision clause no part built | 6 | 6 | 1 | 5 |
| `filing-place`: filed under the wrong project or level | 4 | 4 | 0 | 4 |
| `work-invented`: a part no decision holds | 3 | 3 | 1 | 2 |
| `superseded-decision`: built what a later decision replaced | 3 | 3 | 3 | 0 |

"Still open" counts a fault whose passage or gap the current stencil still has, in whole or in part.

## Stencil changes

Each change answers a fault that two or more splits show and the current stencil still allows.
The splits named are the ones that show it.

### Size counts tests, test data and rewritten lines

The bullet on cost lines now says a package's size counts every line the part adds or writes anew there:
production code, its tests and test data, and the lines a move or a rewrite writes anew.
The darn cut moves from about 1,500 to about 2,000 changed lines, tests included and deleted lines left out,
since 1,500 stated lines landed as about 1,935 at the median ratio; the cut stays where it was in landed lines.

- Passage: "The line count a `cost_line` states is the sum of that part's package sizes.
  Count deleted lines apart from changed lines, and moved tests that will be deleted as deleted."
  It says how to sum, never what a size counts.
- Splits: `reed-slack-relay`, `fabric-test-speed`, `motif-raddle-recipe`, `redundant-test-finder`,
  `testmap-upkeep-design`, `parent-reviews-decision-record`, `codex-same-as-claude`, `claude-account-pick-simple`,
  `dobby-run-watch`, `sandbox-closed-area-build`, `fabric-git-free-core`, `kde-window-placement`, `self-healing-runs`,
  `recipe-build-from-sketch`, `landing-queue`, `pipelined-chain-planning`, `remote-gate-farm`, `fabric-engine-redesign`.
- In the parts over twice their size, test lines are about half the landing,
  as in `dobby-run-watch` (767 production, 1,465 test)
  and `kde-window-placement` (2,695 production, 6,241 test with recorded KWin output).
  `fabric-engine-comment-cut` (5.65) and `fabric-core-foundation` (2.05) count lines a rewrite or a move writes anew.
  In `pipelined-chain-planning` three parts stated under the darn cut landed past 2,000 lines, so the cut never saw them.

### A planned part has a size bound

The `arras` bullet now cuts an `arras` part past about 4,000 changed lines, tests included and deleted lines left out,
at a seam into chained parts, and asks a part that keeps no seam to say why and price the cut in `next_best`.

- Passage: "Split only where [...] one part would exceed what one run builds:
  a `darn` part past about 1,500 changed lines [...]" gives a figure for darns only.
- Splits: `adopt-redesign`, `testmap-uses-design`, `hardener`, `config-keys-nested-by-area`, `sandbox-closed-area-build`,
  `landing-queue`, `remote-gate-farm`, `language-as-config`.
- The two parts cut by the orch stated about 3,400 lines (`language-table` 3,412, `claude-account-pick` 3,370),
  about 4,400 on the new basis.
  `farm-tier-run` (4,660 stated, 8,856 landed)
  and `landing-queue-batch` (4,646 stated, three plan fix rounds and a halt) lie past it;
  `autonomy-table` (2,499) and `motif-jacquard-config` (2,826), which ran clean, lie under it.
  The figure is this study's judgment from those parts, not a measured threshold.

### The writer searches for every site a decision touches

Step 2 now asks, for each symbol, key, file or event name a decision adds, renames, moves or reads,
where it is defined, called and read, and to list every package the part must edit for it,
the package holding a name two parts share and each package a seam rule forces included.

- Passage: "Read the packages and files the Sketch names, enough to say which packages each part changes,
  roughly how much, and who calls whom." It names no search.
- Splits: `config-keys-nested-by-area` (eight packages of a rename's sites missed),
  `full-autonomy-dobby-check` (`reportcli` and `reportengine`, which the dobby's seam allowlist forced),
  `fabric-engine-redesign` (14 `gitrepo` and 28 `fabriccore` files no package line carried),
  `intake-under-full-autonomy` (event kind names both parallel parts added in `hubevents`, a package neither listed),
  `adopt-build-resplit` (a reader whose call closed an import cycle).

### Drafts of another split count in the dependency check

The dependency bullet now compares a part's packages with the draft tasks another raddle run filed,
through `lym board raddle`,
and asks the writer to name, in the cost line, a Sketch whose raddle run has filed nothing yet.

- Passage: "Compare each part's packages with the changed paths of every run in flight and with every released task."
  A draft has no changed paths, and a Sketch still in Raddle has no entries.
- Splits: `reed-slack-relay` and `creel-cross-hub-mail` (split the same evening, chained the wrong way round),
  `machine-name-config` (an edge to the `adopt-robust` chain added at release),
  `keep-landed-records` (an edge to `fabric-core-records-guards`, a part of `fabric-git-free-core`,
  which was split the next day, added after filing).

### Docs go with the code that makes them stale

A new bullet puts the docs a part's change makes stale in that part, the docs on the whole split in its last code part,
and files a docs-only part only for docs no code part touches.

- Passage: "A part that only writes docs takes `docs`" names the profile and invites the part.
- Splits: `python-support` (`python-hub-docs` merged into the farm part), `board-entry-claude-account`
  (`account-board-column-docs` merged into a running part five minutes after filing),
  `motif-raddle-recipe` (`arras-shipped-text`, 115 stated, 28 lines landed),
  `remote-gate-farm` (`farm-docs-glossary`, 262 stated, 117 landed).

### Each export names its production caller

The bullet "Every part lands whole" now asks the part's `contract.exports` to name the production caller
of each symbol, field or flag the part adds, in the part itself or an earlier one.

- Passage: "Every part lands whole. It holds no code whose only production caller a later part builds [...]"
  states the rule and asks for no check the writer can show.
- Splits, all written under that rule:
  `intake-under-full-autonomy` (`Deadline` and `Conclude`, then `ReadSpan`, landed with no caller),
  `test-package-time-budget` (the budget line's reader landed before its printer),
  `remote-gate-farm` (memory fields only a later part could fill, caught at plan review).

## Faults the change leaves

- Closed already, and left alone: wrong profiles (`solid` for breadth, `docs` for a measure part), superseded decisions,
  parts merged for fixed cost after the earlier study's push toward small darns, missing edges to runs in flight,
  chain heads against the record's order, and work the record files as a note.
- One split each, so no stencil change: a part built on a decision the record makes conditional
  (`sandbox-closed-area-build`'s AppArmor barrier); a wait on an event outside the board (`python-support`'s quarry tag);
  a clause carried in `takes` that no criterion observes (`full-autonomy-real-rules`);
  a part nothing takes from at the head of a chain (`adopt-build-resplit`);
  a later chained part editing a PATTERN entry an earlier part deletes (`single-repo-records-branches`);
  a criterion naming a package its test cannot live in (`landing-queue`).
- Not the stencil's to stop: where the entries are filed (four splits).
  The proposal has no key for the project, and Raddle-File takes it from the Sketch's own field;
  the stencil already asks the writer to state it.
- Still open after the change: an edge to a running peer left out because the record's own decision says neither waits
  (`language-as-config`), which the orch overrode after filing; the trial repeated it.

## What would stop each fault

| Stopper | Faults |
|---|---|
| The stencil | 75 |
| A mechanical check after Raddle-Write | 25 |
| A second seat reviewing the split with the record and the code | 16 |

### Mechanical checks

Each is a check over the proposal and data lym holds, run after the writer:

- A part with no edge to a run in flight, a released task or another split's draft that changes one of its packages:
  `testmap-upkeep-design`, `testmap-checked-in`, `codex-same-as-claude`, `claude-account-pick-simple`,
  `dobby-run-watch`, `keep-landed-records`, `sandbox-closed-area-build`, `fabric-git-free-core`, `self-healing-runs`,
  `test-package-time-budget`, `language-as-config`, `machine-name-config`, `reed-slack-relay`, `claude-accounts-design`.
- An edge to a task already landed: `adopt-redesign`.
- A cost line whose line count is not its package sum:
  `redundant-test-finder`, `fabric-single-repo-mode`, `hardener`, `code-review-result-checks`, `adopt-redesign`.
- A criterion or risk not carried as the record's whole bullet, where the record parser cut it short:
  `sandbox-closed-area-build`, `kde-window-placement`.
- A slug the board refuses, checked before filing: `single-repo-records-branches`.
- A darn part past the size cut: `motif-raddle-recipe`.
- A board merge of filed parts that leaves a decision id in no part's record: `self-healing-runs`.

### What a second seat must check

These took judgment the writer did not apply, with the decision record and the code in hand.

- **Shared names between parallel parts.**
  For each pair of parts with no `depends_on` path between them, the symbols, constants or keys both add or read,
  and the package that holds them; the names belong to a common earlier part or are fixed in both bodies.
  Splits: `intake-under-full-autonomy`.
- **A production caller for each addition.**
  Each new symbol, field or flag has its production caller in its own part or an earlier one,
  and no criterion is observable only through a later part's output.
  Splits: `intake-under-full-autonomy`, `test-package-time-budget`, `remote-gate-farm`, `adopt-redesign`.
- **Import direction.**
  For each cross-package call a part's `takes` or `delivers` names, the imports of both packages,
  and the package that must move when the call closes a cycle.
  Splits: `adopt-build-resplit`.
- **Seam rules and the package list.**
  For each decision that names a function or package outside the part's list, the caller's seam rules
  (allowlists, boundary tests), and whether the part must then edit that package.
  Splits: `full-autonomy-dobby-check`.
- **Behaviour a part reads without sharing a package.**
  For each run in flight and released task, from its change description and record,
  whether it changes behaviour the part reads.
  Splits: `code-review-result-checks`.
- **An edge that removes what the part builds on.**
  For each edge to a task a risk names, whether that task removes code, files or verbs a decision of the part builds on.
  Splits: `keep-landed-records`.
- **Conditional decisions and stops.**
  No part for a decision the record builds only on a condition not yet met,
  and no edge serving a stop the record gives the operator.
  Splits: `sandbox-closed-area-build`.
- **Order between splits made the same day.**
  Whether a part's edges agree with the order the sibling split's own proposal states, and which split heads the chain.
  Splits: `creel-cross-hub-mail`.
- **Delivers worded as the record words them.**
  Each part's `delivers` and `takes` against the decision clauses it builds, for a trigger or condition worded otherwise.
  Splits: `adopt-build-resplit`.
- **Criteria whose test cannot live where they say.**
  For each criterion naming a package for its test, whether that package can build the real seams.
  Splits: `landing-queue`.
- **Targets owned by a building part.**
  Each target criterion owned by a part that builds toward it, its stated deletions summing to it,
  never only by a measuring part.
  Splits: `fabric-engine-redesign`.
- **Keys or sites landed since the record.**
  For a rename or move, the keys and sites landed on `main` since the record's date that the move table must include.
  Splits: `config-keys-nested-by-area`.
- **Two parts that fit one darn.**
  Whether a planned part needs a plan of its own, or two chained parts fit one darn under the cut.
  Splits: `machine-name-config`.

## The trial

Two past decision records whose outcome is known, one Raddle-Write call each with the tuned stencil, no repeats.
Each call ran as one Claude Opus agent (`claude-opus-5-5`) at high effort, outside the raddle recipe, filing nothing.
The stencil at `575ef8176` was rendered by hand: auto mode, no parent, no subagents,
and the lym verbs of Step 1 replaced by files frozen at the original run's start:
the board from the Bolt history, the peers with the paths their landing commits changed, the other splits then stored,
and today's cost report.
The code was read only through git at the `main` commit of the original run, `db283643e` and `efa5d5e07`,
since today's tree holds each split's own landed result.
The frozen board already held each original split's drafts, which both agents saw by slug.

### language-as-config

| | Original (2026-12-05) | Trial |
|---|---|---|
| Parts | one `jacquard`/solid, `language-table`, 3,412 lines over 20 packages | `lang-table-core` arras/solid (D1-D5, D8, D9), 2,745 lines over 16 packages; `lang-table-farm` darn/light (farm side, D6, D7, D10 docs), 1,652 over 8 |
| Size against landed | 3,412 stated; landed 3,527 inserted over three commits | 4,397 stated, 1.25 times the landing |
| Edge to running `pytest-counter` | left out, citing the record's arbiter entry; the orch added it after filing | left out for the same reason |
| Outcome | re-cut by the orch 25 minutes after filing into `language-table-gate`, `-farm` and `-plan` (1,310, 1,109 and 1,108 lines) | cut at the farm seam the orch cut; keeps the gate and plan sides in one planned part |

The bound on planned parts made the trial cut where the orch cut first.
It kept gate and plan together under one plan, and the edge the orch added is still missing.
Counting tests overshot here, since the original's stated size was already near the landing.

### intake-under-full-autonomy

| | Original (2026-12-02) | Trial |
|---|---|---|
| Parts | five darns: `intake-agent-guard`, `dobby-intake-triage`, `hub-event-record`, then `hub-event-writers` and `hub-event-digest` side by side | three in series: `intake-trust-and-triage` arras/solid (D1-D6, D11, 3,730 lines), `hub-event-choke-writes` arras/solid (D7-D9, D12, 3,762), `hub-event-digest-report` darn/light (D10, 700) |
| Size against landed | 5,580 stated; landed 7,627 inserted (0.73 times the landing) | 8,192 stated (1.07 times the landing) |
| Parallel parts guessing shared names | `hub-event-writers` and `hub-event-digest` both needed new event kinds in `hubevents`; the operator replaced both records after filing | none: the digest part follows the writers |
| Code landed with no caller | `Deadline` and `Conclude`, and `ReadSpan`, each landed before its caller | none: each export names its caller, and the span read moves to the digest part, its one caller |
| Recipe | five darns, `light` but for one | two arras/solid parts; the arras cell reads "too few runs", so no cost is given; its next-best is five darns at 92.50 USD (the original cost 90.71 USD) |

Both cut-line faults of the original are gone, and the stated size is near the landing.
The trial moved to two planned parts:
it reads the record's criteria, one of which names D1 with D2 to D6, as binding those decisions into one part,
and that part is past the darn cut.
The operator's standing preference is darns over planned parts, so this result counts against the change,
and a later Raddle-Write on a record of the same shape should be watched for it.

## Every split

The faults column lists each split's fault classes; a class found twice is marked `x2`.

| Split | Date | Stencil | Parts | Outcome | Faults |
|---|---|---|---|---|---|
| `reed-slack-relay` | 11-05 | `257ab79a4` | 1 darn/light, 1 tapestry/solid | both landed, at 2.83 and 2.34 times stated | dep-wrong, size-off, wording |
| `creel-cross-hub-mail` | 11-05 | `257ab79a4` | 1 tapestry/solid | landed after the sibling split's part, the reverse of the intended order | dep-wrong |
| `fabric-test-speed` | 11-07 | `f7465bd86` | 1 darn/docs, 9 darn/light, 2 darn/solid | all 12 landed within 2.5 hours | dep-wrong, filing-place, size-off, too-many-parts, work-invented |
| `slack-v2` | 11-08 | `731004c36` | 1 tapestry/solid | landed; the cold proposal built a superseded record | superseded-decision |
| `motif-raddle-recipe` | 11-08 | `731004c36` | 1 darn/docs, 1 darn/light, 3 darn/solid | all landed; one part cut in two before filing | size-off, too-large |
| `redundant-test-finder` | 11-08 | `731004c36` | 2 darn/light, 3 darn/solid | all landed; three at 2.2 to 2.5 times stated | recipe-profile, size-off, superseded-decision, wording |
| `machine-name-config` | 11-09 | `2ad39d261` | 1 darn/solid, 1 tapestry/solid | both landed; profile and an edge changed after filing | dep-missing, recipe-profile, too-many-parts |
| `adopt-robust` | 11-09 | `2ad39d261` | 2 darn/light, 1 tapestry/solid | all landed | none |
| `gate-scope-by-coverage-map` | 11-11 | `2ad39d261` | 3 darn/solid | all landed, held first for a later Sketch's map format | none |
| `decision-record-replace` | 11-11 | `2ad39d261` | 1 darn/light, 1 darn/solid | both landed | none |
| `testmap-upkeep-design` | 11-11 | `2ad39d261` | 4 darn/solid | all landed; one part cut in two before filing | cut-line, dep-missing, filing-place, size-off, too-large |
| `parent-reviews-decision-record` | 11-11 | `2ad39d261` | 2 darn/solid | both landed; one part cut in two before filing | size-off, too-large |
| `testmap-checked-in` | 11-12 | `2ad39d261` | 1 tapestry/solid | never ran; the feature was dropped after a payoff study | dep-missing, filing-place, recipe-profile |
| `slack-machine-bridge` | 11-12 | `2ad39d261` | 1 tapestry/solid | landed | recipe-profile |
| `adopt-redesign` | 11-15 | `2ad39d261` | 1 darn/solid, 4 tapestry/solid | two landed in one beam merge; three replaced by `adopt-build-resplit` | cut-line x2, dep-wrong, too-large, wording |
| `weaver` | 11-16 | `15bdd976f` | 1 darn/solid, 1 tapestry/solid | both landed | none |
| `adopt-build-resplit` | 11-16 | `15bdd976f` | 1 darn/light, 3 darn/solid, 3 tapestry/solid | all seven landed in one beam merge, 2.06 times stated | cut-line x2, dep-wrong, wording, work-missing |
| `codex-same-as-claude` | 11-16 | `15bdd976f` | 3 darn/solid, 2 tapestry/solid | all landed; moved to another project at filing | dep-missing, filing-place, size-off, work-invented |
| `gate-builds-testmap` | 11-17 | `77b47ae10` | 1 tapestry/solid | landed | none |
| `review-rounds-converge` | 11-17 | `77b47ae10` | 1 tapestry/solid | landed | none |
| `board-viewer` | 11-17 | `40c66912c` | 1 darn/solid | never ran; redesigned as `board-viewer-editor` | none |
| `claude-account-pick-simple` | 11-18 | `40c66912c` | 1 tapestry/solid | landed at 3.58 times stated, on a superseded pick rule | dep-missing, size-off, superseded-decision |
| `code-review-result-checks` | 11-18 | `40c66912c` | 1 tapestry/solid | landed | dep-missing, wording |
| `testmap-uses-design` | 11-18 | `40c66912c` | 1 tapestry/solid | landed; D10 built by a later task | cut-line, too-large |
| `fabric-single-repo-mode` | 11-18 | `40c66912c` | 2 tapestry/solid | one landed; one replaced by `single-repo-records-branches` | wording |
| `hardener` | 11-19 | `40c66912c` | 1 tapestry/solid | landed; plan and code review closed on budget | too-large, wording, work-missing |
| `board-viewer-editor` | 11-19 | `40c66912c` | 1 tapestry/solid | landed | none |
| `single-repo-records-branches` | 11-19 | `40c66912c` | 1 darn/solid, 1 tapestry/solid | both landed; a PATTERN entry re-added after filing | cut-line, wording |
| `orch-full-autonomy-mode` | 11-22 | `40c66912c` | 1 tapestry/solid | landed; D1 reversed by the operator after filing | dep-missing |
| `move-task-by-handback` | 11-22 | `40c66912c` | 1 darn/light | landed; profile set to `docs` after filing | recipe-profile |
| `later-transition-push-wait` | 11-23 | `40c66912c` | 1 tapestry/solid | landed | dep-missing |
| `config-keys-nested-by-area` | 11-23 | `40c66912c` | 1 tapestry/solid | landed after three halts; a comment sweep deferred to a note | dep-missing, too-large, wording, work-missing |
| `dobby-run-watch` | 11-26 | `40c66912c` | 1 tapestry/solid | landed at 2.22 times stated | dep-missing, size-off |
| `keep-landed-records` | 11-26 | `40c66912c` | 1 tapestry/solid | landed after six days; D2 dropped | dep-missing, dep-wrong |
| `sandbox-closed-area-build` | 11-26 | `40c66912c` | 3 darn/solid, 1 tapestry/solid | three landed; the AppArmor part never ran | dep-missing, dep-wrong, size-off, too-large, wording, work-invented |
| `fabric-git-free-core` | 11-27 | `548291383` | 7 tapestry/solid | all seven landed | dep-missing, size-off x2, wording |
| `kde-window-placement` | 11-27 | `548291383` | 1 tapestry/solid | landed at 2.64 times stated | size-off, wording |
| `self-healing-runs` | 11-28 | `9acc400f8` | 1 darn/docs, 6 darn/light, 4 darn/solid | three parts merged six minutes after filing; their decisions built by a later Sketch | dep-missing, dep-wrong, size-off, too-many-parts, work-missing |
| `recipe-build-from-sketch` | 11-28 | `9acc400f8` | 4 darn/light, 1 darn/solid | all landed | size-off |
| `landing-queue` | 11-28 | `9acc400f8` | 1 darn/light, 1 tapestry/solid | both landed; the batch plan took three fix rounds | size-off, too-large, wording |
| `pipelined-chain-planning` | 11-29 | `0a6fb8d38` | 2 darn/light, 5 darn/solid | all landed | recipe-profile, size-off |
| `recorded-llm-session-standin` | 11-29 | `0a6fb8d38` | 1 darn/docs, 2 darn/light, 1 jacquard/solid | the first part's run was cancelled at plan review and every part removed | none |
| `remote-gate-farm` | 11-29 | `0a6fb8d38` | 1 darn/docs, 6 darn/light, 2 darn/solid, 2 jacquard/solid | all 11 landed | cut-line, size-off, too-large |
| `full-autonomy-dobby-check` | 11-30 | `0a6fb8d38` | 3 darn/light, 1 darn/solid | all landed | too-many-parts, wording |
| `board-entry-claude-account` | 12-01 | `0a6fb8d38` | 4 darn/light, 3 darn/solid | four landed; three merged into them five minutes after filing | recipe-profile, too-many-parts |
| `fabric-engine-redesign` | 12-02 | `0a6fb8d38` | 1 darn/docs, 3 darn/light, 6 darn/solid | all ten landed; D1's targets missed | recipe-profile x2, size-off x2, work-missing |
| `test-package-time-budget` | 12-02 | `0a6fb8d38` | 2 darn/solid | both landed, set to `light` after filing | cut-line, dep-missing, recipe-profile |
| `claude-accounts-design` | 12-02 | `0a6fb8d38` | 6 darn/light, 2 darn/solid | all eight landed; 13 cold parts merged to eight before filing | dep-wrong, recipe-profile, too-many-parts |
| `recipe-config-by-recipe` | 12-02 | `8c2df4358` | 1 jacquard/solid | landed | none |
| `intake-under-full-autonomy` | 12-02 | `8c2df4358` | 4 darn/light, 1 darn/solid | all landed; two records replaced after filing for shared names | cut-line x2 |
| `autonomy-levels-rules` | 12-04 | `2b51379c9` | 1 jacquard/solid | landed | none |
| `full-autonomy-real-rules` | 12-05 | `2b51379c9` | 6 darn/light, 1 darn/solid | all landed; one clause of a part's `takes` unbuilt | work-missing |
| `python-support` | 12-05 | `2b51379c9` | 1 darn/docs, 6 darn/light | two landed; five stopped by the operator, then merged into two | dep-missing, too-many-parts |
| `language-as-config` | 12-05 | `2b51379c9` | 1 jacquard/solid | re-cut into three tasks 25 minutes after filing | dep-missing, too-large |
| `full-triage-agent` | 12-05 | `2b51379c9` | 1 darn/light, 1 darn/solid | both landed | none |
