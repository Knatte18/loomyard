// Package fabriccore holds fabric's rules, as pure functions over what fabric has read.
// A rule's input is the snapshot, the facts read from the hub and from origin,
// and its output is an answer that refuses, asks for another read phase, or lists actions to run.
// The words are "snapshot" and "action list"; neither is called a plan.
//
// The package holds the snapshot, phase, action list and outcome types every rule reads and returns,
// and it is the home of every fabric rule over them.
//
// An action carries every input its kind needs to run, as fields a rule sets.
// Where two verbs need one kind of action to behave differently, the difference is a field of the action too.
// Such fields say what proves the target is the verb's to destroy and what work it must not lose.
// They also mark force, an undo, or a pair the action acts on whole.
// What running an action learned comes back on its outcome as produced facts, in fields this package declares per kind.
//
// A snapshot also says which required seams the process has supplied.
//
// It holds the rules of:
//   - the failed-push record
//   - a side's push
//   - a pair's origin record and its beam mark
//   - a pair's push
//   - judging local branches against origin, and moving the judged branches
//   - removing the pairs of runs origin has ended
//   - the records push lock
//   - a teardown's remote job
//   - removing a pair
//   - the two sweeps, of the records branches and of the branches on the code store's origin
//   - pruning stale pairs
//   - a store's daily compaction
//   - the owner archive
//   - judging an origin branch under a new pair's slug
//   - the teardown lock
//   - a records push that meets a takeover entry
//   - replaying local records commits onto their upstream
//   - the task patch's skip list, and a history that only merges from the parent made
//   - a merge
//   - the runs origin has ended
//   - the hub workspace file's layout
//   - the exclude lines fabric writes and strips
//   - the wired and pathspec name sets
//   - what each junction and the scratch link need
//   - an add's pre-flight
//   - a clone's refusals and ways forward
//   - a one-repository clone's seed push that failed
//   - the commit trailers
//   - which warp and weft commits belong together
//   - the anchor
//   - a move of records content between anchors
//   - the one-repository layout, and the probes a clone makes before any hub exists
//   - reading another pair's records tags, and setting uncommitted paths aside
//   - the board branch's squashed history
//   - judging whether origin rewrote a branch's history, and whether a local commit is left unpushed
//   - a committed tree's anchor
//   - reading a run's code tip from origin
//   - restoring a detached code worktree
//   - a failed push's owing, and a reconcile's fast-forward
//   - what a code reset does to a pair's remote task branch
//   - which pairs a local drop acts on
//   - reading a pair off the worktree list
//   - a commit's merge guard, a board write's paths and the reason a pair is not clean
//   - a pair's health
//   - a hub's code store binding, and a clone's own checks
//   - reading landings off a branch's first-parent commits
//   - a beam's own line
//   - when a kept answer about a code HEAD still holds
//
// It also holds the flows of:
//   - taking a run over to this machine
//   - handing a run over to another machine
//   - a records replay
//   - a pull and the Bolt pull
//   - a pair's fast-forward to its upstream
//   - reading a code branch's tips
//   - the reconcile sweep
//   - discarding a task branch
//   - a merge-in and a merge
//   - continuing a merge, aborting it, staging its resolutions and answering the mid-merge probes
//   - returning a run to its previous transition
//   - reading which branch a pair stands on
//   - an add
//   - a checkout
//   - a clone
//   - an anchor change
//   - a commit
//
// A board checkout realigns onto a rewritten board branch only where the new chain holds the twin of its last-held tip.
// A board still at that tip also realigns where the new chain has folded the tip's day.
// Any other divergence keeps the ordinary handling of a diverged board, and the realign drops no commit.
//
// It runs no git, starts no process, touches no filesystem and takes no lock.
package fabriccore
