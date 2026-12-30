# PATTERN-shuttle-provider-seam

Provider specifics live only under `internal/shuttleengine/<engine>`.

- `shuttleengine` and `reedengine` never reference a concrete engine's specifics,
  and `shuttleengine` never imports a concrete engine.
- Only `internal/shuttleengines` imports or constructs a concrete engine.
- A package under `internal/shuttleengine/` that holds no engine is engine-neutral code every engine may import;
  the seam scan's `sharedPackages` names each one.
- An engine's config module reaches `configreg` only through `internal/shuttleengines`.
- An engine's name is a registry key, not a provider specific, and may appear outside its directory.
- An engine's capabilities reach outside code only through `internal/shuttleengines`:
  - its environment scrub keys through `EnvScrub()`, which every production `reedengine.New` caller passes;
  - its session namer through `SessionNamers()`, keyed by reed's strand provider tag,
    which shuttle sets to the engine name and reed stores and never interprets;
  - its record reading through `RecordReaders()`, as adapters that expose reading alone;
  - the PATH entries it adds for its own session, through `WithoutSessionPath()`, which takes them out of an environment;
  - the environment variables that decide its account, through `AccountEnvNames()`;
  - the move of its provider's sessions with a moved hub, through `HubMovers()`.
- Claude's user setup reaches `codexengine` only through `shuttleengine.UserSetupSource`,
  wired in `internal/shuttleengines`.
  `shuttleengines.NewWithSeams` is the one entry point that builds the set with a caller's hook runner
  and sandbox probe, for `lym shuttle manifest` and the parity test.
- No caller outside `internal/shuttleengine` probes provider readiness or plays startup-gate keys:
  an issued `*Run` has already resolved its startup probe (`doc.go`, "Startup").

`TestProviderSeamImportRule` in `internal/shuttleengine` checks the production files' imports.

## Model choice mapping

A resolved model-spec reaches a spawn only as a `shuttleengine.ModelChoice` built by `shuttleengine.NewModelChoice`.
An engine takes a role by its model key alone, since the engine, model, effort and version travel together.

- Outside `internal/modelspec` and `NewModelChoice`, no production code reads
  `Resolved.Engine`, `Resolved.Model` or `Resolved.Params`.
- Every function that resolves a model key, whichever module owns it,
  returns a `ModelChoice` built by `NewModelChoice`, or a list or map of them.
- A model-spec's text becomes a `ModelChoice` through `shuttleengine.ResolveModelChoice`,
  or `LoadModelChoice` where the caller holds no registry, and the caller wraps the error once in its own words.
  A caller that needs the parsed spec, or words the parse and the lookup apart, calls the two steps itself.
- A timeout or spawn budget the same resolver also resolves stays beside the choice, never inside it.

`TestModelChoiceMappingRule` in `internal/shuttleengine` enforces the field reads.
Bound: the scan is syntactic, a tripwire and not a proof.
It cannot see a `Resolved` reached through a struct field or a call chain; review covers those.

## Prompt engine

A prompt rendered for one engine never launches on another.

- A producer names the engine its launch resolves to with `EngineName` on the engine set or runner,
  renders its prompt for that engine and sets it as the spec's `PromptEngine`.
- Each engine's `Prepare` refuses, through `shuttleengine.CheckPromptEngine`,
  a spec whose prompt engine is another engine's or unset.
- Only `lym shuttle run` marks a spec `HandWrittenPrompt` in place of a prompt engine,
  for a prompt the operator wrote inline or in a file.
- The orch spec names the Claude engine and prompt engine explicitly,
  so a Codex default engine never takes the orch role.

`TestPromptEngineRule` in `internal/shuttleengine` fails on a production `shuttleengine.Spec` literal
that sets `Prompt` but neither `PromptEngine` nor `HandWrittenPrompt`,
and on one that sets `HandWrittenPrompt` outside `internal/shuttlecli`.
Bound: a spec filled field by field is outside its sight; `Prepare`'s refusal covers it at launch.

## Shuttle stop

A shuttle run's strand is stopped from Go only through shuttle's stop verb, which settles the run's record first.
Removing it any other way leaves the record saying the run is live,
and an attach probe or a Wait then reads a strand that is gone.

- `internal/shuttleengine` owns the stop verb; every other removal of a run's strand goes through it.
- The packages that may remove a strand themselves are in `removeStrandAllowlist`, each with its reason.
  A strand whose record no attach probe or Wait reads is exempt.
- A pane line may remove its own strand when its provider exits, for an unawaited run whose spec sets `EndsWithSession`.
- While the stop verb's relaunch mode has the record marked relaunching, the strand is kept:
  until the mark clears or its bound passes, every running-run reader reads the run as live,
  a step stop stops it and the orphan sweep keeps it.

`TestShuttleStop_RemoveStrandOnlyInAllowedPackages` in `cmd/lym` fails on any selection of `RemoveStrand`
outside the allowlist, a method value included.
Bound: it sees the selector, not whose strand it removes;
an allowed package bypassing the stop verb on a run's strand is caught by review.

## Completion signal

Every code path in `internal/shuttleengine` that finalizes a NEGATIVE answer to "did this run finish"
first consults `allOutputFilesExist` over the run's `OutputFiles`,
directly or through a helper that does, and never reimplements it.
The run's output files are its return value.

The negative answers are `OutcomeDied`, `OutcomeTimeout`, `OutcomeAPIError`, `runOutcomeStopped`,
a mechanism-failure error and `verdictRespawnEligible`.
An expired clock, a strand reed lost or an unreadable state or events file says something went wrong,
not whether the run finished (`wait.go`'s file doc comment, "Completion Signal Invariant").

### The done-when list

A reed strand's done-when list is the one place reed learns a strand finished.

- Only `shuttleengine` fills it (`doc.go`, "Provider-neutral done-when list").
- Only `reedengine`'s resume reads it.
  It drops a non-live strand whose list is non-empty and fully present instead of relaunching it.
  It neither drops nor relaunches a strand held for a relaunch.
- Reed cannot know that a gate passed,
  so a finished gated run's strand is still relaunched when shuttle's own teardown did not run,
  and the relaunch types no prompt.

### Enforcement

`TestCompletionSignal_NegativeVerdictReturnSites` and `TestCompletionSignal_FileContractCallSites`
in `internal/shuttleengine` pin the audited sites in the files `completionSignalScannedFiles` lists,
so adding an exit or deleting a guard makes a human confirm the change.
Bound: it is a tripwire, not a completeness proof.
