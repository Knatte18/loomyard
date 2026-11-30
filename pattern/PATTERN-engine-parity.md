# PATTERN-engine-parity

A role launched on one engine gets what a session of that role gets on another,
each through its own channel and in its own wording.

## The launch manifest

Each engine's `Prepare` writes a manifest of what the launch hands its session, as `manifest.json` in the run directory.
The manifest is read back from the launch:
an item an engine delivers is listed only when the artifact as written holds its text or hook command,
so a delivery dropped anywhere in `Prepare` drops its item.

- An item is identified by its channel and an engine-neutral key.
  The compared channels are:
  the prompt engine, the edit directive, standing passages by slug, instruction sources by origin,
  skill loads, the skill listing, plugin session-start contexts by plugin and hook,
  guard rows and spec-level denies, the batching nudge and the notices.
- An engine is told no stencils directory, so the edit-directive item is read off the prompt rendered for it,
  by `internal/shuttleparity`.
- An item the provider loads itself is listed as native, from the engine's resolution of it.
- An item from a heddle target shared by the engines is keyed by that target and compared.
  Only an item from a target aimed at one engine is keyed to that engine, and it is not compared,
  since that target is a repository's choice for one engine.
- A settings item, such as the Claude settings document or the Codex sandbox mode, is listed and not compared.
- The webster fork deny belongs to fork support.
  It is compared only when the other engine meets the fork requirement.

## The verdict and the copy

The record's verdict holds the items the session goes without, such as a plugin hook's context left out.
An omitted item counts as missing in that verdict.
A launch also keeps a copy of the record, named by the run id,
in the `manifests` directory at the run-directory root.
A done run's cleanup leaves the copy in place, and the orphan sweep and the run lookup skip the directory.
Bound: nothing removes those copies.

## The parity test

The test builds one launch spec per engine for every seat of the seat catalog and every producer of the producer table:
the same role and skills, with the producer's prompt rendered for that engine.
It runs both engines' `Prepare` on fixtures and fails when the compared engine's manifest lacks a compared item of the
reference engine's.
Every seat is compared, one that an engine cannot start included,
since `Prepare` refuses no unmet requirement.

- The producer table holds one entry per function holding a production launch-spec literal:
  a `shuttleengine.Spec` composite literal that sets `Prompt`.
- A scan fails on a launch-spec literal whose enclosing function the table does not list,
  and on a seat table or a stencil-naming seat that no catalog entry names.
- The scan skips the orch's launch sites, the shuttle CLI, whose spec is hand-written or carries no role,
  the test-support packages under `internal/testkit`,
  and a literal that sets no `Prompt`, which launches nothing.
- Bound: the seats of a `MultiLLM` recipe row come from an operator-written row config, so the catalog does not list them.

## lym shuttle manifest

`lym shuttle manifest` prints both engines' manifests for a seat.
It exits non-zero for a missing compared item, and otherwise only when it cannot build the report.
It names an engine's unmet requirements, which never fail it.
Bounds:

- It starts no session and runs no plugin hook or sandbox probe.
- It writes nothing outside its temporary directory but the Codex home a Codex `Prepare` readies.
- It calls `Prepare` directly, so it keeps no lasting copy of a record.
- Plugin contexts are listed unrun, and only a run's record says whether one was delivered.
- The developer-instructions size check leaves out plugin contexts,
  so a seat it passes can still be refused at a real launch.

## Enforcement

`internal/shuttleparity`'s `TestSeats_CodexManifestHoldsClaudes`, `TestProducers_CodexManifestHoldsClaudes`
and `TestLaunchSpecLiterals_AreListed`.
