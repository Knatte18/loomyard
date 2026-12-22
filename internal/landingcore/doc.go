// Package landingcore holds the rules internal/landingshed applies for Finalize, PR review, the fixer and ahead-align.
// Each rule is a function from plain facts in this package's own types.
// No fact has a type of a package that reads the hub.
// A rule's output is a choice, a refusal with its way forward, or a step the caller acts on.
// Where a choice turns on reads made one after another, the facts say which read is due next.
// The package imports only the standard library, runs no git, starts no process, touches no filesystem and takes no lock.
//
// Finalize's step choices cover the order of a landing pass and its skips, and the parent pair's sync.
// They also cover the refusals of a dirty parent, the origin reconcile's verdict and the config-change notice.
// The land check and the two merges of the parent are theirs too.
//
// The landing queue's choices cover joining it, the commit of a held landing and the leader's order.
// They also cover the watch for a late run, the bisection of a failed batch, a prefix's landing and the batch wait.
//
// The gate and fixer choices cover the reruns of a failed verify, the verdict of its result and narrowing trust.
// They also cover the fix cap, a fixer turn and its session's end, the fix review's outcome and its acceptance.
//
// The owner choices cover who may land the run and its halts, and the recheck of the parent lock before a landing.
// They also cover the pre-verify behind another run's lock and the order of a landed run's hand-off.
//
// The pull-request choices cover the review's opening, its wakes and gate results, its verdicts and its session.
// They also cover whether a landing needs GitHub, how it uses the run's pull request and the retry of its merge.
//
// The guard choices cover how a parent lock wait ends, its wait kind and its pause,
// and the clearing of the merge state a row finds before it merges.
//
// The ahead-align choices cover a fixer run over its attempt record and the check after each of its turns.
package landingcore
