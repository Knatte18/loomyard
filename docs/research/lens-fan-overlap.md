# Lens overlap per fan, and whether the fans can shrink

```yaml
date: 2026-12-09
commit: 5c087b4b6
by: lens-fan-overlap, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the fix-code fan was cut to fix-code-correctness, fix-code-consistency and fix-proposal;
  fix-code-consistency keeps every check of fix-affected-set, which stays in the plan fixer fan.
  Every other fan stays as it is.
```

Every review, fix and writer fan forks one session per lens.
This study reads which findings each lens raised over one week of runs,
which of them another lens of the same fan also raised, and which survived.
From that it judges whether fewer lenses would find what each fan finds today.
No lens, fan or code changed.

## Findings

- **No fan has a lens whose surviving findings the others also find.**
  In every fan, each lens raised surviving findings that no other lens of its fan raised.
  Dropping any lens loses findings that survived, unless a rewritten text of another lens picks them up.
  These records cannot show whether one would.
- **Overlap is highest in `review-discussion`, at 39% of lens findings, and lowest in `review-code`, at 6%.**
  In `review-discussion` every lens still raised 14 to 40 surviving findings alone, 10 to 23 of them BLOCKING or MEDIUM.
- **`fix-code` is the one fan the findings let shrink: from four lenses to three.**
  `fix-affected-set` raised 4 surviving findings alone over 32 fixer rounds, all LOW, and no gating one.
  Folding its set re-run into a code-only consistency lens cuts one fork in four from every Code-Review fixer round.
- **More than half of the `fix-code` forks find nothing:** 69 of 128.
  `review-code` forks find nothing in 32 of 96.
  No discussion or plan review fork, and no writer fork, came back empty.
- **The darn writer's subagents are no lens fan and cannot be cut this way.**
  Each takes its own share of the work, so no two of them can raise the same finding.

## Sample and method

- Source: the archive tags of the records repository for runs of 2026-12-02 to 2026-12-08, 40 runs in all (`runs.txt`).
  `unpack-runs.sh` unpacks their review, discussion, plan and arbiter records.
- The discussion fans run only in motif runs, whose product is the decision record, not a landing.
  Their sample is the 11 motif runs of the week whose Discussion-Review ran a lens fan,
  each at the archive it took when the record was approved.
- The plan fans ran in 6 runs that week: the 5 landed runs with a lens-fanned Plan-Review,
  and `keep-landed-run-records`, whose run stopped before it landed.
  It stays in so that `twill-plan` reaches five runs; it is the fifth.
- The code fans' sample is 23 landed code-only runs, spaced evenly in date order over the 335 such runs of the week,
  and the plan runs' Code-Review.
  A run whose Code-Review ran solo adds fixer rounds but no `review-code` round,
  so `review-code` covers 24 runs and `fix-code` 26.
- A fan round is counted only where its forks left lens files; a round that ran solo is not.
  Discussion-Review ran the fan in its first two rounds, as this hub's `motif.discussion.reviewer_fan` sets;
  Plan-Review and Code-Review ran it in round one only.
- One judging agent per batch of runs, on `claude-sonnet-5-5`,
  read every lens file of a round and the file that merges them.
  It listed each distinct finding once, with every lens that raised it and whether it survived.
  `judge-brief.md` holds its rules.
  `items.tsv` joins its tables, and `tally.py` produces every figure here: `python3 -I tally.py`.
- A finding survived:
  - in a review fan, when the round kept it and the fixer fixed it,
    or the bouncer or an arbiter carried it, ruled it in or left it to the parent as a real question;
  - in a fix fan, when the fixer changed something for it;
  - in a writer fan, when the writer fixed it.
  It did not survive when the handler rejected it, a dispute of it was upheld or an arbiter ruled it out.
- Gating is BLOCKING or MEDIUM, at the bouncer's severity where it relabelled one.
  Writer fans rarely give a severity, so their gating counts are lower bounds.

## Overlap and survival per fan

| fan | runs | rounds | lens findings | raised by 2+ lenses | surviving | forks that found nothing |
|---|---|---|---|---|---|---|
| `review-code` | 24 | 24 | 128 | 8 (6%) | 98 | 32 of 96 |
| `review-plan` | 6 | 6 | 47 | 8 (17%) | 42 | 0 of 18 |
| `review-discussion` | 11 | 22 | 245 | 95 (39%) | 173 | 0 of 88 |
| `fix-code` | 26 | 32 | 73 | 22 (30%) | 57 | 69 of 128 |
| `fix-plan` | 6 | 11 | 36 | 5 (14%) | 36 | 20 of 44 |
| `fix-discussion` | 11 | 24 | 155 | 25 (16%) | 154 | 8 of 96 |
| `twill-discussion` | 11 | 11 | 317 | 74 (23%) | 301 | 0 of 66 |
| `twill-plan` | 5 | 5 | 166 | 29 (17%) | 152 | 0 of 25 |

The handler of a review fan raised further findings no lens raised:
15 in `review-code`, 36 in `review-discussion` and 13 in `review-plan`.
They are outside the lens counts, since no change to the lenses touches them.

In the per-lens tables, a finding is counted once for each lens that raised it.
**alone** counts the surviving findings no other lens of the fan raised, which a fan without that lens would have lost;
**gating alone** counts those of them that are gating.
**Best k** is the subset of k lenses that covers the most surviving lens findings,
with gating findings covered as the tie-break.

### `review-code`

| lens | findings | shared | surviving | alone | gating alone |
|---|---|---|---|---|---|
| `code-correctness` | 46 | 4 | 37 | 35 | 9 |
| `code-affected-set` | 35 | 5 | 32 | 27 | 5 |
| `code-tests` | 31 | 1 | 17 | 16 | 10 |
| `code-scope` | 25 | 7 | 19 | 14 | 10 |

Best 3: `code-affected-set`, `code-correctness`, `code-tests`, covering 84 of 98 surviving and 28 of 38 gating.

**Stay as it is.** The four lenses barely overlap: 8 findings of 128 came from two lenses or more.
Each lens raised at least 14 surviving findings alone,
and `code-scope` and `code-tests`, the two with the fewest, raised 10 gating ones alone each.
No rewrite of three texts can take over a fourth lens's work when the four share almost nothing now.

### `review-plan`

| lens | findings | shared | surviving | alone | gating alone |
|---|---|---|---|---|---|
| `guard-reach` | 20 | 3 | 17 | 15 | 10 |
| `affected-set` | 18 | 7 | 16 | 10 | 4 |
| `repo-invariants` | 18 | 7 | 16 | 10 | 7 |

Best 2: `guard-reach`, `repo-invariants`, covering 32 of 42 surviving and 21 of 25 gating.

**Stay as it is.** Each of the three lenses raised 10 to 15 surviving findings alone in six rounds,
4 to 10 of them gating.

### `review-discussion`

| lens | findings | shared | surviving | alone | gating alone |
|---|---|---|---|---|---|
| `bound-breaker` | 142 | 79 | 106 | 40 | 23 |
| `interactions` | 99 | 63 | 79 | 23 | 14 |
| `walkthrough` | 100 | 73 | 78 | 18 | 14 |
| `existing-paths` | 69 | 45 | 53 | 14 | 10 |

Best 3: `bound-breaker`, `interactions`, `walkthrough`, covering 159 of 173 surviving and 116 of 126 gating.

**Stay as it is.** This is the fan with the most overlap:
95 of its 245 lens findings came from two lenses or more, and 45 of the 69 from `existing-paths`.
Yet dropping `existing-paths`, the lens with the fewest findings alone,
would have lost 14 surviving findings, 10 of them gating, over 22 rounds.
That is about one gating finding every two rounds in the segment whose misses cost the most later.
A rewritten `bound-breaker` that also traces every existing path over the state a decision changes might find them,
but only a bench can show it.
The 14 include a migration that misses a machine-local file,
an in-process hand-off that breaks a seam's error contract, and a red-first run through a linked `.venv`.
`items.tsv` lists all 14: the `review-discussion` rows whose `lenses` is `existing-paths` alone.

### `fix-code`

| lens | findings | shared | surviving | alone | gating alone | forks that found nothing |
|---|---|---|---|---|---|---|
| `fix-consistency` | 37 | 15 | 36 | 21 | 2 | 15 of 32 |
| `fix-proposal` | 29 | 14 | 21 | 10 | 2 | 16 of 32 |
| `fix-affected-set` | 18 | 10 | 14 | 4 | 0 | 18 of 32 |
| `fix-code-correctness` | 17 | 11 | 11 | 3 | 2 | 20 of 32 |

Best 3: `fix-affected-set`, `fix-consistency`, `fix-proposal`, covering 54 of 57 surviving and 13 of 15 gating.
That subset drops `fix-code-correctness`, which raised 2 gating findings alone;
dropping `fix-affected-set` instead loses one more finding but no gating one.

**Shrink to three lenses: `fix-code-correctness`, `fix-code-consistency`, `fix-proposal`.**
`fix-affected-set` raised 14 surviving findings, 10 of them also raised by another lens.
The 4 it raised alone are all LOW:

- `dotnet-clr-crash-cause`: a commit missing from the description's changes table;
- `fabric-branch-and-handle`: `docs/overview.md`'s removal text leaves out the own-branch removal;
- `implementer-batch-progress`: `docs/overview.md`'s dobby summary line still omits the batch lines;
- `gocache-trim-auto`: no test reaches `MachineLandings`' any-parent read.

Three of the four are a twin left unchanged elsewhere, which `fix-consistency` already asks for.
The new lens `fix-code-consistency` takes over the set re-run of `fix-affected-set` for Code-Review alone.
`fix-consistency` and `fix-affected-set` stay as they are for the plan and discussion fixers,
whose figures do not support a cut:

```yaml
fix-code-consistency: |
  Own the agreement of the change set with its surroundings and the sets
  it had to cover. Check that every sibling caller, test, doc or
  cross-reference the changed code touches or depends on still agrees with
  it, and look for a change made in one place whose twin elsewhere was left
  as it was. For each finding whose premise is a set, tests, callers, docs
  or sites under one key, rerun the finding's own search with one tool call
  per finding, most severe findings first, and check the fix covers every
  member, not only those the review named. Your list: each finding whose
  set you left unchecked.
```

```yaml
fix-code:
  - fix-code-correctness
  - fix-code-consistency
  - fix-proposal
```

The forks of one fixer round drop from 4 to 3.
The Code-Review fixers' forks cost $296.93 in the week of [spend-2026-12-02](tokens/spend-2026-12-02/report.md).
A quarter of that, about $74 a week or 1.3% of all spend, is the most the cut saves,
since the merged lens does more work per fork.
If the merged lens misses what `fix-affected-set` found alone,
the cost is the four LOW findings above, about one every eight fixer rounds.

### `fix-plan`

| lens | findings | shared | surviving | alone | gating alone | forks that found nothing |
|---|---|---|---|---|---|---|
| `fix-consistency` | 14 | 2 | 14 | 12 | 3 | 4 of 11 |
| `fix-proposal` | 12 | 4 | 12 | 8 | 4 | 3 of 11 |
| `fix-claims` | 11 | 3 | 11 | 8 | 4 | 6 of 11 |
| `fix-affected-set` | 5 | 2 | 5 | 3 | 2 | 7 of 11 |

Best 3: `fix-claims`, `fix-consistency`, `fix-proposal`, covering 33 of 36 surviving and 15 of 17 gating.

**Stay as it is.** `fix-affected-set` finds little here too, but 2 of its 3 findings alone were gating:
a BLOCKING file-length ratchet set missing two files (`autonomy-table`),
and an unguarded anchor read (`area-seccomp-core`).
Its 11 rounds come from six runs.
The same merge as in `fix-code` is a candidate once more plan runs show whether its gating finds repeat.

### `fix-discussion`

| lens | findings | shared | surviving | alone | gating alone |
|---|---|---|---|---|---|
| `fix-consistency` | 61 | 11 | 61 | 50 | 8 |
| `fix-proposal` | 49 | 18 | 48 | 30 | 20 |
| `fix-way-forward` | 41 | 13 | 41 | 28 | 11 |
| `fix-claims` | 36 | 15 | 36 | 21 | 6 |

Best 3: `fix-consistency`, `fix-proposal`, `fix-way-forward`, covering 133 of 154 surviving and 58 of 64 gating.

**Stay as it is.** Overlap is low, every finding but one survived,
and each lens raised at least 21 surviving findings alone.

### `twill-discussion`

| lens | findings | shared | surviving | alone | gating alone |
|---|---|---|---|---|---|
| `bound-breaker` | 91 | 46 | 89 | 43 | 10 |
| `leanness` | 86 | 6 | 78 | 72 | 3 |
| `interactions` | 84 | 50 | 84 | 34 | 5 |
| `walkthrough` | 71 | 48 | 71 | 23 | 7 |
| `existing-paths` | 65 | 31 | 63 | 32 | 7 |
| `board-scope` | 30 | 3 | 26 | 23 | 2 |

Best 5: every lens but `board-scope`, covering 278 of 301 surviving and 55 of 57 gating.

**Stay as it is.** `walkthrough` overlaps most, with 48 of its 71 findings shared,
yet it still raised 23 surviving findings alone, 7 of them gating.
`board-scope` raised the fewest but owns the one check no other lens makes, the record against the board and its peers.

### `twill-plan`

| lens | findings | shared | surviving | alone | gating alone |
|---|---|---|---|---|---|
| `coverage` | 55 | 16 | 47 | 31 | 21 |
| `row-validity` | 46 | 13 | 44 | 31 | 12 |
| `way-forward` | 40 | 10 | 39 | 29 | 7 |
| `forced-edits` | 29 | 4 | 27 | 23 | 7 |
| `guard-reach` | 29 | 19 | 28 | 9 | 4 |

Best 4: every lens but `guard-reach`, covering 143 of 152 surviving and 74 of 78 gating.

**Stay as it is.** `guard-reach` overlaps most, with 19 of its 29 findings shared, mostly with `way-forward`.
Its 9 findings alone include 3 BLOCKING ones in two of the five runs.
Among them are a lock cycle in `area-seccomp-core`,
and exceptions that applied only once a record held a kept tip in `keep-landed-run-records`.
Folding it into `way-forward` is the candidate here, but five runs cannot show that the merged lens keeps those.

## The darn writer's subagents

The darn writer hands lookups and per-package edits it has already decided to `general-purpose` subagents,
each owning its own files.
They are no lens fan: no two of them look at the same thing,
so none raises a finding another raises, and they leave no findings to compare.
Their cost, $327.14 of forks under the `darn` role in the spend week,
buys work the writer would otherwise do in its own, longer context.
Cutting them is a question of cost per edit, which this study does not measure, not one of overlap.

## Limits

- One agent judged each run, with no second judge; matching two findings as one defect is a judgement.
- A judge credited a lens with a finding it raised as a side remark outside its emphasis, as each lens text invites.
- Survival is what the records show, not whether the finding was right:
  a fix the fixer made to a wrong finding counts as surviving.
- The plan fans rest on 5 or 6 runs, the discussion fans on 11.
- A rewritten lens text can only be judged by running it;
  every loss given here is for a fan without the lens and with today's texts.

## Files

| File | Content |
|---|---|
| `lens-fan-overlap/runs.txt` | the 40 archive tags read |
| `lens-fan-overlap/unpack-runs.sh` | unpacks their records |
| `lens-fan-overlap/judge-brief.md` | the rules each judging agent followed |
| `lens-fan-overlap/items.tsv` | one row per distinct finding, and one per fork that found nothing |
| `lens-fan-overlap/tally.py` | every count and best subset in this report |
