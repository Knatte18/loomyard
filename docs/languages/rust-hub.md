# Setting up a Rust hub

This guide sets a hub up so its gate builds a Cargo workspace's unit and integration tests
and runs them with cargo-nextest, on this machine or on a gate farm.
The hub's side is its `gate.yaml`, `language.yaml` and `lenses.yaml`, which the operator sets from the prime.
lym supports one setup: a Cargo workspace or package tested by cargo-nextest,
with a `Cargo.lock` at the worktree root or in the folder the tier and its build name as `dir`.
The machine needs `cargo` and `cargo-nextest` on PATH, and `rustfmt` for the format step.

## The preset

`lym config preset rust`, run from the hub's prime, writes this guide's setup into the hub's config,
replacing the value of each key it names.
For a hub that has another language, see [the languages page](README.md#setting-up-a-hub-of-several-languages).

## The rust scoper

A computed, `--base` or `--card` scope of a tier of the `rust` row is the workspace crates a change reaches:
the members that own a changed file and every member that depends on one of them,
dev and build dependencies included.
A dependency that runs through a crate the workspace excludes counts too.
A change of a member's `Cargo.toml` also selects the members it depends on, since it may turn on their features,
and those that use a crate outside the workspace that one of these uses.
A change inside such a crate in a member's folder also selects the members that use the crate.
Bound: a registry crate whose feature a `Cargo.toml` turns on does not select the other members that use it.
The gate reads the workspace from `cargo metadata` in the tier's `dir`.
`{targets}` takes one `--package=<name>@<version>` word per crate, and a whole run takes `all_targets`, `--workspace`.
A tier whose command holds no `{targets}` runs whole under every scope.

A change runs every tier whole, naming the reason, when:

- it touches `Cargo.toml`, `Cargo.lock` or `rust-toolchain.toml` at the workspace root;
- it touches a file no member owns, such as one under `.cargo`;
- a card target names no file;
- the base commit is missing or no ancestor of `HEAD`, or a git read or `cargo metadata` fails.
  That counts a path dependency outside the workspace that cargo cannot read alone;
  the way out cargo prints is to list it under the workspace's `exclude`, or give it an empty `[workspace]` table.

A diff of only inert paths and files under `target` at the worktree root or the workspace root runs nothing.
In a hub of several languages, see also [what a change runs](README.md#what-a-change-runs-in-each-language)
and [a file in another tier's folder](README.md#a-file-in-another-tiers-folder).

Bound: the scope selects crates, not tests,
and misses a crate that reads another crate's files by path outside its dependencies.
The keys of scope `all` catch this.
A member that shares name and version with another package of the resolved graph makes cargo refuse the selection.

Bound: a narrowed run can fail to compile where the whole run passes.
Cargo turns on only the features the selected crates ask for,
so a crate that uses a feature only another crate asks for compiles under `--workspace` and not on its own.
The compile error then names an item that the feature guards.
The way out is to name the feature in the `Cargo.toml` of the crate that uses it.

## The build step

Each worktree keeps cargo's own `target` directory,
and every tier reaches it through `gate.tiers.<tier>.shared_build` set to true.

```yaml
languages:
  rust:
    build:
      about: build the workspace's test binaries from Cargo.lock
      command: cargo test --workspace --locked --no-run
      timeout_min: 20
```

`--locked` refuses a build that would change `Cargo.lock`, so a dependency change lands with its lock.
Keep `target/` out of git.

## Tiers

A tier runs cargo-nextest, with counter `nextest` and results `junit`:

```yaml
tiers:
  tier0:
    about: the tests of the crates a change reaches under cargo-nextest
    command: cargo nextest run --locked --no-fail-fast {targets} {args}
    all_targets: "--workspace"
    counter: nextest
    results: junit
    shared_build: true
    timeout_min: 20
```

- `--no-fail-fast` makes a run go on past a failed test.
  Without it cargo-nextest stops there, and the failure report names no test it left unrun.
- A setup script of `.config/nextest.toml` counts as no test, and one that fails fails the tier and is named.
- The gate runs under its own profile, which inherits the default profile of `.config/nextest.toml`;
  another profile's settings, such as `ci`'s, do not reach the gate's runs.
- The gate owns `--profile`, `-P` and `--tool-config-file`:
  it refuses a call with one after `--`, and a tier command that names a profile makes cargo-nextest fail.
- A call's explicit targets are paths, such as `lym gate test crates/x`:
  each becomes the `--package` word of the crate that owns it, or of every crate below it,
  and a path no crate owns is refused.
  Pick tests by name with a filterset, as in `lym gate test --all -- -E 'test(=<module::path::test>)'`.
- A run that selects no test passes when lym computed its scope,
  such as a crate with no test, and the JUnit file records no failure.
  A call whose own targets or words after `--` select no test in any tier it runs fails and names them.
  Words that only shape output or pace pick no test, so they fail nothing on a computed scope:
  `--no-capture`, `--nocapture`, `--no-fail-fast`, and `--retries`, `--test-threads`, `--status-level`,
  `--final-status-level`, `--failure-output` and `--success-output` written with `=<value>`.
- The tier fails when its command exits 0 over a file that records a failure;
  a test that passes on a retry records none.
- A tier may choose its tests with a filterset, such as `-E 'not test(slow)'`,
  but the gate then refuses a call's own filterset,
  so keep it out of a tier whose tests a call selects by name.
- A run's agent runs one test of [a slow `tier3`](dotnet-hub.md#a-slow-tier-numbered-3) as
  `lym gate test --tier 3 --all -- -E 'binary_id(=<binary>) & test(=<module::path::test>)'`.
  `cargo nextest list` prints both names; the binary id is the crate's name for its library's unit tests,
  and `<crate>::<file>` for those of `tests/<file>.rs`.

Bound: an `#[ignore]` test counts nowhere,
and no tier the preset writes runs doctests, so run `cargo test --doc` by hand or in CI.

## Red-first

`lym gate red-first` leaves a Rust run's tests unjudged.

## Formatting

lym rewrites those `.rs` files the task branch changed that `cargo fmt` would rewrite, and commits the rewrite.
It reads the crates and their editions from `cargo metadata`, run at the nearest `Cargo.toml` above each changed file,
so a workspace may lie in any folder.
A file takes the edition of its crate and the `rustfmt.toml` that rustfmt finds from the crate's root file.

These are left alone:

- a module skipped by `#[rustfmt::skip]`, also where the attribute stands on its declaration;
- a file that is no crate's root file and that no crate declares as a module, such as a fragment only an `include!` reads;
- a file in rustfmt's `ignore` list, which only a nightly applies;
- every file of a crate that does not parse; the step then names the crate's root file.

A machine with no `rustfmt` or no `cargo` on PATH formats no Rust file, and the step names the skip.

## Inert paths and gate keys

`gate.inert_paths` lists glob patterns of files no test reads; the preset sets `["*.md", "docs/*"]`.
A matched file in a test folder, or one that code names, as `include_str!` does,
[counts all the same](README.md#inert-files-a-test-may-read).
The preset sets `gate.gates.weave` to scope `diff`, and the template's other keys keep the whole suite
to the landing gates.
A change `gate.risk` ranks low narrows `gate.gates.finalize` too, as does `gate.tiers.<tier>.diff_only`.

## Refusing raw test runs

The preset sets `gate.refuse_raw`,
so the shell guard refuses an agent's raw cargo test run and steers it to `lym gate test`:

```yaml
refuse_raw: ["cargo test", "cargo t", "cargo nextest run", "cargo nextest r", "cargo-nextest nextest run", "cargo-nextest nextest r"]
```

It refuses one with a toolchain or options before the subcommand, as in `cargo +stable --locked test`, too.
A call with `--help`, `--version` or `--doc` after the listed command passes,
so an agent can run the doctests no tier runs.
So does `cargo nextest list`, which the entry `cargo nextest` would refuse.

## Skills, lenses and rename tools

The preset sets `language.skills` to `[scribe:rust-code, scribe:rust-testing]`,
and `lenses.lens_set` to `rust`, the Rust layer of the review lenses.
A hub of several languages lists their sets, as in `lens_set: [go, rust]`.

No rename tool ships for Rust.
`language.rename_tools` stays empty, so a plan with a symbol Rename pair is refused.

## Plans

A Rust glyph's unit is a file's repository-relative path: `src/ring.rs#` is the file,
`src/ring.rs#Ring.push` the method `push` of an `impl Ring` block,
`src/token.rs#Token.Display.fmt` the method `fmt` of `impl Display for Token`,
and `src/lib.rs#vec_of!` a `macro_rules!` macro.
The landing's fixer cap reads every path of a Rust plan as a test file, since unit tests sit in source files.
In a run without a plan it reads a `.rs` file as one when the file holds a test attribute, such as `#[test]` or `#[cfg(test)]`.

## The farm

A Rust hub's tier runs go to a paired gate farm as [gate-farm.md](../guides/gate-farm.md) describes.

The farm gets the rustup toolchain `rustc --print sysroot` names in the hub's anchor worktree,
so a `rust-toolchain.toml` there picks it,
and the `cargo-nextest` on the `PATH` of the hub's gate calls.
A rustc under `/usr` or `/usr/local`, or a sysroot not laid out as rustup's, keeps the tier on this machine;
install rustup and `cargo install --locked cargo-nextest`.
The farm machine needs `gcc` and `libc6-dev`, which the script `lym peer start` prints installs.

A run sends the crates.io crates of its `Cargo.lock`, which this machine fetches; the farm reads no registry.
A tier stays on this machine, naming why, when:

- there is no readable `Cargo.lock` at the root of its folder's workspace or, outside a workspace, in the folder or above it;
- git ignores that `Cargo.lock`, since the farm would not be sent it;
- its folder pins another toolchain than the anchor worktree's, as with a `rust-toolchain.toml`,
  and the farm does not hold that one;
- a lock package comes from git or another registry than crates.io, or has no checksum;
- a `Cargo.toml` takes a used crate from a path outside the worktree, by a path dependency or a `[patch]`;
- a `nextest` tier has more than one invocation.

Bound: a worktree's own `.cargo/config.toml` that replaces crates.io outranks the farm's cargo home.
