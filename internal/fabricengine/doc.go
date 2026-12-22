// Package fabricengine is lym's sole warp↔weft git-coordination module.
// It runs the git of every fabric verb over two `internal/gitrepo.Repo` stores: the code side (warp) and records (weft).
// It presents the two to the rest of lym as one repository.
// A warp branch `<branch>` always pairs with the weft branch `<branch>-weft`;
// the suffix is fixed and non-configurable.
// `Open` is the constructor other packages call.
//
// A verb's rules live in `internal/fabriccore`.
// This package reads the facts a rule asks for and runs the actions it lists.
// It also holds what a rule cannot: the locks, the guards, the mutation record and the seams.
// The same split holds for the rules outside a verb's snapshot.
// Those include the rules of a rescue push, a merge's leftovers and the changed config files.
// They also include the rules of an archive tag and its namespace, a pair's completeness and the listed code worktrees.
// `internal/fabriccore` decides each, and this package reads the facts and acts.
//
// # The reader
//
// `runRule` asks the rule again after each phase and each action list, so every next step is the rule's.
// `snapshotReader` holds one read function per `fabriccore.Field`.
// Within one run of a rule it reads a field once a phase, and again in that phase only when an answer names it stale;
// a field asked in a later phase is read again then, under that phase's lock.
// A cursor field, which reads the item a walk or a retry loop stands on, is read on each ask.
// A field whose read fetches fetches its side at most once a phase under the same rule.
// The reader opens one repository handle per directory, shared by its reads, the verb's locks and the run's runners.
// A read that fails only as transport failures enters the snapshot as read failures,
// so the rule decides what an unreachable origin means.
// A reader is not safe for concurrent use.
//
// A run another machine owns is read from origin's records branch as last fetched, with no network call:
// its records from the tip's tree, and the age of the owner's last push from `OriginRecordsPushedAt`.
//
// The engine runs git only through typed `gitrepo` methods and parses no git output.
// Two files run git through `gitexec` themselves: destroy.go for its destructive calls and housekeeping.go.
// housekeeping.go runs gc and repack, and deletes a local archive tag origin holds at the same commit.
// With the origin retention on, it also deletes a records store's local archive tag that origin's expiry discarded.
// It also expires a realigned Bolt's reflog entries for the old board history.
// It holds the daily expiry of the records store's archive tags on origin, whose leased deletes go through gitrepo.
// A store whose ref storage is `files` has its refs read in process; any other is read through git.
//
// # The runner registry
//
// `runnerRegistry` in runners.go holds one runner per action kind, shared by every verb that lists the kind.
// A runner takes its inputs from its action's fields and the run's `runEnv`.
// It returns the facts it produced on the outcome.
// It keeps no state that a later read copies into the snapshot,
// so a verb's action list is its whole git sequence.
// An action list runs in order until an action is not done.
// `outcomeClassOf` is the one place an error is mapped to the outcome class a rule decides on.
//
// # Guards
//
// destroy.go is the one file that performs a destructive primitive.
// One exception is the allowlisted leased push of boltsquash.go described below.
// The other is housekeeping.go's leased delete of archive tags on origin.
// The guard admits that call by a token-scoped exemption.
// The primitives are:
// a removal of a path, a worktree, a link or a branch;
// a branch delete or leased force push on a remote;
// a hard reset of a checkout.
// Each executor there either runs the gate or meets a guard its doc comment names.
// The gate checks containment, ownership, dirtiness and force against live state.
// The executor then acts itself, so a raw primitive is bannable everywhere else.
// Another file may remove fabric's own bookkeeping, scratch or generated files, or a directory it has just emptied.
// A local archive tag that origin holds at the same commit is no primitive: its tip stays fetchable from origin.
// A local copy of a tag origin's expiry already deleted follows that expiry.
// Where the destructive guard matches the call, the file needs a reasoned allowlist entry there.
// Ownership is a closed set of kinds the gate resolves; a call site picks the kind, never the check.
// Containment resolves symlinks up to the target's last component.
// The executors act through an `os.Root` at the container, so a link planted after the check cannot escape it.
// The dirtiness probe and the act are not atomic: a write landing between them is lost.
//
// boltsquash.go is the one file that rewrites the board branch's history, by a leased force push of a squashed chain.
// Its verb pushes what the board owes and pulls, reads the tips and the chain, and writes the fold as new commits.
// The new commits reuse the trees the chain already holds, and the rule checks them against the chain read.
// Only then does the push move origin's board branch, and only while origin still holds the tip the verb read.
// The steps up to the push hold no board write lock and no push lock; the pulls and the push take their own.
// Its one `UpdateRemoteBranchLeased` call is exempt from the destructive guard for that reason.
//
// A run keeps the ownership token of each path and branch it creates in `createdTokens`.
// An inverse action that undoes a creation presents that token to the gate.
//
// # Host git
//
// A pair's own branch is the one name of the pair with a local code branch, found without reading any HEAD.
// `HostGit` commits, resets and stages on it for a confined session, whose worktree, index and admin dir it writes.
// What reads or writes the worktree or its index runs confined under the hub's host git policy.
// `CheckHostGit` tells ahead of any operation whether that policy is installed and approved.
// An approved policy gets a refusal of its own while the machine lacks a layer it enforced at the approval.
// Ref moves and commit objects are made outside it, on the common git dir.
// Each move is a compare-and-swap from the tip read.
// Every file the session can write is opened without following a symlink, and a linked git file of the branch refuses.
//
// `ReadHostGitFacts` reads what an admission rule judges one such stage, commit or reset by, running no filter.
// `RunHostGitOperation` runs the admitted operation and answers as git would, with an exit status and two streams.
// A tenter start costs far more than the git it runs,
// so the confined git runs of one `HostGit` share a tenter start, which runs them one after another.
// The exception is a stage's add, in the index stage and in the records commit, which has a start of its own.
// That start has exited before the gitlink check that follows the add, so the add cannot answer for the check.
// A later start otherwise follows only a wait on a lock another process holds,
// or a registering start that checks git trees.
// Inside tenter's PID namespace, no process a git leaves behind outlives that git.
// `OpenHostGitFor` makes that start as it opens for any kind but a stage or a commit.
// A refused policy so changes nothing.
// A stage or a commit makes it at its first confined run, whose refusal is the same, and a commit writes its tree once.
//
// `OpenHostRecordsGit` and `ReadHostRecordsFacts` do the same for the pair's records worktree.
// Its own branch is the records branch of the own code branch.
// There a records commit commits the worktree content of its pathspecs alone.
// A records pull fast-forwards the branch, its index and its worktree to its upstream.
// `ReadHostBoltFacts` and `RunHostBoltOperation` serve a board commit and a board pull in the hub's Bolt checkout.
// That checkout is the records store's main checkout, where no confined host git opens.
// Their git therefore runs in process, as every host verb's git there does.
// A board commit takes no board write lock, which the asking verb holds; a board pull takes the board's locks itself.
// Inside a tent, a process hands each commit and pull of its own pair's records worktree to the host.
// It does the same with each commit and pull of its hub's Bolt checkout.
// Both go through the routes `InstallTentHost` installs.
// The process writes every other records worktree and Bolt checkout itself.
//
// `HostMergeIn`, `HostMergeStage`, `HostMergeContinue` and `HostMergeAbort` run the merge flows for such a session.
// The code side acts on the own branch as above, and checks the merge record against what the host reads itself.
// The records side runs its git as any merge does, with these differences.
// It fetches nothing and opens its files without following a link.
// It refuses a linked git file when the run takes up the pair, and again before its write lock.
// Bound: the objects directories are not checked for links, so git writes loose objects through a planted one.
//
// # Locks
//
// The engine takes and holds every lock a verb needs; the core never does.
// A phase's lock is taken at the phase's first request.
// Every phase lock is held until the rule's run returns, and they are released in reverse order.
//
//   - Records writes take the weft write lock, and pushes take `fabric.push.lock`.
//     A verb never waits on one of the two while it holds the other.
//   - A fetch, pull or push that writes remote-tracking refs holds the store's remote-refs lock through `gitrepo`.
//   - A realign of the board onto an origin tip that does not descend from the tip it last held, as after a squash,
//     holds the board write lock and the push lock, and judges the realign verdict again under them.
//   - A pair's teardown lock, `fabriclayout.TeardownLockPath`, is shared by the pair's push.
//     Work that makes, tears down, rebuilds, archives, hands over or takes over the pair takes it exclusive.
//   - A hub workspace regeneration holds `HubWorkspaceLockPath`.
//
// # The mutation record
//
// Every mutating verb builds one `*Mutations` recorder and threads it through everything it performs.
// It copies the recorder's snapshot into the result on every return.
// An entry is appended right after a primitive changed state, never for a no-op or a refusal;
// the executors in destroy.go record their own kinds.
// The recorder also keeps the local Bolt changes a replay lost or refused, outside the entries,
// and `TakeReplayLosses` hands each one out once, however many callers share the recorder.
// A mutating verb's result type embeds `MutationRecord`, and a read-only one does not.
// `TestMutationRecord_FabricengineProductionSource` in `cmd/lym` guards it.
//
// # Seams
//
// What fabric needs from a module above it reaches it through a seam installed once per process.
// The required seams are the run-records paths, the run locks and the status codec.
// `SetRunRecordPaths`, `SetRunLocks` and `SetStatusCodec` set them;
// a verb whose run would use one that is unset refuses before acting.
// The optional seams are:
// the worktree seam, the push notifier and the Bolt replayers;
// the hub workspace builder and its folder namer;
// the `OriginSeams` a reconcile is handed.
// Each unset one has a stated meaning and its verb goes on.
// Every setter returns a restore that puts back the value before it.
package fabricengine
