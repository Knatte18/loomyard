# PATTERN-shuttle-provider-seam

Provider specifics live only under `internal/shuttleengine/<engine>`,
and only `internal/shuttleengines` constructs or imports a concrete engine.

- `shuttleengine` and `reedengine` never reference a concrete engine's specifics,
  and `shuttleengine` never imports a concrete engine.
- Only `internal/shuttleengines` imports or constructs a concrete engine;
  the scan in `internal/shuttleengine`'s `seam_enforcement_test.go` covers production files.
- A package under `internal/shuttleengine/` that holds no engine, such as `bashlookup`, is shared engine-neutral code every engine may import;
  the scan's `sharedPackages` names each one.
- An engine's config module reaches `configreg` only through `internal/shuttleengines`.
  That package lists each registered engine's module for it.
- An engine's name is not a provider specific and may appear outside its directory.
  Such a name is a registry key, like `shuttle.engine: claude` or a `modelspec` engine name.
- An engine's scrub keys are the environment keys reed's server spawn strips.
  They reach reed only through `shuttleengines.EnvScrub()`, which every production `reedengine.New` caller passes.
- reed's strand provider tag is opaque:
  shuttle sets it to the run's engine name, and reed stores it and never interprets it.
  An engine's session namer reaches reed's watchdog only through `shuttleengines.SessionNamers()`, keyed by that tag.
- An engine's record-reading capabilities reach a reader outside the engines through `shuttleengines.RecordReaders()`.
  They arrive as adapters that expose reading alone.
- Claude's user setup reaches `codexengine` only through `shuttleengine.UserSetupSource`, wired in `internal/shuttleengines`.
  The Codex engine takes that source, the plugin hook runner and the sandbox probe as `codexengine.Seams`.
  `shuttleengines.NewWithSeams` is the one entry point that builds the set with a caller's hook runner and sandbox probe,
  for `lym shuttle manifest` and the parity test.
- A `*Run` issued by `Start` or `StartGated` has already resolved its provider's startup probe.
  No caller outside `internal/shuttleengine` probes provider readiness or plays startup-gate keys.

## Model choice mapping

A resolved model-spec reaches a spawn only as a `shuttleengine.ModelChoice` built by `shuttleengine.NewModelChoice`;
no other production code reads a `modelspec.Resolved` field.
An engine takes a role by its model key alone, since the engine, model, effort and version travel together.

- Outside `internal/modelspec` and `NewModelChoice`, nothing reads these `Resolved` fields:
  `Resolved.Engine`, `Resolved.Model` and `Resolved.Params`.
- Every function that resolves a model key returns a `ModelChoice` built by `NewModelChoice`, or a list or map of them.
  The rule binds every such resolver, whichever module owns it.
- A timeout or spawn budget the same resolver also resolves stays beside the choice, never inside it.

### Enforcement

`TestModelChoiceMappingRule` lives in `internal/shuttleengine/modelchoicemapping_enforcement_test.go`.
It walks the production files, skips `internal/modelspec/`, and parses each file that imports `internal/modelspec`.
It reports the file and line of a selector `x.Engine`, `x.Model` or `x.Params` whose `x` holds a `modelspec.Resolved`.
A selector inside `NewModelChoice` in `internal/shuttleengine/modelchoice.go` is exempt.
An identifier holds one when it is assigned from a call of a method named `Resolve`;
when it is declared with the type `modelspec.Resolved`;
or when it is the value of a range over a map or slice of it.

The scan is syntactic, so it is a tripwire and not a proof.
It cannot see a `Resolved` reached through a struct field or a call chain; review covers those.

## Prompt engine

A prompt rendered for one engine never launches on another.

- A producer names the engine its launch resolves to with `EngineName` on the engine set or runner,
  which gives a choice naming no engine the set's default.
  It renders its prompt for that engine and sets it as the spec's `PromptEngine`.
- Each engine's `Prepare` refuses, through `shuttleengine.CheckPromptEngine`,
  a spec whose prompt engine is another engine's or unset.
- Only `lym shuttle run` marks a spec `HandWrittenPrompt` in place of a prompt engine,
  for a prompt the operator wrote inline or in a file.
- The orch spec names the Claude engine and prompt engine explicitly, so a Codex default engine never takes the orch role.

### Enforcement

`TestPromptEngineRule` in `internal/shuttleengine/promptengine_enforcement_test.go` scans every production `shuttleengine.Spec` literal.
It fails on one that sets `Prompt` but neither `PromptEngine` nor `HandWrittenPrompt`,
and on one that sets `HandWrittenPrompt` outside `internal/shuttlecli`.
A literal that sets no `Prompt`, such as an attach probe's, is skipped.
A spec filled field by field is outside its sight; `Prepare`'s refusal covers it at launch.

## Shuttle stop

A shuttle run's strand is stopped from Go only through shuttle's stop verb, which settles the run's record first.
Removing the strand any other way leaves the record saying the run is live,
and an attach probe or a Wait then reads a strand that is gone.

- `internal/shuttleengine` owns the stop verb; every other removal of a run's strand goes through it.
- `internal/reedengine` owns the strand removal itself, and `internal/reedcli` exposes it as reed's own remove verb.
- `internal/testkit/shuttlefake` is the test fake of the stop seam.
  Both it and `reedengine` declare `RemoveStrand` and select it nowhere, so the scan carries no entry for them;
  a selector in either is a finding until an entry with a reason is added.
- `internal/loomcli` removes the loom driver's strand and `internal/orchcli` the orch strand.
  Both are exempt because no attach probe or Wait reads their records.
- `internal/strandbroker`'s end calls the stop verb first, then removes a strand the stop left listed, such as one whose identity record binds no pane.
  It is exempt because the stop has already settled the run's record.
- A pane line may remove its own strand when its provider exits, for an unawaited run whose spec sets `EndsWithSession`.
  No attach probe or Wait reads such a run's record.
- `cmd/lym/removestrand_test.go` enforces it.
  It fails on a selector expression selecting `RemoveStrand` in a package outside that list.
  So a method value handed to a wrapper is caught as well as a call.
- Bound: the scan sees the selector, not whose strand it removes.
  A call inside an allowed package on a run's strand that bypasses the stop verb is caught by review.
- The stop verb's relaunch mode marks the run record relaunching and keeps the strand.
  Until the mark clears or its bound passes, every running-run reader reads the run as live,
  a step stop stops it, and the orphan sweep keeps it.

## Completion signal

Every code path in `internal/shuttleengine` that finalizes a NEGATIVE answer to "did this run finish" follows one rule.
It consults `allOutputFilesExist` over the run's `OutputFiles` first.

- The negative answers are:
  `OutcomeDied`, `OutcomeTimeout`, `OutcomeAPIError` and `runOutcomeStopped`.
  The others are a mechanism-failure `error` and `verdictRespawnEligible`.
  `stopOutcome` in `stop.go` is the one site that chooses `runOutcomeStopped`,
  and it consults `allOutputFilesExist` first.
- The check is reached directly or through the helpers that own it:
  `classifyDeadlineExpiry` and `finishedDespiteMechanismFailure` (`wait.go`), and `soleFinishedCandidate` (`attach.go`).
  `retryAPIError` (`apierrorretry.go`) reaches it through `classifyDeadlineExpiry`.
- A clock expiring, `reed` losing a strand and `reed.Status` erroring answer "has something gone wrong".
  So do an unreadable events file and an absent or undecodable `reed.json`.
  None answers "did this run finish".
  The run's output files are its return value.
- Stated at length in `wait.go`'s own file doc comment, under the same heading.

### The done-when list

A reed strand's done-when list is the one place reed learns a strand finished.
Only `shuttleengine` fills it, from an ungated run's `OutputFiles`,
or with the exit marker of a session whose pane line ends its own strand;
a gated run's strand carries none, since its outputs existing does not mean its gate passed.
Only `reedengine`'s resume reads it.
It drops a non-live strand whose list is non-empty and fully present instead of relaunching it.
It neither drops nor relaunches a strand held for a relaunch.
Reed cannot know that a gate passed,
so a finished gated run's strand is still relaunched when shuttle's own teardown did not run,
and the relaunch types no prompt.

### Enforcement

A **tripwire, not a completeness proof** (`internal/shuttleengine/completionsignal_enforcement_test.go`).
AST scans pin two sets of sites in `wait.go`, `attach.go` and `stop.go`:
the audited negative-verdict return sites and the audited `allOutputFilesExist` call sites.
Adding an exit or deleting a guard fails loudly and forces a human to confirm.
It is not a `shape.go`-style ledger, because that mechanism needs a closed value enum,
and these outcomes span more than one type and file.
