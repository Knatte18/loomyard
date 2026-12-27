# PATTERN-fabric-boundary

## Fabric vocabulary

Rule: Naming the wired composite: "fabric". (test)

**warp** and **weft** name its two sides, used only where they must be told apart.
"repo" alone never substitutes for warp.
`host` is retired in the fabric sense, everywhere.

- Bare side tokens belong to the owner set alone, `owners` in `internal/fabricvocab`, test files included.
- A non-owner file carries no side-named spelling, owner-set exports included.
- `internal/weftname` is imported only from the packages in `weftnameImportOwners`, not from every owner.
- `TestEnforcement_FabricVocabulary` in `internal/lymcwd` enforces it and holds `weftnameImportOwners`;
  `fabricVocabularyFailures` states its scope; `README.md` may spell the records repository's proper name.

## Git through fabric

Every git op of lym's own code on weft or warp goes through `internal/fabricengine`, in-process, never raw git.
No test enforces the whole rule.
Review holds what `rawgitmutation_test.go`, `boardguard_test.go` and `destructiveguard_test.go` in `cmd/lym` leave.

### Scope

- Weft-internal git and warp-to-weft topology go through `fabricengine` only;
  read-only verbs (SHA, `status --porcelain`) are exempt.
- The weft commit is Go calling the engine at a boundary the run controls.
  Code that writes into `_lym` through the junction never commits it,
  and code that commits to warp never commits weft.
- Code outside the `lym` binary is not bound.
  Its one raw-git mutation is the stranded-branch exception:
  deleting a local warp branch a failed step's trace proves was created, which makes no commit.

### Weft commits

- **Board carve-out:** `boardengine` may write `weft:main` from any worktree or session, only through `Bolt`.
- Every weft-commit caller passes a positive-only file list via `fabriclayout.ScopedPathspec`.
- `Commit` hard-errors on a path under `fabriclayout.StructuralNeverCommittedDirs`,
  and refuses, before any lock, to add a new path `internal/secretpath` matches, `fabric.secret_paths` included.
- A push of a code, records or board branch, a rescue branch, an archive tag or a hand-over's owed tip
  refuses a line `internal/secretform` matches in every commit origin lacks, whoever made it,
  also one a later commit deletes; an archive tag so refused stays local.
  A code push refuses a path `internal/secretpath` matches the same way.
  A new push path checks a fixed commit and sends it.
  One exception: `PushArgs`, behind `lym fabric git-push`, sends refs,
  so one that moves just before the transfer goes unchecked.
- The refusal never prints the secret.
  A text that only looks like one passes once `fabric.secret_fixtures` lists its fingerprint.
- A raw `git push` skips the check, so the shell guard refuses it in every session lym launches.
  The guard refuses `lym fabric git-push`, the checked push by hand, unless the launch spec sets `AllowPush`:
  the orch's, and a `lym shuttle run`'s when the operator's own shell or an orch starts it.
  Any other role needing a push gets a lym verb that runs the check.

### Excludes

- Junction exclusion on both sides, and every ignore lym needs in a warp worktree, the prime included,
  goes to `.git/info/exclude` through `fabricengine.mutateGitExclude`, its only mutator, never to a `.gitignore`.
- The one weft-side `.gitignore` writer is `boardengine`'s render-manifest pattern in the Bolt checkout,
  the weft's `main` worktree.

### Unwire and teardown

- `Unwire` removes only warp junctions and exclude entries, never weft-side `_lym` or `.lym` content.
- `Remove` and `Cleanup` tag the local weft tip `archive/<slug>/<tip>` before deleting the branch.
  `Remove` first commits the sibling worktree's uncommitted record changes, so the tag holds them.
  `force` skips neither; a rolled-back `Add` is excepted from the tag.
- Their detached child deletes on origin only once origin holds a tag of the tip,
  one of a diverged or ahead origin tip, and every `archive/<slug>/*` tag left local by an earlier teardown.
  A `Remove` pushes the weft branch first when origin lacks the local tip.
- A rolled-back `Add` also deletes the warp branch it created, locally only, since `Add` pushes nothing.
- `Cleanup`'s remote flag also takes a weft branch only origin holds, leased on the tip it listed,
  but never one a run may need, a review pair's author owns or whose runs cannot be read (`CleanupBranchFacts`).
  A branch moved off that tip gets neither tag nor delete.
- `Add` leaves the new branches committed locally;
  its callers push them through the detached `SpawnPairPush`, never a synchronous push.
- `Add` replaces a leftover remote weft branch only when an `archive/<slug>/*` tag covers its tip.

### Destruction chokepoint

`internal/fabricengine/destroy.go` is the only file in `package fabricengine` permitted a destructive primitive,
with three exceptions:

- the leased push of `boltsquash.go`, the one file that rewrites the board branch's history;
- the leased delete of origin's archive tags in `housekeeping.go`,
  by a token-scoped exemption of the destructive guard that admits no other banned token;
- a file removing what holds no work of the operator or an agent:
  a temporary file or directory the same call made, a record, marker, flag or cache fabric alone writes,
  a directory the call just emptied by moving its entries, through a removal that refuses a non-empty one,
  or a beam's workspace file with fabric's own mark, through the hub's `os.Root`.

`destructiveGuardAllowlist` in `cmd/lym/destructiveguard_test.go` names each file of the third kind with its reason.
Bound: the `os.Root` removal in `hubworkspace_write.go` matches no banned token,
so the list leaves that file out and review holds it.

Every executor that deletes a path or a branch, locally or on a remote,
checks containment, ownership, dirtiness and force in that order, stopping at the first failure.
`--force` answers dirtiness only, never containment or ownership.
A gate refusal is never silently discarded.
Three executors are excepted:

- `removeWorktreeLeftover` keeps containment through `os.Root`,
  and takes ownership and dirtiness from the gated `git worktree remove` its caller ran on the target,
  in this call or, for a records directory the repository no longer lists, an earlier one.
  A directory holding a `.git` directory is then refused.
- `Topology.RemoveStrayTaskPath` takes its caller's proof:
  a run that created the pair at that path, or an operator who asked to remove the slug's pair.
  It refuses a registered linked worktree and a `.git` entry, and `--force` and dirtiness do not apply.
- `removeIgnoredTaskPath`, for `Add`, takes `git check-ignore` ignoring every file under the directory.
  It refuses a registered linked worktree and a `.git` entry at any depth, and `--force` and dirtiness do not apply.

A primitive moving or deleting a ref, or resetting an index or worktree, may run outside the gate,
as may the prune of a worktree registration.
Each meets a guard of its own, named in its doc comment, one of:

- a compare-and-swap of a branch from the tip its caller read;
- a lease on the remote tip, for a push of the run's own branch;
- a caller that writes or deletes only a ref lym owns, such as a run's held-records ref;
- a state of its target that its caller ensures,
  as no files yet, no uncommitted file or a directory it just made;
- git's own refusal to lose a tracked change, or to prune a registration whose directory exists;
- a lock its caller holds, such as the records store's write lock.

No sequence moves a branch off a commit that only the process's memory names.
It writes the replacements as objects and moves the branch once,
or it tags the old tip first and drops the tag once it ended.
A tag a dead process left is put back, or named in an error, by the next verb that moves the branch.
Kill rows in `TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection` and `TestPushReplayFlow`
end a real process in the middle of a replay; review holds any other sequence.

`fabricengine` writes the hub workspace file only through an `os.Root` opened on the hub.

### Store housekeeping

The hub's code store and records store never auto-gc,
or a commit by an agent or the operator would start a detached repack under live steps.
Only `housekeeping.go` runs `gc` or `repack` on them, expires reflog entries after a Bolt's realign,
deletes their local archive tags, writes their `gc.*` and `maintenance.*` keys,
or expires the records store's archive tags on origin, past `fabric.origin_archive_tag_retention_days`.
`PATTERN-pair-remote` states which tags expire.

- The keys bind the operator too: a manual `git gc` works, and `git maintenance start` is outside lym's control.
- `Topology.Remove` compacts only after a successful teardown; a failure there never fails the caller.
- No object is pruned while another pair has a live reed session or the in-flight probe fails;
  a nil probe reports none.
- Gc deletes only unreachable loose objects older than a day, and never a worktree's admin entry.
  A realign drops at once only the board's reflog entries that their ref's own tip no longer reaches,
  and for HEAD those no ref reaches; any other entry goes only past git's default expiry.
- The gc threshold is git's default `gc.auto`, not operator configuration.
- A tag delete checks no path, so it lives apart from `destroy.go`;
  it names the commit it read, so git refuses a tag that moved.

## Fabric isolation

Rule: Changing fabric: it learns nothing of IDEs, shuttle, shed, the board or heddle;
a module reaches fabric through a general seam, never one tailored to it.

Fabric is `fabricengine`, `fabriccore`, `fabriclayout` and `fabriccli`, all under `internal/`.

- The first three, tests included, import nothing above fabric, as `aboveFabric` in `internal/fabriccore` reads it;
  tests may import `internal/hubforge` and the `internal/testkit` kits whose one import above fabric is it.
- A seam is general, a path, an event or a hook any module can take, never shaped for one consumer.
  A seam only one module could use belongs in that module, which drives fabric through its general verbs.
- Fabric gains no import of those modules' packages and no knowledge of their files or records.
- `internal/fabriccli` is the command layer, and its imports of modules above fabric are debt.
  A change that touches one moves the knowledge out to the module, and never extends it.
  The one extension is the seam installer's imports of the adapters it installs.

`TestFabricProduction_ImportsNothingAboveFabric` and `TestFabricTests_ImportNothingAboveFabric`
in `internal/fabriccore` enforce the import rule; review alone holds the rest.
