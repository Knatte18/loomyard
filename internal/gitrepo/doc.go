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
// Anything that authenticates to a remote or mutates the working tree runs the git CLI.
// A test pins the methods that run the CLI, but it cannot see a new call inside a pinned method: review that by hand.
//
// The CLI-bound methods stay so because go-git:
//
//   - performs no CRLF conversion, so a file it commits is permanently "modified" to CLI git under core.autocrlf=true;
//   - deletes untracked and gitignored files on a hard reset, which would destroy .lym/, .scratch/ and build output;
//   - moves HEAD before its dirty check on Checkout and Pull, so a rejection leaves a half-applied state;
//   - never invokes a git credential helper and ships no rebase;
//   - reads no `core.excludesFile` in its status, so every read of a checkout's changes asks the CLI.
//
// The walks of a first-parent history by path or message run git too.
// So does the read of a whole first-parent chain with each commit's author and committer identity:
// go-git decodes every commit and diffs whole trees, which is slow on a long history.
// A merge base comes from git as well:
// go-git lists every ancestor of one of the two commits, where git stops soon after the base.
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
// Every handle on a checkout of one common git directory shares the objects and pack indexes the process keeps in memory.
// The cache of decoded objects is bounded.
// Memory that no object lookup has used for a while returns to the operating system.
// A process about to wait long releases all of it at once with ReleaseObjectMemory.
// The reads of one common git directory's objects are serialized.
//
// Some outcome classification matches git's untranslated (C/English locale) message text.
// Examples are a push's rejection and authentication refusal and a lease that no longer held.
//
// # The Repo API
//
// New(path) wraps an existing checkout with no validation and no I/O, so it cannot fail.
// NewBare(path) wraps a bare repository the same way.
// Clone and Init make a new repository and take its directory, since no repository exists there to wrap.
// gitrepo does not manage repo topology.
//
//   - Fetch refreshes remote-tracking refs without merging, so it never moves the local branch.
//     It prunes the tracking ref of every branch the remote deleted, and never a local tag.
//   - No fetch or pull brings a tag its caller did not name, so a deleted local tag stays deleted.
//     A plain fetch leaves out the configured refspecs that write local tags.
//   - A fetch or pull that fails while refs name objects the repository lacks fetches those objects from origin
//     and runs once more.
//     Refs are never moved or deleted for it, and an object origin does not advertise stays missing.
//     MissingRefTips lists such refs.
//     Bound: only the object a ref names is looked for, not one deeper in its history.
//   - HoldRemoteRefs takes the remote-refs lock, a file in the common git dir that every worktree shares.
//     Fetch, FetchWithArgs, Pull, DropRemoteTracking and DeleteRemoteTrackingRef run under it and wait while it is held.
//     Push methods transfer outside the lock and take it only to write the tracking ref or upstream afterwards.
//     PushArgs is the exception: git writes its tracking refs itself, so its transfer runs under the lock.
//     A caller that reads origin and then judges the tracking refs holds the lock across both.
//     It passes the pause gate before taking the lock, so a pause never holds a lock others wait on.
//     That gate is the one a handle NewContext returned carries, else the process's installed gate.
//     The end of that handle's context ends its wait for the lock.
//     It waits out the machine's host wait on origin before either,
//     and a remote call made while the lock is held sleeps no host wait, so none is slept while others queue on the lock.
//     WithFetchesHeldOff takes the same lock around local work, such as a gc that prunes, and waits for no host.
//     CreateTag and CreateAnnotatedTag take it too, and wait for no pause and no host,
//     so a tag lands before a pruning gc reads the refs, or fails after the prune.
//     Bound: a branch written to an old unreachable commit takes no lock.
//   - A push goes out in the repository's push round.
//     That covers a plain push, as PushCommit makes,
//     a tag push, a remote-branch delete, and a leased update or delete.
//     PushArgs, the push by git's own arguments, takes no part in a round.
//     A push in a round passes the pause gate before it takes the round lock.
//     The pushes of every worktree and process of a repository share one connection per round,
//     and each push gets its own outcome.
//     A ref the remote refused fails no other ref.
//     SetPushRoundWindow sets how long a process holding the lock waits for more pushes to queue; at zero it pushes at once.
//   - UpdateRemoteBranchLeased and DeleteRemoteBranchLeased act only while the remote branch sits at the expected SHA;
//     a moved branch is ErrLeaseRejected, distinct from any other push failure,
//     and an update refused for want of authentication or permission matches ErrPushAuthRefused.
//   - DeleteRemoteTagsLeased deletes several remote tags in one call, each under its own lease.
//     It answers each tag its own error;
//     a tag whose lease failed is ErrLeaseRejected and holds back no other tag.
//     It writes no local ref and takes no remote-refs lock.
//   - RefNamespace maps local branch and tag names to the ref names they take on the remote.
//     Its zero value is the identity namespace; gitrepo holds no other layout and follows the remote's refspecs.
//
// Caller-supplied SHA arguments are validated as plain hex object names before they reach git.
// An option-shaped value such as "--hard" is never parsed as a git flag.
// An invalid SHA surfaces as ErrInvalidSHA, or as false from SHAExists.
//
// MergeTreeStages computes a merge and its conflict entries touching neither a worktree nor an index.
// MergeTreeFrom does the same from a merge base its caller names.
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
// CommitEmptyKeepingStaged(msg) records such a commit over a dirty index and leaves every staged path staged.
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
// A push only pushes: committing is the caller's separate, prior step, and push never stages anything.
// Every push names its branch explicitly, except PushArgs, which sends what its arguments name.
// PushCommit with no remote named sends to the branch's push remote, its upstream remote or origin.
// A branch with no upstream takes that remote branch as its upstream once that push succeeds.
// No push rebases, so a rejected one returns ErrPushRejected and leaves the local commits and the worktree as they were.
//
// PushCommit retries a push whose branch the remote refuses for a transient reason.
// The retry uses no force and runs inside whatever lock the caller holds.
// A push that exhausts its attempts returns an error wrapping ErrPushRetriesExhausted and the last push error.
// It never returns ErrPushRejected.
// A rejection's error carries git's rejection line and the push's `remote:` lines,
// so a hook's own refusal text reaches the caller.
// PushLockPath names the single-pusher lock file in the checkout's own git dir.
// A caller that lets one push run at a time takes it around the push.
// Every push or remote-branch delete that lands leaves a trace line naming the checkout, the remote ref and its new tip.
// The line of PushArgs names the checkout and the refspecs it sent.
//
// # Pull and reset
//
// Pull is fast-forward-only by contract.
// A diverged local branch is an error and never a merge commit; recovering from divergence is caller policy.
//
// ResetHard points HEAD, the index and the working tree at a caller-supplied SHA.
// It discards local commits and uncommitted changes past it.
// ResetKeep suits a checkout holding uncommitted work.
// It changes nothing and returns git's refusal when an uncommitted change sits in a path the move would rewrite.
//
// # Tree stream
//
// A copy of a checkout is made elsewhere without its history.
// WriteFilesTar writes the worktree's files at the paths it is given as one tar stream, and names the blob of each.
// IsBlob tells whether a file still has the bytes of such a blob, or of a tree's.
// ExcludePatterns returns the ignore patterns that live outside those files.
// HasUncommittedChanges reports whether the checkout differs from its commit, untracked files included.
// Neither it nor Status lets the user's `status.showUntrackedFiles` setting hide an untracked file.
//
// The copy can also start from the tree of the checkout's commit, kept in a store of tree objects that holds no commit.
// HeadTree names that tree.
// PresentTrees finds which of a store's trees the checkout holds too.
// TreePack packs the objects of the tree that those trees do not reach.
// WorktreeChanges lists the worktree's files that differ from the tree, which travel as a tar stream beside the pack.
package gitrepo
