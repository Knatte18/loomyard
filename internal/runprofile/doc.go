// Package runprofile holds the hub's named run profiles.
// They live in the `profiles` config module, whose one file is `profiles.yaml` on Bolt.
//
// A profile maps a recipe name, such as `tapestry` or `darn`, to that recipe's settings.
// The settings take the shape of a board task's `run_settings`: module name to that module's config keys.
// One profile name serves every recipe, and each recipe's block may set the same key to its own value:
// tapestry's and darn's Code-Review perches read the `loom.code` area,
// so each recipe's block sets `loom.code.max_bounces` for its own runs.
// A block never sets `beam.account` or `beam.task_account`: an entry names its Claude account in its own `account` field,
// and `beam.task_account` is set only in the beam.yaml of the prime or a beam.
// The reserved top-level `defaults` entry maps a recipe name to the profile a task of that recipe takes.
// A task takes it when it names no profile.
// A discussed task naming no profile takes `light` instead when `light` holds a block for its recipe:
// its Discussion already reviewed the design.
// A board task names a profile in its `profile` field.
// At seeding, the block of the recipe the task runs is written into the pair's local config layers.
// The block comes from the profile the task resolves to,
// and the task's own `run_settings` are layered on top.
// A later change of the profile never reaches a run already seeded.
// The exception is the Code-Review settings of a profile picked by risk level.
// Those settings are every loom.code key of its block for the recipe.
// The hub's `gate.risk` names that profile for the level of the run's change.
// Those settings are read from the profile each time a loom run needs them.
// A task naming no profile, whose recipe has no default, runs on the hub's own config.
//
// When to choose each profile is the rule set `lym board entry-types` prints; this doc says what each one sets.
//
// The template's starting profiles are a ladder of review rounds per perch, `speed`, `light`, `solid` and `wide`.
// Each perch's hard cap is its rounds plus one.
// The Code-Review perch's rounds climb the ladder in a `darn` or `sampler` block, which sets no other review perch.
// That perch keeps one round in every `tapestry` and `arras` block, where the plan perch gives `solid` more review.
// The `darn` block of `speed` sets a Sonnet writer, and the ladder's other `darn` blocks set none.
// The `darn` blocks of `light` and `lean` set a Sonnet code reviewer, and every other `darn` block an Opus one.
// `lean` is a darn-only profile for a small change its task describes in full:
// a Sonnet writer makes it, and it gets one review round with no fan.
// `docs` is a darn-only profile with a Sonnet writer that writes no report.
// `research` is a darn-only profile for studies, benches and spikes:
// an Opus writer commits the study's report under `docs/research`.
// `groundwork` is a darn-only profile for a study of whether something can and should be built.
// It is `research` with the report made the body of the task's board entry, a dossier, instead of a committed file.
// Its run lands no code, so its Code-Review perch is off.
// `driver` is a darn-only profile for work that runs things: trials, walks and test drives against a real hub.
// It is `research` with a Sonnet writer, which commits its own report of what it ran and recorded under `docs/research`.
// Any analysis of that report afterwards is a task of its own on `research`.
// When that directory's index defines a report preamble, a report opens with it.
// `evaluation` is a darn-only profile for the tasks that evaluate a project's approved goal.
// Its Opus writer tries the result and files notes, and its run lands no code, so its Code-Review perch is off.
// It sets `darn.no_change`, so a run whose task branch changes a repository path halts instead of landing unreviewed.
// It also empties `darn.report_dir`, so its writer is asked for no committed report.
// No starting profile or default covers the `pawl` recipe.
// It is a beam's run, whose rows hold no review perch a block could tune.
// A pawl run naming no profile runs on the hub's own config.
// `tapestry` and `arras` are for large work that needs a plan, so `speed` holds a block for neither.
// `wide` holds no `arras` block, since its plan and code reviews would be those of `solid`.
// In `light` and in `solid`, the `tapestry` and the `arras` block hold the same settings.
// The exception is that the arras block holds no `motif` module and no `loom.discussion`.
// The reason is that an arras run holds tapestry's rows after Discussion.
// A round count of 0 turns a perch off: it then settles approved with no review round.
// A darn run has no Discussion or Plan review,
// so its Code-Review reviewer also judges whether the run did what the entry asks.
// The tapestry recipe's plan perch keys are set under the `arras` module,
// and its Discussion perch keys under `motif`, not under `loom`.
//
// The module is hub-wide and seed-only.
// An absent file is seeded with the template's entries.
// Beside a present file, `profiles.template-base` on Bolt holds the template the file last carried in.
// On each reconcile a key the file holds as that base does takes the template's new value, gained, changed or dropped.
// A key the operator set, added or removed is kept, and reported under `differs` when the template holds it otherwise.
// A profile's block that `defaults` names is kept too when the template drops it.
// A file with no base yet gains each template key it lacks and keeps every value it holds.
// It reports under `differs` a value the template holds otherwise.
// Each profile, like `defaults`, is one whole entry,
// and `lym config profiles --set <name>='<json object>'` adds or replaces one whole entry.
// A dotted key sets one value inside a profile and keeps the rest, as in `--set docs.darn.loom.code.max_bounces=0`.
// No key is open to the local layer.
//
// `Load` decodes the stacked file without filling it from the template,
// so a removed starting profile stays removed.
// It reads the template when no file is present.
// In a loaded file, each default names a profile holding its recipe's block.
package runprofile
