// Package fabricengine is lym's sole warp↔weft git-coordination module.
// It runs the git of every fabric verb over two stores: the code side (warp) and records (weft).
// It presents the two to the rest of lym as one repository.
// A warp branch `<branch>` always pairs with the weft branch `<branch>-weft`;
// the suffix is fixed and non-configurable.
// `Open` is its constructor.
//
// A verb's rules are not in this package.
// It holds the locks, the guards, the mutation record and the seams of the verbs.
// The reader of a rule's facts is not safe for concurrent use.
// A run another machine owns is read from origin's records branch as last fetched, with no network call.
//
// # Guards
//
// destroy.go is the one file that performs a destructive primitive.
// One exception is the allowlisted leased push of boltsquash.go described below.
// Another is housekeeping.go's leased delete of archive tags on origin.
// The third is the leased move in publish.go, which destroy.go alone calls.
// The guard admits the last two calls by a token-scoped exemption each.
// The primitives are:
// a removal of a path, a worktree, a link or a branch;
// a branch delete or leased force push on a remote;
// a hard reset of a checkout.
// Each executor there either runs the gate or meets a guard its doc comment names.
// The gate checks containment, ownership, dirtiness and force against live state.
// `RestoreHeadFiles` runs the gate too: it discards the uncommitted changes of the files its caller names, and no more.
// A raw primitive is bannable everywhere else.
// Another file may remove fabric's own bookkeeping, scratch or generated files, or a directory it has just emptied.
// A local archive tag that origin holds at the same commit is no primitive: its tip stays fetchable from origin.
// A local copy of a tag origin's expiry already deleted follows that expiry.
// Where the destructive guard matches the call, the file needs a reasoned allowlist entry there.
// Ownership is a closed set of kinds the gate resolves; a call site picks the kind, never the check.
// Containment resolves symlinks up to the target's last component.
// A link planted after the containment check cannot escape the container.
// The dirtiness probe and the act are not atomic: a write landing between them is lost.
// The probe of a whole worktree's removal also finds commits only its detached HEAD holds.
// In its submodules it finds uncommitted changes, and commits that no remote-tracking branch there holds.
// Those commits are counted from its HEAD, local branches, stash and each tag on a commit its HEAD reflog lists.
// A tag on a commit the submodule's checkout never stood on is not found.
// A submodule checked out at another commit than the worktree records is no loss when that commit is pushed.
// Neither is a commit at which a shallow submodule's history is cut off.
// It also finds files at a submodule path with no checkout, and a submodule repository that no checkout uses.
//
// boltsquash.go is the one file that rewrites the board branch's history, by a leased force push of a squashed chain.
// The push moves origin's board branch only while origin still holds the tip the verb read.
// Its one `UpdateRemoteBranchLeased` call is exempt from the destructive guard for that reason.
//
// publish.go is the one file that sends a commit to origin.
// It checks the commit for secrets first, and refuses one that would publish any with an error wrapping ErrSecretFile.
// Its leased move of a branch runs only behind destroy.go's gate.
// The guard lists the exceptions, each with its reason:
// the squashed board history, the seed of a new clone and the push by hand.
//
// A replay of local commits never leaves one of the commits it started from on no ref, whenever its process ends.
// A commit made while a replay moves the branch onto its picks is put back by a check after that move;
// only the reflog holds it if the process ends before that check.
// Its picks are written as objects first, and the branch then moves once, onto the last of them.
// A by-entry commit of the board is made on the moved branch, so a tag `set-aside/interrupted-replay/` keeps the old tip.
// The replay drops the tag as it ends, except when a failed move onto the picks may have left files in the checkout.
// A board pull, push or reconcile that finds such a tag under the board's locks puts the commits back.
// When it cannot, it stops with an error naming the tag.
// A board commit refuses too while the branch stands on such a tag's tip with files another may have half moved there.
//
// Git writes the files of a branch move before it moves the branch, so a move that ends early can leave a file cut short.
// Each move a replay makes, its restore of the starting tip included, runs under a tag `set-aside/half-move/<branch>/`.
// The tag goes once no file of the move can be left uncommitted.
// A commit or a replay refuses while the branch stands where such a move started and a file of the move is uncommitted.
// The error names the tag, the files and the way forward.
//
// Some commits of a few named files wait for the write lock and need it for themselves alone.
// Each such commit goes through one function per checkout:
// `commitRecords` in the records and `Bolt.commitBoard` in the board.
// Each takes the lock and refuses over half-moved files before the caller's write runs.
// `commitRecordsHeld` is the part of `commitRecords` under the lock, and a caller that already holds the lock calls it.
//
// `ResetPairCode` drops commits from a task branch on purpose, and keeps the old tip under a tag `set-aside/<slug>/`.
// No verb deletes that tag.
//
// # Locks
//
// The engine takes and holds every lock a verb needs.
//
//   - Records writes take the weft write lock, and pushes take `fabric.push.lock`.
//     A verb never waits on one of the two while it holds the other.
//     A commit reads the merge state of the pair under the write lock, before it stages anything.
//   - Commits in the records and the board carry no signature, whatever the user's git config says,
//     since a signing program that waits for a passphrase would hold the write lock against every other writer.
//     A code commit is signed as the config says.
//   - A wait of more than some seconds for the board write lock is logged with the lock's holder.
//   - A fetch, pull or push that writes remote-tracking refs holds the store's remote-refs lock.
//     So does a gc that prunes, since a fetch beside it could write a ref to an object it is about to prune.
//     So does a tag write, for the same reason; a branch written to an old unreachable commit takes no lock.
//   - A realign of the board onto an origin tip that does not descend from the tip it last held, as after a squash,
//     holds the board write lock and the push lock, and judges the realign verdict again under them.
//   - A pair's teardown lock, `fabriclayout.TeardownLockPath`, is shared by the pair's push.
//     Work that makes, tears down, rebuilds, archives, hands over or takes over the pair takes it exclusive.
//   - The parent reset of a hand-over and the hard reset of a pull past a rewritten origin
//     hold the branch's parent lock, which package parentlock owns.
//     Each reads the branch's tip again under the lock, and leaves the branch alone when the tip moved.
//     Neither waits for a lock another run holds or is queued for: the verb fails and can be run again.
//   - A hub workspace regeneration holds `HubWorkspaceLockPath`.
//
// # Which commits belong together
//
// A weft commit names the warp commit it belongs to in its `Warp-SHA` trailer.
// Those trailers are the only record of it: a diff since a warp commit and a pull past a rewritten warp read them.
// A commit made for its own path scope alone, such as a plain `CommitAnchoredPaths`, carries none.
// A merge changes no weft content, so it ends in an empty weft commit that names the merged warp head.
//
// # The mutation record
//
// A mutating verb's result type embeds `MutationRecord`, and a read-only one does not.
// The result holds the record on every return.
// An entry records a change of state, never a no-op or a refusal.
// The `*Mutations` recorder also keeps the local Bolt changes a replay lost or refused, outside the entries,
// and `TakeReplayLosses` hands each one out once, however many callers share the recorder.
//
// # Seams
//
// What fabric needs from a module above it reaches it through a seam installed once per process.
// The required seams are the run-records paths, the run locks and the status codec.
// `SetRunRecordPaths`, `SetRunLocks` and `SetStatusCodec` set them.
// The optional seams are:
// the worktree seam, the push notifier and the Bolt replayers;
// the hub workspace builder and its folder namer;
// the `OriginSeams` a reconcile is handed.
// Each unset one has a stated meaning and its verb goes on.
// Every setter returns a restore that puts back the value before it.
package fabricengine
