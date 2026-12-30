# Where lym says all is well when it is not

```yaml
date: 2026-12-28
commit: fb6988314
by: weak-hidden-failures, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; the fifteen filed weaknesses are fixed, and these unfiled ones stand:
  a test binary killed on the base counts as the changed test failing; an unreadable TRX file is left out of the verdict;
  an approval on a pull request counts from any account; the cost report drops the findings of the timing it builds on;
  a run whose record does not decode is reported as abandoned; an unreadable stencil is listed as `absent`;
  and a pair with no origin is removed with nothing archived.
```

This is a hunt for one kind of weakness: something went wrong or was never done,
and lym reports success, nothing or a wrong cause.
Ten readers each took one area of the code, and the writer judged each of their findings again in the code.
A weakness counts as shown when a temporary test failed for the claimed reason on the commit above,
or, for a wrong text, when the text and the code beside it contradict each other.
The tests are in the notes; none is kept in the tree.

The worst cases let unchecked or lost work land:
a merge conflict git writes no marker for counts as resolved,
and a landing's rerun of a flaky test never runs the tests that a panic stopped.
Among the languages C# fares worst: three of the filed faults are its own, and each lets a test go unrun or skipped.

## Filed weaknesses

Each is a board note labelled `bug` in the project `fault-hunt-2026-12`, most harmful first.
Each holds its test, the failing output, the cause and the advised fix.

| Slug | Weakness |
| --- | --- |
| `markerless-conflict-resolved` | A binary or modify/delete conflict the session left alone is concluded with the task's version, so the parent's change is lost. |
| `flaky-rerun-skips-unrun-tests` | A landing passes when a panicking test passes on its rerun, though the tests the panic stopped ran in neither call. |
| `uncarried-pass-recorded` | `verifytree.Verify` records and reuses a pass the gate says is not carried, such as one that skipped tests for a missing program. |
| `csharp-test-attributes-unseen` | C# test methods with attributes such as `SkippableFact` or `StaFact` are selected by no card or diff gate, and red-first does not see them. |
| `csharp-red-first-refusal-ok` | A C# red-first run the gate refused reads as a base that cannot build, which passes. |
| `junit-reader-takes-any-xml` | A results file in NUnit3, xUnit or TRX form reads as a JUnit file with no tests, also when it records failures. |
| `accept-drops-findings` | A review loop's accept at a spent budget drops a finding below BLOCKING, or one of the parent's, that the judge's ledger leaves out. |
| `prose-only-finding-dropped` | A blocking finding that stands in a review's prose under another form of heading reads as approved with no findings. |
| `cleared-send-reads-as-sent` | A text lym cleared from the input box is reported as sent on the retry once any turn has started. |
| `plan-parser-drops-card-text` | A card's Verify command, target or dependency written in a slightly different form is dropped with no finding. |
| `adopt-check-ends-silently` | The background check of an adopt that ends on an early error tells nobody, and the hold stands. |
| `lens-without-report-unseen` | A lens whose fork never reported shows in the judge's facts as one that found nothing. |
| `fix-cap-misses-csharp-skips` | The cap on a landing's fixer misses the common ways to skip a C# test. |
| `ts-coverage-folder-untested` | A change below a TypeScript source folder named `coverage`, `.vitest` or `node_modules` selects no test. |
| `hidden-failure-texts` | A gate message, the help of `validate-plan --require-approved` and comments in `internal/shuttleengine` say what the code does not do. |

The two points known before the hunt are settled in `hidden-failure-texts`.
`withOnlyTests` does lack the space before "way forward", and no other joined message does.
The checks for `InputBoxReader` and `SessionCycler` cannot fail, since `Engine` embeds both; they hide no failure.

## Shown and not filed here

- A repository with `status.showUntrackedFiles=no` hides untracked files from lym.
  `remove-misses-hidden-untracked`, filed by another hunt, covers the removal that deletes them.
  The same cause reaches `verifytree.DirtyPaths`:
  a test showed `Verify` passing, and not reading `dirty`, over an untracked file its command needs.
  The fix that note advises, in `gitrepo`'s `Status`, mends both;
  its run should add the `DirtyPaths` case.

## Read in the code and not shown

These hold in the code as read, but no test was written, so none is filed.

- `internal/gatecli/tierrun.go`: a tier stops at its first failing invocation,
  so a landing's rerun can leave the later ones unrun; named in `flaky-rerun-skips-unrun-tests`.
- `internal/creelcli/delivery.go`: a mail whose text was cleared is settled as not landed and is not typed again;
  named in `cleared-send-reads-as-sent`.
- `internal/fabricengine/ownerarchive.go` and `internal/pairteardown/leftover.go`:
  removing an orphan pair with no origin remote archives nothing and then forces the removal.
- `internal/gatecli/redfirst.go`: a Go test binary killed on the base counts as the changed test failing there.
- `internal/gatecli/trx.go`: one unreadable TRX file among several is logged, and the rest decide.
- `internal/pullrequest/client.go`: a review by any account that approves ends the PR review,
  while the landing pattern asks for the operator's word; it is a guard rather than a hidden failure.
- `internal/reportengine/cost.go`: the cost report drops the findings of the timing it is built on.
- `internal/reportengine/timing.go`: a run whose record cannot be decoded is reported as "left out as abandoned".
- `internal/stencilcli/cli.go`: a stencil copy that cannot be read is listed as `absent`.
- `internal/machinecli/start.go`: `lym machine start` exits 0 when the peer service or the farm server fails to start;
  a comment there says so on purpose.

## Suspicions that could not be settled

Each was followed in the code and neither shown nor ruled out.

- Gate: a JUnit file with no test case leaves Python and TypeScript red-first unjudged, which passes;
  existing test rows pin it.
- Gate: a card's Verify line that selects no test, such as `go test -run Nothing`, passes.
- Gate: `internal/testcover/runner.go` ignores an exit code.
- Scope: a file of a nested Go module, a `//go:embed` into a child package, a C# `global using` alias
  and a symlinked source folder may each select too little.
- Review: `internal/shedadapters/roundcontext.go` and `internal/burlerengine/roundcheck.go`
  may leave out a prior finding, and the envelope of `lym burler run` omits the fix gate.
- Plan and lint: an unclosed fence in a parts file swallows parts,
  `ParsePatternChanges` reads the first section alone, and `CheckDecisionIDs` knows one heading level.
- Drift: `internal/driftengine/capture.go` may treat a change of symlinks alone as none.
- Landing: Finalize does not read the approval again before it merges, and a flaky test that is skipped on its rerun
  counts as passed.
- Fabric: any error reading a remote's URL counts as no origin in `internal/fabricengine/weftbranch.go`.
- Sessions: an unreadable run record is skipped in `internal/shuttleengine/stepstop.go`,
  and instructions are dropped without a log line in `carryover.go`.
- Dobby: a lasting read error may skip beam landings with no notice,
  and a triage report that names no note marks the notes as listed.
- Farm: a run on a repository with a submodule may miss the submodule's files.

A tier that finds no test passes under pytest, nextest and vitest.
The hub documents of those languages say so, so it is no finding.

## Read and not read

Files named here are the ones a reader opened in full unless the text says otherwise.

| Area | Read | Not read |
| --- | --- | --- |
| Gate verdict | the counters, readers, tier run and red-first of `gatecli`, `cardverify`'s runner; `run.go`, `gatecore`'s green record and `langtable` in part | most of `gatecore` and `langtable`, the `verifyrun` tie files |
| Test scope | `pythonimpact`, `typescriptimpact`, `rustimpact`, `importimpact`, `unusedimports`, nearly all of `dotnetimpact`, `impactset`, `testcover` | `testcover`'s spawn scan |
| Carry and farm | `verifytree`, the green record, detach, farm results and card verify of `gatecli`; the farm run, tiers, `gaterun`, `farmserve` and `farmwire` in part | `farmcore`, most of `gateslot`, the farm choice, peer and throttle files, `tenderengine` |
| Review | `burlerengine`'s verdict, review, fix and cluster files, the bouncer and rounds of `shedadapters`, `partsparser`, the capture and check of `driftengine` | the rest of `driftengine`, `burlerengine`'s prompts, `hardenshed`, `tenderengine`, most of `loomshed` |
| Plan and loom | `planparser`, `planglyph`, `discussionparser`, `commentlint`, `sourceformat`; `weaverengine` and `loomcli` in part | `loomengine`, `loomcore`, `loomrecipe`, `batcher`, most recipe entries |
| Landing | most of `landingshed`, `mergeresolve`, `pullrequest`, `landingqueue`; Finalize, the runners and `battenshed` in part | `githubclient`, `shedengine`, `sheddriver`, most of `shedrun` |
| Fabric | `configsync`, `lymcwd`, the replay, reconcile, archive and status files of `fabricengine`; remove, detach, push and teardown in part | `fabriclayout`, `gitkit`, `hubgeom`, most of `hubreconcile` |
| Board and config | the store's views, intake and guards of `boardengine`, much of `reportengine`, `shellguard`, `stencilstore`, `cliwire` | most of `yamlengine` and `heddleengine` |
| Sessions and mail | `shuttleengine`, `claudeengine` and `codexengine` but their settings and usage files, `relayengine`, the delivery, queue and hooks of creel | `creelengine`'s protocol, most of `reedengine`, `agentname` |
| Dobby and machines | `actionengine`, `adoptcli`, `fronttask`, much of `dobbyengine` and `beamcli`; hibernate, orch, peer and view in part | `orchengine`, `slackcli`, the peer engine of `lymnet`, `autonomyengine` |

The hunt started no hub, session or beam, and ran no tier 2 or tier 3 test.

## Places found sound

- Gate: a missing, empty or cut JUnit file fails its tier, and so do a timeout and a memory stop.
  The first failing code of several copies is kept, and a farm run with no result exits 1 with no verdict.
- Scope: untracked files and both names of a rename count as changed,
  and a bad base or a failed scan runs the whole tier.
- Review: a BLOCKING finding the ledger leaves out is refused, a changed review is refused by its digest,
  and an unreadable review or ledger escalates.
- Plan: an orphan card file, a quarry failure and an unknown recipe key are errors, and the validators exit non-zero.
- Landing: paging of reviews and checks, waits on a passing GitHub fault, the bisect and the owed push.
- Fabric: a failed push, a replay's errors, the parsing of `git status` and the reconcile.
- Board and config: unknown keys are refused, and a failed write exits non-zero.
- Sessions: a mail is marked read only after its text is written, and Codex refuses a read-only run it cannot enforce.
- Dobby and machines: an action that fails is recorded as failed, a report's posting is retried,
  and a stop of all beams collects each failure.
