# Running the tests

How to run Loomyard's Go test suite, what the tiers mean, and how to measure the tests.

## The tiers

A test earns a tier above `tier0` for touching a real substrate, never merely for being slow.
A substrate is one a hermetic, in-process test cannot fake:
`git` subprocesses, junctions and symlinks, subprocesses and cross-compilation, `tmux` sessions, LLM and desktop sessions, and network services.
`tier5` is the one exception: release tests, which need what `tier1` needs, run there because they matter at release.

A test names its tier in its opening `tiergate.Require(t, N)` call, and one test binary per package holds every tier.
`LYM_TEST_TIER` chooses at run time which tier's tests run, and an unset variable runs `tier0`.
The hub declares its tiers in `gate.yaml`, and `lym gate test --tier <n>` runs one over a scope lym computes, or over everything with `--all`.

- **`tier0`, the default offline loop**: pure unit and static guard tests, which spawn nothing.
  A git call that is expected to fail counts too: a test that makes one is `tier1`.
  `cmd/lym/tierpurity_test.go` enforces this.
- **`tier1`, integration**: real `git`, junctions and symlinks, a built `lym` and other subprocesses.
- **`tier2`, `tmux`**: real tmux servers and panes.
  It needs `tmux` on `$PATH` and spends no tokens.
- **`tier3`, LLM and desktop**: a real `claude` session or desktop session.
  It needs a logged-in `claude` or the desktop session the test names, and costs tokens, time and RAM.
  No gate runs it.
- **`tier4`, the network**: a real GitHub repository.
  It spends no tokens.
  Finalize runs it over the packages a landing's change reaches.
  Its tests read GitHub through `internal/testkit/githublive`, with the machine's GitHub login where it finds one that GitHub accepts.
  A used-up quota makes a test wait for the reset, or fail with a notice that the gate reports as no verdict.
  A server error or no answer from GitHub makes a test fail with such a notice too.
- **`tier5`, the release**: `internal/farmlive`'s tests, which install, update and probe a built `lym` and serve it to a peer.
  The production deploy that signs a release runs it before it installs anything,
  and installs and signs nothing when it fails.
  A task's gate runs it only when the change touches a path the tier's `watch_paths` names, or under `--no-carry`.
  Finalize never runs it.
- **`tier6`, tents**: the installed `tenter` over the camps of hubs the test builds.
  It needs Linux with `tenter` installed, and it cannot run in a tent itself.
  Finalize runs it over what a landing's change reaches, and it is otherwise run by hand.

The tiers do not nest: `LYM_TEST_TIER=1` runs neither `tier0`'s tests nor a higher tier's, and a run that wants several names a range, such as `1-2`.
The rules behind the tiers are in the PATTERN entry `PATTERN-test-speed`, which `lym heddle get pattern-test-speed` prints.

## Commands

```sh
lym gate test --tier 0 --all
lym gate test --tier 1 --all
lym gate test --tier 2 --all

# tier3: run one test by hand, never in a gate.
lym gate test --tier 3 ./internal/<package> -- -run <TestName>

# tier4: one package by hand.
lym gate test --tier 4 ./internal/reviewtask

# tier5: the release tests.
lym gate test --tier 5

# tier6: the tent tests.
lym gate test --tier 6 ./internal/tentengine ./internal/hubmove ./internal/gatecli

# One package of a tier, verbose, with per-test seconds.
lym gate test --tier 0 ./internal/fabricengine -- -v

# One fuzz test of one package, past its stored inputs, by hand.
lym gate test --tier 0 ./internal/dotnetimpact -- -run '^$' -fuzz '^FuzzParseSource' -fuzztime 5m -parallel 6
```

A `Fuzz` test runs its stored inputs in every run of its tier, and makes new ones only under `-fuzz`.
An input that fails is written under the package's `testdata/fuzz/`.
Fix the fault, and move the input to the test's `f.Add` calls.

A tier reuses cached test results only when it sets `gate.tiers.<tier>.test_cache: true`; otherwise the gate passes `-count=1`.

## Slowest tests — `lym gate report`

`lym gate report` lists each tier's slowest top-level tests, from the newest whole-tree run that measured each package.

## Measuring packages — `cmd/testtiming`

`cmd/testtiming` has two modes, `-redundancy` and `-resources`, and refuses a call that names neither.
`-tags` names the tiers to run, which must form one range, such as `tier0,tier1`.
`-pkg` takes comma-separated package patterns.

`go run ./cmd/testtiming -redundancy` reports the tests whose coverage other tests of their package repeat.
It writes `docs/benchmarks/test-redundancy.md`, or the file `-out` names.
How to act on a candidate is in the test economy section of `PATTERN-test-speed`.

### Making the redundancy report in parts

One run over the whole module runs `tier0`, `tier1` and `tier2`, the tmux tier included, and then every test alone.
To split that work, start a new report from one group of packages with `-new`, and add the other groups in later calls:

```sh
go run ./cmd/testtiming -redundancy -new -pkg ./internal/lock,./internal/fsx
go run ./cmd/testtiming -redundancy -pkg ./cmd/...,./contracts/...
```

- `-new` replaces the report at `-out`, so its old figures go.
- Give every call the same `-out` and `-tags`; a call whose tags differ from the report's header is refused.
- Until every package is measured, the report's header lists the ones with test files and no figures.
- A call that is stopped loses its own group alone.

`go run ./cmd/testtiming -resources` measures what each package costs: wall time, CPU, peak memory, processes and git processes.
It runs `tier0` unless `-tags` names another tier; `-tags tier3` spends tokens.
The process count is system-wide, so run it with nothing else using the machine.

## `LYM_TRACE=1`

Under `go test`, lym writes no durable trace log unless `LYM_TRACE=1` is set.

## Reducing wall-clock

- Scope to the package you are editing: `lym gate test --tier 0 ./internal/fabricengine` beats the whole repo.
- Stay in `tier0`, and run a higher tier only for a change to the substrate it covers.
