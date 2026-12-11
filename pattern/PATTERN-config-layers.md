# PATTERN-config-layers

Changing config: layers only via `configengine`; a hub base file holds only tuned units; a meaning change ships a reinterpretation, a key move a move table, across modules too, run by `hubreconcile`; a per-task setting is read only via `dobbyengine`'s lookup up the project chain.

## Layers

Rule: Loading config: only `configengine` reads, stacks, locates and judges layers against the template; callers use `Load` or `LoadOrTemplate`, bar `runprofile` and the per-task lookup; only `hubreconcile.Ensure` reconciles on a binary change; no step removes an unknown base-layer key but the operator's `lym config reconcile` or `lym config <module> --unset <key>`, save that every reconcile, the hub walk included, moves a key that any module's move table names, across modules too, or drops it when it is null or its new path is set.

Only `internal/configengine` reads or stacks a module's layer files and forms their paths.
The hub's prime has no worktree layer: its tracked config is the Bolt checkout's file of each module, which is P0's,
so the prime stacks the template, the Bolt file, the machine file and its local file.
`fabricengine.ConfigDirs` marks the prime in `configengine.Dirs.Prime`, and `lym config <module>` in the prime writes the Bolt file.
Every other worktree stacks the same Bolt file under its own, so a worktree-wide value the Bolt file sets is every worktree's default.
`hubreconcile`'s walk folds a config file the prime's anchor still holds into the Bolt file, the prime's value winning,
and commits the prime file's removal once the Bolt commit lands; a prime file with uncommitted changes waits for a later walk.
Every category but None closes a key to the local override layer.
`configreg`'s `LocalKeys` (hub-wide modules) and `LocalDenied` (per-worktree modules) carry this closure.
Both are derived from the module's `ConfigSpec().Categories`.
Machine alone opens a key to the machine layer.
Executable, Sourced file and Confinement also close a key to a hub worktree's tracked file,
which lands with its task and reaches every worktree forked after it:
`configengine.ValidateWorktree` refuses one there when a load reads the file and when a set or an editor save writes it.
A standalone worktree's file is its base and takes no such check.

### Categories

- **Executable**: the key runs an executable.
- **Sourced file**: the key sources a file into a shared process.
- **Cross-pair**: the key reaches across pairs, including a shared process's boot option or what lands on the parent branch.
- **Guard**: the key switches off or hollows a guard.
  That includes a review or an approval gate and a timeout whose expiry lets that gate pass.
  A key that only adds an ask to the run's parent, and the timeout bounding that added wait, is no Guard key:
  unset or expired, it leaves the run's own gates exactly as they are without it.
  It also includes the prose or lens set a reviewer is given.
  `loom.code.reviewer_fan` is the one reviewer fan key open to the local layer:
  its value names only a fan the guarded `lenses.yaml` defines, or `""` for a solo round,
  and the perch's rounds, rubric and whole-diff read are unchanged.
  `arras.plan.lenses`, the plan writer's own lens fan, is open to the local layer on the same ground:
  its value names only a fan the guarded `lenses.yaml` defines, or `""` for a plan written with no lens forks.
  `motif.discussion.lenses` stays closed.
- **Machine**: the key's value is a property of the machine.
  It is a bound on a resource every worktree of the hub on that machine shares, or a fact of the machine.
  It may also be a convention of the person working on that machine.
  Examples are the command run after lym opens a window, an `env.vars` variable naming a path on its disk,
  and `fabric.branch_prefix`.
  It opens the key to the machine layer and keeps it closed to the local layer.
- **Confinement**: the key decides whether lym confines the programs it starts, such as `shuttle.tenting`.
  Only the hub's default layer sets it, so no worktree turns its own confinement off or on.

The test asks what a key's value can do to a guard, not what kind of key it is.
A key meeting no category is `CategoryNone` and the local layer may hold it.

### Classifying a key

- Each module classifies every template key in its `ConfigSpec`;
  `TestModules_EveryTemplateKeyClassified` fails on a key left out.
- A key added to a template later takes the same test and is classified in the same change.
- The registry never restates a key: `LocalKeys` and `LocalDenied` are derived.

### Machine layer

- The open set is `configengine.MachineKeys`, the template keys classified `CategoryMachine`.
- The layer applies only for a module with a `machine` key, hub-wide or per-worktree.
  It also needs the told `Dirs` to carry both `Board` and `Anchor`.
  It stacks below the local layer and above every tracked file: the hub file, or a per-worktree module's worktree file.
  A hub-file check loads `Dirs{Board}` and so never stacks it.
- Its file is `<BoltDir>/.lym/config/<module>.machine.yaml`, never tracked.
- No reconcile, `hubreconcile.Ensure` included, reads, rewrites or removes the file.

### Local files

- No cleanup, `lym-cleanup` included, deletes a local override file.
  The only removals are Seed-Child rewriting the pair's local layer to equal the task's run settings;
  reconcile deleting a local file whose unknown keys it pruned to nothing;
  and reconcile deleting a local file that a key move emptied.
- The git-ignored per-worktree `.env` stays an untracked route for marker-carrying denied keys;
  the local layer must not widen it.
- A hub's area file, `~/.config/lym/area-<hub key>.yaml`, lies outside every layer.
  Only `internal/areaengine` reads it, from outside the area.
  The one area setting a hub layer holds is the hub-wide `area` module's switch, `area.enabled`,
  which `internal/areaengine` reads with no symbolic link followed.
  The area's grant list lies outside every layer too, in `~/.config/lym/area-<hub key>.grants.yaml`:
  only `internal/areaengine` reads it, and only `lym config area` from a host shell writes it.
  No part of it is read from the hub's `_tenter/` in the Bolt checkout, which processes inside the area write.
  The module's former `area.grants` is a retired key, never moved into that file, since agents could write it.
  The area is on only while the area file exists and the switch is on.

### Template overlay

Judging a config document against its template goes only through `configengine`'s effective template.

### Binary-change reconcile

Reconciling a hub's config after a binary change goes only through `hubreconcile.Ensure`.

### Keys the template lacks

Only the operator removes a key the running template lacks, from a hub base or worktree file,
save a key that a module's move table names, which may move it across modules.
Every reconcile, the hub walk included, moves such a key, or drops it when it is null or its new path is set.
A move across modules runs ahead of every module's own move and prune in the same reconcile.
A retired module's hub base file then stays as a header-only stub until the operator's `lym config reconcile --layer default --apply`.
Until then the load refuses it, naming that layer's reconcile command as the way forward,
`lym config reconcile --apply` or `lym config reconcile --layer default --apply`,
and `lym config <module> --unset <key>` removes it.
`lym config reconcile` prunes every such key, and `lym config <module> --unset <key>`, through `configengine.Unset`, removes one by name.
A key a module retired is such a key like any other: the load warns of it and no loader reads it.
The reconcile command alone sets `configsync`'s `PruneUnknown`.
Every other reconcile keeps such a key and carries it in `configsync`'s `Result.Preserved`,
save a key a move table names, which it moves or drops as above.
That covers the binary-change walk, a clone and `lym fabric reconcile`.
The walk logs it when it writes the file.
A binary older than the one that wrote a key cannot tell a key it never knew from one the template dropped.
An automatic removal would therefore strip a newer binary's settings from the committed board.
A local override file is pruned of every such key on any reconcile, since its load refuses one.

A seed-only board file's key that its template base, `<module>.template-base` beside it, holds is no such key:
the base records that the template held it, so the template dropped it.
Every reconcile of the board dir removes it while the file holds the base's value.
Otherwise it keeps the key as the operator's.
A binary older than the base's writer reads that drop the same way,
and the newer binary's next walk adds the key back, since the older one wrote its own template as the base.

### Strictness

`internal/configengine` offers `Load` (strict) and `LoadOrTemplate` (degrades to the embedded template);
a caller adopts exactly one, except `runprofile` and the per-task lookup.

- Degrading callers: `{shuttleengine, claudeengine, reedengine, websterengine, weaverengine, batcher, orchengine, loggerconfig, battenshed, languageconfig, agentconfig, lenses, desktophook, heddleengine, hibernateconfig, ideconfig, envconfig, reportconfig, creelconfig, slackengine, areaengine}`.
- Strict callers: `{fabricengine, boardengine, loomengine, landingshed, gateslot, hardenshed, configcli, configreg}`.
  `configcli` loads strictly only to validate a hub-wide module's file before committing it.
  `configreg` loads strictly only to answer a recipe row's setting.
- `runprofile` is a third stance.
  It reads the stacked layers through `configengine.StackLayers` with no template fill.
  It reads the template only when no layer file exists.
  A removed starting profile must stay removed, which a template fill would undo.
- The per-task lookup is a further stance.
  It reads each place's own file layers through `configengine.TopLevelValue` with no template fill.
  It reads the template only when no file sets the key.
- Strictness applies to the base layer: the repo default or hub file when a board dir is told, else the worktree file.
  The layers above it are sparse, and an absent upper file adds nothing under either policy.
- A template list is a default, not a minimum length.
- A header-only base file is a present base.
- A key the stacked layers lack resolves to its template default; the fill runs down to the template.
  It is logged as layer `template` only for a standalone stack and a seed-only module, since a hub's base is sparse.
  A key a sparse upper layer inherits from a file layer below it is not logged.
- A local file refuses keys the template lacks, besides the other rules of the local layer.
- `Load` and `LoadOrTemplate` differ only on an absent base-layer `_lym/` or file.

## Per-task beam settings

Rule: Reading a per-task beam setting, `beam.pull_request`, `beam.land_notice`, `beam.autonomy`, `beam.run_watch`, `beam.window_placement`, `beam.plan_ahead`, `beam.gate_host`, `beam.account`, `beam.task_account`, `beam.triage_cadence`, `beam.triage_types`, `beam.triage_batch_min` or `beam.triage_batch_count`: only `dobbyengine`'s one lookup, at call time, over the chain `hubgeom.TaskSettingChain` builds from the board's project links.

- The chain runs from the entry through its project and on up to the root, then P0, the prime.
  The nearest place that sets the key decides, in both directions; absence means the next place up.
- A task with a worktree on this machine reads that worktree's own files first, for every key but the two account keys and `beam.window_placement`:
  its worktree file and its local file, through `configengine.TopLevelValue`.
  A merged value never counts.
  A task's worktree forks its `beam.yaml` from its parent, so a `beam.window_placement` there is the parent's as it stood at the fork.
- A task then reads its entry's values: `run_settings` `beam.<key>`, or the `account` field for `beam.account`.
  A note or a plain project reads its entry's values.
- A beam, open or done, reads its worktree's own files when the worktree is on this machine and is passed over otherwise.
  Its entry's values are never read.
  `beam.account` and `beam.task_account` are the exception to the pass:
  a beam whose worktree is not on this machine stops the resolution with an error naming the beam.
  Its way forward is to make the beam's worktree on this machine, and for `beam.account` also to set `account` on the task's own entry.
  A beam takes no `account` on its entry, so a beam under an absent beam sets it in its own `beam.yaml` instead.
- P0 reads the Bolt checkout's `beam.yaml`, the prime's tracked config, and the prime's local file.
- With no place setting the key, the template applies.
- `beam.autonomy_cells` sits beside these settings but is read per cell, by `dobbyengine`'s own lookup:
  from the beams' tracked files and the prime's Bolt file only, never a task worktree's file, `run_settings` or a local or machine layer.
- A slug the board lacks keeps the old walk through `hubgeom.ParentOf` over the worktrees on this machine.
- A loop among project links ends at P0.
- A task moved to another project reads the new project's chain, while `hubgeom.ParentOf` still lands it on its recorded parent.
- The chain is built from one board read per chain.
- A plain project's entry may carry `run_settings` holding only the per-task beam keys, the two account keys excepted:
  its tasks' account is the `account` field.
  Anything else is refused.
- The accounts take `auto` or a hub letter, which each machine maps to its own account number through `claude.account_numbers`;
  an older build's `default` and account number 1 to 26 still read, as `auto` and as the letter at that position.
- `beam.account` and `beam.task_account` are two settings over the same chain:
  - The prime's or a beam's `beam.account` is its own orch's account,
    and its `beam.task_account` is the account of the tasks below it, apart from the orch's.
    `beam.task_account` is set only in the prime's or a beam's `beam.yaml`;
    a board entry's or a run profile's `run_settings` that carry it are refused.
    Its template value `""` sets nothing, so the tasks follow `beam.account`.
  - A task's account is its worktree's pin on this machine, which the caller tells as the chain's pin.
    Failing that, nearest place first, it is a board entry's `account` field, or a place's `beam.task_account`, else its `beam.account`.
  - An orch's account is its own `beam.account`, else the nearest place above's; `beam.task_account` never reaches an orch.
  - A pin is the pin marker of the task worktree's row in the engine's machine-local account file.
    Only `lym claude account set <letter>` run in a task worktree writes it, and `lym claude account set auto` clears it.
    A row without it, every row an older build wrote included, is read only for display.
- Every value is checked by the same check wherever it is read from.
- The Bolt checkout's `beam.yaml` is P0's file, so it takes every one of these keys.
  `hubgeom.OwnSettingDirs` names the prime's own files, the Bolt file and the prime's local file, for a reader of one place alone.
- `beam.max_runs` and the other worktree-wide keys stack the Bolt file under each worktree's own file,
  so the Bolt file sets P0's value and every worktree's default at once.
- The board files show the root's and each beam's value, and the place that set it, through the same lookup:
  `hubgeom.BeamModes` reads them with `LookupWithSource`, `beam.account` and `beam.task_account` included.
  A beam whose worktree is not on the rendering machine shows no value.
- The account a running task runs on, which the board files and `lym board list --text` show,
  is read only by `hubgeom.ListedAccounts`,
  from the task's worktree row on the rendering machine and the hub letters that map to its account number now;
  no setting lookup is involved.

## Sparse hub base

Rule: Writing a hub base file, from any package: only the units the hub tuned, never a template fill.

## Config reinterpretation

Rule: Changing a hub config value's meaning: a binary carries a `configreg.Reinterpretation` on its module that rewrites the value to its old meaning, moves a value the hub pinned only by holding a whole per-name entry forward to the new template default and reports each move, or flags it with a way forward; only `hubreconcile`'s walk applies it, once per hub behind its board marker, and mails the prime orch. Moving a key ships a move table on the module's `ConfigSpec`, which `configsync` applies on every reconcile and `hubreconcile`'s walk carries to the board's `run_settings`.
A board that holds no module's config file has no earlier value to carry:
`fabric clone` writes every reinterpretation's marker there, through `hubreconcile.MarkReinterpretationsOnFirstWrite`,
before its first config write, and the walk and `fabric reconcile` do the same for such a board, so none is applied or mailed.
A table may move a key across modules: it runs ahead of every module's own move and prune in the same reconciles, and a retired module's hub base file stays as a header-only stub until the operator's `lym config reconcile --layer default --apply`. A value no layer admits any more is renamed in the board's `run_settings` by that walk too, on every walk, with no marker, and in each walked worktree's own tracked file, committed with that worktree's reconcile. The same value-rename step renames an older build's account value, `default` to `auto` and a number 1 to 26 to its letter, in each walked worktree's `beam.yaml` and in every board entry's `account` field, committed with the step's `run_settings` rename; on a hub that sets `claude.account_letters`, the hub-wide step first adds each letter those renames write, and a rename whose letter the committed list lacks waits for a later walk, as does every number rename while the board's `claude.yaml` has uncommitted changes. No machine file is touched. The fold of a config file the prime's anchor still holds into the Bolt file is `hubreconcile`'s own walk step on every walk, with no marker, as the layers section describes.

A hub pins a value only by holding a whole per-name entry when it tuned another key of that entry, such as a gate key's tiers.
The entry then carries the template's old value of every other key with it, and the template's new default never reaches it.
A reinterpretation may move such a value forward to the new default, since the hub never chose it;
a value the hub chose keeps its meaning or is flagged.

A newer build's reconcile can write a value an older build still running on the machine does not know.
That older build's refusal is a build skew, not a config at fault:
`configengine.RefusalOfNewerBuild` marks a refusal on a hub whose config writer file names a newer build as the last to commit its hub-wide config,
and its way forward is the current binary.
