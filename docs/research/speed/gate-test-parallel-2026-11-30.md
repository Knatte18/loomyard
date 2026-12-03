# `-parallel=12` in tier1 and tier2, 2026-11-30

```yaml
date: 2026-11-30
commit: d193c1ae0
by: gate-test-parallel-12, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  both tiers took `-parallel=12` in the hub's gate config (`4c3419960`, `gate-test-parallel-12`);
  measuring total CPU per run and tier2's wall again is still open.
```

Checks of `-parallel=12` before it goes into the tier1 and tier2 commands, following item 1 of `docs/research/gate-cpu-study.md`.
That study measured `-parallel=12` on one tier1 package set and asked for three checks first:
flaky tests under more parallelism, tier2 on its own, and the effect on runs beside it.

## Answer in brief

- **No failure.** Seven runs passed with no failed test: three tier1 runs and two tier2 runs with the flag, and two tier2 runs without it.
- **tier1:** the three runs with the flag took 64, 82 and 83 s, against the study's 121 and 112 s without it and 74 and 98 s with it.
  `internal/fabricengine`, tier1's wall, took 60 to 78 s, against the study's 105 and 115 s without the flag.
  The runs without the flag are the study's own, from an earlier tree and set-up that `## Reading` names.
- **tier2:** no change in wall shown.
  With the flag the runs took 88 and 84 s, without it 80 and 89 s.
  `internal/loomcli` is tier2's wall at 74 to 84 s either way.
  `internal/reedengine` and `internal/reedcli`, the next slowest, ran faster with the flag:
  19 and 29 s against 35 s for `reedengine`, and 41 and 49 s against 53 and 54 s for `reedcli`.
- **Change:** both tiers take the flag, since no run with it failed.
- **Runs beside it:** no run beside a measured run failed from it.
  The total CPU a run takes was not measured, so the cost the flag puts on runs beside it is unknown.

## Method

Every run went through `lym gate test --wait` on a clean tree at `d193c1ae0`, one at a time.
The hub had 2 slots, `-p=4` and `GOMAXPROCS=4`.
`-parallel` defaults to `GOMAXPROCS`, so the runs without the flag ran at most 4 tests of a package at once.

| Run | Command |
|---|---|
| tier1 with | `lym gate test --wait --no-carry --tier 1 ./internal/fabricengine ./internal/loomcli ./internal/reedcli ./internal/webstercli ./internal/pairteardown -- -parallel=12` |
| tier2 with | `lym gate test --wait --no-carry --tier 2 <13 packages> -- -parallel=12` |
| tier2 without | the same tier2 command with no args after `--` |

The tier1 set is the study's.
The first tier1 run had no `--no-carry` and ran in full;
a repeat without `--no-carry` ran nothing, since the gate carried the green result over the unchanged tree, and is left out of the tables.
The 13 tier2 packages named are those whose test files hold the text `tiergate.Require(t, 2)`.
The tier's command ran 10 of them, which are every package with tier2 tests.
The other three, `cmd/lym`, `internal/impactset` and `internal/testcover`, hold that text only in string fixtures,
such as `cmd/lym/tierpurity_test.go:177`, `internal/impactset/tiertests_test.go:20`
and `internal/testcover/spawnscan_test.go:114`.

## tier1 results

Times in seconds; package times are `go test`'s own.

| Run | Slot wait | Wall | `fabricengine` | `loomcli` | `webstercli` | `pairteardown` | `reedcli` |
|---|---|---|---|---|---|---|---|
| 1 | 0 | 64.4 | 60.4 | 20.6 | 5.7 | 3.2 | 1.9 |
| 2 | 0 | 82.1 | 77.9 | 21.7 | 5.7 | 5.4 | 2.8 |
| 3 | 0 | 83.3 | 75.4 | 38.0 | 10.0 | 7.1 | 3.3 |

Each run discovered 2 657 tests: 2 088 passed, 569 skipped, none failed.

## tier2 results

| Run | Flag | Slot wait | Wall | `loomcli` | `reedcli` | `reedengine` | `pairteardown` | `creelcli` |
|---|---|---|---|---|---|---|---|---|
| 4 | `-parallel=12` | 52.2 | 88.3 | 82.8 | 49.3 | 29.4 | 7.6 | 3.0 |
| 5 | none | 0 | 80.2 | 73.8 | 54.2 | 35.3 | 9.1 | 2.9 |
| 6 | `-parallel=12` | 4.0 | 84.3 | 80.3 | 41.2 | 19.3 | 5.8 | 2.1 |
| 7 | none | 0 | 88.8 | 83.7 | 52.7 | 35.2 | 7.8 | 2.9 |

The other five packages took under 2 s each in every run.
Each run discovered 1 678 tests: 312 passed, 1 366 skipped, none failed.

## Load beside each run

Seconds of overlap with each other gate run on the hub, read from the gate's run records.

| Run | Other runs beside it |
|---|---|
| 1 | none |
| 2 | tier0 35 s, tier0 3 s |
| 3 | tier0 47 s, tier1 36 s |
| 4 | tier1 76 s, tier0 12 s |
| 5 | tier1 47 s, tier2 34 s |
| 6 | tier2 30 s, tier0 23 s, tier0 4 s, tier0 3 s |
| 7 | tier1 89 s |

Only run 1 had the hub to itself: tier1 with the flag at 64 s.
Runs 2 and 3 took about 18 s more than run 1,
with another run beside them for about half (run 2) and all (run 3) of their time.

One run beside a measured run failed: a tier0 run beside run 4.
Its `cmd/lym` test `TestCLIForm_EveryCommand` reported a help text over its length cap
(`lym gate test: Long is 2114 bytes; the cap is 2000`).
The flag reached only the measured run's own `go test`, and a length check does not depend on load.

## Reading

- **tier1** gains from the flag: all three runs beat both of the study's runs without it, and run 1 beat both of its runs with it.
  `fabricengine`'s parallel tests are what gain.
  The gain is not measured on one tree, since no tier1 run here went without the flag.
  The study's two runs without it differ from the runs here:
  - they ran at an earlier tree, with 2 081 tests passed and 565 skipped against 2 088 and 569 here;
  - they passed `-debug-actiongraph=<file>`;
  - other runs were beside them: its call 1 beside a tier1 run for 120 s,
    and its call 3 beside a tier1 run for 56 s and a tier0 run for 52 s.
- **tier2** wall does not move, since `loomcli`'s smoke tests set it and gain nothing:
  they wait on tmux panes rather than run side by side.
  The flag takes 6 to 16 s off `reedengine` and up to 13 s off `reedcli`, but none of that reaches the wall.
- **Flakes:** none across 5 runs with the flag, covering 6 264 passed test results in tier1 and 624 in tier2.
  Five runs do not rule out a rare flake.

## Open risks

- **Total CPU per run** was not measured.
  More tests at once in one package raise a run's peak CPU, which a run in the other slot shares.
  Both slots running tier1's `fabricengine` at once is the case to watch.
- **Rare flakes** below one in five runs would not show here.
  Failures the landing gate later passes on a rerun name such a test.

## Change

`-parallel=12` goes into `GOFLAGS` of the tier1 and tier2 entries in the hub's gate config,
beside the flags each already carries:

- tier1: `-trimpath -p={parallel} -timeout=20m -parallel=12`
- tier2: `-trimpath -p={parallel} -parallel=12`

No run with the flag failed a test in either tier.
tier2 takes the CPU and flake risk above with no measured gain in its wall.
Its wall is worth measuring again once the `loomcli` smoke tests no longer set it.
