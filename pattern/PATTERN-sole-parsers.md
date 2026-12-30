# PATTERN-sole-parsers

## Formats and their sole parsers

A consumer of a format reads only the model its sole parser returns.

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
- The merge fixer's report and the fix review's report: `internal/landingshed`.
- The conflict session's report, of which only the open-conflict section
  and the choices for conflicted paths without markers are read: `internal/mergeresolve`.
- Bridge envelope: `internal/slackengine`.
- The Bouncer's verification file: `internal/shedadapters`, through `parseVerification`.
- A review segment's hard-cap grant: `internal/shedadapters`, through `ReadHardCapGrant`,
  with `RecordHardCapGrant` its one writer.
- The plan-ahead record and the Ahead-Check verdict file: `internal/loomshed`.
- The triage agent's record, `beam/triage.json`: `internal/triageagent`, through `ReadRecord`;
  the board reads it only through `BoardListing`.
- The goal and the checks a project's body or a goal interview's record states: `internal/boardengine`, through `ParseGoal`.
  The budget such a record states: the same package, through `ParseGoalBudget`.
- The pairing a farm connection opens with: `lymnet/farmwire`, through `DecodePairing`.
- The farm listener's state record: `lymnet/farmlisten`, through `ReadState`.
- A farm wheel root's held marker: `lymnet/farmserve`, through `heldWheelsItem`,
  with `lymnet/farmcaller`'s `holdWheels` its one writer.
- A worktree's `package-lock.json`, read for a farm run: `lymnet/farmcaller`, through `readLockedTarballs`.
- The farm server's status record, `peer-runs.json` (`netdirs.FarmStatusRecordName`):
  `lymnet/farmserve`, through `ReadPeerStatus`.
- A run's landing wait record: `internal/landingwait`, through `Parse`, with `Append` its one writer.
- The `<prefix>: <producer> -> <state>` message of a per-transition status commit:
  `internal/statuscommit`, through `ParseMessage`, with `Message` its one writer.
- A run's index row: `internal/shedrun`, through `ParseIndexRow`, with `WriteIndexRow` its one writer;
  the landing record through `ReadLandingRecord` and `WriteLandingRecord`.
- The hub's event record: `internal/hubevents`, through `ReadSpan`,
  with its `Recorder` the one writer and its `Replayer` the one merge.
  The web log beside it has the same writer and merge, `Recorder.AppendWeb` its one append.
- The dobby's log, `dobby.log`: `internal/dobbyengine`, through `ReadLog`.
- A line creel typed or handed to a session, read back from a transcript:
  `internal/creelengine`, through `FindSentLine`.
- A heddle-held PATTERN entry's text and the rendered `PATTERN.local.md`: `internal/pattern`,
  through `ParseLocalEntry` and `ReadLocalOverview`, with `RenderLocal` the one render.
- The language table file: `internal/langtable`, through `Parse`.
- The cost line a test binary prints: `internal/testcost`, through `Parse`;
  `internal/testkit/costkit`'s `Report` writes it.
- The hub's cost baseline record: `internal/gateslot`, through `ReadBaselines`,
  with `KeepMeasurement`, `SettleMeasurement` and `RaiseBaselines` its writers.
- The holder record an exclusive lock writes into its lock file: `internal/lock/oslock`, through `ReadHolder`,
  with its exclusive acquires the one writer;
  `internal/lock`'s `HolderNote` words it for a refusal,
  and `RunningHolder` returns the process it names while that process runs.

A format another task adds joins this list with its sole parser.

## Bounds on single formats

- **Plan** (`_lym/plan/`) and its approval (`_lym/plan-approval.yaml`):
  `internal/planparser` is their sole production parser and writer.
  Consumers read only the `planparser.Plan` model.
  `RecordApproval`, `KeepApproval` and `CarryFlag` write the approval.
  These are the write paths of the plan, and no others: `RewriteRefs` (ref substitution),
  `AppendAmendment` (the append-only amendment log), `InsertCard` and `RemoveCard` (renumbering under a journal),
  `RestoreRenumber` (the journal's only reader, undoing an interrupted renumber)
  and `JoinParts` (a split task's parts' plans joined).
  In tests, `internal/testkit/plankit` is the one writer of valid plans,
  and a test may write raw plan bytes only to test rejection of a malformed plan.
  The kit renders through `planparser.RecognizedFormat`, so a format bump fails at one site;
  `TestValidate_GoldenFixture_ZeroFindings` stays the parser-side anchor.
- **Parts** (`_lym/parts/parts.md`): `internal/partsparser` also solely declares the parts directory's paths,
  and reads decision ids only through `discussionparser.DecisionIDs`.
  A part directory's plan is read and written only by `internal/planparser`.
- **Halt note**: `internal/haltnote` is its sole renderer too.
- **Language table** (`internal/langtable/languages.yaml`):
  consumers read only the `Table` and `Row` models, through `Shipped` or a table a test parses.
- **Summary**: in production code `internal/summaryparser` is also the sole declarer of the artifact's filename.
- **Drift** (`_lym/drift/`): `ParseExpectation` and `ParseJudgement` are the only readers;
  consumers read their `Expectation` and `Judgement` models.
- **Raddle proposal** (`_lym/raddle/agent/proposal.yaml`): `internal/raddleparser` is also the sole home of its checks;
  consumers read only the `raddleparser.Proposal` model and the findings.
  The format is `contracts/specs/raddle-proposal-spec.md`.
- **Lens report**: `lensreport.Returned` is the sole Go reader, of the `outcome` key alone
  (`contracts/specs/twill-lens-report-spec.md`).
- **Plan-ahead** (`_lym/loom/plan-ahead.json`): `ReadPlanAhead` and `UpdatePlanAhead` are its only reader and rewriter,
  both through `internal/state`, so an undeclared key survives a rewrite.
  `ParsePlanAhead` alone reads the record's bytes as a commit stores them,
  and `ParseAheadVerdict` alone reads the verdict file.
- **Landing reports**: `ParseFixerReport` and `ParseFixReviewReport`, specified in
  `contracts/specs/landing-fixer-report-spec.md` and `contracts/specs/landing-fix-review-spec.md`;
  Finalize reads only the models they return.
- **Burler**: `ParseReview` parses the review file's frontmatter, `ParseCurrentReview` adds the current round's
  strict checks, and `burlerengine.ParseFixerReport` parses the fixer-report's.
  Every consumer reads only the `Verdict`, `Finding` and `FixerReport` models.
- **Bridge envelope**: `FormatBridgeMessage` is its sole writer and `ParseBridgeMessage` its sole parser;
  consumers read only the `BridgeEnvelope`.
- The language table, drift and plan-ahead verdict parsers are strict and refuse an unknown key,
  and the burler fixer-report's an unknown top-level key:
  a misspelt or agent-invented key never reads as a zero value.

## Ref shapes

`internal/planparser` is the sole declarer of ref-shape vocabulary:
classification (`classifyRef` and `refKind`) and the `plan:` handle grammar (`HandlePrefix` and the exported helpers).
Every ref-shape decision in `internal/planparser` and `internal/planglyph` asks
a shape test of `internal/planparser/shape.go`, such as `isPathRef`, or the exported handle vocabulary, such as `IsHandleRef`.
Nothing fails when a new kind of ref is added: whoever adds one reads each call of these tests and decides what it answers.

## Enforcement

In `internal/planparser`, `TestRefKindScan_RealTreeClean` and `TestPlanOpScan_RealTreeClean` scan both packages,
with their exempt files in `refKindScanExempt` and `planOpScanExempt`.
`TestSoleParser_NoOtherProductionFileSpellsTheNoteTitle` covers the halt note's title.
The discussion, summary, halt note and raddle parsers have import allowlist tests:
the first three import the standard library only, bar `internal/codefence` in the discussion's and the summary's
and `internal/fsx`, for its atomic write, in the discussion's,
and `internal/raddleparser` adds `internal/discussionparser` only,
through which alone it reads the Sketch's decision record.
Review alone holds the rest.
