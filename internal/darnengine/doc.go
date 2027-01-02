// Package darnengine owns the darn recipe's hub-wide configuration.
// It also owns the tree scope classification for darn's verify sites.
//
// `darn.yaml` is a hub-wide config module, so a task cannot weaken `darn.tree_scope` through its own tree.
// LoadConfig loads it strictly and validates the `darn.writer` model-spec at load time.
// The Code-Review perch's settings come from `loom.yaml`.
// The driver, tackler and arbiter keys come from `shed.yaml` alone.
//
// IsMergeTaskWriter reports whether a strand is the writer of a merge task, from the strand name alone.
// IsBenchPairSlug reports whether a slug names a bench pair of a task: the task's slug, `-b` and a positive number.
// A darn writer makes such a pair for its own bench, forked from its task worktree.
//
// Tree scope applies to a diff wholly under the hub's non-production trees.
// Each darn verify site's own gate key then covers the touched trees' targets, in place of the key's scope.
// `darn.tree_scope` maps a worktree-relative tree path to its test target; an empty target means the tree has no tests.
// It is a guard key, so it is not set in the local layer or through `run_settings`.
// An error for a malformed or duplicate tree key wraps ErrTreeScopeKey and names the key as written.
// TreeScopedTargets classifies a diff's changed paths; an empty path list is tree-scoped.
// A diff whose touched trees have no target, such as one of documents alone, runs the module's guard tests and no others,
// so a broken link between documents stops the run that made it.
// A diff that touches such a tree and one with a target runs the guard tests beside that target.
// A diff that changes no file runs nothing.
// A tree-scoped diff gets no whole-module run before it lands.
// A break outside the listed trees reaches the parent unless the trees' tests or the guard-marked scans exercise it.
//
// DarnTable composes the darn writer session as a one-seat seat table from a DarnInputs, the Config and a model registry.
// The session is non-interactive and carries the change description as its output file.
// The warning comes `darn.writer_timeout_notice_min` minutes before `darn.writer_timeout_min` runs out.
// The session is then told to hand its work over, and the run's parent gets one notice.
// A pause or machine sleep that moves the deadline out by more than the lead has both warnings given again.
// With `darn.report_dir` set, the writer commits the task's report under it.
// When that directory's `README.md` defines a report preamble, the report opens with it.
// With the key set, the writer also fills the task's follow-up note, the `user` note a `research` task's release files.
// The note names the report and each finding that asks for a decision, with the advice.
// When no finding asks for one, it says so and gives the conclusion.
// The writer never files, closes or reopens the note, and a task with none has a prompt that names none.
// A finding that names work and needs no decision gets a note of its own, under the type of that work.
// With `darn.dossier` on, the writer commits nothing and writes its report as a second output file.
// The run's board entry takes that report as its body, and `darn.report_dir` is not used.
// With either key set, the writer runs each trial program as the task's body says: by whom and from where.
// The body lifts only the standing rules it names.
//
// `darn.no_change` is for a run that may change no file of the repository.
// With it on, a run whose task branch changes a path halts before it lands; the writer's prompt stays the same.
//
// `darn.switch_profile_to` is for a run on a profile too cheap for a task that turns out harder than its text.
// With it set, the prompt tells the writer to hand the task back instead of searching for places or choosing a design.
//
// The writer's prompt leaves out a passage only when its case is ruled out.
// The run's config, its entry's labels and the hub's test tiers decide that.
//
//   - The rules on tests are left out of a dossier run,
//     and of a run with `darn.report_dir` set whose entry has `research` as its only type label.
//   - The lines on a project that ran no test are left out where no tier's counter names such a project.
//
// The package is told every path it reads and imports no resolver.
package darnengine
