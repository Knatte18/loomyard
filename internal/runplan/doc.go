// Package runplan holds the run-plan state and the batch machinery an implementer runs a plan's batches with.
//
// The run-plan state holds the plan fingerprint, the plan file hashes and the overview frame hash.
// It also holds the recorded partition and the batch records.
// An implementer's own state type embeds State beside its own fields, so the run-plan part keeps one schema.
// A batch-record field only one implementer fills is optional and stays empty under another.
// Every batch record carries when the batch first began.
// That time is carried across the records that replace it.
// A record also carries when the batch last turned terminal.
// It carries each wait on the run's parent too.
// A wait opens when the batch is recorded waiting and closes when the batch resumes or ends.
// ParseState decodes the run-plan part of an implementer's state file for a reader outside the implementer.
// Progress reads the state into one entry per batch with its cards, phase and times.
// A display of how far a run has come uses it.
//
// The machinery covers the batch report contract and its parser, and the plan fingerprint and its re-baseline.
// It also covers the plan re-resolution at dispatch, the post-batch checks and the card gate rendering.
// The done checks skip a Create target the run's decision record drops, and warn about it.
// A drop matches only the target as its card spells it; a failed done check names each drop no card spells.
//
// Every piece is told its paths through Geometry: the implementer's run, reports, prompts and scratch directories,
// and the scratch directory its state-mutation lease sits in.
// Two texts keep webster's names because readers pin them:
// the begin-batch header of the plan-conflict record and the handle-bind log line.
// Nothing else here names an implementer or its verbs.
// A refusal that ends in a way forward takes that text from its caller,
// so each implementer names its own way forward.
package runplan
