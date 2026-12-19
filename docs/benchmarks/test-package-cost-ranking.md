# Go test package cost ranking

This is a measurement report: it records the cost baselines as they stood on one day and goes stale as packages land.
It ranks the Go test packages by the processes and git calls their tests start and by their CPU time,
so a pass that folds narrow tests into a few broad flows starts where it sheds the most.

```yaml
commit: efe698cce
date: 2026-12-19
source: lym gate report, package_costs, tier2 baselines
hosts: [neve, septim]
packages_ranked: 230
```

## Why rank by cost

Folding narrow tests cut test counts but not gate cost where each kept test still builds its own hub:
`internal/shuttleengine/codexengine` went from 63 to 48 top-level tests and started as many processes after the fold as before.
The figures below rank packages by what their tests spawn, so the next fold targets packages whose cost sits in repeated setups.

## Method

- Source: `lym gate report`'s `package_costs`, each package's cost baseline in tier2.
  Tier2 runs the tests of tiers 0 through 2 together, so its baseline is a package's whole cost in the gates that run on every change.
  A baseline holds the least each count reached in any measured run, so it is a floor, not an average.
- Processes and git calls: the baseline's `processes` and `git_calls` counts.
  Processes include every git process, so a package whose two counts match spawns only git.
- Git setup sites: call sites in the package's `_test.go` files that build a hub, a pair or a repository:
  the `hubforge` constructors, `AddPair` and `AddPairWith`, `fabrickit.Repo` and a git `init`.
  This is a static count of places, not of runs: a site in a loop or a helper builds more than once.
  `internal/hubforge` calls its own constructors unqualified, so its sites read 0.
- Top-level tests: `func Test` declarations bar `TestMain`.
- CPU seconds: the baseline's least CPU time per host; `—` marks a host with no measurement.
- Left out: every package another change in flight is rewriting the tests of, as the list below names,
  and four baselines of packages that no longer exist under that path
  (`internal/farmserve`, `internal/farmlisten`, `internal/farmwire`, `internal/testkit/farmkit`).
  A package with an open baseline raise holds no baseline and is not ranked; every such package is in the left-out list but `internal/gatecore`, `internal/landingcore` and `internal/webstercore`, new core packages of those same changes.
- No test ran for this report.

Left out because tests are being rewritten:
`cmd/lym`, `lymnet/farmserve`,
`internal/battencli`, `internal/battenshed`, `internal/beamcli`, `internal/boardcli`, `internal/boardengine`, `internal/burlerengine`,
`internal/creelcli`, `internal/creelengine`, `internal/dobbyengine`, `internal/driftengine`,
`internal/fabriccli`, `internal/fabriccore`, `internal/fabricengine`, `internal/gatecli`, `internal/gitrepo`,
`internal/landingshed`, `internal/loomcli`, `internal/loomengine`, `internal/loomrecipe`, `internal/loomshed`,
`internal/orchcli`, `internal/orchengine`, `internal/pairteardown`, `internal/planglyph`, `internal/planparser`,
`internal/reedcli`, `internal/reedengine`, `internal/reportengine`,
`internal/shedadapters`, `internal/sheddriver`, `internal/shedengine`, `internal/shedrecipe`, `internal/shedverbs`,
`internal/shuttleengine` and its subpackages, `internal/slackengine`, `internal/webstercli`, `internal/websterengine`.

## Ranking

Heaviest first by processes; every package with at least 100 processes or 3 CPU seconds on neve.
The 185 packages below that line start 988 processes between them.
Across the 230 ranked packages, tests start 16148 processes, 14746 of them git.

| Rank | Package | Processes | Git calls | Git setup sites | Top-level tests | CPU s neve | CPU s septim |
|---|---|---|---|---|---|---|---|
| 1 | `internal/hubforge` | 1942 | 1942 | 0 | 13 | 16.2 | 11.7 |
| 2 | `internal/ideengine` | 1073 | 1073 | 35 | 11 | 5.9 | 4.3 |
| 3 | `internal/hubreconcile` | 880 | 880 | 3 | 30 | 9.6 | 7.9 |
| 4 | `internal/machinecli` | 870 | 870 | 6 | 15 | 6.3 | 4.5 |
| 5 | `internal/cleanupcli` | 640 | 638 | 4 | 6 | 3.0 | 2.6 |
| 6 | `internal/shellguard` | 603 | 0 | 0 | 7 | 5.0 | 3.1 |
| 7 | `internal/testkit/tmuxrec` | 591 | 0 | 0 | 9 | 2.7 | 1.5 |
| 8 | `internal/adoptcli` | 587 | 587 | 14 | 24 | 3.9 | 2.6 |
| 9 | `internal/hubgeom` | 541 | 540 | 31 | 34 | 4.4 | 2.9 |
| 10 | `internal/viewcli` | 493 | 482 | 9 | 12 | 11.1 | 7.1 |
| 11 | `internal/tendercli` | 454 | 454 | 4 | 15 | 3.1 | 3.3 |
| 12 | `internal/heddleengine` | 428 | 428 | 5 | 25 | 3.6 | 2.8 |
| 13 | `internal/hardencli` | 426 | 425 | 4 | 2 | 3.5 | 2.0 |
| 14 | `internal/runpusher` | 410 | 406 | 2 | 24 | 2.0 | 1.5 |
| 15 | `internal/shedcli` | 329 | 329 | 10 | 18 | 3.1 | 2.7 |
| 16 | `internal/preflight` | 320 | 320 | 3 | 7 | 1.5 | 1.6 |
| 17 | `tools/forkaudit` | 317 | 268 | 1 | 4 | 5.9 | 3.7 |
| 18 | `internal/tenting` | 313 | 306 | 11 | 29 | 4.4 | — |
| 19 | `internal/driftcli` | 308 | 290 | 5 | 8 | 3.5 | 2.9 |
| 20 | `internal/verifytree` | 291 | 291 | 2 | 8 | 0.7 | 0.6 |
| 21 | `internal/heddlecli` | 283 | 283 | 19 | 1 | 2.7 | 1.9 |
| 22 | `internal/preflightshed` | 225 | 225 | 4 | 10 | 1.8 | 1.4 |
| 23 | `internal/configcli` | 202 | 202 | 3 | 16 | 5.2 | 5.2 |
| 24 | `internal/slackcli` | 193 | 193 | 4 | 12 | 1.5 | 1.1 |
| 25 | `internal/gitexec` | 192 | 192 | 18 | 25 | 0.5 | 0.4 |
| 26 | `internal/fronttask` | 189 | 189 | 2 | 6 | 1.2 | 1.0 |
| 27 | `internal/retrocli` | 182 | 182 | 2 | 3 | 1.3 | 1.0 |
| 28 | `internal/orchroute` | 180 | 180 | 11 | 3 | 1.0 | 0.8 |
| 29 | `internal/reportcli` | 177 | 177 | 3 | 8 | 0.9 | 0.8 |
| 30 | `internal/shuttlecli` | 163 | 163 | 10 | 44 | 1.4 | 1.3 |
| 31 | `internal/hibernatecli` | 161 | 161 | 2 | 4 | 1.2 | 0.9 |
| 32 | `internal/weavercli` | 142 | 142 | 2 | 2 | 0.9 | 0.6 |
| 33 | `internal/reviewtask` | 135 | 135 | 2 | 4 | 0.6 | 0.6 |
| 34 | `internal/relayengine` | 129 | 126 | 2 | 12 | 1.5 | 1.4 |
| 35 | `internal/unusedimports` | 127 | 123 | 1 | 2 | 14.3 | 11.1 |
| 36 | `internal/claudecli` | 114 | 114 | 3 | 4 | 0.6 | 0.7 |
| 37 | `internal/arbiterstop` | 103 | 103 | 1 | 7 | 0.7 | 0.5 |
| 38 | `internal/dotnetimpact` | 101 | 101 | 1 | 9 | 0.2 | 0.2 |
| 39 | `internal/sourceformat` | 101 | 101 | 1 | 6 | 0.3 | 0.3 |
| 40 | `internal/shuttleparity` | 85 | 85 | 1 | 7 | 3.8 | 4.3 |
| 41 | `internal/gitkit` | 77 | 73 | 5 | 13 | 3.0 | 2.2 |
| 42 | `internal/gaterun` | 37 | 37 | 1 | 14 | 5.0 | 3.4 |
| 43 | `internal/proc` | 26 | 0 | 0 | 52 | 5.5 | — |
| 44 | `internal/lymcwd` | 17 | 17 | 0 | 28 | 7.1 | 6.3 |
| 45 | `tools/machinecost` | 3 | 3 | 0 | 12 | 19.5 | 12.7 |

Three packages spend CPU without spawning much, so a fold sheds little there:
`tools/machinecost`, `internal/unusedimports` and `internal/lymcwd` spend it in process.
`internal/shellguard` and `internal/testkit/tmuxrec` spawn no git; their processes are shells and tmux servers, which a hub fold does not reach.

## Pilot: `internal/ideengine`

`internal/ideengine` is the pilot.
Its tests start 1073 processes, all git, from 35 setup sites across 11 top-level tests,
and its test code is about four times its production code (2275 lines against 572).
Most of the cost is hubs and pairs built per subtest, which a few broad flows over shared hubs replace.

Tests to fold:

- `TestFabricVerbsRegenerateHubWorkspace`: six subtests, each on its own hub copy with its own pairs.
- `TestRegenerateHubWorkspace_WritesTheBuiltFiles`: a warm-up copy and three subtests, each on its own hub copy.
- `TestCloneReset_CountsTheEditorFilesAsLyms`: its own one-repository hub.
- `TestSpawnScenario`: one hub already, but each of its eight pair steps adds a pair of its own.
- `TestSpawnAnchoredScenario`: builds its hub from scratch with `hubforge.NewHub` rather than copying a template.
- `TestMenuScenario`: builds its own git repository and worktrees with raw git.

The tier0 tests (`TestLookFor*`, `TestBuildWorkspaceFile*`) start nothing and stay.

The two packages ranked beside it were weighed and not taken:

- `internal/hubforge` ranks first, but its tests check the hub builder itself: concurrent builds, templates and teardown.
  They are 13 tests that each build what they check, and every other package's fixtures rest on them.
- `internal/hubreconcile` starts 880 processes from about 14 hub copies over 15 integration tests;
  it is the next candidate, behind `internal/ideengine`'s higher count from fewer tests.

## Regenerate

```
lym gate report
```

Read `package_costs`; take each package's tier2 `baseline.counts` and `baseline.cpu_seconds`.
