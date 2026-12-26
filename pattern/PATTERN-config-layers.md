# PATTERN-config-layers

## Layers

`internal/configengine`'s package doc describes the layers, their refusals and the move tables.

Only `internal/configengine` stacks a module's layer files and forms their paths, and only it
judges the layers against the template, through its effective template.
Other code reads a layer file itself in two cases only:

- to print, rewrite, compare or check that one file, as `lym config`, a reconcile, a reinterpretation,
  Seed-Child's run settings and a search for a retired key do;
  the only value lym takes from such a read is the retired `gate.farm.slots`, for `lym peer join`;
- in `dobbyengine`'s lookup of `beam.autonomy_cells`, which decides each cell over tracked files alone
  and reports a file it cannot read instead of failing.

Callers take their config from `Load` or `LoadOrTemplate`, except as [Strictness](#strictness) lists.
Only `hubreconcile.Ensure` reconciles a hub's config after a binary change.
Code that writes a hub's tracked config, stencils or specs from the running binary's own templates
first asks `sandboxhub.DevBuildLeaves` or `sandboxhub.RefuseDevBuild`,
so a dev build rewrites no hub but its sandboxes.

- The config registry never restates a key: `LocalKeys` and `LocalDenied` derive from `ConfigSpec().Categories`.
- No reconcile reads, rewrites or removes a machine file.
- No cleanup, `lym-cleanup` included, deletes a local override file.
  The only removals are Seed-Child rewriting the pair's local layer to equal the task's run settings,
  and reconcile deleting a local file that its pruning of unknown keys, or a key move, left empty.
- The git-ignored per-worktree `.env` stays an untracked route for marker-carrying denied keys;
  the local layer must not widen it.

### Classifying a key

Each module classifies every template key in its `ConfigSpec`, and a key added later in the same change;
`TestModules_EveryTemplateKeyClassified` in `internal/configreg` fails on a key left out.
Classifying asks what a key's value can do to a guard, not what kind of key it is.
A key meeting no category is `CategoryNone`.

- **Executable**: the key runs an executable.
- **Sourced file**: the key sources a file into a shared process.
- **Cross-pair**: the key reaches across pairs,
  including a shared process's boot option or what lands on the parent branch.
- **Guard**: the key switches off or hollows a guard.
  That includes a review or an approval gate, a timeout whose expiry lets that gate pass,
  and the prose or lens set a reviewer is given.
  A key that only adds an ask to the run's parent, and the timeout bounding that added wait, is no Guard key:
  unset or expired, it leaves the run's own gates exactly as they are without it.
- **Machine**: the key's value is a property of the machine:
  a bound on a resource every worktree of the hub on that machine shares, a fact of the machine,
  or a convention of the person working on it.

Some lens-fan keys are open to the local layer,
because their value names only a fan the guarded `lenses.yaml` defines, or `""` for no lens forks:
`loom.code.reviewer_fan`, the one fan key of a perch's own reviewer so opened,
which leaves the perch's rounds, rubric and whole-diff read unchanged;
the review assistant's `assist_reviewer_fan` keys under `loom.code`, `motif.discussion` and `arras.plan`;
and `arras.plan.lenses`, the plan writer's own fan.
`motif.discussion.lenses` stays closed.

### Keys the template lacks

Only the operator removes a key the running template lacks from a hub base or worktree file,
with `lym config reconcile --apply`, `lym config reconcile --layer default --apply`
or `lym config <module> --unset <key>`.
An older binary cannot tell a key it never knew from one the template dropped,
so an automatic removal would strip a newer binary's settings.
Only the reconcile command sets `configsync`'s `PruneUnknown`;
every other reconcile, the hub walk, a clone and `lym fabric reconcile` included, keeps such a key.

The exceptions:

- A key a module's move table names: every reconcile moves or drops it, across modules too,
  as `internal/hubreconcile`'s and `internal/configengine`'s package docs describe.
  A machine file keeps a drop entry's key, so the module retires it as a machine key.
- A local override file is pruned of every key the template lacks on any reconcile, since its load refuses one.
- A seed-only board file's key that its `<module>.template-base` holds was dropped by the template:
  a reconcile removes it while the file holds the base's value.
  A binary older than the base's writer does the same, and the newer binary's next walk adds the key back.

A module that retires a key an older build on another machine still reads gives it no drop entry
and lists it in its spec's `KeptRetiredKeys`.

### Strictness

A caller adopts exactly one of `Load` (strict) and `LoadOrTemplate` (degrades to the embedded template).
A module degrades when it has, or is slated to have, a standalone entry point,
or when a hub with no base file for it must still load;
otherwise it is strict, since an absent config then means the hub is broken.
`TestConfigStrictness_PinnedCallSiteSets` in `cmd/lym` pins which packages call which.
`configcli` and `configreg` load strictly for one purpose each only, as that test's strict set states.

The exceptions, each with a stance of its own:

- `runprofile` reads through `StackLayers` with no template fill, and the template only when no layer file exists:
  a removed starting profile must stay removed.
- `modelspec` reads through `StackLayers`, checking each layer strictly,
  and lays the merged entries over its built-in registry, each replacing a whole built-in entry.
- The per-task lookup reads each place's own files through `configengine.TopLevelValue` with no template fill,
  and the template only when no file sets the key.
- The account letter reads, of `claude.account_letters` and each place's `beam.account`, use `TopLevelValue` too.

Any caller may read `StackLayers` for which layer holds a value, never for the value it runs with.
Strictness applies to the base layer only, and an absent upper file adds nothing under either policy.
`Load` and `LoadOrTemplate` differ only on an absent base-layer `_lym/` or file.
A header-only base file is a present base.
A template list is a default, not a minimum length.

## Per-task beam settings

A per-task beam setting, one of `beamsetting.TaskKeys`, is read only by `dobbyengine`'s one lookup, at call time,
over the chain `hubgeom.TaskSettingChain` builds from the board's project links, up to the root and then P0, the prime.
The nearest place that sets a key decides, in both directions.
`dobbyengine`'s package doc states what each place reads, how the two accounts resolve
and the separate lookup of `beam.autonomy_cells`.
Beyond it:

- A beam, open or done, never reads its entry's values, and takes no `account` on its entry.
  The one exception is `end_pull_request`, which makes the beam's own landing read `beam.pull_request` as `review`;
  the beam's tasks never read it.
- A slug the board lacks walks `hubgeom.ParentOf` over the worktrees on this machine, and a loop of links ends at P0.
  A task moved to another project reads the new project's chain,
  while `hubgeom.ParentOf` still lands it on its recorded parent.
- A plain project's entry may carry `run_settings` holding only the per-task beam keys,
  the two account keys excepted, since its tasks' account is the `account` field; anything else is refused.
- Every value is checked by the same check wherever it is read from.
- The Bolt checkout's `beam.yaml` is P0's file and takes every per-task key.
  `beam.max_runs` and the other worktree-wide keys stack it under each worktree's own file,
  so it sets every worktree's default too.
- `beam.task_account` is set only in the prime's or a beam's `beam.yaml`;
  a board entry's or a run profile's `run_settings` that carry it are refused.
- A pin is the pin marker of the task worktree's row in the engine's machine-local account file.
  Only `lym claude account set <letter>` run in a task worktree writes it, and `set auto` clears it.
  A row without it, every row an older build wrote included, is read only for display.
- One place's own value is read through `hubgeom.OwnSettingDirs`, `hubgeom.BeamModes`
  or `dobbyengine.GateHostOverrides`.
- The board files show the root's and each beam's value and its place through the same lookup,
  none for a beam whose worktree is not on the rendering machine.
  The account a running task runs on is no setting lookup:
  only `hubgeom.ListedAccounts` reads it, from the task's worktree row there.

## Sparse hub base

Writing a hub base file, from any package: only the units the hub tuned, never a template fill.

## Config reinterpretation

Changing a hub config value's meaning: the binary carries a `configreg.Reinterpretation` on its module
that rewrites the value to its old meaning or flags it with a way forward.
Only `hubreconcile`'s walk applies it, once per hub behind its board marker, and mails the prime orch.
A board with no module's config file has no earlier value to carry:
`fabric clone` marks every reinterpretation there through `hubreconcile.MarkReinterpretationsOnFirstWrite`
before its first config write, and the walk and `fabric reconcile` do the same.

A hub that holds a whole per-name entry, such as a gate key's tiers, pins values in it that it never chose.
A reinterpretation may move such a value to the new default, reporting each move;
a value the hub chose keeps its meaning or is flagged.

Moving a key ships a move table on the module's `ConfigSpec`, which `configsync` applies on every reconcile
and the walk carries to the board's `run_settings`.
The walk's renames of old values run with no marker, as `internal/hubreconcile`'s package doc describes.
A name that comes back with another meaning needs a mark that tells its old uses from its new ones,
as the current `beam.autonomy` level `off` does for `beam.autonomy_cells` entries.

A newer build's reconcile can write a value an older build still running on the machine does not know.
That refusal is a build skew, not a config at fault: `configengine.RefusalOfNewerBuild` marks it,
and its way forward is the current binary.

Beyond the two tests named above, review holds this file's rules.
