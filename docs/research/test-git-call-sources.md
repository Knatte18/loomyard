# Where the git calls of seven git-heavy test packages come from

```yaml
date: 2026-12-17
commit: e5fc0e183
by: test-git-call-sources, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the recommendation to cut the production git layer's lookups was acted on by `git-lookups-in-process`,
  which reads repository config and remote URLs in process;
  the template recommendation was acted on in all seven packages:
  by `hubforge-onerepo-fabric-teardown` for `internal/fabricengine`, `internal/pairteardown` and `internal/landingshed`,
  over templates that can now be one-repository hubs,
  and by `hubforge-batten-beam-board-fab` for `internal/battencli`, `internal/beamcli`, `internal/boardengine` and `internal/fabriccli`,
  with second clones still built per test;
  `batten-fabric-test-restructure` made `internal/fabriccli`'s tests share hubs
  and dropped verb runs that only restored a shared hub, a tier2 fall from 5,041 git processes to 4,720,
  and moved two `internal/battencli` catch-up tests onto one shared one-repository template, a fall from 9,345 to 9,300,
  both after figures from a run on tree 9c7c8085e, not on the tree that lands;
  later commits restored the `remove` run in the hub-mutation scenario's push-and-unwire step, which the before run also counted,
  and moved the dobby readings test of a parked run's slot onto one copy of the one-pair template,
  and no run measured either, so `internal/fabriccli`'s fall on the tree that lands is somewhat below 321;
  `battencli-code-share-restructure` folded the repeated create runs of `internal/battencli`'s three heaviest flows,
  a fall in code git processes from 587 to 381 in `TestWorktreeCreate_ForksFromTheBeam`,
  from 553 to 242 in the rows' `SeedChild` group and from 480 to 245 in their `FourRowRun` group,
  with the package at 8,476 git processes against 9,300 on tree 9c7c8085e, a fall that also holds other changes since that tree;
  `fabriccli-broad-flow-tests` cut `internal/fabriccli`'s code-under-test share
  by folding its scenarios into flows, sharing hub copies
  and dropping CLI re-tests of rules that core rows and the engine and teardown tests hold,
  a tier1 fall from 4,997 git processes to 3,971;
  `battencli-broad-flow-tests` then rewrote `internal/battencli`'s tier1 tests as a few broad flows,
  each over one copy of a shared template, which folds most per-test hub copies, pair creations and teardowns,
  a fall from 8,476 git processes to 5,464 in the package's tier1 run;
  `boardengine-broad-flow-tests` made `internal/boardengine`'s hub-scope reconcile cases share one hub of eight pairs
  in place of two hubs of thirteen, merged the failed-push case into the Bolt replay case's hub,
  replaced the one-repository Bolt replay case's second wired hub with a plain clone,
  built the owner write's fixture once per binary for each test to copy,
  put the run-scope reconcile case on a registered two-pair hub,
  and had `gitkit.CommitOnBare` write its commit with one `git fast-import`,
  a tier1 fall from 5,382 git processes to 4,090,
  a fall that also holds a sync test folded into the sync scenario and a dropped success row of the status push test;
  `boardengine-git-calls-rest` had a template copy write its folded board commit into its records bare in process,
  so a copy runs one git process, its amend, in place of the amend, the push and the push's children;
  `loomcli-pair-beam-git-cut` made `internal/pairteardown` hand over from copies of one primed pair template
  and `internal/beamcli` read its dobby runs in one flow,
  a fall in integration-test git processes from 3,452 to 2,448 and from 2,598 to 1,855,
  the `internal/beamcli` after figure from before its owner archive test gained one `git tag -d` call;
  it also made the landing flows of `internal/loomcli`, outside this study, copy the queue hub template,
  a fall from 5,447 to 5,058;
  a later `tier1` test cut of `internal/fabriccli` deleted its scenarios over pairs, merges and a clean hub
  and folded its add, push and sync tests into one flow over one hub;
  a later test cut of `internal/landingshed` moved its tests of a deleted directory's leftovers,
  which built a hub each, into its one hub flow;
  the rest of `internal/fabriccli`'s code-under-test share stays open.
```

The package cost baselines show git processes as the bulk of the heaviest test packages' cost.
This study splits the git processes of seven of them into fixture setup and code under test,
names the builders, code paths and tests behind each side,
and recommends where to restructure.
`internal/loomcli` is left out, since its own restructure covers it.

Across the seven packages, fixture setup ran 28,497 of 54,578 git processes, 52 percent.
Most of that fixture git is production code:
hub builders add pairs through fabric's real verbs in every test that needs one.
A fifth of all git processes, fixture and code alike,
are lookups the production git layer makes before the call it was asked for.

## Method

Each package ran once at tier2, its heaviest tier, on this machine,
from the tree at `e5fc0e183` plus `bba84d9be`:

```text
lym gate test --tier 2 --host local --no-carry ./internal/<package> -- -parallel 1 \
  -costkit.git-census=<file> -costkit.git-census-env=LYM_FIXTURE_GIT
```

- `bba84d9be` gave `internal/testkit/costkit` an opt-in census.
  Its flags make every test binary write four trace2 events of each git process it counts to a file:
  `start`, `cmd_name`, `def_repo` and `def_param`.
  They also make git record the fixture marker `LYM_FIXTURE_GIT` in each process's events.
  Without the flags nothing changes.
- Every run passed on its first call, so no package was repeated.
  Each census holds exactly as many git processes as the run's own cost line counts.
- A **fixture** process carries the marker.
  `internal/gitkit`'s helpers and some package-local helpers set it on the git they start.
  `internal/hubforge` sets it process-wide while one of its builders runs,
  so every git a builder starts through production code carries it too.
  A **code** process is any other git.
  `-parallel 1` runs one test at a time, so no test's code git ran inside another test's hub build,
  and the split is exact.
- A process's **layer** comes from its argv.
  The production git layer, `internal/gitexec` and `internal/gitrepo` above it,
  starts git by its absolute path or with `-c core.hooksPath=…`.
  A bare `git` argv is a direct exec from a test or a kit.
  A child git, such as the `receive-pack` of a push, takes its root process's layer.
- A process's **place** is the test whose temp directory holds its worktree, read from `def_repo`.
  A process in a bare repository takes its root process's place.
  A hub template's build counts under the template, since it runs once per test binary.
  A temp directory's name drops the `/` of a subtest's name and keeps 64 characters at most,
  so a cut name below ends in `…`.

## Results

| package | git | fixture | code | fixture % | template builds | per-test builds through production verbs | per-test direct execs | layer lookups | child processes |
|---|---|---|---|---|---|---|---|---|---|
| `fabricengine` | 13,182 | 6,863 | 6,319 | 52 | 165 | 5,076 | 1,622 | 2,576 | 3,342 |
| `battencli` | 13,214 | 5,700 | 7,514 | 43 | 1,627 | 3,030 | 1,043 | 2,663 | 3,092 |
| `boardengine` | 7,122 | 4,306 | 2,816 | 60 | 87 | 2,753 | 1,466 | 1,350 | 1,962 |
| `pairteardown` | 6,636 | 3,759 | 2,877 | 56 | 87 | 3,168 | 504 | 1,392 | 1,675 |
| `fabriccli` | 6,058 | 2,424 | 3,634 | 40 | 87 | 1,274 | 1,063 | 1,082 | 1,518 |
| `beamcli` | 4,752 | 3,524 | 1,228 | 74 | 241 | 2,889 | 394 | 975 | 1,044 |
| `landingshed` | 3,614 | 1,921 | 1,693 | 53 | 87 | 1,638 | 196 | 769 | 833 |
| all seven | 54,578 | 28,497 | 26,081 | 52 | 2,381 | 19,828 | 6,288 | 10,807 | 13,466 |

The three columns after `fixture %` split the fixture column.
`layer lookups` counts `config --list` and `remote get-url` on both sides;
`child processes` counts git started by another git, on both sides.
Only 55 code processes in all seven packages are direct execs,
so almost all code git goes through the production git layer.

### Fixture git is mostly pairs built per test

- Template builds are 8 percent of fixture git: hubforge builds each template once per test binary.
  A copy of a template costs about seven git processes:
  an amend of the board's binding, its push and the push's children.
- Per-test builds through production verbs are 70 percent of fixture git.
  They are `hubforge.AddPair` and `hubforge.AddPairWith`, which run `fabricengine.Add`,
  and `hubforge.NewOneRepoHub`, `hubforge.CloneSecond` and `hubforge.ReanchorPair`.
  A builder runs about 50 to 80 git processes for each `git worktree add` it makes,
  and a pair adds one worktree per repository.
  The busiest calls are the layer lookups below, `worktree add`, `worktree repair`,
  the `gc.auto` and `maintenance.auto` settings, `DropRemoteTracking`'s `config --unset`,
  `ls-remote origin` and the push of both branches.
- Per-test direct execs are 22 percent of fixture git:
  `gitkit.Git`, `gitkit.CommitFile`, `gitkit.CommitOnBare` and package-local helpers,
  mostly `add`, `commit` and the pushes those commits are sent with.

### The production git layer's lookups

Three production calls start a git process before or around the call a verb asked for:

| call | git processes | where |
|---|---|---|
| `remote get-url [--push] <remote>` | 5,747 | `gitexec`'s host gate resolves a remote name to its URL before each remote command |
| `config --list --show-scope --show-origin -z` | 5,060 | `gitexec` reads a directory's config before its first git call there, and again once a watched config file or `HEAD` changes |
| `rev-list --count @{u}..HEAD` | 2,149 | `gitrepo.Repo.HasUnpushed`, read by fabric's push paths |

The first two are 20 percent of all git processes, split about evenly between fixture and code.
Each test builds fresh repositories in fresh directories,
so the config read rarely finds an entry it can keep.

### Child processes

A quarter of all git processes are children of another git:
`upload-pack`, `receive-pack`, `pack-objects`, `index-pack` and their `rev-list`s.
Every push or fetch to a local bare starts three to five of them, on either side.

## Per package

### `internal/fabricengine`

- Fixture 6,863, code 6,319.
  Per-test builds through production verbs are 5,076 of the fixture git:
  the broad tests' rig copies a template and adds its pairs with `hubforge.AddPairWith` in each test.
  Direct execs, 1,622, are the rig's own commits, such as `add -- ended-runs.txt`, and `gitkit.CommitOnBare`.
- Code git is the verbs' remote reads and pushes:
  `remote get-url origin` 724, `rev-parse --verify --quiet` 493, `config --list` 447,
  the transport children of fetches and pushes, `diff` 167 and `merge-base --is-ancestor` 159.
- Heaviest tests:
  `TestPushPairAnchored_LandsBothSidesAndClassifiesEachRejection…` with 891 fixture and 504 code,
  `TestRemove_ArchivesTheRecordsTip…` with 290 and 436,
  `TestExpireOriginArchiveTags_…` with 293 and 390,
  and the two `TestBoltSquash_FoldsOriginAndRealignsBothClones…` tests with 205 and 407, and 150 and 420.

### `internal/battencli`

- Fixture 5,700, code 7,514: the code side is the larger.
  Its registered templates cost 1,627 git processes once per binary.
  `hubforge.AddPair` and `hubforge.AddPairWith`, with 34 call sites, carry the 3,030 per-test builds.
- Code git is the batten rows' runs over real hubs:
  `remote get-url origin` 740, `config --list` 698, `diff` 560, `add` 405, `commit` 383 and `ls-remote` 302.
- Heaviest tests: the `TestBattenIntegration_Rows/…` subtests:
  `TeardownLocal` with 461 fixture and 613 code, `SeedChild` with 162 and 688,
  `TeardownRemote` with 315 and 418, `RunShed` with 562 and 117,
  `CommandRows` with 475 and 178, and `FourRowRun` with 7 and 565.
  `TestWorktreeCreate_ForksFromTheBeam` runs 723 code processes over 36 fixture ones.

### `internal/boardengine`

- Fixture 4,306, code 2,816.
  Per-test builds through production verbs run 2,753, and direct execs 1,466, the most of the seven:
  `gitkit.Git`, `gitkit.RevParse` and `gitkit.CommitOnBare` seed commits on origin and read them back.
- Code git is the board's push and replay: `rev-list` 605, `remote get-url` 480 and `fetch` 146.
- Heaviest tests:
  the `TestReconcileOrigin_EndedRuns/…` and `TestReconcileOrigin_OwnedElsewhere/…` subtests,
  which build 190 to 621 fixture processes each for 47 to 123 code ones,
  and two `TestPush_BoardReplay/…` subtests, with 266 and 284 fixture and 214 and 184 code.

### `internal/pairteardown`

- Fixture 3,759, code 2,877.
  Per-test builds through production verbs run 3,168: `hubforge.AddPair` with 10 call sites, and `CopyHub` with 9.
- Code git is the teardown's pushes and reads:
  `remote get-url` 490, `rev-list` 356, `for-each-ref` 237 and `log` 153.
- Heaviest tests:
  `TestPushRun_HandsOverOnATakeover/ATakeoverOnAPairsRecordsBranch` with 671 fixture and 724 code,
  `TestRemoveBenchPairs` with 550 and 243,
  `TestHandOverOwnedElsewhere/HandOversThatEndWell` with 335 and 420,
  and `TestRemoveOrphanPair` with 399 and 124.

### `internal/fabriccli`

- Fixture 2,424, code 3,634: the code side is the larger.
  Fixture git splits about evenly between per-test builds, 1,274, and direct execs, 1,063.
  The direct execs are mostly `gitkit.MustRun` and `gitkit.Git`, with 120 call sites between them.
- Code git is the fabric commands run end to end:
  `remote get-url origin` 391, `config --list` 327, `diff` 202 and `ls-files` 166.
- Heaviest tests: `TestCommand_RemoveScenario` with 399 fixture and 449 code,
  `TestCommand_AdoptRemoteWeftScenario` with 59 and 405,
  `TestCommand_HubMutationScenario` with 30 and 393,
  and `TestCommand_AddAndReconcileOverOneHub` with 64 and 368.

### `internal/beamcli`

- Fixture 3,524, code 1,228: the most fixture-bound of the seven.
  `hubforge.AddPair` and `hubforge.AddPairWith`, with 38 call sites, carry 2,889 per-test builds.
- Code git is small and spread:
  `diff` 139, `remote get-url origin` 96 and the hub event log's `add` and `commit`, 55 each.
- Heaviest tests: `TestDobbyRuns_ReadsTheLandOutcome…` with 547 fixture and 31 code,
  `TestDobbyRuns_ReadsWhetherAPausedRunsWorkReachedItsParent` with 317 and 20,
  `TestArchiveOwnerTips_…` with 216 and 96,
  and `TestTearDownLeftovers_…` with 207 and 255.

### `internal/landingshed`

- Fixture 1,921, code 1,693.
  Per-test builds through production verbs run 1,638, from `hubforge.AddPair`'s 7 call sites, several in table rows.
- Code git is the Finalize steps:
  `remote get-url origin` 306, `diff` 198, `rev-parse --verify` 165, `status` 140 and `fetch` 102.
- Heaviest tests: `TestFinalize_OverRealHub` with 411 fixture and 695 code,
  and the rows over the ignored leftovers of a deleted directory,
  each building a hub and pair for 172 to 348 fixture processes.

## Recommendation

Fixture git is the larger side in five of the seven packages and 40 percent or more in all of them,
and most of it comes from one shared path: a pair built per test through `fabricengine.Add`.
So the recommendation is one restructure of the shared fixture code, not one per package.

- **Build pairs into templates, once per binary.**
  `hubforge`'s templates already carry pairs:
  the `Shapes` set holds one pair slug, and a `Registration` holds the commits, pushes and pairs a package declares.
  The restructure lets a test get a copied hub with the pairs, anchors and options it needs, built once per test binary,
  in place of a copy followed by `AddPair` or `AddPairWith`.
  The same goes for hubs from `NewOneRepoHub` and `CloneSecond`.
  Its ceiling is the per-test production-verb column, 19,828 processes or 36 percent of the seven packages' git,
  less about seven processes a copy.
  It saves only where tests share a template.
  `internal/loomcli`'s move of pairs into registered templates left its traced git count at 16,334 against 15,587 before,
  while its time fell.
  So each package's tests must first be grouped by the hub they need,
  and a template that only one test copies saves nothing.
  The copies stay real hubs built by the binary's own run, which `pattern/PATTERN-test-stand-ins.md` allows.
- **Decide whether the production git layer's lookups can be cut.**
  `remote get-url` and `config --list` are 20 percent of all seven packages' git, on both sides.
  Reading a remote's URL and a repository's config in process,
  or keeping the config read across one repository's worktrees,
  would cut them in every package and in production.
  That is a production change, outside this study's bounds, and asks for a decision.
- **Restructure `internal/battencli` and `internal/fabriccli` only after the template restructure.**
  Their code side is the larger, 57 and 60 percent, in broad scenario tests over real hubs.
  A per-package restructure after `internal/loomcli`'s pattern,
  rules moved into a pure core and reads made in process,
  is the next step for those two once their fixture side has shrunk.

No recommendation here replaces git, a hub or a repository with a recording, a snapshot or a replay.
