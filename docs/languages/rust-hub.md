# Setting up a Rust hub

This guide sets a hub up so its gate builds a Cargo workspace's unit and integration tests
and runs them with cargo-nextest, on this machine or on a gate farm.
lym's side of a Rust hub is the language table's `rust` row in `internal/langtable/languages.yaml`.
The hub's side is its `gate.yaml`, `language.yaml` and `lenses.yaml`.
The operator sets them from the prime, and lym writes them only when asked, through the preset below.
lym supports one setup: a Cargo workspace or package tested by cargo-nextest,
with a `Cargo.lock` at the worktree root or in the folder the tier and its build name as `dir`.
The machine needs `cargo` and `cargo-nextest` on PATH, and `rustfmt` for the format step.

## The preset

`lym config preset rust`, run from the hub's prime, writes this guide's setup into the hub's config:
`gate.languages` with the build step, the `tier0` tier, `gate.gates.weave` at scope `diff`, `gate.inert_paths`,
`gate.refuse_raw`, `lenses.lens_set` and `language.skills`.
The other gate keys keep the template's tiers and scopes,
which are the ones [below](#inert-paths-and-gate-keys) recommends.
Each key the preset names replaces the value the hub file held, and each module's write is committed as a `--set` is.
In a hub that has another language it adds a tier instead,
as [the languages page](README.md#setting-up-a-hub-of-several-languages) says.

## The rust scoper

The `rust` row names the `rust-crates` scope kind,
which narrows a computed, `--base` or `--card` scope of a tier of the row to the workspace crates a change reaches.
A tier is of that row when `gate.languages` lists `rust` alone or the tier's `scoper` names it.
The gate reads the workspace from `cargo metadata --no-deps`, run in the tier's directory, `gate.tiers.<tier>.dir`.
It runs a tier over the members that own a changed file and every member that depends on one of them,
through a path dependency of any kind, dev and build dependencies included.
A dependency that names a member without a path, as one redirected by `[patch]` does, counts too.
A member owns the files under its manifest's directory, and of several members the deepest one owns a file.
A package at the workspace root owns only the directories of its targets' source files,
and a target file beside its manifest, such as `build.rs`.
A target's source file selects its member wherever it lies, along with the member whose directory holds it.
The tier's `{targets}` takes one `--package=<name>@<version>` word per crate,
and a whole run takes `gate.tiers.<tier>.all_targets`, `--workspace`.
A `--card` scope starts from the files the cards name by path or by a glyph, whose unit is the file's path.

A change runs every tier whole, naming the reason, in these cases:
it touches `Cargo.toml`, `Cargo.lock` or `rust-toolchain.toml` at the workspace root;
it touches a file no member owns, such as one under `.cargo`;
a card target names no file;
the base commit is missing or no ancestor of `HEAD`;
or a git read or `cargo metadata` fails.
A diff of only inert paths and files under the root's `target` directory runs nothing.
In a hub of several languages, a changed source file of another one that no member owns is skipped, as [the languages page](README.md#what-a-change-runs-in-each-language) says.
So is a file in [another tier's folder](README.md#a-file-in-another-tiers-folder) that nothing in the tier's own names.
A key of scope `all` narrows a tier of the row that sets `gate.tiers.<tier>.diff_only` the same way,
bar that it skips neither of these.
For a change `gate.risk` ranks low, `gate.gates.finalize` narrows every tier of the row that way.
The scope `own` runs as scope `diff`.
A tier whose command holds no `{targets}` runs whole under every scope.

Bound: the scope selects crates, not tests,
and misses a crate that reads another crate's files by path outside its dependencies.
A module file beside a target source kept outside its member's directory goes to the member whose directory holds it.
The keys of scope `all` catch both.
A member that shares both name and version with another package of the resolved graph makes cargo refuse the selection.

A hub set up before the scoper narrowed keeps a tier command with `--workspace` and no `{targets}`, which runs whole;
the reconcile that brings the change names each such tier and the way to narrow it.

## The build step

Each worktree keeps cargo's own `target` directory,
and every tier reaches it through `gate.tiers.<tier>.shared_build` set to true.
The build step compiles the workspace's test binaries from the lock:

```yaml
languages:
  rust:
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

The rust row's `tool_paths` name `target` too, so a change inside that directory at the root is no change of the scope.

## Tiers

A tier runs cargo-nextest, with `gate.tiers.<tier>.counter` nextest and `gate.tiers.<tier>.results` junit:

```yaml
tiers:
  tier0:
    about: the tests of the crates a change reaches under cargo-nextest
    command: cargo nextest run --locked {targets} {args}
    all_targets: "--workspace"
    counter: nextest
    results: junit
    shared_build: true
    timeout_min: 20
```

cargo-nextest takes no option for its JUnit file's path, only a profile's `junit.path` in a config file.
So before each run the gate writes a tool config file beside its JUnit file,
declaring the profile `lym-gate` with that file as its `junit.path`,
and puts `--tool-config-file=lym:<config> --profile=lym-gate` at the front of the `{args}` words.
The profile inherits the settings of the repository's default profile in `.config/nextest.toml`,
such as retries and timeouts;
the settings of another profile, such as `ci`, do not reach the gate's runs.
The gate owns `--profile`, `-P` and `--tool-config-file`,
so it refuses a call whose words after `--` hold one of them,
and a tier command that names a profile of its own makes cargo-nextest refuse the second one.
The gate reads the run's counts and failed tests from the JUnit file.
cargo-nextest's exit code 4, no test selected, reads as a pass
when the file holds no test but skipped ones and records no failure.
The tier fails when its command exits 0 over a file that records a failure; a test that passes on a retry records none.
A tier chooses its tests with a filterset in its command, such as `-E 'not test(slow)'`.
The gate refuses a call whose own filterset would join such a tier's,
since cargo-nextest runs the union of the two,
so keep the filterset out of the command of a tier whose tests a call selects by name.

Bound: cargo-nextest writes no skipped test into its JUnit file by default,
so an `#[ignore]` test counts nowhere.

Bound: cargo-nextest runs no doctests, and the build step's `cargo test --no-run` compiles none,
so no tier the preset writes runs a crate's doctests.
A hub that relies on them runs `cargo test --doc` by hand or in CI.

## Red-first

The rust row names the red-first kind `none`, so `lym gate red-first` leaves a Rust run's tests unjudged.

## Formatting

The row's formatter kind is `rustfmt`.
Once the gates of a run's row that writes code have passed,
lym rewrites those `.rs` files the task branch changed that `cargo fmt` would rewrite, and commits the rewrite.
It reads the crates and their editions from `cargo metadata`, run at the nearest `Cargo.toml` above each changed file,
so a workspace may lie in any folder.
It then asks `rustfmt --check -l` which files it would change from each crate's root file, such as `src/lib.rs`.
A file takes the edition of its crate and the `rustfmt.toml` that rustfmt finds from the crate's root file.
These files are left alone, as `cargo fmt` leaves them:

- a module skipped by `#[rustfmt::skip]`, also where the attribute stands on its declaration
- a file that is no crate's root file and that no crate declares as a module,
  such as a fragment only an `include!` reads or a file in no crate at all
- a file in rustfmt's `ignore` list, which only a nightly applies

The unchanged modules of a crate are left alone too.
A crate that does not parse is left as it is, also its files that do parse.
The step then names the crate's root file, when a changed file is that file or lies in the crate's package directory.
A machine with no `rustfmt` or no `cargo` on PATH formats no Rust file, and the step names the skip.

## Inert paths and gate keys

`gate.inert_paths` lists glob patterns of files no test reads, as on any hub:

```yaml
inert_paths: ["*.md", "docs/*"]
```

The recommended keys run the whole suite only at the landing gates, where a key's scope allows it:

```yaml
gates:
  card: {tiers: [0], scope: card}
  batch: {tiers: [0], scope: card}
  weave: {tiers: [0], scope: diff}
  darn-write: {tiers: [0], scope: own}
  code-burler-fix: {tiers: [0], scope: own}
  pr-review: {tiers: [0], scope: diff}
  finalize: {tiers: [0], scope: all}
  adopt: {tiers: [0], scope: all}
```

The keys of scope `card`, `diff` and `own` run the crates a change reaches, and those of scope `all` the whole tier.

## Refusing raw test runs

```yaml
refuse_raw: ["cargo test", "cargo nextest"]
```

With `gate.refuse_raw` listing them, the shell guard refuses an agent's raw cargo test run
and steers the agent to `lym gate test`.

## Skills, lenses and rename tools

A Rust hub's code-writing and reviewing roles load the Rust skills through `language.skills`,
after the skills their own roles name:

```yaml
skills: [scribe:rust-code, scribe:rust-testing]
```

The scribe plugin ships them: one for Rust code and its doc comments, and one for Rust tests.

`lenses.lens_set: rust` picks the Rust language layer of the review lenses.
It replaces the base entries named `error-handling`, `test-gaps`, `performance`, `api-design` and `concurrency`
with Rust's.
A hub of several languages lists their sets, as in `lens_set: [go, rust]`.

No rename tool ships for Rust.
`language.rename_tools` stays empty, which means no tool, so a plan with a symbol Rename pair is refused.

## Plans

The rust row names quarry's `rust` glyph alphabet, so a plan of the row runs the glyph checks every alphabet shares.
A Rust glyph's unit is a file's repository-relative path, and `src/ring.rs#` is the file itself.
Its member is an item's name, owned by the inline modules, traits and `impl` blocks it sits in:
`src/ring.rs#Ring.push` is the method `push` of an `impl Ring` block,
`src/token.rs#Token.Display.fmt` the method `fmt` of `impl Display for Token`,
and `src/lib.rs#vec_of!` a `macro_rules!` macro.
The row's plan kind is `none`, so a plan runs no check of its own beside them.
The row names no test-file patterns, since a Rust unit test sits in the source file it tests,
so the landing's fixer cap reads every path of a Rust plan as a test file.

## The farm

A Rust hub's tier runs go to a paired gate farm as [gate-farm.md](../guides/gate-farm.md) describes.
The rust row's farm block names the `rustup` toolchain kind and the `cargo-lock` dependency kind.

The farm's toolchain is the rustup toolchain directory `rustc --print sysroot` names in the hub's anchor worktree,
so a `rust-toolchain.toml` there picks it.
It travels without its documentation and standard library source,
and with the `cargo-nextest` on the `PATH` of the hub's gate calls in its `bin`.
Its version is rustc's release with cargo-nextest's appended, such as `1.83.0+nextest0.9.85`,
so a new rustc or a new cargo-nextest provisions the farm again.
A rustc under `/usr` or `/usr/local`, or a sysroot not laid out as rustup's, keeps the tier on this machine,
and the line names rustup and `cargo install --locked cargo-nextest` as the way forward.
The farm machine needs `gcc` and `libc6-dev`, since rustc links a test binary with the system's C compiler.
The peer link carries them into the peer setup script that `lym peer start` prints, which installs them,
and the farm's lacking-package line names `lym peer start`.

A run sends the crates.io crates of the `Cargo.lock` of the folder the tier or its build runs in,
or else of the nearest above it in the worktree.
This machine's gate call fetches each crate the farm lacks from crates.io, checks it against the lock's checksum,
and unpacks it in `.lym/farm/fetched/cargo-lock`.
On the farm each run's cargo home replaces crates.io with a directory source of those crates,
and `CARGO_NET_OFFLINE` is true,
so the build step and the tiers read no registry there.
A tier stays on this machine, naming why, when there is no readable `Cargo.lock` in its folder or above it,
for a lock package from git or another registry than crates.io, and for a crates.io package with no checksum.
So does one whose `Cargo.toml` takes a used crate from a path outside the worktree, by a path dependency or a `[patch]`.
Bound: a worktree's own `.cargo/config.toml` outranks the farm's cargo home,
so one that replaces crates.io itself wins there.

A `nextest` tier's JUnit file path lives in the tool config file the gate writes.
On the farm the run's request carries that file, and the farm writes it beside the run's JUnit file.
A `nextest` tier with more than one invocation stays on this machine.
