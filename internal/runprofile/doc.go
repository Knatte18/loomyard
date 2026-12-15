// Package runprofile holds the hub's named run profiles.
// They live in the `profiles` config module, whose one file is `profiles.yaml` on Bolt.
//
// A profile maps a recipe name, such as `tapestry` or `darn`, to that recipe's settings.
// The settings take the shape of a board task's `run_settings`: module name to that module's config keys.
// One profile name serves every recipe, and each recipe's block may set the same key to its own value:
// tapestry's and darn's Code-Review perches read the `loom.code` area,
// so each recipe's block sets `loom.code.max_bounces` for its own runs.
// A block never sets `beam.account` or `beam.task_account`: an entry names its Claude account in its own `account` field,
// and `beam.task_account` is set only in the beam.yaml of the prime or a beam,
// so a profile holding either key does not load, and an entry's `run_settings` refuse it too.
// The reserved top-level `defaults` entry maps a recipe name to the profile a task of that recipe takes.
// A task takes it when it names no profile.
// A discussed task naming no profile takes `light` instead when `light` holds a block for its recipe:
// its Discussion already reviewed the design.
// A board task names a profile in its `profile` field.
// Batten's Seed-Child writes the block of the recipe the task runs into the pair's local config layers.
// The block comes from the profile the task resolves to:
// the one it names, else `light` for a discussed task, else the recipe's default;
// the task's own `run_settings` are layered on top.
// A later change of the profile never reaches a run already seeded.
// The exception is the Code-Review settings of a profile picked by risk level.
// Those settings are every loom.code key of its block for the recipe.
// The hub's `gate.risk` names that profile for the level of the run's change.
// A loom run reads those settings from the profile each time it needs them.
// A task naming no profile, whose recipe has no default, runs on the hub's own config.
//
// The template's starting profiles are a ladder of review rounds per perch, `speed`, `light`, `solid` and `wide`.
// Each perch's hard cap is its rounds plus one.
// The Code-Review perch runs at most one round in every starting profile.
// `docs` is a darn-only profile for documentation changes and config value edits that write no report.
// `research` is a darn-only profile for studies, benches and spikes:
// an Opus writer commits the study's report under `docs/research`.
// `driver` is a darn-only profile for work that runs things: trials, walks and test drives against a real hub.
// It is `research` with a Sonnet writer, which commits its own report of what it ran and recorded under `docs/research`.
// Any analysis of that report afterwards is a task of its own on `research`.
// When that directory's index defines a report preamble, a report opens with it.
// No starting profile or default covers the `pawl` recipe.
// It is a beam's run, whose rows hold no review perch a block could tune.
// A pawl run naming no profile runs on the hub's own config.
// The reconcile drops a starting profile's pawl block that the hub left as shipped.
// A default for the recipe naming a profile left with no block for it would then keep the file from loading.
// A one-time reinterpretation drops that default.
// The retired `arras` recipe, which ran Discussion and the split perch, is removed, and its `loom.split` keys with it.
// A block holding those keys would otherwise keep the file from loading.
// Its name now belongs to the recipe below, whose block never holds a Discussion setting or a `loom.split` key.
// A one-time reinterpretation therefore drops only the `arras` blocks that hold one.
// It drops `defaults.arras` when the profile it names is then left with no `arras` block.
// Each profile holding a `tapestry` block also holds an `arras` block.
// The two hold the same settings, except that the arras block holds no `motif` module and no `loom.discussion`.
// The reason is that an arras run holds tapestry's rows after Discussion.
// The reconcile would give a starting profile the template's arras block whatever the hub tuned in its tapestry block.
// A one-time reinterpretation therefore sets each profile's arras block from its tapestry block.
// It also sets `defaults.arras` to the profile `defaults.tapestry` names.
// It drops that default when the profile holds no arras block.
// The arras recipe was named `jacquard` before.
// A one-time reinterpretation moves each profile's `jacquard` block and `defaults.jacquard` under `arras`.
// It lays a moved block over the `arras` block the reconcile wrote, so a value the hub set under `jacquard` wins.
// Once written, a derived block that differs from `profiles.template-base` is the hub's own on later reconciles.
// A profile written before the per-recipe blocks holds one flat block, module name to keys, which does not load.
// A one-time reinterpretation replaces such a profile with the template's profile of its name and drops its old keys.
// It flags each replacement, and each flat profile the template does not name, with its hand fix.
// A round count of 0 turns a perch off, since its Bouncer then settles approved with no review round.
// A darn run has no Discussion or Plan review,
// so its Code-Review reviewer also judges whether the run did what the entry asks.
// The tapestry recipe's plan perch keys are set under the `arras` module,
// and its Discussion perch keys under `motif`, not under `loom`.
//
// The module is hub-wide and seed-only.
// The hub reconcile seeds an absent file with the template's entries.
// Beside a present file it keeps `profiles.template-base` on Bolt, the template the file last carried in.
// On each reconcile a key the file holds as that base does takes the template's new value, gained, changed or dropped.
// A key the operator set, added or removed is kept, and reported under `differs` when the template holds it otherwise.
// A file with no base yet gains each template key it lacks and keeps every value it holds.
// It reports under `differs` a value the template holds otherwise.
// Seed-Child refuses a profile or `defaults` that holds a recipe only under its former name,
// and the refusal names the hand rename with `lym config profiles` as the way forward.
// Each profile, like `defaults`, is one whole entry,
// and `lym config profiles --set <name>='<json object>'` adds or replaces one whole entry.
// A dotted key sets one value inside a profile and keeps the rest, as in `--set docs.darn.loom.code.max_bounces=0`.
// No key is open to the local layer.
//
// `Load` decodes the stacked file without filling it from the template,
// so a removed starting profile stays removed.
// It reads the template when no file is present.
// It checks the shape, and that each default names a profile holding its recipe's block;
// `configreg` checks each recipe block's keys against the modules' config, as it does a task's `run_settings`.
// These checks run on every write of the file, and at the board write and Seed-Child that read it.
package runprofile
