# PATTERN-engine-parity

A session launched on an engine gets every skill, standing passage, instruction file, guard, hook and directive
that a session of the same role gets on another engine.
Each engine delivers them through its own channel, and a test compares the launch manifests the engines write.

## The launch manifest

Each engine's `Prepare` writes a manifest of what its session receives, through `shuttleengine.WriteManifest`.
`internal/shuttleengine/manifest.go` defines its channels, keys and deliveries.

- An item is compared between engines unless it is keyed to one engine or is a settings item.
  A heddle target or an engine's own settings document that only one engine reads is keyed to that engine.
- An omitted item carries its reason.
- A launch keeps a copy of its manifest under the run-directory root, which nothing removes.
- An engine lists an item only when the artifact its launch wrote holds it,
  so dropping a delivery anywhere in `Prepare` drops its item.
  `internal/shuttleparity` reads the edit directive off the rendered prompt.
- A repository `CLAUDE.md` beside a heddle-rendered `AGENTS.override.md` in a Codex session's working directory
  is written for Claude Code alone.
  A Codex launch omits it from the render and the instruction-file pointers,
  and lists it as an omitted instruction-source item with its reason.
- The guard `agent-worktree-deny` is keyed to the Claude engine,
  since no other engine has Claude Code's Agent tool and its field for a subagent's own git worktree.
- The guard `edit-trailing-space-deny` is keyed to the Claude engine,
  since no other engine has Claude Code's edit tools, which can drop a space that ends their old or new text.
- The guards `fork-edit-deny` and `fork-target-write` are keyed to the Claude engine,
  since only Claude Code's hook payload is known to mark the call of a fork.
- The guard `read-only-edit-deny` is keyed to the Claude engine,
  since Codex's hooks cannot refuse an `apply_patch` call.
  A read-only launch requires an engine that can refuse edits outside the run's output files,
  so a start refuses it on Codex and it runs on Claude alone.

## The parity test

`internal/shuttleparity` prepares one spec per engine on a fixture machine
and fails for each compared item of the Claude manifest that the Codex manifest lacks.
Every seat and every launch-spec producer is compared, including those an engine cannot start,
since `Prepare` refuses no requirement and only `Start` does.

A new seat table builder takes a seat catalog entry, and a new producer takes a producer table entry,
which renders the prompt through the producer's own render function.
A recipe row whose seats an operator writes in config holds none in code and is not in the catalog.

## `lym shuttle manifest`

`lym shuttle manifest <seat>` prints both engines' manifests for one seat of the catalog; its `--help` says more.
It starts no session and writes nothing outside its temporary directory but the Codex home a Codex `Prepare` readies.
Bound: it runs no plugin hook or sandbox probe, so each plugin context is listed unrun,
and its developer-instructions size check leaves them out,
so a seat it passes can still be refused at a real launch.

## Enforcement

In `internal/shuttleparity`, `TestSeats_CodexManifestHoldsClaudes` compares every seat of the catalog
and `TestProducers_CodexManifestHoldsClaudes` every producer of the table.
`TestLaunchSpecLiterals_AreListed` fails on a launch-spec or seat literal that neither lists,
outside the places in `skippedPlaces`, such as the orch's, whose spec names the Claude engine.
It skips a literal that sets no prompt, such as an attach probe's.

- Bound: that scan is syntactic, so a spec filled field by field is outside its sight.
- Bound: the comparison matches by channel and key, whatever the delivery,
  so it does not see an item delivered with other text than the reference engine's,
  and an omitted or unrun plugin context counts as present.
- Bound: an item is compared only when the engine lists it,
  so a delivery no engine lists as a candidate is outside the comparison.
