// Package gitrepo provides a typed Repo over a single local git checkout.
// It exposes the semantic operations a consumer of a git-backed repo needs,
// so no consumer parses raw git stdout itself.
// It is not a general-purpose git wrapper:
// rebase as a caller operation, interactive staging, conflict resolution and branch management are not supported.
// gitrepo reports conflicts; resolving them is the caller's job.
//
// # Two backends
//
// Reads of local objects and refs go through go-git (gogit.go) and spawn no git.
// Anything that authenticates to a remote or mutates the working tree runs the git CLI through internal/gitexec.
// A few writes in the git dir are made in process, each only where git would write the same bytes.
// They are the registration of a moved linked worktree, a pushed branch's remote-tracking ref with its reflog entry,
// and a branch's upstream section new to the repository's own config file.
// The ref and config writes take git's own lock file for the file they change, so they and a git exclude each other.
// PATTERN-gitrepo-client-boundary states the enforced split and the review obligation of a new CLI call.
// gitexec stays a low-level package that imports no gitrepo or feature package.
//
// The CLI-bound methods stay so because go-git:
//
//   - performs no CRLF conversion, so a file it commits is permanently "modified" to CLI git under core.autocrlf=true;
//   - deletes untracked and gitignored files on a hard reset, which would destroy .lym/, .scratch/ and build output;
//   - moves HEAD before its dirty check on Checkout and Pull, so a rejection leaves a half-applied state;
//   - never invokes a git credential helper and ships no rebase;
//   - reads no `core.excludesFile` in its status, so HasUncommittedChanges, a read, asks the CLI.
//
// The walks of a first-parent history by path or message run git too.
// So does the read of a whole first-parent chain with each commit's author and committer identity:
// go-git decodes every commit and diffs whole trees, which grows to tens of seconds on a long history.
// So do the reads whose answer is git's own judgment or listing.
// These are the porcelain status, the remote listing, commit walks and counts,
// and the ahead-and-behind count of a pair of commits.
// The tree listings, the other diff listings, line counts, the ignore rules and the worktree list run git too.
//
// Some reads answer in process where they can answer exactly as git would, and run git everywhere else.
// They are the config listing, the ref listings, branch checkouts, reflogs and commit probes.
// The ancestry check and the unpushed and unpulled checks answer in process on a history of a few hundred commits.
// The conflicted paths and the tracked-file listing are read from the index.
// The paths that differ between two commits are read by diffing their trees.
// git answers for a filter, a pattern or a repository with a replace ref.
// It also answers for a pathspec on a handle off a checkout root.
// It also answers for a revision other than a full commit name, HEAD or the full name of a ref all worktrees share.
// Each runs git for a wrapped handle and for a repository whose refs are in a backend other than files.
// Each but the config listing also runs git where the environment redirects what git reads, as GIT_INDEX_FILE does.
// So does the fast-import chain writer, which writes commits over existing trees and touches no working tree.
// So does the reflog expiry, which drops the entries a ref's tip no longer reaches.
// Each parses git's output once here, so a caller gets typed values and never reads git's text.
// The merge tree of two commits runs git once per process, which keeps the answer for the next caller.
//
// goGit never calls git.PlainOpen or sets DetectDotGit, and keeps KeepDescriptors false:
//
//   - PlainOpen on a linked worktree returns no error but reports every ref in the shared common dir as absent.
//   - DetectDotGit walks up to an ancestor and can silently open the wrong repository.
//   - KeepDescriptors true locks packfiles and blocks `git worktree remove` on Windows.
//   - extensions.worktreeConfig makes go-git refuse to open; that typed error is wrapped with %w, never swallowed.
//   - go-git reads every file under refs/ as a ref, the `<ref>.lock` file git writes while it updates a ref included,
//     and fails a whole ref listing on such a file while it is still empty.
//     The handle's filesystem hides those lock files from its listings, as git's own listing skips them.
//
// Every handle on a checkout of one common git directory reads objects through one object store the process keeps,
// so a long-lived process decodes a repository's pack indexes once per pack set instead of once per handle.
// A store's cache of decoded objects is bounded.
// Once no read looked up an object for a while, the store drops it and returns the freed memory to the operating system.
// A process that waits between reads then holds its pack indexes and little else.
// The reads through a store are serialized.
// Each read first compares the pack set on disk with the one the index was built from.
// It rebuilds the index when a fetch, repack or garbage collection changed the pack set.
// An object in a packfile written while a read ran still reads as object-not-found.
// readGoGit then rebuilds the index and reruns the read once, when the pack set changed under it.
// A failed index build is never kept.
// Over one, only a read that succeeds without looking up an object, such as of a ref, is returned;
// every other read reports the build's error.
//
// Some outcome classification matches git's untranslated (C/English locale) message text.
// Examples are Push's rebase-retry triggers and the "no rebase in progress" abort check.
// Under a translated locale those matches fail loudly, as a hard push error, never as a silent wrong success.
//
// # The Repo API
//
// New(path) wraps an existing checkout with no validation and no I/O, so it cannot fail.
// NewBare(path) wraps a bare repository the same way and names it to git with --git-dir on every run.
// gitexec's git takes no bare repository a call does not name.
// Clone and Init make a new repository and take its directory, since no repository exists there to wrap.
// gitrepo does not manage repo topology.
//
//   - Fetch refreshes remote-tracking refs without merging, so it never moves the local branch.
//     It prunes the tracking ref of every branch the remote deleted, and never a local tag.
//     It runs one `git fetch --prune origin` where origin's fetch refspecs all land under refs/remotes/,
//     the checked-out branch's remote is origin or unset, and fetch.all and every pruneTags setting are off;
//     otherwise it runs two fetches.
//   - HoldRemoteRefs takes the remote-refs lock, a file in the common git dir that every worktree shares.
//     Fetch, FetchWithArgs, Pull, DropRemoteTracking and DeleteRemoteTrackingRef run under it and wait while it is held.
//     Push methods transfer outside the lock and take it only to write the tracking ref or upstream afterwards.
//     The one exception is UpdateRemoteBranchLeasedUnderHeldLocks, which transfers under the lock its caller holds.
//     A caller that reads origin and then judges the tracking refs holds the lock across both.
//     It passes the pause gate before taking the lock, so a pause never holds a lock others wait on.
//     That gate is the one a handle NewContext returned carries, else the process's installed gate.
//     It waits out the machine's host wait on origin before either, and a remote call made while it is held
//     refuses a standing host wait instead of sleeping it, so no host wait is slept while others queue on the lock.
//   - A push goes out in the repository's push round.
//     That covers a plain push, as Push, PushBranch, PushCommit and PushRebaseFree make,
//     a tag push, a remote-branch delete, and a leased update or delete, whose lease its request carries.
//     It queues its refspec in the common git dir and takes the round lock, passing the pause gate first.
//     The lock's holder sends every refspec queued for one URL in one git push and answers each push its own outcome,
//     so the pushes of every worktree and process of a repository share one connection per round.
//     One git push carries a capped count of refs, which keeps its command line within Windows' limit;
//     a larger batch for one URL goes out in several pushes.
//     A ref the remote refused in a push of several is pushed again alone, so it fails no other ref.
//     SetPushRoundWindow sets how long a process holding the lock waits for more pushes to queue; at zero it pushes at once.
//     UpdateRemoteBranchLeasedUnderHeldLocks is the one push outside the round,
//     for a caller that holds the round lock and the remote-refs lock.
//   - UpdateRemoteBranchLeased and DeleteRemoteBranchLeased act only while the remote branch sits at the expected SHA;
//     a moved branch is ErrLeaseRejected, distinct from any other push failure,
//     and an update refused for want of authentication or permission matches ErrPushAuthRefused.
//   - DeleteRemoteTagsLeased deletes several remote tags in one call, each under its own lease.
//     It queues every tag in the push round before the round runs, and answers each tag its own error;
//     a tag whose lease failed is ErrLeaseRejected and holds back no other tag.
//     It writes no local ref and takes no remote-refs lock.
//   - RefNamespace maps local branch and tag names to the ref names they take on the remote.
//     Its zero value is the identity namespace; gitrepo holds no other layout and follows the remote's refspecs.
//   - A push whose recovery rebase failed and was aborted satisfies errors.Is(err, ErrPullRebaseFailed).
//
// Caller-supplied SHA arguments are validated as plain hex object names before they reach git.
// An option-shaped value such as "--hard" is never parsed as a git flag.
// An invalid SHA surfaces as ErrInvalidSHA, or as false from SHAExists.
//
// # Confined and git-dir handles, and plumbing writes
//
// NewThroughRunner returns a handle whose every local git runs inside a wrapper program that a Runner starts for many.
// The wrapper can, for one, confine git to a worktree and its index.
// NewAtGitDir returns a handle on a git directory, named with --git-dir on every run;
// on a common git dir, HEAD is the main worktree's, and no linked worktree's reflog is written.
// The plumbing writes follow no HEAD.
// UpdateRefFrom moves a ref by compare-and-swap and answers ErrRefMoved when the old value is stale.
// ReadTreeReset, ReadTreeMove, StageIntoIndex and UpdateIndexInfo write an index and, for the first two, a worktree.
// StageUpdateIntoIndex stages into a named index the tracked files' changes alone.
// HasUnmergedEntries reads the checkout's own index for an unresolved conflict.
// MergeTreeStages computes a merge and its conflict entries touching neither.
// TryHoldPushRound and TryHoldRemoteRefs take the two locks of a push without waiting.
//
// # Commits and the never-sweep norm
//
// An automated commit must never absorb content nobody asked it to commit.
// StageAndCommit takes an explicit file list and never wildcard-stages.
// It enforces the norm structurally: its pathspec cannot commit an unlisted path, whatever races it.
// StageAllAndCommit is the opt-in wildcard exception.
// CommitEmpty(msg) records a commit whose only content is msg, for a caller that wants a commit regardless.
// It has no pathspec, so it refuses instead: a dirty index returns ErrIndexNotEmpty without committing.
// That guarantee is narrower: an index write landing between the pre-check and the commit is swept in.
// Serializing writes against that window is the caller's discipline.
// CommitPathAllowEmpty(msg, relPath) scopes the commit to one path and leaves other staged paths staged.
// It never returns ErrIndexNotEmpty.
//
// # SHAExists
//
// A human always has plain git in the working tree,
// so a rebase, amend or force-push can invalidate a stored SHA under any consumer.
// gitrepo is not rebase-aware; SHAExists is a cheap existence check.
// Code that reads a stored SHA calls it first and treats a missing SHA as staleness: it rebuilds or re-syncs.
//
// # Push
//
// Push and PushCoalesced are push-only: committing is the caller's separate, prior step, and push never stages anything.
// Every push names its branch explicitly.
// The checked-out branch goes to the same-named branch of its push remote, its upstream remote or origin.
// A branch with no upstream takes that remote branch as its upstream once the push succeeds.
// Push recovers from one non-fast-forward rejection with a `pull --rebase` and a retry.
// That recovery requires a worktree clean of tracked-file changes.
// A push that recovered rewrote the local commits it replayed,
// so a SHA captured before it, such as StageAndCommit's return value, may name an off-history commit.
// Callers re-read CurrentSHA after a successful push before recording a SHA anywhere.
//
// Push, PushCoalesced and PushRebaseFree also retry a push the remote refuses on the pushed branch.
// The retry uses no rebase or force and runs inside whatever lock the caller holds.
// A push that exhausts its attempts returns an error wrapping ErrPushRetriesExhausted and the last push error.
// It never returns ErrPushRejected.
// A rejection's error carries git's rejection line and the push's `remote:` lines,
// so a hook's own refusal text reaches the caller.
// PushCoalesced takes a single-pusher lock file in the checkout's own git dir before it checks for unpushed work,
// so a burst of concurrent callers collapses into as few pushes as possible.
// Every push or remote-branch delete that lands leaves a trace line naming the checkout, the remote ref and its new tip.
//
// # Pull and reset
//
// Pull is fast-forward-only by contract.
// A diverged local branch is an error and never a merge commit; recovering from divergence is caller policy.
// A non-zero exit names the repo path and git's exit code without git's raw "fatal:" text.
//
// ResetHard points HEAD, the index and the working tree at a caller-supplied SHA.
// It discards local commits and uncommitted changes past it.
// ResetKeep suits a checkout holding uncommitted work.
// It changes nothing and returns git's refusal when an uncommitted change sits in a path the move would rewrite.
//
// # Tree stream
//
// A copy of a checkout is made elsewhere without its history.
// WriteWorktreeTar writes the worktree's tracked and untracked, non-ignored files as one tar stream.
// WriteFilesTar writes the files at the paths it is given the same way.
// ExcludePatterns returns the ignore patterns that live outside those files.
// HasUncommittedChanges reports whether the checkout differs from its commit, as git itself judges it.
//
// The copy can also start from the tree of the checkout's commit, kept in a store of tree objects that holds no commit.
// HeadTree names that tree.
// PresentTrees finds which of a store's trees the checkout holds too.
// TreePack packs the objects of the tree that those trees do not reach.
// WorktreeChanges lists the worktree's files that differ from the tree, which travel as a tar stream beside the pack.
//
// # Tests
//
// broadrig_test.go builds the package's shared scratch repositories and remotes.
// The broad flows of flows_integration_test.go run one family of operations each:
// reads, local writes, push and fetch, the remote-refs lock and the tree stream.
// A new git effect extends its family's flow.
// The choices of where a push lands and what it records are table rows in pushrules_test.go.
package gitrepo
