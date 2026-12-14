# Setting up a Rust hub

This guide sets a hub up so its gate builds a Cargo workspace's unit and integration tests
and runs them with cargo-nextest, on this machine or on a gate farm.
lym's side of a Rust hub is the language table's `rust` row in `internal/langtable/languages.yaml`.
The hub's side is its `gate.yaml` and `lenses.yaml`.
The operator sets them from the prime, and lym writes them only when asked, through the preset below.
lym supports one setup: a Cargo workspace or package with a `Cargo.lock` at the worktree root, tested by cargo-nextest.
The machine needs `cargo` and `cargo-nextest` on PATH, and `rustfmt` for the format step.

## The preset

`lym config preset rust`, run from the hub's prime, writes this guide's setup into the hub's config:
`gate.scoper`, the build step, the `tier0` tier, `gate.gates.webster` at scope `diff`, `gate.inert_paths`,
`gate.refuse_raw` and `lenses.lens_set`.
The other gate keys keep the template's tiers and scopes.
Those are the ones [below](#inert-paths-and-gate-keys) recommends.
Each key the preset names replaces the value the hub file held, and each module's write is committed as a `--set` is.

## The rust scoper

`gate.scoper: rust` names the `whole` scope kind, which narrows nothing.
A computed, `--base` or `--card` scope runs every tier whole, bar a diff of inert paths alone, which runs nothing.
The scope `own` runs as scope `diff`.

## The build step

Each worktree keeps cargo's own `target` directory, and every tier reaches it through `gate.tiers.<tier>.shared_build` set to true.
The build step compiles the workspace's test binaries from the lock:

```yaml
build:
  about: build the workspace's test binaries from Cargo.lock
  command: cargo test --workspace --locked --no-run
  timeout_min: 20
```

`--locked` refuses a build that would change `Cargo.lock`, so a dependency change lands with its lock.
Keep the build output out of git:

```
target/
```

The rust row's `tool_paths` name `target` too, so a change inside it is no change of the scope.

## Tiers

A tier runs cargo-nextest, with `gate.tiers.<tier>.counter` nextest and `gate.tiers.<tier>.results` junit:

```yaml
tiers:
  tier0:
    about: the workspace's tests under cargo-nextest
    command: cargo nextest run --workspace --locked {args}
    counter: nextest
    results: junit
    shared_build: true
    timeout_min: 20
```

cargo-nextest takes no option for its JUnit file's path, only a profile's `junit.path` in a config file.
So before each run the gate writes a tool config file beside its JUnit file,
declaring the profile `lym-gate` with that file as its `junit.path`,
and puts `--tool-config-file=lym:<config> --profile=lym-gate` at the front of the `{args}` words.
The profile inherits the settings of the repository's default profile in `.config/nextest.toml`, such as retries and timeouts;
the settings of another profile, such as `ci`, do not reach the gate's runs.
A call whose words after `--` hold `--profile`, `-P` or `--tool-config-file` is refused, since the gate owns them,
and a tier command that names a profile of its own makes cargo-nextest refuse the second one.
The gate reads the run's counts and failed tests from the JUnit file.
cargo-nextest's exit code 4, no test selected, reads as a pass with zero tests when the file holds none.
A tier chooses its tests with a filterset in its command, such as `-E 'not test(slow)'`.

Bound: cargo-nextest writes no skipped test into its JUnit file by default,
so an `#[ignore]` test counts nowhere.

Bound: cargo-nextest runs no doctests, and the build step's `cargo test --no-run` compiles none,
so no tier the preset writes runs a crate's doctests.
A hub that relies on them runs `cargo test --doc` by hand or in CI.

## Red-first

The rust row names the red-first kind `none`, so `lym gate red-first` leaves a Rust run's tests unjudged.

## Formatting

The row's formatter kind is `rustfmt`.
Before a run's verify gate, lym runs `rustfmt` from PATH over the `.rs` files the task branch changed and commits the rewrite.
Run on files alone, rustfmt parses them as the 2015 edition,
so lym passes `--edition` per crate and runs `rustfmt` once per edition.
A file's edition is the one the nearest `Cargo.toml` above it names in its `[package]` table;
a package that sets `edition.workspace = true` takes the one in the root manifest's `[workspace.package]` table.
A manifest that names none leaves the edition to rustfmt and the repository's `rustfmt.toml`.
rustfmt also formats the files a changed file declares as modules, and the step puts those back.
A machine with no `rustfmt` on PATH formats no Rust file, and the step names the skip.

## Inert paths and gate keys

`gate.inert_paths` lists glob patterns of files no test reads, as on any hub:

```yaml
inert_paths: ["*.md", "docs/*"]
```

The recommended keys keep the whole suite to the landing gates where a key's scope allows it:

```yaml
gates:
  card: {tiers: [0], scope: card}
  batch: {tiers: [0], scope: card}
  webster: {tiers: [0], scope: diff}
  webster-fix: {tiers: [0], scope: diff}
  darn-write: {tiers: [0], scope: own}
  code-burler-fix: {tiers: [0], scope: own}
  pr-review: {tiers: [0], scope: diff}
  parent-align: {tiers: [0], scope: all}
  finalize: {tiers: [0], scope: all}
  adopt: {tiers: [0], scope: all}
```

Under the whole scope every key but a diff of inert paths runs the whole tier.

## Refusing raw test runs

```yaml
refuse_raw: ["cargo test", "cargo nextest"]
```

With `gate.refuse_raw` listing them, the shell guard refuses an agent's raw cargo test run.
It steers the agent to `lym gate test`.

## Skills, lenses and rename tools

The scribe plugin ships no Rust skills, so the preset sets no `language.skills`, and the code roles load their own skills alone.

`lenses.lens_set: rust` picks the Rust language layer of the review lenses.
It replaces the base entries named `error-handling`, `test-gaps`, `performance`, `api-design` and `concurrency`
with Rust's.

No rename tool ships for Rust.
`language.rename_tools` stays empty, which means no tool, so a plan with a symbol Rename pair is refused.

## Plans

The rust row names no glyph alphabet, since quarry parses no Rust, so a plan of the row runs no glyph check.
It names no test-file patterns either, since a Rust unit test sits in the source file it tests,
so the landing's fixer cap reads every path of a Rust plan as a test file.

## The farm

A Rust hub's tier runs go to a paired gate farm as [gate-farm.md](gate-farm.md) describes.
The rust row's farm block names the `rustup` toolchain kind and the `cargo-lock` dependency kind.

The farm's toolchain is the rustup toolchain directory `rustc --print sysroot` names in the hub's anchor worktree,
so a `rust-toolchain.toml` there picks it.
It travels without its documentation and standard library source,
and with the `cargo-nextest` on the `PATH` of the hub's gate calls in its `bin`.
Its version is rustc's release with cargo-nextest's appended, such as `1.83.0+nextest0.9.85`,
so a new rustc or a new cargo-nextest provisions the farm again.
A rustc under `/usr` or `/usr/local`, or a sysroot not laid out as rustup's, keeps the tier on this machine,
and the line names rustup and `cargo install --locked cargo-nextest` as the way forward.
The farm machine's setup script installs `gcc` and `libc6-dev`, since rustc links a test binary with the system's C compiler.

A run sends the crates.io crates of the worktree's `Cargo.lock`.
This machine's gate call fetches each crate the farm lacks from crates.io, checks it against the lock's checksum,
and unpacks it in `.lym/farm/fetched/cargo-lock`.
On the farm each run's cargo home replaces crates.io with a directory source of those crates, and `CARGO_NET_OFFLINE` is true,
so the build step and the tiers read no registry there.
A tier stays on this machine, naming why, for a worktree with no readable `Cargo.lock`,
for a lock package from git or another registry than crates.io, and for a crates.io package with no checksum.
Bound: a worktree's own `.cargo/config.toml` outranks the farm's cargo home, so one that replaces crates.io itself wins there.

A `nextest` tier's JUnit file path lives in the tool config file the gate writes.
On the farm the run's request carries that file, and the farm writes it beside the run's JUnit file.
A `nextest` tier with more than one invocation stays on this machine.
