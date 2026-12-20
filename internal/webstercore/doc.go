// Package webstercore holds the rules that `websterengine` and `webstercli` decide over what they read.
// Each rule is a function from plain facts in this package's own types.
// No rule takes `websterengine.State` or another reading package's type.
//
// Its outputs are a choice, a refusal with its way forward, or a path list the caller acts on.
// Where a choice turns on reads made one after another, the facts say which read is due next,
// so a verb reads no more than before and in the same order.
//
// The reset family decides what a reset refuses and which commit it moves the task branch to.
// It also decides which tracked paths count as the run's own writes.
//
// The merge family decides whether a merge commit cleanly merges the run's parent branch.
// It also decides whether HEAD may sit above an expected commit and which fixer commit is rejected.
// It decides whether a merge in progress refuses a verb.
//
// The audit family decides whether pending audit findings are accepted and words the refusal when they are not.
// It also classifies a path on the run's records side and decides which HEAD an acceptance may stand on.
// It decides too whether a failed batch's pathless fabric references may be accepted.
//
// The verify gate family decides what an arrival at the gate reads and does, and what each verify run's result leads to.
// It also routes a failure to a fixer, decides whether an earlier pre-fix head still holds and what a pass records.
//
// The batch record family decides when a batch's commits are checked for secret files and what a hit fails it with.
// It also decides what the result of a post-batch pass leads to.
//
// The run level family decides how Master's session ended and how a done outcome settles.
// It also decides which batches contradict a done and whether the fork audit fell short.
//
// The classification family decides how severe an audit finding is.
// It also decides what a rebaseline makes of a begun card.
//
// The reset verb family decides how a reset reaches the worktree and what a tented session is refused.
// It also decides whether the run's records are pushed and what the verb answers after its fabric sync.
//
// The verb outcome family decides whether a records sync commits and what a recovery call answers.
// It also decides which check set a plan validation runs and how a verb is refused under a pause.
//
// It imports only the standard library, runs no git, starts no process, touches no filesystem and takes no lock.
package webstercore
