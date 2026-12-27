# PATTERN-gitrepo-client-boundary

## Git client boundary

Rule: Running git: `gitexec.Run`, or `runChecked` and its kin in `internal/gitrepo`,
raw only at pinned `//gitexec:raw` sites;
in `internal/gitrepo`, local reads via `readGoGit` and `dotgit` except where the bullets below run git;
transients via `.git/info/exclude`, never `git add -f`. (test)

`internal/gitrepo` splits local from remote by client.
Go-git and the `dotgit` geometry do its local reads;
`gitexec` owns anything that authenticates to a remote or mutates the working tree.

- A local read also runs git where go-git lacks the mode, as first-parent blame,
  or where its walk grows with the history, as a first-parent walk by path or message.
- A local read runs git too where its answer is git's own judgment or listing,
  as a porcelain status, the ignore rules, or a commit count.
  A read that answers one of these in process runs git wherever it cannot answer as git would.
- Git's output is parsed in `internal/gitrepo` and returned as typed values, so no caller parses git's text.
  Fabric parses none: its reads are typed `gitrepo` methods and `dotgit` geometry.

Every CLI-bound method is pinned in `cmd/lym/gitrepoboundary_test.go` (`TestGitrepoBoundary_PinnedRunCallSites`).
Review a new git call inside an already pinned method by hand: the test cannot see it.

- A write in the git dir runs git,
  bar the writes `internal/gitrepo` makes in process where git would write the same bytes.
  They are a moved worktree's registration, a push's remote-tracking ref with its reflog entry,
  and a branch's upstream section new to the repository's own config file.
  Each runs git wherever git could write otherwise, as for a ref backend other than files or a name git would quote.
- A ref or config write takes the lock file git takes for the file it changes:
  `<file>.lock`, created only where none exists and renamed over the file to commit.
  So it and a git writing the same file exclude each other, and a held lock leaves the write to git.
  A ref write appends the reflog entry git would, under git's committer identity and its `core.logAllRefUpdates` rule,
  before the rename.
- The parity oracle `internal/gitrepo/internal/gitoracle` never imports `gitrepo`.
  It imports only the standard library and `gitexec`, and its `TestLeafInvariant_AllowlistOnly` enforces it.

### Checked calls

Running git goes through `gitexec.Run`, or in `internal/gitrepo` through `runChecked`
or its kin that feed stdin, add to the environment or bound a remote command.
A raw `RunGit` or `r.run` call stands only at a site pinned with a `//gitexec:raw` marker.

`TestCheckedCallInvariant_RawSitesMarkedAndPinned` in `cmd/lym` pins the sites per package.
It matches text, so review holds a call split across lines or added inside an already marked region.

### Never force-add

A transient file is kept out of the index through `.git/info/exclude`, and lym never runs `git add -f`.
`internal/gitrepo/noforceadd_test.go` enforces it for the files directly in `internal/gitrepo`;
elsewhere review holds it.

### The go-git read helper

Every go-git read in `internal/gitrepo` runs through `readGoGit` in `gogit.go`,
the only production caller of `goGit()`.
It serializes reads over the object store the common git directory's checkouts share,
and retries once when an object is missing because the pack set changed.

- A read closure resolves everything it needs from the handle it is given and calls no other `Repo` method:
  the lock is not reentrant, and the closure may run twice.
- A method that expects a missing object maps the not-found after `readGoGit` returns.

`TestGoGitCallers_OnlyReadGoGitCallsGoGit` enforces the single caller.
`TestMixedBackend_RepackBetweenCommitAndRead` and `TestGoGit_StandaloneRepo` cover the stale index.

## Repository programs

Rule: Starting git: every child but the unconfined spawns takes lym's own hooks and runs no program of the repository's,
and takes a bare repository only when the call names it with `--git-dir`. (test)

A hook or a program-running config key an agent writes in a worktree would otherwise run at lym's next git call.
`gitexec`'s package doc, under "Repository config", states what every child is started with,
the unconfined spawns, the overridden keys and what `-c` cannot reach.

`TestRun_StartsNoProgramTheRepositoryNames` and `TestRun_EntersNoRepositoryTheCallDoesNotName`
in `internal/gitexec` enforce it.

## Remote-refs lock

Rule: Writing remote-tracking refs by fetch, pull or push:
under the repository's remote-refs lock via `gitrepo`, waiting while held;
the pause gate, writes that take none and judges that hold it per the background. (test)

`internal/gitrepo`'s package doc states how the lock is waited for, host wait included.

- Every taker but a tag write passes the pause gate before it takes the lock,
  and until the release every call through that gate passes.
  A paused process therefore never holds the lock,
  and no other process, an exempt cancel included, waits on a pause through it.
- A push's transfer, retries included, runs outside the lock, since a push to the push URL writes no tracking ref.
  After a successful transfer it takes the lock to write the tracking ref and, on a first push, the upstream.
  A tracking ref a later fetch already moved past the pushed commit stays where it is.
- Two pushes transfer under the lock:
  `UpdateRemoteBranchLeasedUnderHeldLocks`, whose caller holds it together with the push round lock,
  and `PushArgs`, whose git writes the tracking refs itself.
- A tag push, a `--refmap=` fetch and a probe-clone fetch write no remote-tracking ref and take no lock.
- A judge of origin against tracking refs holds the lock from reading origin to its verdict,
  so no tracking-ref write lands between the read and the verdict.
  A push transfer that lands meanwhile is judged against the origin read before it.
- A gc that prunes holds the lock, through `WithFetchesHeldOff`,
  since a fetch beside it could write a ref to an old object the gc is about to prune.
- A tag write through `gitrepo` holds the lock for the same reason, and waits for no pause and no host.
  Bound, left to review: a branch written to an old unreachable commit takes no lock.
- A fetch or pull through `gitrepo` brings no tag its caller did not name,
  so it never brings back an archive tag the retention dropped.
- A fetch or pull that fails while a ref's object is missing restores the object from origin and runs once more.
  The restore fetches from a throwaway repository into the shared object store with maintenance off,
  since maintenance there would prune the store by the throwaway's few refs.

`TestRemoteRefsLock` in `internal/gitrepo` holds that fetch, pull, push and a tag write wait for the lock,
and `TestRemoteRefsLock_FabricengineFetchesWritingTrackingRefsGoThroughGitrepo` in `internal/fabricengine`
catches a fetch there that skips it; review holds the rest.
