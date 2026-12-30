# PATTERN-gate-slot

## Gate slot

Rule: Running gate build, test or verify: in held `internal/gateslot` slots, verify via `verifytree.Verify`,
a tier skipped only on `lym gate test`'s green record;
a gate and its self-check call one function. (test)

The slots keep the hub from running more gate builds and tests at once than its configured count.

- A gate build or test runs only holding `internal/gateslot` slots:
  - inside a `lym gate test` tier run, holding the slots its tier asks for,
    with parallelism and environment from the tier's config;
  - or in a non-tier holder, as `internal/gateslot`'s doc describes it, holding one slot
    and setting its Go flags through `gateslot.HolderEnv`.
- A tier run on the farm holds a farm lease from `internal/gateslot`, and the slot count then holds per machine.
- Every Go gate build keeps `-trimpath`, so a fresh worktree reuses the build and test cache;
  a `dotnet` build takes no Go flags.
- No Go file of the module imports `"C"`:
  the shared cache keeps a cgo package's generated files, which name the first checkout's absolute paths,
  so `go vet` in another worktree opens that checkout's files.
  A cgo dependency in the module cache stays allowed.
  Enforced by `cmd/lym/nocgo_test.go`.

### Trimpath-safe root

Code a gate run builds never locates the module root from a `runtime.Caller` path alone:
`-trimpath` strips the absolute path.

### Gate carry

A test tier is skipped as already green only on `lym gate test`'s own green record, and only over a clean tree.
The record never leaves the machine.
The billed tier, which is `gateslot.BilledTier` unless `gate.tiers.tier3.billed` is false,
a manual tier and every tier of a gate key whose `gate.gates.<key>.reuse` is false
are never skipped so.
What the record holds and how it carries between worktrees is in `internal/gatecli`'s doc.

### Self-check parity

A mechanical gate's **closure** and its CLI self-check verb call the same package function for every mode.
A gate's call sits in a standalone row or in a producer's own closure; the rule holds either way.
Adding a mechanical gate means adding its verb and its parity check in the same task.

The pairs, gate and verb, with the shared function:

- Discussion-Write and Discussion-Burler-Fix gates, `validate-discussion`: `loomshed.ValidateDiscussion`.
- Plan-Burler-Fix gate and a Plan-Write gate with no fork authorization, `validate-plan`: `loomshed.ValidatePlan`.
- A twill-spawned Plan-Write gate, `validate-plan --lens-review`: `loomshed.ValidatePlanLensReview`,
  which the run's recorded fork authorization selects.
- Describe gate, `validate-description`: `summaryparser.ValidateDescription`.
- Every burler round's `review` gate, `lym burler validate-review`: `burlerengine.CheckReviewFile`.
- Code-Burler-Fix's `verify` gate (`loomshed.NewVerifyGate`): `verifytree.Verify`.
- A gate key's `comments` lint step, `lym loom lint-comments`: `commentlint.Lint`;
  that `verify` gate runs the same rules through `commentlint.LintCommitRange`.
- A gate key's `pattern` lint step, `lym loom lint-pattern`: `patternlint.Lint`;
  that `verify` gate, told a merge base, calls it too and measures from the same base as the lint step.
- A gate key's `tiers` lint step, `lym loom lint-tiers`: `tierlint.Lint`.
- The test count check of a tier run, `lym loom lint-limits`:
  `readTestCounts` and `countRise` in `internal/gatecli/testcounts.go`.

Exceptions:

- `validate-plan --overlay` is a mode no gate runs; it calls `loomshed.ValidatePlan` over a `planparser.Overlay`.
- `validate-plan --require-approved` has no gate counterpart by design:
  both plan gate sites run before the Plan-Review segment's approve seam writes the approval flag,
  so demanding it would fail every fix round.
  The flag's guarantee rests on that seam failing loudly, never on a row re-checking it.
- `TestCLIForm_EveryCommand` in `cmd/lym` and `lym loom lint-limits` share the help text cap, not the reading:
  the test measures the built commands,
  and `helplint.Lint` reads the source against the constant marked `//lym:help-cap`.
- The verify gate's notebook lint (`notebooklint.LintCommitRange`) has no self-check verb;
  its fixer verb `lym loom strip-notebooks` runs `notebooklint.StripChanged` with the same check.

### Verified tree

Every verify site runs the call rendered from a gate of the hub's `gate.yaml` through `verifytree.Verify`,
and tells `Site.Hold`, built by `verifytree.NewPauseHold` from its wiring's pause geometry.
While its run holds the parent lock, Finalize's site hold counts only hub pause entries.
The record, skips, logs and landing failure record are in `internal/verifytree`'s doc;
the verify rows' lint bases and darn form are in the doc of `loomshed.NewVerifyGate`,
and Finalize's reruns and tier0 narrowing in `internal/landingshed`'s.

- `Verify` takes no gate slot and applies no timeout,
  so its command is `lym gate test --wait` or `lym gate red-first` calls, which take their own slots and bound themselves.
- No site verifies a dirty tree: `Verify` refuses one with its paths before running anything.
- Only `Verify` writes the verified-tree record, and only after a pass; no prompt names its path.
  A pass whose log says it is not carried, on the line `gateslot.UncarriedPassLine` renders, is never recorded.
- Only Finalize writes or removes the landing failure record.
- Each row runs its own gate key's call, and records are per command,
  so a pass carries only to a site running the same command.
- Every site tells `Site.GateConfig`, the reader of the hub's gate config.
  A pass carries only while the config declares the same tiers and gate keys for the command,
  and never for a key whose `gate.gates.<key>.reuse` is false.
- The failed-tests rerun from `gateslot.FailedTestsCall` is the one call a site spells with tiers and targets.

A direct `verifyrun.Run` or `verifyrun.RunIn` caller is no verify site and tells no hold;
`verifyRunAllowed` in `cmd/lym/verifiedtree_test.go` names each with its reason.

#### Enforcement

`cmd/lym/verifiedtree_test.go`, a tripwire rather than a completeness proof.
Each file in `planVerifySites` names `verifytree.Verify` and a `Hold` and a `GateConfig` it passes;
outside `internal/verifytree`, only the files `verifyRunAllowed` names call `verifyrun.Run` or `verifyrun.RunIn`;
and no production file names the retired `verify-pending` marker.

## Gate fixer

Rule: Clearing a failed gate with a cold agent: only `gatefixer`, one fixer per failed evaluation;
Go's re-run of the gate judges, never the fixer;
a fixer's own gate calls spawn none;
a runner crash gets none.

Held by review alone; no test enforces it.
