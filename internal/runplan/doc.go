// Package runplan holds the run-plan state and the batch machinery that runs a plan's batches.
//
// The run-plan state holds the plan fingerprint, the plan file hashes and the overview frame hash.
// It also holds the recorded partition and the batch records.
// The run's own state type embeds State beside its own fields, so the run-plan part keeps one schema.
// Every batch record carries when the batch first began.
// That time is carried across the records that replace it.
// A record also carries when the batch last turned terminal.
// Progress reads the state into one entry per batch with its cards, phase and times.
// A display of how far a run has come uses it.
//
// The machinery covers the batch report contract and its parser, and the plan fingerprint and its re-baseline.
// It also covers the plan re-resolution at dispatch, the post-batch checks and the card gate rendering.
// The done checks skip a Create target the run's decision record drops, and warn about it.
// A drop matches only the target as its card spells it; a failed done check names each drop no card spells.
//
// The machinery is told the worktree, plan and run directories through Geometry.
// Its state-mutation lease sits in the scratch directory the caller names.
// The handle-bind log line is pinned by its readers.
// A refusal that ends in a way forward takes that text from its caller.
package runplan
