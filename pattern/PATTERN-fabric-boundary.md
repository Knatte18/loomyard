# PATTERN-fabric-boundary

Running git on warp or weft: only `internal/fabricengine`, in-process;
destroying only in its `destroy.go`, hub writes via a hub `os.Root`,
store gc, repack, reflog and archive-tag expiry only in `housekeeping.go`,
the board branch's history rewrite only in `boltsquash.go`.

## Fabric vocabulary

Rule: Naming the wired composite: "fabric". (test)

**warp** and **weft** name its two sides, used only where they must be told apart.
"repo" alone never substitutes for warp.
`host` is retired in the fabric sense, everywhere.

- Owner set (bare weft and warp carve-out):
  `fabricengine`, `fabriccli`, `fabriclayout`, `fabriccore`, `weftname`, `gitkit`, `hubforge`, `boardengine`,
  `configsync`, `fabricvocab`.
- `internal/fabricvocab` is the home of the predicates the scan and the plan check share; neither declares its own.
- Outside the owner set, the bare weft and warp rule covers:
  - every `*_test.go` file anywhere in the module;
  - every non-test `.go` file under `internal/`, `lymnet/` and the doc roots;
  - every `.md` and `.yaml` file under `contracts/`, `docs/`, `plugins/` and `cmd/`;
  - every `.md` file under `internal/`;
  - `README.md`:
    it may spell the public records repository's proper name `loomyard-weft` (`fabricvocab.BareTokenInRootDoc`),
    and it carries no other side token.
- The scan skips `_lym`, `.lym` and the repo-root `sandbox/` fixture tree, matched on the path's first segment,
  and the paths in `vocabScanAllowlist` in `internal/lymcwd/enforcement_test.go`.
- `internal/configsync` keeps a narrower carve-out in its test files too:
  string literals and comments may name the sides, identifiers may not.
- A non-owner file carries no side-named spelling, owner-set exports included.
- `internal/weftname` is imported only from the owner set and from `internal/lymcwd`;
  `lymcwd` names a worktree's own anchor marker through `weftname.SiblingPath`.
- `TestEnforcement_FabricVocabulary` enforces the vocabulary,
  and `internal/lymcwd/vocabscan_test.go` backs it with fixtures.
  The sets it scans by, `owners` in `internal/fabricvocab` and `weftnameImportOwners`,
  are narrower than the owner set above.

## Git through fabric

Rule: Running git on warp or weft: only `internal/fabricengine`, in-process;
destroying only in its `destroy.go`, hub writes via a hub `os.Root`,
store gc, repack, reflog and archive-tag expiry only in `housekeeping.go`,
the board branch's history rewrite only in `boltsquash.go`.

No test enforces the whole rule, and review holds what these tests in `cmd/lym` leave:
`rawgitmutation_test.go`, `boardguard_test.go` and `destructiveguard_test.go`.

Every git op lym's own code performs on weft or warp goes through `internal/fabricengine` in Go, in-process.
Raw git is never used.
The entry binds lym's own code only.

### Scope

- Weft-internal git and warp-to-weft topology both go through `fabricengine` only;
  read-only verbs (SHA, `status --porcelain`) are exempt.
- The weft commit is Go calling the engine at a boundary the run controls.
  Code that writes into `_lym` through the junction never commits it,
  and code that commits to warp never commits weft.
- Code outside the `lym` binary is not bound.
  Its one raw-git mutation is the stranded-branch exception:
  deleting a local warp branch a failed step's trace proves was created.
  That makes no commit, so the commit clause above does not reach it.

### Weft commits

- **Board carve-out:** `boardengine` may write to `weft:main` from any worktree or session, always through `Bolt`.
- Every weft-commit caller passes a positive-only file list via `fabriclayout.ScopedPathspec`.
- `fabriclayout.ClassifyPaths` routes `fabriclayout.StructuralNeverCommittedDirs` paths to a third bucket,
  and `Commit` hard-errors when that bucket is non-empty.
- `Commit` refuses, before any lock, a commit that would add a new path `internal/secretpath` matches,
  over lym's shipped patterns and the ones `fabric.secret_paths` adds.
- A push of a code branch refuses the same paths in every commit origin lacks, whoever made the commit,
  also when a later commit deletes the file.
  A rescue branch, an owner archive tag and a hand-over's owed tip are checked too.
  So are the archive tags that a discard of a task branch pushes, and the ones an earlier teardown left unpushed:
  a tip that would publish such a file stays under its local tag.
  A raw `git push` passes no such check, so the shell guard's push row refuses it in every session lym launches,
  bar one whose launch spec sets `AllowPush`: the orch's,
  and a `lym shuttle run`'s when the operator's own shell or an orch starts it.
  A role that needs a push gets a lym verb that runs the check, never the exemption.

### Excludes

- Junction exclusion is `.git/info/exclude` on both sides, never a tracked `.gitignore`;
  `fabricengine.mutateGitExclude` is the only mutator.
- The same holds for every warp-side writer:
  lym's own code never writes a `.gitignore` in a warp worktree, the prime included,
  and every ignore it needs there goes to `.git/info/exclude` through `fabricengine`.
- The one weft-side `.gitignore` writer is `boardengine`'s render-manifest pattern in the Bolt checkout.
  The Bolt checkout is the weft's `main` worktree.

### Unwire and teardown

- `Unwire` removes warp junctions and exclude entries only; weft-side `_lym` and `.lym` content is always preserved.
- Every teardown of an existing pair's weft branch (`Remove`, `Cleanup`) first tags the local weft tip:
  the tag is `archive/<slug>/<tip>`, made before the branch is deleted locally.
  Its detached child then pushes the tag to the weft origin before any delete on origin,
  so the run records stay reachable.
  A rolled-back `Add` is excepted, and `force` never skips the tag.
  The child of a `Remove` pushes the weft branch first when origin lacks the local tip.
  The tag follows, and a diverged or ahead origin tip gets a tag of its own;
  only then does it delete on origin.
  Before those steps it pushes every `archive/<slug>/*` tag an earlier teardown left on this machine alone,
  so the re-run after a child that died deletes no branch on origin whose tip only a local tag holds.
  A rolled-back `Add` also deletes the warp branch it created, locally only:
  `Add` pushes nothing, so no origin branch is its to delete.
- `Cleanup` with its remote flag also takes a weft branch that only origin holds.
  It leaves out:
  - the branch of a run another machine owns;
  - the branch of a slug that origin's run ledger holds and the local one lacks;
  - a branch whose name, its records suffix removed, ends in the slug of a run that stands
    or that another machine owns.

  Any other branch whose run stands at its entry in origin's run ledger is listed as skipped and kept.
  So is a branch whose slug has a local set-aside tag on a commit carrying the review mark, since its author owns it.
  The runs are read again under the teardown lock.
  A ledger or an owner it cannot read keeps every such branch.
  The child tags origin's tip, pushes the tag and then deletes the branch, leased on the tip the sweep listed;
  a branch origin moved off that tip gets neither the tag nor the delete.
- `Add` leaves the new pair's branches committed locally;
  its callers push them through the detached `SpawnPairPush`, never a synchronous push.
- `Remove` first commits the sibling worktree's uncommitted changes under the scoped record pathspec,
  so the local archive tag holds them;
  `force` skips neither the commit nor the tag.
- `Add` replaces a leftover remote weft branch only when an `archive/<slug>/*` tag covers its tip.

### Destruction chokepoint

`internal/fabricengine/destroy.go` is the only file in `package fabricengine` permitted a destructive primitive.
There are three exceptions.
The allowlisted leased push of `boltsquash.go` rewrites the board branch's history.
The leased delete of the records store's archive tags on origin in `housekeeping.go`
passes the destructive guard through a token-scoped exemption,
which admits that one call and no other banned token.
A file may itself remove what holds no work of the operator or an agent, which is one of these:

- a temporary file or throwaway directory the same call made;
- a record, marker, flag or cache that fabric alone writes;
- a directory the same call just emptied by moving its entries, through a removal that refuses a non-empty one;
- a beam's workspace file that carries fabric's own mark, through the hub's `os.Root`.

`destructiveGuardAllowlist` in `cmd/lym/destructiveguard_test.go` names each such file with its reason,
bar `hubworkspace_write.go`, whose `os.Root` removal matches no banned token.

- The gate binds the deletion of a path or a branch:
  a worktree, a pair's directory, link or leftover, and a branch, locally or on a remote.
  Every executor of such a deletion checks, in order, stopping at the first failure:
  containment, ownership, dirtiness, force.
  There are three exceptions.
  - `removeWorktreeLeftover` keeps containment through `os.Root`,
    and it takes ownership and dirtiness from the gated `git worktree remove` its caller just ran on the same target.
    A records worktree directory left on disk by an earlier removal's git run
    reaches it with no git run in the same call:
    the records repository no longer lists the path, and a directory holding a `.git` directory is refused.
    On a permission failure it makes every directory under the target owner-writable through the same `os.Root`;
    it then tries once more.
  - `Topology.RemoveStrayTaskPath` reaches the same delete with no git run before it:
    its caller proves ownership;
    the proof is a run that created the pair at that path or an operator who asked to remove the slug's pair;
    the function refuses a registered linked worktree and a directory holding a `.git` entry,
    and `--force` and dirtiness do not apply.
  - `Add` reaches the same delete for a directory at the task worktree path through `removeIgnoredTaskPath`:
    the proof is `git check-ignore` ignoring every file under it;
    the function refuses a registered linked worktree and a directory holding a `.git` entry at any depth,
    and `--force` and dirtiness do not apply.
- Some primitives that move or delete a ref, or reset an index or a worktree, run outside the gate.
  So does the prune of a worktree registration, which holds no work.
  Each such primitive meets a guard of its own in the gate's place, and its doc comment names that guard.
  The guard is one of these:
  - a compare-and-swap of a branch from the tip its caller read;
  - a lease on the remote tip, for a push of the run's own branch;
  - a caller that writes or deletes only a ref lym owns, such as a run's held-records ref;
  - a state of its target that its caller ensures,
    such as no files yet, no uncommitted file or a directory the caller just made;
  - git's own refusal to lose a tracked change, or its rule that prunes only a registration whose directory is gone;
  - a lock its caller holds, such as the records store's write lock.
- `--force` answers dirtiness only, never containment or ownership.
- A gate refusal is never silently discarded.
- The executor records in `fabricengine.Mutations` the entries today's code records for the same effect, kind for kind,
  and destructive primitives stay in `destroy.go`.

### Write containment

`fabricengine` writes the hub workspace file only through an `os.Root` opened on the hub.

### Store housekeeping

The hub's code store and records store never auto-gc.
Only `internal/fabricengine/housekeeping.go` runs `gc` or `repack` on them,
expires reflog entries after a Bolt's realign, deletes their local archive tags,
or writes their `gc.*` and `maintenance.*` keys.
It is also the one file that expires the records store's archive tags on origin,
past `fabric.origin_archive_tag_retention_days`.

- Both stores hold more unreferenced loose objects than git's auto-gc threshold,
  so a commit, merge or fetch by an agent or the operator would otherwise start a detached repack under live steps.
- `Topology.Add` sets `gc.auto=0` and `maintenance.auto=false` in both stores' shared config,
  once its pre-flight refusals pass.
  `maintenance.auto=false` stops git's post-command `git maintenance run --auto`,
  whose repack tasks under a `geometric` or `incremental` `maintenance.strategy` are outside `gc.auto`'s control.
- `Topology.Remove` runs `housekeepStores` after a successful teardown:
  it sets the keys again, then compacts each store in the foreground, best-effort.
  A refused or failed Remove runs none of it, so the `PATTERN-pair-remote` order is untouched.
- A store gets the daily compaction once its last one is a day old,
  its last runs recorded under the hub's board-level `.lym` in `lymdirs.HousekeepingDirName`.
  The pruning full gc is recorded apart.
  It also runs on the first removal with no other pair live once it is a day old,
  so a geometric repack earlier that day does not hold it off.
- The daily compaction first deletes each local `archive/` tag
  dated, by the commit it names, past `fabric.archive_tag_retention_days`,
  and only one that origin holds at the same commit.
  With `fabric.origin_archive_tag_retention_days` on, it also deletes local tags in the records store:
  each one past that retention that origin no longer holds, since origin's expiry deleted it.
  The removed pair, a pending or running teardown, or an origin records branch of its slug keeps such a tag.
  It reads origin only when a tag is past a retention, and an origin it cannot read keeps every tag.
  It then runs a full `git gc` while no other pair is live,
  and otherwise a geometric repack with a multi-pack index,
  which deletes no object and is safe under concurrent git work.
- The prime dobby's daily job runs `ExpireOriginArchiveTags`,
  which deletes the records store's archive tags on origin past `fabric.origin_archive_tag_retention_days`.
  It keeps a tag whose date cannot be read and every tag of a slug with an origin records branch.
  Its deletes are leased on the tag refs as it read them, in batches through the records store's push round.
- Between two daily compactions a store gets `git gc --auto`, and only while no other pair is live.
- Another pair counts as live while an in-flight probe reports its live reed session or fails:
  a live step may hold objects no ref reaches yet, so no object is pruned then.
  The keys are still written.
  The probe rides on `Topology` through `SetInFlightProbe`,
  and `pairteardown`, the only production route to `Remove`, sets the real one;
  a nil probe reports none.
  A failure is a logged warning and never fails the caller.
- Housekeeping also expires, after a Bolt's realign, the reflog entries of the board branch, its tracking ref,
  the Bolt worktree's HEAD and, in the two-repository layout, `refs/remotes/origin/HEAD`.
  It drops only entries the ref's own tip no longer reaches, and for HEAD those no ref reaches, and prunes nothing.
- Housekeeping's gc and repack destroy nothing live:
  gc deletes only unreachable loose objects older than a day, through `gc.pruneExpire=1.day.ago`;
  it drops at once, after a realign, the reflog entries the ref's own tip no longer reaches,
  and for HEAD those no ref reaches.
  Otherwise it drops only those past git's default expiry,
  and housekeeping passes `gc.worktreePruneExpire=never`,
  so a worktree's admin entry stays under the destruction gate.
- Housekeeping's archive tag deletes are irreversible once origin's copy is gone, so the lease is their gate.
  Every delete, local or on origin, names the commit it read, so git refuses a tag that moved since.
  The destructive guard bans the origin delete's call token in every file of the package,
  the whole-file allowlisted ones included;
  a token-scoped exemption lets `housekeeping.go` call it and holds every other banned token out of the file.
  `housekeeping.go` is the only file in the package that may hold that token.
  The deletes need no containment, ownership or dirtiness check of a path,
  which is why they live apart from `destroy.go`.
- The keys disable git's automatic gc and maintenance for everyone using the store, operators' manual git included.
  A manual `git gc` still works,
  and maintenance an operator registers with `git maintenance start` stays outside lym's control.
- The gc threshold is git's default `gc.auto`;
  it is a variable only so a test can lower it, and is not operator configuration.

## Fabric isolation

Rule: Changing fabric: it learns nothing of IDEs, shuttle, shed, the board or heddle;
a module reaches fabric through a general seam, never one tailored to it.

Fabric is `internal/fabricengine`, `internal/fabriccore`, `internal/fabriclayout` and `internal/fabriccli`:
the paired worktrees, their branches and their git.
It serves every module the same way and knows none of them.

- `internal/fabricengine`, `internal/fabriccore` and `internal/fabriclayout` import nothing above fabric.
  A package is above fabric when it is one of `internal/shedengine`, `internal/shedrun`, `internal/stencilstore`
  and `internal/vscode`,
  or when it lies outside those three fabric packages and its dependency closure holds `internal/fabricengine`
  or one of those four modules.
- Their test files import nothing above fabric either, other than `internal/hubforge`
  and the kits under `internal/testkit` none of whose imports is above fabric save `internal/hubforge`.
- `TestFabricProduction_ImportsNothingAboveFabric` enforces the rule over the production imports,
  and `TestFabricTests_ImportNothingAboveFabric` over the test files.
- Knowing nothing of IDEs, shuttle, shed, the board or heddle beyond imports is held by review alone.
- A seam fabric offers is general:
  a path, an event or a hook any module can take, never a call, field or type shaped for one consumer.
  A seam only one module could use belongs in that module, which drives fabric through its general verbs.
- Fabric learns nothing new of IDEs, shuttle, shed, the board or heddle:
  it gains no import of their packages and no knowledge of their files or records.
- `internal/fabriccli` is fabric's command layer, and its imports of modules above fabric are debt.
  A change that touches one moves the knowledge out to the module, and never extends it.
  The one extension is the seam installer's imports of the adapters it installs.
