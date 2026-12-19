# PATTERN-sole-parsers

Each on-disk format has one parser; consumers read only its model.

## Formats and their sole parsers

- The plan: `internal/planparser`.
- The parts file: `internal/partsparser`.
- The discussion: `internal/discussionparser`.
- The summary: `internal/summaryparser`.
- The recipe: `internal/shedbuild`.
- The halt note: `internal/haltnote`.
- The drift expectation and judgement: `internal/driftengine`.
- The raddle proposal: `internal/raddleparser`.
- The lens report's outcome: `internal/lensreport`.
- The burler review file and the fixer-report frontmatter: `internal/burlerengine`.
- Bridge envelope: `internal/slackengine`.
- The Bouncer's verification file: `internal/shedadapters`, through `parseVerification`.
- A review segment's hard-cap grant: `internal/shedadapters`, through `ReadHardCapGrant`, with `RecordHardCapGrant` its one writer.
- The plan-ahead record and the Ahead-Check verdict file: `internal/loomshed`.
- The triage agent's record, `beam/triage.json`: `internal/triageagent`, through `ReadRecord`;
  the board reads it only through `BoardListing`.
- The farm server's stored pairing: `lymnet/farmwire`, through `DecodePairing`.
- The farm listener's state record: `lymnet/farmlisten`, through `ReadState`.
- A farm wheel root's held marker: `lymnet/farmserve`, through `heldWheelsItem`, with `lymnet/farmcaller`'s `holdWheels` its one writer.
- A worktree's `package-lock.json`, read for a farm run: `lymnet/farmcaller`, through `readLockedTarballs`.
- The farm server's status record, `peer-runs.json` (`netdirs.FarmStatusRecordName`): `lymnet/farmserve`, through `ReadPeerRuns`.
- A hub's farm lacking-package notice: `internal/gatecli`, through `farmLackingWarning`, with `recordFarmLacking` its one writer.
- A run's landing wait record: `internal/landingwait`, through `Parse`, with `Append` its one writer.
- A run's index row: `internal/shedrun`, through `ParseIndexRow`, with `WriteIndexRow` its one writer; the landing record through `ReadLandingRecord` and `WriteLandingRecord`.
- The hub's event record: `internal/hubevents`, through `ReadSpan`, with its `Recorder` the one writer and its `Replayer` the one merge.
  The web log beside it has the same writer and merge, `Recorder.AppendWeb` its one append.
- A heddle-held PATTERN entry's text and the rendered `PATTERN.local.md`: `internal/pattern`,
  through `ParseLocalEntry` and `ReadLocalOverview`, with `RenderLocal` the one render.
- The language table file: `internal/langtable`, through `Parse`.
- The placeholders a tenter grants file declares, and whether it holds a `git_check` section:
  `internal/tenting`, through `ForAgent` and `CreateAgentCache`;
  the keys where a hub's grants file differs from the shipped agent policy: `internal/tenting`, through `AgentPolicyLag`;
  every other check of the file is tenter's own.
- A pane line that starts a program inside tenter, as a stored strand line holds it: `internal/tenting`, through `Unwrap`;
  `Confinement.Line` writes the shape it reads.
- The cost line a test binary prints: `internal/testcost`, through `Parse`;
  `internal/testkit/costkit`'s `Report` writes it.
- The hub's cost baseline record: `internal/gateslot`, through `ReadBaselines`,
  with `KeepMeasurement`, `SettleMeasurement` and `RaiseBaselines` its writers.

A format another task adds joins this list with its sole parser.

## Language table (`internal/langtable`)

`internal/langtable`'s `Parse` is the sole parser of the language table file, `internal/langtable/languages.yaml`, which the binary embeds.
Consumers read only the `Table` and `Row` models it returns, through `Shipped` or a table a test parses.
The parser is strict and refuses an unknown key, so a misspelt fact never reads as its zero value.

## Plan format (`internal/planparser`)

`internal/planparser` is the sole production parser and writer of the on-disk plan format (`_lym/plan/`).

- Consumers read only from the `planparser.Plan` model.
- These are the write paths, and no others:
  - `SetApproved` (approval).
  - `RewriteRefs` (ref substitution across the plan).
  - `AppendAmendment` (the append-only amendment log).
  - `InsertCard` and `RemoveCard` (one card added or dropped, the cards after it renumbered under a journal).
  - `RestoreRenumber` (the journal's only reader, which undoes an interrupted renumber).
  - `JoinParts` (a plan joined from the plans of a split task's parts).
- In tests, `internal/testkit/plankit` is the one writer of valid plans,
  and a test may write raw plan bytes only to test rejection of a malformed plan.
  That admits a second, test-only writer of the plan format.
  The testkit importer rule makes it reachable only from `_test.go` files.
- It renders through `planparser.RecognizedFormat`, so a format bump fails at one site,
  and `TestValidate_GoldenFixture_ZeroFindings` stays the parser-side anchor.

### Ref shapes

`internal/planparser` is the sole declarer of ref-shape vocabulary:
classification (`classifyRef` and `refKind`) and the `plan:` handle grammar (`HandlePrefix` and the exported helpers).

- Every ref-shape decision in `internal/planparser` and `internal/planglyph` routes through one of two places.
  They are the kind-policy ledger in `internal/planparser/shape.go` and the exported handle vocabulary.
- Enforced by these checks:
  - The `refKind` enum to `allRefKinds` sync meta-test.
  - The `refGate` constants to `ledger` keys sync meta-test.
  - The ledger completeness meta-test.
  - The AST-based boundary-enforcement scans, each with a package-qualified exempt set.
    The `refKind` scan exempts `{internal/planparser/classify.go, internal/planparser/shape.go}`.
    The `plan:`-op scan also exempts `internal/planparser/handle.go`.
    No planglyph file is exempt.
- The two sync meta-tests are separate obligations,
  and both parse a const block from the AST because Go cannot reflect over constants.
  Ledger completeness ranges `ledger`'s own keys and therefore cannot see a gate missing from it entirely.

## Parts format (`internal/partsparser`)

`internal/partsparser` is the sole parser of `_lym/parts/parts.md` and sole declarer of the parts directory's paths.
It reads decision ids only through `discussionparser.DecisionIDs`.
A part directory holds a plan in the plan format, which only `internal/planparser` reads and writes.

## Discussion format (`internal/discussionparser`)

`internal/discussionparser` is the sole reader of `_lym/discussion/`'s on-disk format.
It imports the standard library only.

## Summary format (`internal/summaryparser`)

In production code, `internal/summaryparser` is the sole declarer of the final-summary artifact's filename.
It is also the sole parser of the artifact's format.
It imports the standard library only.

## Halt-note format (`internal/haltnote`)

`internal/haltnote` is the sole renderer and parser of the Go-authored halt note.
`loomcli` writes that note into the loom friction directory.
It imports the standard library only.

## Recipe format (`internal/shedbuild`)

`internal/shedbuild` is the sole parser of the recipe file format, and declares no on-disk location for recipe files.

## Drift expectation and judgement (`internal/driftengine`)

`ParseExpectation` is the only reader of `_lym/drift/expected.yaml`.
`ParseJudgement` is the only reader of `_lym/drift/judgement.yaml`.
Consumers read the `Expectation` and `Judgement` models they return.
Both files are agent-written, so both parsers are strict and refuse an unknown key.

## Raddle proposal (`internal/raddleparser`)

`internal/raddleparser` is the sole parser of the raddle proposal, `_lym/raddle/proposal.yaml`.
It reads the format `contracts/specs/raddle-proposal-spec.md` pins and is the sole home of the checks that judge it.
It imports the standard library and `internal/discussionparser` only.
It reads the Sketch's decision record through `internal/discussionparser` alone.
Consumers read only the `raddleparser.Proposal` model and the findings its checks return.

## Lens report outcome (`internal/lensreport`)

`internal/lensreport`'s `Returned` is the sole Go reader of a lens report.
It reads the `outcome` key alone, in the format `contracts/specs/twill-lens-report-spec.md` pins.

## Plan-ahead record and verdict (`internal/loomshed`)

`ReadPlanAhead` and `UpdatePlanAhead` are the only reader and rewriter of `_lym/loom/plan-ahead.json`.
Both go through `internal/state`, so a key the record's type does not declare survives a rewrite.
`ParsePlanAhead` is the only reader of the record's bytes as a commit stores them, such as the committed park mark.
`ParseAheadVerdict` is the only reader of the Ahead-Check session's verdict file.
The verdict file is agent-written, so its parser is strict and refuses an unknown key.

## Fixer report format (`internal/landingshed`)

`internal/landingshed`'s `ParseFixerReport` is the sole parser of the merge fixer's report format.
`contracts/specs/landing-fixer-report-spec.md` defines that format.
Finalize reads only the `FixerReport` it returns.

## Burler review file and fixer-report frontmatter (`internal/burlerengine`)

`internal/burlerengine`'s `ParseReview` is the sole parser of the burler review file's frontmatter.
`ParseCurrentReview` adds the current round's strict checks to it.
`internal/burlerengine`'s `ParseFixerReport` is the sole parser of the fixer-report's frontmatter.
Every consumer, the round gates, the producers and the judges among them, reads only the `Verdict`, `Finding` and `FixerReport` models they return.
The fixer-report is agent-written, so `ParseFixerReport` is strict and refuses an unknown top-level key.

## Bridge envelope (`internal/slackengine`)

`internal/slackengine`'s `FormatBridgeMessage` is the sole writer, and `ParseBridgeMessage` the sole parser,
of the envelope line that opens a bridge message between two machines' orchs.
Consumers read only the `BridgeEnvelope` it returns.

## Fix review report format (`internal/landingshed`)

`internal/landingshed`'s `ParseFixReviewReport` is the sole parser of the fix review's report format.
`contracts/specs/landing-fix-review-spec.md` defines that format.
Finalize reads only the `FixReviewReport` it returns.
