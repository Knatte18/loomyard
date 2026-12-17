# PATTERN-tent-git-writes

A tented session writes the code store's git only through lym:
a typed operation lym's git shim sends through the strand broker, run on the host in the caller's worktree
on its own branch above its pushed tip, or a gated lym run of a merge step or Master's report-head reset.
The tent holds no write grant on the `objects`, `refs` or `logs` of the code store or of the records store, Bolt's common dir,
so the real git called past the shim fails there.
A lym verb's commits and pulls of the session's own pair's records and of its hub's Bolt checkout reach the host through the broker.

## The shim

Rule: Every LLM session a tented start or revival launches finds lym's git shim first on its PATH;
code lym runs gets a PATH without it.

- The shim directory lies under the git shim root in lym's per-user state directory, one per lym binary, keyed by its path.
  Its one script `git` runs that binary's hidden `gitshim` verb.
  lym writes the script by rename before each tented start, and leaves an equal one in place.
- The agent policy grants the directory `[read, exec]` through its `git_shim_dir` placeholder, and no grant writes it.
- Gate tiers, `lym gate test` and `lym gate card-verify` children, verify lines and every other code-run confinement
  run with each shim directory taken off PATH.
  A verify or card line that is one `lym gate test --wait` call keeps the session's environment,
  and that call takes the shim off what it runs.
- The shim is a convenience, never the boundary:
  a session that calls the real git by its full path skips it, and the grants refuse that git's writes.
- With `shuttle.tenting` at shim, a session lym starts outside tenter finds the same shim first on its PATH,
  written before each such start, and its code-store writes go through the broker the same way.
  Nothing confines that session, so the real git called past the shim writes the store.
  A session of the prime's checkout, and a run kept outside tenter, get no shim.

Held by `TestGitShimDirs` in `internal/tenting/gitshim_test.go`, `TestForAgent_FillsTheGitShimDir` in `internal/tenting/tenting_test.go`
and `TestTentAccount` in `internal/shuttleengine/tenter_test.go`.

## The real git

Rule: lym's own git inside a tent is the real git, the first `git` on PATH outside the shim root;
no `gitexec` spawn reaches a shim.

- The resolver skips every directory under the shim root, whichever binary keys it,
  and every directory whose `git` opens with the shim script's header.
- The shim runs the real git through the same resolver.

Held by `TestRealGit_SkipsEveryShimDirectory` in `internal/gitexec/realgit_test.go`
and `TestRun_NeverStartsAShimDirectorysGit` in `internal/gitexec/realgit_spawn_test.go`.

## Routing and the shim's table

Rule: The shim routes only the session's code store, the common dir `LYM_CODE_STORE` names, compared by resolved real path.
There it forwards `add`, `commit` and `reset` in closed forms, refuses a closed list of other write forms with a way forward,
and passes every other subcommand to the real git.

- Every other repository passes through untouched: the records worktree, Bolt, `.scratch/` repositories and test repositories.
- Forwarded: `add` with pathspecs, `-A` or `-u`;
  `commit` with `-m` or `-F`, optionally with `-a`, `--allow-empty` or `--no-verify`;
  `reset` with `--soft`, `--mixed` or `--hard` and an optional commit.
- Refused on a forwarded subcommand: any other flag, `commit --amend`, a commit with no message or with pathspecs,
  a pathspec with git's `:` magic, a location option or variable, and an effective directory outside `LYM_WORKTREE`.
  A hook's `add` into the caller's own admin dir and index is forwarded.
- Refused outright: the write forms of `branch`, `tag`, `stash`, `worktree`, `notes`, `reflog`, `symbolic-ref`,
  and of `checkout` or `switch` that create a branch;
  and `update-ref`, `merge`, `rebase`, `cherry-pick`, `revert`, `am`, `fetch`, `pull`, `push`, `gc`, `repack`, `prune`,
  and the other writers of objects and refs.
  The list is a message aid: a write form it misses fails on the grants.
- The shim rewrites each pathspec relative to the worktree root, reads a `-F` file or standard input itself,
  and forwards `commit -a` as a stage and then a commit.
- Before it forwards a commit, it runs the repository's `pre-commit`, `prepare-commit-msg` and `commit-msg` hooks
  in the session, inside its tent where it has one;
  the host runs no hook, and `post-commit` does not run.
- A `reset` given paths, and every other form that writes only the worktree, the index and the worktree's admin dir, passes through.

Held by `TestRead` in `internal/gitshim/read_test.go` and `TestRun_RunsTheHooksAndForwardsOrPasses` in `internal/gitshim/run_test.go`.

## Placement and rules

Rule: The broker acts only in the worktree the caller's pane identity record names,
on the pair's own branch read from its slug and the code store's local branches, never from HEAD;
it refuses every operation in the prime.
A records commit acts in the records worktree of the caller's own pair, on the records branch of that own branch;
the section `The own records commits` holds its rules.
A records pull acts there too, and a board commit or board pull in the hub's Bolt checkout, on the branch its HEAD names;
the section `The board writes and the records pulls` holds their rules.

- A commit or a ref-moving reset refuses while HEAD is not a symbolic ref to the own branch,
  or while a merge, rebase, cherry-pick or revert is in progress.
- A ref-moving reset refuses below the floor: the tip of the branch's origin tracking ref,
  or its merge base with the parent branch when there is none.
  It refuses a target that is neither an ancestor of the branch's tip nor in a reflog entry the host wrote under the broker's mark.
- A reset that moves no ref refuses while HEAD is a symbolic ref to another commit, and a `--soft` reset refuses during a merge.
- A stage refuses a path that reaches an embedded repository or a gitlink, and a pathspec outside the worktree.
- A session with no pane identity record, such as an operator's `lym claude run` under tenter, is not placed;
  the broker refuses it, and such a session commits from a host shell.

Held by `TestDecide` in `internal/strandbroker/decide_test.go`.

## Host execution

Rule: The host runs each operation through `fabricengine`'s verbs on the own branch, named with its old tip;
no host git follows the worktree's HEAD.

- Commits and ref moves are plumbing outside every confinement:
  `commit-tree` with its parents named, and `update-ref` by compare-and-swap with the common dir as git dir.
  Each move writes a reflog entry under the broker's mark.
- Git that reads or writes the worktree or its index runs under the host git policy, `internal/tenting/hostgitpolicy/grants.yaml`,
  read from its config directory under `tenter-git` in lym's per-user state directory, one per hub.
  It grants no write on the store's `refs` or `logs`, and no network.
  While that policy is missing or not approved, each operation refuses with nothing changed, naming the copy and `lym tenter approve`.
- A layer the machine enforced at the approval and lacks now refuses each operation too.
  That refusal names the layer and the machine's repair, and never calls the policy missing or not approved.
  Only a refusal whose lym binary was replaced on disk during the start is tried again, under the same policy and approval:
  tenter cannot mount a replaced binary by its name, and so reports a layer missing that the machine enforces.
- A stage runs `git add` against a private copy of the index in a stage directory under `lym-host`,
  and refuses a gitlink under its pathspecs before and after the add.
- The host opens a file the tent can write without following a link, and takes only a regular file.
- A ref-moving reset takes the push round lock and the remote-refs lock without waiting,
  then reads the floor and origin's tip of the branch again before its swap.

Held by `TestHostGitRequest_ActsOnTheOwnBranchFromItsFacts` in `internal/fabricengine/broadhostgitrequest_linux_test.go`,
`TestHostGit_RunsEachOperationOnTheOwnBranchUnderThePolicy` in `internal/fabricengine/broadhostgit_linux_test.go`,
`TestOwnBranchPlumbing` in `internal/gitrepo/ownbranch_integration_test.go`
and `TestForHostGit` in `internal/tenting/hostgit_test.go`.

## The grants

Rule: The shipped agent policy, `internal/tenting/agentpolicy/grants.yaml`,
grants no write on the `objects`, `refs` or `logs` of the code store or the records store;
the worktree's and the records worktree's own admin dirs stay writable, so their index and HEAD stay the session's.

- The policy parses to the same policy as tenter's `cli/testdata/lym-agent/grants.yaml` at the tenter version `go.mod` requires,
  so tenter's escape tests prove it.
- No grant writes another worktree's admin dir of either store.
- In the prime the grant on the checkout's git dir covers the common dir, which is why no session starts tented there.

Held by `TestAgentPolicy_GrantsNoWriteOnEitherStore` and `TestAgentPolicy_MatchesTenterLymAgentTestData`
in `internal/tenting/agentpolicy_test.go`,
and `TestAgentPolicy_ATaskSessionWritesItsIndexAndNoRefOfEitherStore` in `internal/tenting/agentpolicy_hub_linux_test.go`.

## The start check

Rule: A tented launch, revival or code run is refused while its tent can write the `objects`, `refs` or `logs`
of the code store or, in a hub, of the records store, the git shim root or the root of the host git policies;
the refusal names the shipped agent policy's copy over the start's grants file and `lym tenter approve` as the way forward.
A tented launch or revival in the prime is refused whatever the probes find, and however tenter's check start fails,
naming the host shell or `shuttle.tenting` off.
A tented launch or revival in a hub is refused while the hub's host git policy is missing or not approved,
naming its directory, the copy and `lym tenter approve`; lym installs and approves no policy itself.
A launch or revival at shim in a hub is refused for a missing or unapproved host git policy too.
A launch or revival in a hub, tented or at shim, is also refused under an approved policy
whose approval had a layer the machine lacks now,
and that refusal names the layer and the machine's repair.
The prime gets no shim and no such check.

- In tenting state n/a, on a kernel that cannot enforce tenter's file grants, no start makes a check start,
  so none of these refusals applies.
- A code run starts no session, so it is refused neither in the prime nor for the host git policy.
- A worktree root that holds no git checkout has no host git, so a start from it is not refused for the host git policy.

Held by `TestTentReach` in `internal/shuttleengine/tenterreach_test.go`,
and `TestRunner_StartsSessionsInTenter` and `TestRevivalLine` in `internal/shuttleengine/tenter_test.go`.

## lym's own writes

Rule: A lym verb that writes the code store inside a tent refuses before any code-store write, naming the host shell,
reaches the host as a gated run, or writes none.

- A merge task writer's `lym fabric merge-in`, `merge-stage`, `merge --continue` and `merge --abort` run as the gated kind `fabric-merge`,
  and Master's `lym webster reset --to report-head` as `webster-reset`; each acts on the own branch alone.
- Every other `lym fabric` verb that writes the code store refuses when the repository it acts on is `LYM_CODE_STORE`,
  whatever the role, so a hardener's sandbox hubs still run.
- A tented `MergeTree` writes its trees into a private object directory,
  and `lym beam ready` and `lym beam merge-parent` take no fetch.

Held by `TestSandboxedRoleGuard` in `internal/fabriccli/roleguard_test.go`,
`TestHostMerge_StepsActOnTheOwnBranchOnly` in `internal/fabricengine/broadhostmerge_linux_test.go`,
`TestResetForTent_MovesOnlyTheOwnBranch` in `internal/webstercli/hostreset_test.go`
and `TestMergeTree_InsideATentLeavesTheStoreUnchanged` in `internal/gitrepo/merge_integration_test.go`.

## The own records commits

Rule: Inside a tent, lym's commit of the own pair's records worktree runs on the host as the broker's records commit;
the verb commits every other records worktree in process, which the grants refuse inside a tent.
The own pair is the one `LYM_WORKTREE` names.

- The commits that go this way are `CommitRecordsPaths`, `CommitAnchoredPaths` and its trailers form,
  `CommitEmptyWithTrailers` and the records side of `Fabric.Commit`.
- The lym binary installs the routes `creelcli.TentHost` answers through `fabricengine.InstallTentHost`.
  `fabricengine` imports neither creel nor the broker, so the binary wires the two.
- The broker admits a records commit as it admits a code commit, on the records branch of the own code branch.
  HEAD is the records worktree's, and pathspecs that reach an embedded repository or a gitlink are refused.
- The host stages the pathspecs into the records worktree's index.
  It then builds the commit's tree in an index of its own over the branch's tip,
  so another staged path stays staged and out of the commit.
  It runs that git under the host git policy, and moves the branch by compare-and-swap.
- The host takes no records write lock: the verb that asks holds that lock across its request.

Held by `TestDecide` in `internal/strandbroker/decide_test.go`
and `TestHostGitRequest_ActsOnTheOwnBranchFromItsFacts` in `internal/fabricengine/broadhostgitrequest_linux_test.go`.

## The board writes and the records pulls

Rule: Inside a tent, lym's commit of paths in its hub's Bolt checkout runs on the host as the broker's board commit,
its pull of that checkout as the board pull, and its fast-forward of the own pair's records worktree as the records pull.
The verb writes every other Bolt checkout and records worktree in process;
inside a tent the grants refuse each such write that reaches the hub's records store.

- The commits that go this way are `Bolt.Commit`, `Bolt.CommitWritten`, `Bolt.CommitPathsHeld`
  and the commits of `Bolt.PullThenCommitWritten`.
  The pulls are `Bolt.Pull`, with the replay and realign it runs, the pull of `Bolt.PullThenCommitWritten`, and `Fabric.PullWeft`.
  The retry of a rejected `Bolt.Push` asks for the board pull in place of its own fetch and replay, and pushes in process.
- A board commit carries a message and pathspecs, and a pull carries nothing beside its operation.
- The broker admits each for any caller outside the prime as it admits a records commit:
  HEAD on the branch, no unfinished operation, and no pathspec of a commit that reaches an embedded repository or a gitlink.
  The Bolt checkout's branch is the one its HEAD names, and a records pull's is the records branch of the own code branch.
- Bolt is the records store's main checkout, where no confined host git opens,
  so the host runs the board commit and the board pull through fabric's Bolt verbs in its own process,
  as every host verb that writes the board does.
- The records pull fetches the store, moves the records branch to its upstream by compare-and-swap,
  and then moves its index and worktree with a two-tree read under the host git policy, keeping uncommitted changes.
  A branch already at or ahead of its upstream moves nothing.
  A branch with no upstream, one diverged from its upstream, and a move that would overwrite a change are refused,
  with nothing moved.

Held by `TestDecide` in `internal/strandbroker/decide_test.go`
and `TestHostGitRequest_ActsOnTheOwnBranchFromItsFacts` in `internal/fabricengine/broadhostgitrequest_linux_test.go`.

## The locks across the broker

Rule: The host takes no lock that the asking verb may hold across its request,
and a verb asks for a host operation that takes a lock while it holds none of that lock.

- A records commit, a records pull and a board commit take no records or board write lock:
  the verb that asks holds the one it needs.
- A board pull takes the board checkout's push lock and the board write lock, as every Bolt pull does.
  `Bolt.Pull` takes neither before it asks.
  `Bolt.PullThenCommitWritten` asks before it takes the board write lock for its writes,
  so a write can follow a commit another writer landed after the pull.
- A records pull takes the store's remote-refs lock for its fetch alone, which no caller of the pull holds.

Held by `TestHostGitRequest_ActsOnTheOwnBranchFromItsFacts` in `internal/fabricengine/broadhostgitrequest_linux_test.go`.

## End to end

`TestSmokeTentedCallerReachesTheHostOnlyThroughTheBroker` in `internal/creelcli/smoke_broker_test.go` runs one tented flow
on a real reed server and creel daemon.
Its steps `checkGatedKindsRunOnTheHost`, in `internal/creelcli/smoke_broker_hostruns_test.go`, hold the two gated kinds,
and its steps `checkGitReachesTheHostThroughTheShim`, in `internal/creelcli/smoke_broker_gitshim_test.go`, hold a tented session's git.
