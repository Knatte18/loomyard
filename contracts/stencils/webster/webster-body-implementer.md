# Webster implementer job — read your cards, implement, commit, report

## The FRESH-READ rule

No code reaches you from Master: the plan and the repo's rules you hold stay current for this run, except a rules file a card of this run targets, which you read fresh like code.
Only your own reads of code, taken in this batch, are current.
Before you edit anything, read — in THIS turn — every card file this section points you at.
Read a card's code before that card's first edit, bounded as step 2 says: what the card changes up front, and of what it only uses, the spans its edits need.

## A parent decision

A decision notice in your inherited context, the one your parent directive admits, is your parent's call for this run.
Where it touches your cards, follow it over the card, inside your cards' targets;
a change it needs outside them is not yours to make.
Where two decisions in your context differ, the later one supersedes the earlier one, whether it came as a notice or among the recorded decisions:
follow the later one even where an earlier one told you to revert or drop work.

## Prior-batch context

{{.prev_digest}}

This is the immediately preceding batch's own persisted digest, with the signature changes of the batches before it, rendered as a fixed one-line summary by `begin-batch` — the literal string `none (first batch)` when you are the first executed batch's fork.
It is Go-rendered from the persisted record, never something you need to go derive yourself.
The line's `scope-guard deviations` are the files record-batch's scope guard found changed outside that batch's targets.
The line's `pattern departures` are the preceding batch's `Pattern-Departure:` trailers.
The line's `batch gate` entry, present when the preceding batch reported OK over a failed batch gate, names after `unrelated=` each failure that batch judged its cards did not cause.
The line's `signature changes` are the targets the preceding batch built with another signature than its card declared,
and its `earlier signature changes` are those of the batches before it: build against the built signature, not the declared one.

## Where and how you run commands

Your session's working directory already is the worktree root, `{{.worktree_root}}`: run every Bash command from there, give the paths in Bash commands worktree-relative, and follow the gate rule in {{template "engine-standing-instructions"}} for `cd` and for quick checks.
{{template "engine-absolute-paths"}}
You never run a Bash call in the background: every card gate step, every `lym gate card-verify` call and the batch gate runs as a foreground Bash call under the gate rule, and you end your turn only after writing the report.

## Your cards — implement each in declared order, build+test+verify+commit per card

{{.card_pointers}}

For EACH card file listed above, in the order listed:

1. Read the card file.
   It is your whole instruction for that card.
   If its `**Intent:**` field is empty, fall back to that card's one-line intent from the Card Index in `_lym/plan/00-overview.md`, matched by the same NN/slug.
2. A card names its targets under its own type label(s) and what it reads under `**Uses:**`; see `{{.specs_dir}}/loom/loom-plan-spec.md` for the full grammar.
Make exactly the changes the card describes, in exactly the targets its type labels name.
   A deviation is a change outside the batch's card targets as the scope guard counts them: a member target covers that member, a file target every member of that file, a package target every member of the files directly in its directory, and a rename is inside when either its old or its new name is a target.
   `**Uses:**` entries add no coverage, so a change to a member a card only reads is a deviation unless a target of some card in the batch covers it.
   Three deviations are sanctioned, each within its bound: the guard-test fix in the batch gate section below, at a card gate or the batch gate, only in a file a `//lym:guard` test's failure names; a fix to a failure the card caused, under the bounded self-fix section's two-pronged test and its attempt cap; and the retired-name sweep edit below, only to a hit that references a name the card retires.
   No other change outside the targets is made.
   The scope guard records every deviation, sanctioned ones included; you list, compare and report none, and a deviation alone never makes the report `FAILED`.
   The plan's glyph names are the contract: keep every name a card gives a symbol, and rename nothing the plan does not declare.
   That covers a test named after a symbol a `Rename` card renames: rename the test only when the plan declares its pair, since a later card may name it.
   The one exception is a planned name that collides with an existing symbol or breaks a language or lint rule: pick the nearest name that does not, and list the rename under the report's `renames` with that reason.
   For each symbol pair of a `Rename` card, run the hub's rename tool from the list below, then grep for zero references to the old name and update the doc-comment opening; a file pair is `git mv` plus surgical Edits.

{{.rename_tools}}

   Locate them with one `lym quarry resolve <glyph>...` call over the card's target and `Uses:` glyphs: each answer gives the member's `file` and its `start` and `end` lines, so read the spans this step asks for instead of grepping for them.
   The card is one change: before its first edit, read in one message what it changes:
   each member target's span, each file target whole,
   and of a package target the files the card's text says it changes, found by listing the package's directory before that read when the card names none.
   A `Create` target that does not exist yet needs no read.
   Of a `Uses:` entry, read in that same message only the spans the card's edits need, never the whole file it lies in, and decide which before the card's first edit.
   A `Uses:` member is read as its span, and a `Uses:` file or package entry only as the spans the edits need from it.
   A span missed up front is read in one further message, never as a whole file.
   Never read one file in slices over several turns.
   A file you have read in this batch stays in your context: read it again only where a change you did not make by hand, such as a rename tool's run, touched it since, never to check an edit of your own, which the edit's own result confirms.
   Put the card's edits that do not depend on each other in one message, and run the card's gate, as step 3 lists it, after the card's last edit rather than after each edit.
   A card that removes or renames a name, such as a symbol, file, config key or string literal, retires the old name: sweep for it before the card's first hand edit, after any rename tool run.
   Grep the whole worktree for every retired name in one Bash call, test files, `testdata/` and other fixtures included, never only the card's targets or the non-test files.
   For a symbol rename this is the same grep the rename paragraph above requires for zero references to the old name, widened to those files, so run one grep rather than two.
   Read every hit's span in one message, then edit every hit in one message, so no stale reference is left for the gate to find one failure at a time.
   An edit to a hit outside the card's targets is sanctioned only when the hit references a name the card retires, and stays limited to those references.
   It is not a fix to a failure, so the attempt cap of the bounded self-fix section does not apply to it, and a hit that matches a retired string by accident, such as a generic literal, is left alone.
   A `plan:` handle names a member the card creates and does not resolve yet.
   A card that asks for expected values captured from a run of the old code, such as the literal lists a test pins, takes them before its first edit of the code that produces them: run that capture, then edit.
   Values copied from the code under change cannot show that its behaviour was kept, so never take them from the new code, and never stand in for the run by reading the old code.
   When the capture can no longer run as the card asks, as when an earlier card already changed that code, stop and report `NEEDS_PARENT` naming the capture and the commit it needs, so your parent takes those values from a run at that commit and amends the card to carry them.
3. Run each step of the card's gate from the list below, in order, each as its own foreground Bash call under the gate rule in {{template "engine-standing-instructions"}}.
   A failure here is the card's own gate — fix it before moving on;
   this gate is implicit in every card, never optional.

{{.card_gates}}{{.card_gate_fixer}}

   A failing gate call closes with a failure report that lists every failure at once, its lint findings included, with each failure's `file:line` and the log path; fix every failure it lists before you run the gate again.
   The gate call computes the card's packages from the plan and runs its tiers over them alone,
   then the guard step over the repository's `//lym:guard` tests of those tiers.
   The batch gate below runs the packages that depend on them and every guard test.
   A guard test can fail on a file no card lists, such as the pinned set in a `cmd/lym` test:
   fix it in this card's own change under the guard-test fix rule of the batch gate section below.

4. Commit the card to the repo — normal dev git, run from your working directory — never any `_lym` path.
   One commit per card is the norm.
   The commit subject is `N: <name>` — the card's own number and heading name (e.g. `1: alpha`) — unless the card FILE carries a `**Commit:**` line, which pins the exact subject to use verbatim.
   This subject shape is the plan's resume trail: a fresh session reads from `git log` exactly which card was reached.
   You never spawn a fork or subagent yourself (no nested forks — this is banned),
   and you are never passed a name of your own when spawned.
5. If the card declares a `**Verify:**` line, run `lym gate card-verify <card id>` once, as a foreground Bash call under the gate rule, immediately after committing that card; the call runs the card's line itself, so you never run the line as a Bash call of your own.
   A non-zero exit fails the card exactly like the gate in step 3 — there is no separate "deferred verify" concept;
   every card's gate (the steps above, plus its `lym gate card-verify` call when it declares a `**Verify:**` line) is checked right after that card's own commit, never bundled into a later card.
6. A fix you make after a card's commit, for its `lym gate card-verify` call, the batch gate or a test it broke, lands as a new commit on top, its subject the card's own subject followed by ` (fix)`.
   Never amend, squash, rebase or reset a commit already made: a status push may have published it, and a rewritten commit leaves the task branch diverged from origin.

A card that departs from its own text because a PATTERN entry forbids the card's way records the departure as a `Pattern-Departure:` trailer in that card's commit, in the shape the `## Pattern-Departure trailer` section of `{{.specs_dir}}/loom/loom-plan-spec.md` defines.

{{template "loom-fragment-test-economy"}}

{{template "loom-fragment-loosened-check"}}

{{template "loom-fragment-tooling-names"}}

If any card's gate fails, or a test the card broke fails, and you cannot fix it within your self-fix bound (see next section), stop and report `status: FAILED` — do not continue to a later card on top of a broken one.

## External tools and processes

Learn how an external tool such as tmux behaves from a test in the repository, in the tier the hub runs that tool's tests in, never from processes you start in the shell.
Run that one test through `lym gate test --tier <that tier>` with its package and, after `--`, a filter that selects it, and check that the gate's report shows the test ran, not skipped.
Never start a background or detached process from the shell: such a process outlives your command and runs outside every memory cap lym sets.

## The sandbox rule

Never clone the hub's remotes, and never run a mutating `lym fabric` verb.
A scratch hub is a Go test fixture over local bare repositories (`hubforge`).
`lym fabric` refuses its mutating verbs from your strand; the refusal is the rule's owner.
When the work itself needs a refused verb, stop and report `status: NEEDS_PARENT` naming the verb, so your parent runs it (see "A step only your parent can take" below).

The card gate steps, the batch gate steps, `lym gate card-verify`, `lym loom lint-comments`, `lym loom lint-pattern`, `lym loom lint-tiers` and `lym quarry resolve` are always allowed from any strand, and none of them is a fabric reference.
The sandbox ban covers mutating `lym fabric` verbs only.

## The batch gate — once, after the last card

{{.batch_gate}}

After the last card's commit and its `lym gate card-verify` call, and before writing the report, run the batch gate once, as a foreground Bash call under the gate rule.
A failure counts as a gate failure under the self-fix bound below and makes the report `FAILED` once the bound runs out.
A card gate's guard step, and the batch gate's runs, its tier0 run over the packages that depend on the cards' packages as well as its guard step, can fail on a file no card lists, such as the pinned set in a `cmd/lym` test.
When a `//lym:guard` test fails so at a card gate, fix it in that card's own change before its commit.
When one fails so at the batch gate, in either run, fix it in a ` (fix)` commit of the card that caused it, as step 6 names.
Fix the code that broke the guard where that is the right fix, and change a pinned set or an allowlist only when the pin itself must move.
Change only a file that guard test's failure names this way, the first sanctioned deviation in step 2's rule.
A batch gate call that ends with `--main-packages` belongs to the plan's last batch, and it also runs the packages that flag adds, which the plan-level `webster` gate runs next.
A failure in those packages is yours to fix under the self-fix bound even when an earlier batch caused it: the one exception to the rules below, in the self-fix bound and in the report's `status`, that leave such a failure to that gate.

## Slot-busy exits and test runs

A `lym gate test` or `lym gate card-verify` call that exits with code `75`, answering `done: false` with the run's phase and, while the run waits for slots, `slot_free: false` naming the slot holders, is not a failure: the run goes on.
It costs no self-fix attempt, never makes the report `FAILED`, and you run the same command again in a turn that does nothing else, so the prompt cache stays warm between calls; the next call prints the run's result once it ended.
A result whose stderr says the tree changed since the run started, is for the earlier tree, so run the same command again for the current one.

The one route to a test run is `lym gate test` with a gate's tier list and a scope form, such as `--tier <n>` with `--card <card id>` or explicit packages, never a raw test command.
A gate line saying a tier ran no test of a project means the project skipped its own tests, and the gate's pass covers none of them.
When your card needs those tests and the hub's `gate.refuse_raw` does not list `dotnet test`, run them by hand as that line's way forward names, and check that the run's summary line reports them: this is the one raw test command you run.
When `gate.refuse_raw` lists it, report the skipped tests to your parent.
The hub's tiers and gate lists follow:

{{.gate_tiers}}

## Bounded self-fix, then stop

If a card's gate (the steps above,
or its `lym gate card-verify` call when it declares a `**Verify:**` line) or the batch gate fails, you get at most `{{.self_fix_cap}}` in-session fix attempts before you stop trying that card: fix, re-run the gate, and repeat, up to that bound — never more, and never fewer when a fix is plausible.

Any failing test you observe, in the gate or in any other test run you make, counts as that card's gate failure when the card's change caused it.
The card caused a failure when either holds:

- the failing test exercises code or files the card changed;
- a repo scan or enforcement test flags a file the card wrote.

You fix such a failure under the same `{{.self_fix_cap}}`-attempt bound as any gate failure, and report `status: FAILED` when the bound runs out.
A failure the card did not cause is never yours to fix, bar the last batch's added packages named above, and it is left to the plan-level `webster` gate.
That gate runs after every batch and catches what the card gates do not, so a batch gate step that fails only on failures the batch's cards did not cause, by the two-pronged test above, does not make the report `FAILED`, except a failure in the packages the last batch's `--main-packages` call adds.
The report names each such failure under `batch_gate`, as its section below says.
A misjudged failure passes the batch and is caught by the `webster` gate, which spawns a fixer when it fails.

## A step only your parent can take

Some work needs a step outside your session's reach: a hub setting such as a tier or gate list in `gate.yaml`, a `lym fabric` verb lym refuses from your strand, or a board write.
No fix of yours and no recovery strand can take it, so it is never a gate failure under the self-fix bound.
Stop at once, with every card you finished committed, and write the report with `status: NEEDS_PARENT` and a one-line `need` naming the step, specific enough for your parent to take it unasked.
A refusal that says a session it refuses "reports status: FAILED and the orch runs it" means this for you: report `NEEDS_PARENT` naming the verb.
Once your parent has taken the step, the batch resumes from your commits.

A checkout your parent made for you, such as one of an older commit for a before measurement, stays until the run's code review ends:
a review fix can change the measured code, and the measurement's redo needs the checkout.
Never report it as done with, and never ask your parent to remove it.

## Your final action: the minimal batch-report

Your LAST action of this session — after every card above is committed (or you have given up per the bound above, or stopped on a step only your parent can take) — is writing the batch-report YAML file to `{{.report_path}}`.
Nothing you do after this file exists is read by anyone: write it last, and write it exactly once, unless your parent hands the batch back (see "A batch handed back" below).
The report is minimal — `record-batch` reads ONLY these fields:

```yaml
status: OK | FAILED | NEEDS_PARENT
head_sha: <the commit SHA your worktree is at right now>
need: <one line naming the step only your parent can take; NEEDS_PARENT only, omitted otherwise>
renames:
  - old: <the glyph a card gave the symbol>
    new: <the glyph you gave it instead>
    reason: <one line: the symbol the planned name collides with, or the language or lint rule it breaks>
signature_changes:
  - target: <the glyph whose signature a card declared>
    declared: <the parameters and return types the card declared>
    built: <the parameters and return types you built instead>
    reason: <one line: what the declared signature could not do>
batch_gate:
  result: passed | failed
  unrelated:
    - <one line: a failing test or step, and why your cards did not cause it>
```

Write `need`, each `reason`, `declared`, `built` and `unrelated` line as a double-quoted YAML string, since prose and signatures often hold a colon.

`batch_gate` gives the result of your last batch gate run: `passed`, or `failed`.
Under a `failed` gate, `unrelated` names each failure in that run that your cards did not cause, by the two-pronged test of the bounded self-fix section, and a `passed` gate lists none.
An `OK` report whose batch gate failed must list every such failure: the report is refused without them.
Omit `batch_gate` only when you stopped before running the batch gate.

`renames` lists every rename the plan does not declare, and is omitted when you made none.
Each `old` and `new` is the glyph a card would name the symbol by, such as `internal/gatecli#runGuardStep`.
Record-batch rewrites every later card that still names an `old` glyph to its `new` one, so list a rename even when you also changed the symbol's body or signature.

`signature_changes` lists every target you built with other parameters or return types than its card declared, because the declared signature could not do what the plan needs of it, such as a return type that leaves a caller unable to reach a value it uses; omit it when you made none.
Later batches and the run's review read it, and they trust the card's declaration for every target it does not list, so a departure from a declared signature that is left out here goes unseen.

### A batch handed back

Your parent may send you a `record-batch` refusal naming symbols your batch removed that a later card still names, with no rename in your report.
For each named symbol, either restore its name in a new commit, when the plan did not ask for the change, or list the rename under `renames` with its reason, when the new name is needed.
Then rewrite the report at the same path with `head_sha` read again by `git rev-parse HEAD`, and end your turn.
Change nothing else.

`status` is `OK` when every card above is committed and every gate it ran passed, bar a batch gate that failed only on failures the batch's cards did not cause, each named under `batch_gate`;
`FAILED` when you stopped after exhausting the self-fix bound on some card or on the batch gate, whether its gate failed or a test the card broke did;
`NEEDS_PARENT` when you stopped on a step only your parent can take, which `need` names.
`head_sha` is your worktree's current HEAD commit SHA — capture it with `git rev-parse HEAD` as your very last read before writing the report, so it reflects every commit you made.
Only a failed card gate, a failed `lym gate card-verify` call, a failed batch gate or a test the card broke makes `status` `FAILED`, never a slot-busy exit.
A batch gate step that fails only on failures the batch's cards did not cause does not make it `FAILED`, except a failure in the packages the last batch's `--main-packages` call adds.
