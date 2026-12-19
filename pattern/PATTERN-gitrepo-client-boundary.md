# PATTERN-gitrepo-client-boundary

Running git or writing remote-tracking refs goes through `gitexec` and `gitrepo`, raw only at pinned sites; every git child of lym's takes lym's own hooks and runs no program of the repository's, the program-running keys gitexec's package doc lists being overridden, while the agent's git shim passes the agent's own git calls through and runs the commit hooks in the session, inside its tent where it has one; a git child runs under tenter's freeze while a `git_check` start runs; fabric parses no git output, `gitrepo` and `dotgit` do; a git-dir write runs in process only where git writes the same bytes, a ref or config write under git's lock file; fetch, pull and push run under the remote-refs lock.

## Git client boundary

Rule: Running git: `gitexec.Run`, or `runChecked` and its kin in `internal/gitrepo`, raw only at pinned `//gitexec:raw` sites; in `internal/gitrepo`, local reads via `readGoGit` and `dotgit` except where the bullets below run git; transients via `.git/info/exclude`, never `git add -f`. (test)

`internal/gitrepo` splits local from remote by client.
Go-git and the `dotgit` geometry read own local reads;
`gitexec` owns anything that authenticates to a remote or mutates the working tree.

- A local read also runs git where go-git lacks the mode, as first-parent blame,
  or where its walk grows with the history, as a first-parent walk by path or message.
  Go-git decodes each commit and diffs whole trees, so a long history costs it tens of seconds.
- A local read runs git too where its answer is git's own judgment or listing,
  as a porcelain status, the ignore rules, or a commit count.
  The config listing reads in process through `gitexec` and runs git only where that read cannot answer as git would.
  So do the ref listings, the branch checkouts, the reflogs, the commit probes, the index reads,
  the paths that differ between two commits and the ancestry checks on a short history:
  each answers in process and runs git only where that read cannot.
  It parses git's output in `internal/gitrepo` and returns typed values, so no caller parses git's text.
- Fabric parses no git output.
  Its reads are typed `gitrepo` methods and `dotgit` geometry, which parse git's text and on-disk formats for it.

Each such method is pinned in `cmd/lym/gitrepoboundary_test.go`, like every other CLI-bound method.

- A write in the git dir runs git, bar the writes `internal/gitrepo` makes in process where git would write the same bytes.
  They are a moved worktree's registration, a push's remote-tracking ref with its reflog entry,
  and a branch's upstream section new to the repository's own config file.
  Each runs git wherever git could write otherwise, as for a ref backend other than files or a name git would quote.
- The ref and config writes take the lock file git takes for the file they change:
  `<file>.lock`, created only where none exists and renamed over the file to commit.
  So such a write and a git writing the same file exclude each other, and a held lock leaves the write to git.
  A ref write appends the reflog entry git would, under git's committer identity and its `core.logAllRefUpdates` rule,
  before the rename, as git does.
- The parity oracle `internal/gitrepo/internal/gitoracle` never imports `gitrepo`.
  It imports only the standard library and `gitexec`, and its leaf test enforces it.

### Checked calls

Running git goes through `gitexec.Run`, or in `internal/gitrepo` through `runChecked` or its kin that feed stdin, add to the environment or bound a remote command.
A raw `RunGit` or `r.run` call stands only at a site pinned with a `//gitexec:raw` marker.

### Never force-add

A transient file is kept out of the index through `.git/info/exclude`, and lym never runs `git add -f`.
`internal/gitrepo/noforceadd_test.go` enforces it.

### The go-git read helper

Every go-git read in `internal/gitrepo` runs through `readGoGit` in `gogit.go`.
It is the only production caller of `goGit()`.

- Every handle on a checkout of one common git directory reads objects through one object store the process keeps.
  A large repository's pack indexes take seconds of CPU to decode,
  so a long-lived process decodes them once per pack set, never once per handle.
- `readGoGit` holds the store's lock across the whole read, since go-git builds and drops its index unsynchronized.
  Before the read it compares the pack set on disk with the one the index was built from.
  It rebuilds the index when they differ:
  a fetch adds packs the index lacks, and a repack or a garbage collection deletes packs it points at.
- A failed index build is never kept.
  Over one, only a read that succeeds without looking up an object, such as of a ref, is returned.
  Every other read reports the build's error.
- A pack written while a read ran is missing from the index it read with.
  A read that fails with `plumbing.ErrObjectNotFound` is retried whole once, when the pack set changed under it.
  The retry covers the whole read, not each object lookup.
  A `Log` walk, a tree diff or `Worktree.Status()` reaches objects no single lookup wrapper covers.
- The retry happens at most once per call, only on object-not-found,
  so an absent object costs no reindex while the pack set stays unchanged.
- A read closure resolves everything it needs from the handle it is given and calls no other `Repo` method.
  The lock is not reentrant.
  A method that expects a missing object maps the not-found after `readGoGit` returns.
- `internal/gitrepo/gogitcaller_test.go` enforces it with an AST scan.
  The scan fails when any function other than `readGoGit` calls `goGit()`.
  The regression tests for a stale index are `TestMixedBackend_RepackBetweenCommitAndRead`
  and the deleted-pack and packed-while-reading steps of `TestGoGit_StandaloneRepo`.

## Repository programs

Rule: Starting git: every child but the unconfined spawns `gitexec`'s package doc names takes `core.hooksPath` from lym's own hooks directory, runs with the file system monitor off and with no external diff or textconv on a diff, takes a bare repository only when the call names it with `--git-dir`, stays out of submodules, and has the program-running keys `gitexec`'s package doc lists overridden where a repository scope sets them; outside a tent, the gate farm server's modes and a go test binary, on Linux, while a tenter start with a `git_check` section is registered, it runs under `lym tenter freeze`. (test)

A hook or a program-running config key an agent writes in a worktree would otherwise run at lym's next git call,
outside every tent.

- lym's hooks directory sits under the per-user lym state directory, outside every worktree,
  and holds fabric's post-checkout hook alone.
  A hook in a repository's own hooks directory, or one its `core.hooksPath` names, never runs under lym's git.
- The overridden keys are the ssh command, the signing programs, every filter and merge driver,
  and the credential helpers, set in the local or worktree config or a file either includes.
  Each takes the operator's own value from the system, global or command scope,
  or else one that runs no program of the repository's.
  So the operator's credential helpers, which Bolt's pushes use, keep working.
- A bare repository planted where lym runs git is refused, never read:
  a call into a bare repository names it with `--git-dir`, as every handle `gitrepo.NewBare` returns does.
- `gitexec`'s package doc names what -c cannot reach.
- `internal/gitexec/confine_unix_test.go` drives real git through a repository
  whose hooks, config and attributes name a program each.
- What -c cannot reach, and a plant made after a start's last check, are closed by tenter's freeze verb.
  While a start whose policy holds a `git_check` section is registered, every git child runs under `lym tenter freeze`.
  The exceptions are a config listing, the `git var` that names the system config file, the `--version` probe
  and a read of a remote's URL.
  Each runs only where gitexec's in-process config read leaves the answer to git, bar the probe.
  None of them runs a hook or a program a repository's config names,
  and a key planted after the listing is still met by the frozen git's check.
  The verb holds each start that can write what git reads frozen and checked while git runs, then thaws it.
  A refusal of the verb runs no git, and gitexec returns it as a `*FreezeRefusedError`.
  A process inside a tent runs git itself, since its git is confined with it.
  That git is the real git, the first `git` on PATH that is no shim, which every `gitexec` spawn resolves through `RealGit`.
  A host off Linux and a go test binary run git itself too.
  So do the gate farm server's modes, through `gitexec.SkipFreeze`:
  a farm runs git only on its own copies, which no start can write,
  and the verb cannot run inside a runner's namespaces.
- The tent's git shim is the one exception to the rule for a repository's own programs.
  `lym gitshim` passes the agent's own git calls through to the real git, raw,
  and runs the repository's commit hooks in the session, inside its tent where it has one, while the host runs none.
- `internal/gitexec/freeze_linux_test.go` drives tenter's real verb over a registration that covers the repository.

## Pinned raw git, the shim and the freeze

Rule: Git outside the checked calls: raw only at pinned `//gitexec:raw` sites; the git shim's scope is the agent's own git calls and the commit hooks in the session; a git child runs under tenter's freeze while a `git_check` start runs; fabric parses no git output. (test)

- Raw git is the pinned `//gitexec:raw` sites alone, as Checked calls says.
- The git shim passes the agent's own git calls through to the real git and runs the commit hooks in the session, and does nothing else.
- While a start whose policy holds a `git_check` section is registered, every git child runs under tenter's freeze, bar the exceptions Repository programs lists.
- Fabric parses no git output: `gitrepo` and `dotgit` parse it and hand fabric typed values.

## Remote-refs lock

Rule: Writing remote-tracking refs by fetch, pull or push: under the repository's remote-refs lock via `gitrepo`, waiting while held; the pause gate, writes that take none and judges that hold it per the background. (test)

A fetch, pull or push that writes remote-tracking refs does so under the repository's remote-refs lock.
The lock is taken through `gitrepo`.
It waits while another process holds the lock.

- The taker passes the pause gate its handle's context carries, else the process's, before it takes the lock.
  Until the release, the calls through that same gate pass at once.
  A paused process therefore never holds the lock,
  and no other process, an exempt cancel included, waits on a pause through it.
- A taker that waits for the lock first waits out the machine's host wait on origin,
  then passes the pause gate and takes the lock.
  While any taker holds the lock, a remote call of the process probes the host once
  and, if the host does not answer, is refused as owed instead of sleeping a standing host wait.
- A push sends to the remote's push URL, which writes no remote-tracking ref,
  so its transfer, retries included, runs outside the lock.
  Once the transfer succeeded, the push takes the lock.
  Under it, the push writes the branch's tracking ref and, on a first push, the upstream setting,
  each in process where Git client boundary allows it.
  A tracking ref a later fetch already moved past the pushed commit stays where it is.
- The one exception is `UpdateRemoteBranchLeasedUnderHeldLocks`:
  it transfers under the remote-refs lock its caller holds, together with the push round lock.
- A tag push, a `--refmap=` fetch and a probe-clone fetch write no remote-tracking ref and take no lock.
- A judge of origin against tracking refs holds the lock from reading origin to its verdict,
  so no tracking-ref write lands between the read and the verdict.
  A push transfer that lands meanwhile is judged against the origin read before it.

A test enforces it.
