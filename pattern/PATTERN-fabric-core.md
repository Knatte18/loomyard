# PATTERN-fabric-core

Deciding a fabric verb: rules only in `fabriccore`, from a phased snapshot to an action list, no git or I/O, tested at tier0; `fabricengine` reads and runs them under the verb's locks; fabric's tests import no module above fabric; seams speak fabric's vocabulary.

## The snapshot

Rule: A verb's rule reads a snapshot of plain data, read in phases, and answers each phase with a refusal, an action list or a request for the next phase.

- The snapshot holds the facts the verb's rules read, the answers of its seams included, in fabric's vocabulary.
  A config value is such a fact: the engine loads config, and the core takes the values.
- A phase is read where the verb needs it:
  before any lock for the early refusals, under the verb's lock, and further on, such as from origin,
  only when the rule asks.
  So a verb that refuses early reads no more than that refusal needs.
- An answer with no refusal, phase request or action list means the verb is done.
- The core runs no git, starts no process, touches no filesystem and takes no lock,
  as [PATTERN-leaf-packages](PATTERN-leaf-packages.md) holds it.

## The action list

Rule: The core's output is an action list of typed effects, and the list ends at an answer a rule branches on.

- The core's input is the "snapshot" and its output the "action list".
  "Plan" names neither.
- A list ends at an action whose answer a rule branches on, such as a push that may be rejected or a seam call's report.
  An action that fails, or that a guard refuses, ends it too.
- An action carries every input of its kind's runner in the engine's runner registry, as fields the core sets.
  Where two verbs need that runner to behave differently, the difference is a field of the action.
- A registry runner's produced facts come back on its outcome, in fields the core declares for its kind.
  It keeps no state that a later read copies into the snapshot.
- The engine adds each outcome to the snapshot, reads again the fields the rule named as stale and asks the rule again.
- An outcome is a class the core defines.
  The engine alone maps an error to its class.
- The core alone decides when a loop stops.
  It takes the backoff delays from the snapshot and asks for each wait as a wait action.

## Execution stays in the engine

Rule: Guards, locks and the mutation record sit in the engine, at execution.

- A destructive action runs only through `internal/fabricengine/destroy.go`,
  which checks containment, ownership, dirtiness and force against live state.
  The core's action never replaces a probe made just before acting.
- The engine takes and holds the verb's locks.
- The executor records in `fabricengine.Mutations` what each effect did.
- A rollback is the core's list of inverse actions, run by the same executor.
  The engine keeps each creation's ownership token for the inverse action to present.

## Detached children

Rule: A detached child is a verb of its own, handed facts and verdicts and never an action list.

- It reads its own snapshot under its own lock and asks the core itself.
- Its parent hands it the facts it cannot read again and the verdicts the parent made, which it obeys.

## Seams

Rule: What fabric needs from a module above it reaches it through a seam in fabric's vocabulary: flags, refs, paths, lock handles, bytes and verdicts fabric defines.

- A seam's adapter lives in the module that supplies it, or in the package that wires it into fabric,
  and is tested there against the real module.
- A required seam is one fabric needs to keep its behaviour.
  A verb whose run would use an unsupplied one refuses before acting, naming it,
  through `fabriccore.RefuseUnsupplied`.
- `fabriccli.InstallRequiredSeams` is the one installer of the required seams.
  `cmd/lym` calls it at start, and `internal/hubforge` once per test binary.
- An optional seam left unset has a stated meaning, and its verb goes on.
- A test that sets or unsets a process-wide seam does so through the seam's own setter in `internal/fabricengine`,
  puts back what was there before it returns and does not call `t.Parallel`.
  A test that also builds a hub through `internal/hubforge` builds it first.

## Tests

Rule: A rule is tested in the core, a git effect and a flow in the engine, and fabric's tests drive fabric alone.

- `internal/fabriccore` has `tier0` tests only: table rows over made-up snapshots.
- `internal/fabricengine` holds the tests that pin a git effect, a flow, a guard, a lock or an interleaving,
  each over real repositories.
  The interleaving and guard tests stay there, since they pin the engine's locks and guards.
  A test whose rule a core row covers is deleted from the engine.
- The test files of `internal/fabricengine` together stay under a cap on their `internal/hubforge` and `internal/gitkit` calls.
  `TestEngineTests_StayWithinTheBuilderCallCap` holds it, so a new rule test goes to the core
  and a new git effect extends the engine's existing test of its action kind or flow shape.
- A test file of `internal/fabricengine`, `internal/fabriccore` or `internal/fabriclayout` imports no package above fabric,
  as [PATTERN-fabric-boundary](PATTERN-fabric-boundary.md) defines it.
  `TestFabricTests_ImportNothingAboveFabric` enforces it.
- A test that pins another module's behaviour belongs to that module's package,
  and none feeds fabric made-up data standing in for another module's.
