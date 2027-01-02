# Raddle proposal-spec — how a Sketch splits into filed entries

> **Status: Contract — pinned.** This doc pins **proposal-format**: the proposal the raddle agent writes at `_lym/raddle/agent/proposal.yaml`, which `internal/raddleparser` parses and the `raddle` gate, `lym loom raddle-propose`, `lym loom raddle-approve` and Raddle-File check.
> It is `internal/raddleparser`'s own contract, kept as a durable Go-to-Go reference doc under `contracts/specs/`. The LLM-facing rules for the agent's work are pinned in the raddle stencil, which points here for the format and restates none of it.

## Producer and contract

The raddle agent of Raddle-Write writes the proposal.
It is checked by the gate of the `raddle` recipe, by `lym loom raddle-propose` and `lym loom raddle-approve`, and again by Raddle-File before it files; each check runs over `internal/raddleparser`, the proposal's sole parser.
The parser reads the Sketch's decision record through `internal/discussionparser`.

## File form

The file is one object in YAML's JSON-compatible flow form, so a JSON object is a valid proposal.
The reason: the sole parser imports the standard library and `internal/discussionparser` only, and neither holds a YAML decoder, while a JSON object is a valid YAML file.
The parser refuses an unknown key at any level and a file that is not one object, each with an error naming the key or the line and the way forward.

## Keys

The proposal holds these keys:

- `sketch` — the Sketch's slug, which is the slug of the run's own entry.
- `shape` — one of `tapestry`, `tasks`, `project`, `beam`.
- `project` — `{slug, title, type}`, present exactly when `shape` is `project` or `beam`, and absent otherwise.
  `type` is required: one of the board's type labels other than `sketch`, `user`, `dossier` and `chore`, the agent's pick of the kind of work, which is approved with the rest of the proposal.
- `board_checked` — a list of `{slug, revised}`, one per board entry the agent weighed.
  `revised` is the entry's `revised` stamp in RFC 3339, as `lym board list` prints it.
- `parts` — a list of parts.
- `order_departures` — optional, a list of `{parts, record_order, cost}`,
  one per place the parts' order departs from an order the Sketch's decision record states.
  `parts` holds the slugs of the parts concerned, `record_order` the order the record states with the decision id that states it,
  and `cost` what the departure costs, such as a saving that lands later.
  It is absent or empty when the order follows every order the record states.
- `settled_risks` — optional, a list of `{risk, landed}`, one per Open risks bullet of the record whose named tasks have all landed.
  `risk` is the bullet's whole text and `landed` the slugs of the tasks it names, each set in backticks in the bullet.
  No part carries a settled risk, and the operator reads it apart from the parts' open risks.
  It is absent or empty when no risk is settled.
- `parts_reason` — optional, why the split files more than three parts:
  for each part past the third, why it cannot merge into another.
  A part cut from another because their merge would exceed what one run builds states that it is cut by size.
  It is absent or empty when the split files three parts or fewer.
- `cost` — the proposal's cost.

A part holds:

- `slug` and `title`.
- `type` — a type label of the board's vocabulary, never `sketch`, `user`, `dossier` or `chore`: the board refuses those on a filed entry.
- `labels` — the module labels of the modules the part's own work changes, at least one, each listed once and each a module label of the board's vocabulary.
  A label the Sketch does not carry is allowed, since a split can find a module the Sketch's labels missed.
  Raddle-File files the part with its `type` and these labels, and the project with its `type` and every label its parts carry.
- `recipe` — `arras` or `darn`.
  A part is filed with its decision record, so a part that needs a plan names `arras`, which builds from that record, and never `tapestry`.
- `profile` — a profile of `profiles.yaml` that holds a block for that recipe,
  chosen as the section `## Profiles` of the text `lym board entry-types` prints says for a part of a discussed Sketch.
  The `cost_line` of an `arras` part with profile `solid` names the boundary as `crosses the <name> boundary`.
- `decisions` — the Sketch decision ids the part builds, such as `D3`.
- `packages` — a list of `{path, size}`, `size` the rough number of changed lines.
- `contract` — `{takes, delivers, exports}`, each a text.
- `depends_on` — part slugs, board slugs, or `<hub shortname>:<slug>` for an entry of the board of a hub `lym creel hubs` lists.
  An isolated board entry is never named, since the board refuses a dependency on one.
  Raddle-File files a wait on another hub's entry unchanged.
- `open_risks` and `criteria` — the Sketch's Open risks and Acceptance criteria bullets the part carries, each the bullet's whole text as the decision record holds it.
- `pattern_changes` — the PATTERN entry ids the part carries, as the Sketch's record names them.
- `pattern_clusters` — optional, a list of `{sketch_id, entry, text}`, one per carried change a live entry of `PATTERN.md` or `PATTERN.local.md` absorbs: `sketch_id` is the carried id, `entry` the live entry's id and `text` its whole new text.
  Raddle-File writes every record it files with that change as the bullet `` - `<entry>` — changes: <text> ``, whatever the Sketch's action was, so the Sketch's id never reaches the plan gate;
  a `background` change is the exception and takes no mapping.
  The Sketch's own record keeps its bullets.
- `expected_cost_usd` — a number, or null when a cell the figure rests on reads "too few runs".
- `cost_line` — one line saying what the figure rests on and why the part's split stands.
  It states the sum of the part's package sizes as `<N> changed lines`, `N` in digits with or without thousands commas.
  An `arras` part's line states why the part cannot be cut into at most four chained `darn` parts, as `not four darns: <why>`.

`cost` holds:

- `expected_usd` — a number, or null when a cell the figure rests on reads "too few runs".
- `line` — one line saying what the figure rests on.
  It states the run count, one run per part, as `<N> runs` with `N` in digits,
  and the fixed cost each run pays whatever its size.
  The run count is the first `<N> runs` the line states.
- `next_best` — `{split, expected_usd, line}`: the next-best split in one line, its expected cost and the line that says what that figure rests on.
- `cells` — the `lym report cost` cells both figures rest on, each `{recipe, profile, stored_record}`.
  An arras part is filed as discussed, so its cost rests on the arras cell with `stored_record` true,
  where `lym report cost` counts such runs.

Shape `tapestry` has exactly one part, which builds every decision.
Every filed slug, each part's and the project's, is new, and one the board's slug rules admit: free on the board and in the raddle store, and not the Sketch's.

## Checks

The parser and the checks name each finding by its check name, with the part, id, slug or entry it concerns.

The gate, `raddle-propose` and `raddle-approve` run the checks of the proposal alone, and Raddle-File runs them before it files:

- `sketch-mismatch` — a `sketch` that is not the slug of the run's own Sketch, which names the directory of the raddle store the filing writes.
- `decision-unbuilt` — a decision id of the record that no part builds.
- `decision-unknown` — a decision id a part builds that the record does not hold.
- `criterion-uncarried`, `risk-uncarried` — an Acceptance criterion or Open risk bullet of the record that no part carries;
  an Open risk bullet `settled_risks` lists is exempt.
- `criterion-unknown`, `risk-unknown` — a bullet a part carries that the record does not hold.
- `criterion-cut`, `risk-cut` — a carried text that is only the start of a record bullet, such as one that stops before the bullet's later paragraph; it is reported instead of `criterion-unknown` or `risk-unknown`.
- `risk-settled-invalid` — a `settled_risks` entry whose `risk` is no Open risks bullet of the record or is carried by a part too,
  whose `landed` is empty or lists a slug the bullet does not set in backticks,
  or whose bullet sets in backticks a task or project open on the board, the run's own entry aside.
  A task gone from the board passes as landed.
- `pattern-uncarried`, `pattern-shared` — a PATTERN change of the record that no part carries, or that two parts carry.
- `pattern-unknown` — a PATTERN id a part carries that the record's PATTERN changes do not hold.
- `pattern-cluster-invalid` — a `pattern_clusters` mapping of an id its part does not carry, a second mapping of one id, a mapping of an id whose background the record edits, or a `text` that is empty, spans lines or runs past the PATTERN rule-text cap.
- `pattern-cluster-unknown` — a mapping whose `entry` neither the worktree's `PATTERN.md` nor its `PATTERN.local.md` holds.
- `pattern-cluster-shared` — a mapping whose `entry` another mapping or another declared change claims, or has its background edited by the record.
- `criteria-miss-decision` — a part whose carried criteria do not name every decision id it builds, so its record would fail the discussion check.
- `carried-decision-unbuilt` — a carried criterion or risk that names a decision id neither the part nor a part on its `depends_on` path builds.
- `board-unchecked` — an open task or project, other than the run's own entry, that carries a module label the Sketch carries and is absent from `board_checked`.
- `depends-cycle` — a cycle in `depends_on`.
- `depends-unknown` — a `depends_on` that names no part, no board entry and no `board_checked` entry; a `board_checked` entry that is gone from the board passes as landed.
  A `<hub shortname>:<slug>` fails when it is malformed, when `lym creel hubs` does not list the hub,
  or when that hub's board does not read or holds no entry of the slug.
  Raddle-File checks only its form and its hub, since a done entry may have been pruned from that board by then.
  An entry removed without this board having seen it done is marked gone, and its wait stays until `lym board set-deps` drops it.
- `depends-landed` — a `depends_on` that names a task or project done on the board.
- `depends-isolated` — a `depends_on` that names an isolated entry of the board; the run's own entry is exempt, since the filing drops a dependency on it.
- `depends-missing` — a part that lists a package an open task on the board also changes, when no `depends_on` path from the part reaches that task, a path through a board task's own `depends_on` included, and the part's `cost_line` does not name its slug.
  A task changes the files its run in flight has changed since it forked, and the packages its part lists in another Sketch's approved proposal in the raddle store, a draft's included.
  A file changes a package when it lies directly in the package's directory.
  The run's own entry is never weighed.
- `packages-shared` — two parts with no `depends_on` path between them that list a common package.
- `recipe-invalid` — a recipe that is neither `arras` nor `darn`; for a part naming `tapestry` the finding names `arras` as the recipe of a part filed from a Sketch.
- `profile-unknown` — a profile that `profiles.yaml` does not hold, or holds without a block for the part's recipe.
- `profile-not-allowed` — a profile that section `## Profiles` gives no part of the recipe:
  for a `darn` part one other than `light` and `speed`, for an `arras` part one other than `light` and `solid`.
- `profile-boundary-unnamed` — an `arras` part with profile `solid` whose `cost_line` names no boundary as `crosses the <name> boundary`.
- `arras-unreasoned` — an `arras` part whose `cost_line` states no `not four darns: <why>`.
- `type-invalid` — a part's or the project's type that is not in the board's vocabulary, or is `sketch`, `user`, `dossier` or `chore`.
- `labels-missing` — a part with no module label.
- `label-unknown` — a part label that is not a module label of the board's vocabulary, a type label included.
- `label-duplicate` — a part that lists one module label more than once.
- `slug-taken` — a new slug already on the board or in the raddle store; the run's own entry is exempt, which `slug-sketch` judges.
- `slug-sketch` — a filed slug equal to the Sketch's.
- `slug-duplicate` — a slug that two filed entries share.
- `slug-invalid` — a filed slug the board's slug rules refuse: one over the board's slug length limit, the reserved `root`, one that does not match `[a-z][a-z0-9-]*`, the grammar of the names a run takes from it, or one the pair slug rule refuses, which `lym board` writes and pair creation apply; its way forward is a slug the board admits.
- `shape-invalid` — a `tapestry` shape with other than one part or with a part that does not build every decision, a `project` or `beam` shape with no project, or another shape with one.
- `cost-missing` — a missing proposal cost line or next-best cost line.
- `cost-line-sum` — a part whose `cost_line` states no `<N> changed lines` equal to the sum of its package sizes.
- `cost-runs` — a proposal whose `cost.line` states no `<N> runs`, or whose first `<N> runs` differs from its number of parts.
- `parts-over-bound` — a proposal of more than three parts with no `parts_reason`.
- `darn-over-size` — a `darn` part whose package sizes sum past 2,000 changed lines.

Raddle-File runs every check but `depends-landed`, `depends-missing`, `cost-line-sum`, `cost-runs`, `parts-over-bound`,
`profile-not-allowed`, `profile-boundary-unnamed` and `arras-unreasoned`,
which weigh the board, the cost lines, the part count and the profiles as the approval saw them.

The re-check against the board runs at `raddle-approve` and in Raddle-File, which runs it before its first step and again inside its board write.
It passes only when it names none of these failures:

- `revised-moved` — a `board_checked` entry still open whose `revised` stamp differs from the proposal's.
- `board-unchecked` — as above, whenever the entry was created or promoted.
- `slug-taken` — as above.

A `board_checked` entry that is done or gone from the board counts as landed: the re-check names it and does not fail on it, and Raddle-File drops a `depends_on` on one gone from the board.
The re-check skips a `board_checked` entry written `<hub shortname>:<slug>`, which it neither names as landed nor drops.

A Raddle-File retry whose board write landed but whose raddle store write did not finds every filed entry on the board and the stage holding the proposal's hash.
It skips the checks, the approval match and the re-check's failures, which would count the run's own filed slugs as taken, reads only the entries the re-check names as landed, and writes the store.
A proposal edited since is not skipped: the stage then holds another hash, and every check runs again.

## Approval hash

The approval hash is the SHA-256 of the proposal file's bytes, in hex.
`raddle-approve` records it, and in parent mode Raddle-File files only a proposal whose hash matches the recorded approval.
Auto mode files with no approval match.

## Example

```json
{
  "sketch": "usage-records",
  "shape": "tasks",
  "board_checked": [{"slug": "report-cost", "revised": "2026-11-04T09:30:00Z"}],
  "parts": [
    {
      "slug": "usage-writer",
      "title": "Usage record writer",
      "type": "feature",
      "labels": ["shed"],
      "recipe": "arras",
      "profile": "light",
      "decisions": ["D1", "D2"],
      "packages": [{"path": "internal/shedrun", "size": 120}],
      "contract": {"takes": "a session's usage reading", "delivers": "one record file per session", "exports": "WriteSessionUsage"},
      "depends_on": [],
      "open_risks": [],
      "criteria": ["D1 and D2: every session leaves one record file"],
      "pattern_changes": [],
      "expected_cost_usd": null,
      "cost_line": "the arras cell reads too few runs; 120 changed lines in one part, since the work changes a single package; not four darns: the writer and the cost report share the record's shape, which one plan fixes"
    }
  ],
  "cost": {
    "expected_usd": null,
    "line": "1 run of one arras part; its cell reads too few runs",
    "next_best": {"split": "two parts", "expected_usd": null, "line": "two arras parts; the same cell reads too few runs"},
    "cells": [{"recipe": "arras", "profile": "light", "stored_record": true}]
  }
}
```
