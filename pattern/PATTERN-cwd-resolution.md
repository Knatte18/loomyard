# PATTERN-cwd-resolution

`internal/lymcwd` owns cwd resolution alone — never weft, a junction path, or any per-module subdirectory.

- `root` is the worktree or repo root and `cwd` is the current working directory; the two are never conflated.
- `Resolve` requires cwd to be a git worktree root and to equal `Join(worktreeRoot, AnchorRel)`.
- `ResolveWithin` accepts cwd at or below `Join(worktreeRoot, AnchorRel)` or anywhere in the records sibling.
  Only a verb a session runs from wherever its harness moved the cwd calls it,
  and only one that reads, or rewrites only files its caller names inside the worktree.
- `ResolveInside` accepts cwd anywhere in the worktree, above or beside the anchor too, or anywhere in the records sibling.
  Only a verb that reads lym's records alone and takes no path from its caller calls it.
- It exposes only `RepoName`, `HubPath`, `WorktreeName`, `AnchorRel`, `WorktreePath()` and `AnchorPath()`.
- Every cwd or worktree-root query goes through `lymcwd.Getwd()` or `Resolve()`;
  raw `os.Getwd` and `git rev-parse --show-toplevel` are banned elsewhere.
  The one exception is the tent's git shim, which reads with that flag the toplevel of the repository a call names,
  to compare it with `LYM_WORKTREE`, and resolves no lym root.
- A module's own durable subdirectory is its own constant joined onto `AnchorPath()`, never a `lymcwd` call.
- A worktree's anchor comes from its own `.lym-anchor` at the root of its weft branch.
  With none recorded, the anchor is `"."`,
  but a resolver that takes a path in an existing worktree refuses one whose hub's prime records a subdirectory anchor:
  that worktree's root is never its anchor.
  The Bolt checkout and a records sibling record none and are not refused.
- Code outside `lymcwd` gets another worktree's `Location` through `lymcwd.NamedWorktree(hubPath, name)`.
  The `Location` is at that worktree's own anchor.
- A caller that places files under another worktree's anchor, and can meet one on disk with no marker,
  uses `NamedWorktreeForWrite`, which refuses it as the resolvers do.
- A caller that reports or removes a pair resolves it through `ResolveForCleanup`,
  which also takes a pair whose records sibling was never made.
- Only `fabricengine` writes the marker or reads it from git; `lymcwd` reads the working tree alone.
- `lymcwd` imports the standard library, `internal/dotgit`, `internal/lymdirs` and `internal/weftname` only.

## Told geometry

An engine is handed the absolute paths it operates on and derives none of its own,
so it never imports `internal/lymcwd` directly.

### Tiers

- Two tiers: `lymcwd.Resolve`, then `preflight.Check` (fabric wired, synced, clean).
- A producer needs none of the tiers.
- An orchestrator needs tier 2.
- A standalone CLI probes tier 1 through `preflight.ResolveMode` only.

### Constructors

`internal/hubgeom` and `internal/standalonegeom` are the only `Geometry`-struct constructors.

### Bound packages

`internal/pattern`, `buildinfo`, `standalonestate`, `shedengine`, `sheddriver`, `shedarbiter`, `loomshed`, `landingshed`, `mergeresolve`, `shedrecipe`, `shedbuild`, `loomrecipe`, `planparser`, `planglyph`, `configengine`, `shuttleengine`, `shuttleengines`, `reedengine`, `burlerengine`, `websterengine`, `weaverengine`, `verifytree`, `cliwire`, `battenshed`, `battenrecipe`, `orchengine`, `parentlock`, `hubreconcile`, `reportengine`, `creelengine`, `dobbyengine`, `slackengine`.

### Detached runners

A `shuttleengine` runner whose anchor is outside its worktree root is constructed only through `shuttleengine.NewDetachedRunner`.
Only a standalone CLI's own wiring calls it.
`NewRunner`'s containment assertion is never relaxed to accommodate it.

## Hub containment

No hub-level container is ever junctioned into a worktree.
The Bolt checkout is reachable from the hub only.

- `_portals` and `_launchers` are names no verb writes; they stay reserved, so no pair can claim one.
- Workspace files are the hub's `<RepoName>.code-workspace` and each beam's `<RepoName>-<beam>.code-workspace`.
  They sit directly in the hub dir and reference hub-inward folders only.
  They are never written into a worktree.
