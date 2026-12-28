# PATTERN-decision-cores

A verb's decisions sit in a pure core, and its reads, locks and effects outside it.
The sections up to the loom verb's cover fabric.
`internal/fabriccore`'s package doc states the snapshot, the action list and what the core never does.

## The snapshot

Rule: A verb's rule reads a snapshot of plain data, read in phases,
and answers each phase with a refusal, an action list or a request for the next phase.
An answer with none of them means the verb is done.

- The snapshot holds the facts the verb's rules read, the answers of its seams included, in fabric's vocabulary.
  A config value is such a fact: the engine loads config, and the core takes the values.
- A phase is read where the verb needs it:
  before any lock for the early refusals, under the verb's lock,
  and further on, such as from origin, only when the rule asks.
  So a verb that refuses early reads no more than that refusal needs.
- The engine reads a field once a phase.
  It reads the field again in that phase only when an answer names it stale,
  and again in a later phase under that phase's lock.

## The action list

Rule: The core's output is an action list of typed effects, and the list ends at an answer a rule branches on.

- The core's input is the "snapshot" and its output the "action list".
  "Plan" names neither.
- A list ends at an action whose answer a rule branches on,
  such as a push that may be rejected or a seam call's report.
  An action that fails, or that a guard refuses, ends it too.
- The engine's runner registry holds one runner per action kind, which every verb listing that kind runs.
- An action carries every input of its kind's runner, as fields the core sets.
  Where two verbs need that runner to behave differently, the difference is a field of the action.
- A registry runner's produced facts come back on its outcome, in fields the core declares for its kind.
  It keeps no state that a later read copies into the snapshot.
- The engine adds each outcome to the snapshot, reads again the fields the rule named as stale
  and asks the rule again.
- An outcome is a class the core defines.
  The engine alone maps an error to its class.
- The core alone decides when a loop stops.
  It takes the backoff delays from the snapshot and asks for each wait as a wait action.

## Execution stays in the engine

Rule: Guards, locks and the mutation record sit in the engine, at execution.

- A destructive action runs only through `internal/fabricengine/destroy.go`,
  which runs the gate, or meets a guard of a kind `PATTERN-fabric-boundary` lists,
  named in the executor's doc comment.
  The one exception is the board branch's leased history push in `internal/fabricengine/boltsquash.go`,
  as `PATTERN-fabric-boundary` states it.
  The core's action never replaces a probe made just before acting.
- The engine takes and holds the verb's locks.
- The executor records in `fabricengine.Mutations` what each effect did.
- A rollback is the core's list of inverse actions, run by the same executor.
  The engine keeps each creation's ownership token for the inverse action to present.

## Detached children

Rule: A detached child is a verb of its own, handed facts and verdicts and never an action list.

It reads its own snapshot under its own lock and asks the core itself.
Its parent hands it the facts it cannot read again and the verdicts the parent made, which it obeys.

## Seams

Rule: What fabric needs from a module above it reaches it through a seam in fabric's vocabulary:
flags, refs, paths, lock handles, bytes and verdicts fabric defines.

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

## Fabric's tests

Rule: A rule is tested in the core, and the engine has broad flow tests only.

- `internal/fabriccore` has `tier0` tests only: table rows over made-up snapshots.
- `internal/fabricengine` has a few broad `tier1` tests over real repositories,
  each driving the exported API through one action kind family or flow shape, a guard or a lock interleaving.
- The engine holds no narrow test of one rule, helper or corner, whether or not a core row covers it.
  A rule's corner is a core row; a new git effect extends the broad test of its family.
  The exceptions are:
  - `config_test.go`, `tier0` tables over the reading of `fabric.yaml` values:
    the engine loads config, and no core row reaches that code.
  - `snapshotread_reftable_test.go`, which holds the snapshot reader's ref reads
    over a repository whose refs are not files, since the core runs no git.
  - `spawn_test.go`, which holds that a test binary forks no detached pusher, since the core starts no process.
  - `remoterefslock_test.go` and `builderbudget_test.go`, guards that scan source files:
    one for a fetch outside the remote-refs lock, one for the builder call cap below.
- The test files of `internal/fabricengine` together stay under a cap
  on their `internal/hubforge` and `internal/gitkit` calls.
  `TestEngineTests_StayWithinTheBuilderCallCap` holds it.
- A test that pins another module's behaviour belongs to that module's package,
  and none feeds fabric made-up data standing in for another module's.

## Deciding a loom verb

Rule: Deciding a loom verb: its rules in `loomcore` over read facts, as tier0 rows;
`loomcli` keeps reads and effects, tested by broad flows via exported verbs, never by a test of a core rule.

A hub test trimmed alone comes back in later changes;
moving the rules out and capping the fixture builder calls keeps a hub step for what needs a hub.

### The loom core

A choice a `lym loom` verb makes over what it read is a function of `internal/loomcore`.

- Its input is the facts the verb read: plain values in the core's own types,
  never a type of a package that reads the hub.
  Its output is what the verb acts on: a refusal with its way forward, a choice, a path list or a notice.
- Where a choice turns on reads made one after another, the facts say which read is due next,
  so the verb reads no more than the choice needs and in the same order as before.
- The core imports only the standard library and does no I/O ([PATTERN-leaf-packages](PATTERN-leaf-packages.md)).
- Each rule has tier0 rows in `internal/loomcore`, its expected values taken from literals.
- A refusal or way forward that moves into the core keeps its words.

### The loom verbs and their tests

`internal/loomcli`'s tier1 and tier2 tests are broad flows.

- Such a test copies a shared hub template and enters through a `lym loom` cobra verb, an exported function,
  a deps constructor the verb's wiring calls, or a `loomCLI` wiring member
  (a method the verb calls to build its seams, or a seam field that wiring sets).
  It never enters through a helper below such a constructor or member.
- It keeps the steps that need a real repository: a real commit, a merge, a merge base, rename detection or a push.
- A test that asserts a rule a `loomcore` row decides is deleted.
- A rule a landing or push engine owns, such as `internal/landingshed`'s or `internal/runpusher`'s,
  is tested in that package, and a `loomcli` test of it is deleted too.
- A new hub step extends a family's broad test or becomes a tier0 row where its rule lives.
- Tier0 tests of `internal/loomcli` that build their facts by hand and run no git stay.

A goto guard whose refusal text or lazy read belongs to another package stays in `internal/loomcli`,
such as `aheadCheckGotoGuard`:
a function over injected reads, with tier0 rows in `internal/loomcli`.

`TestLoomcliTests_StayWithinTheBuilderCallCap` in `internal/loomcli` caps the fixture builder call sites.
Review holds the rest of the loom rules.
