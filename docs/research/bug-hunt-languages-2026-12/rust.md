# Faults in how lym handles Rust projects

```yaml
date: 2026-12-29
commit: 8a7145341
by: hunt-rust, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

This is a hunt for faults in lym's support for Rust, from the preset to the landing gates.
Five readers each took one part of it and wrote sample projects that lym's fixtures do not cover.
A fault counts as shown when a temporary test failed for the claimed reason on the commit above.
The tests ran with cargo 1.100.1 and cargo-nextest 0.9.154; they are in the notes, and none is kept in the tree.

The worst fault lets untested code pass:
a gate call that names a crate by its folder, as `lym gate test crates/a` does, runs no test and exits 0.
Next come four ways in which a narrowed run leaves out a crate whose test the change broke.
Only the layouts named below have them: every ordinary dependency edge was followed right.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.

| Slug | Fault |
| --- | --- |
| `nextest-no-match-passes` | A call that names a path, or a test that is misspelled or ignored, runs no test and passes. |
| `rust-scope-feature-edit` | An edit of a member's `Cargo.toml` that turns on a feature of another member does not select that member. |
| `rust-scope-excluded-crate` | A crate that depends on the changed one through a crate outside the workspace is not selected. |
| `rust-scope-root-target-claim` | A root package's test target inside a member's folder takes the folder's test data from the member. |
| `inert-markdown-embedded` | The preset calls every Markdown file inert, also one a test takes in with `include_str!`. |
| `farm-toolchain-of-tier-dir` | A farm run of a tier in a subfolder ignores the toolchain that folder pins. |
| `rustfmt-ignores-module-skip` | Formatting rewrites modules skipped with `#[rustfmt::skip] mod x;` and files only an `include!` reads. |
| `rustfmt-nested-ws-edition` | An inherited edition is not found when the workspace is in a subfolder, so rustfmt takes 2015. |
| `farm-kept-build-old-path` | A later farm run of one call runs tests compiled with the path of the first run's directory. |
| `farm-ignored-lock-not-sent` | A `Cargo.lock` that git ignores is read but not sent, so `--locked` fails on the farm alone. |
| `farm-nearest-lock-stale` | A tier in a member's folder takes an old lock there, though cargo uses the workspace's. |
| `rust-narrowed-run-features` | A narrowed run can fail to compile where the whole run passes, since cargo turns on fewer features. |
| `nextest-one-test-name-rule` | The rule for one named `tier3` test refuses `r#type` and `prüfe`, and accepts a name two tests share. |
| `rust-generic-impl-typo-error` | A misspelled method of `impl From<u64> for Money` ends the plan gate with an error that blames quarry. |
| `nextest-build-error-not-shown` | The failure report of a tier that did not compile, or could not list its tests, does not say why. |
| `rust-preset-fail-fast` | The preset's command stops at the first failed test, and the report does not say so. |
| `nextest-setup-scripts-misread` | nextest's setup scripts count as tests, and exit code 105 has no explanation. |

Four more faults share their cause with a note of another language's hunt, and the Rust evidence is in that note:

| Slug | Fault in Rust |
| --- | --- |
| `farm-dependency-outside-tree` | A path dependency outside the worktree does not keep the run off the farm. |
| `pytest-module-skip-fails` | A crate with only ignored tests fails when the repository's nextest config reports skipped tests. |
| `python-branch-defs-ambiguous` | A plan cannot name a function that has one variant per `#[cfg]`, and a card that creates the pair never passes. |
| `refuse-raw-launchers` | The shell guard lets `cargo t` and `cargo +nightly test` through, and refuses `cargo test --help` and `cargo test --doc`. |

The farm faults were shown at lym's own functions, with the real cargo over what lym would send.
None was shown by a run on a farm.

## Shown but not filed

- A failed test whose message holds the character U+FFFF makes the JUnit file unreadable.
  The run still fails, but names no test.
- With `flaky-result = "fail"` and `flaky-fail-status = "success"` in the nextest config, a flaky test fails the run and is not named.
- A version 1 `Cargo.lock` keeps its checksums in another place, so the run stays on this machine.
  The command lym advises was run and sets it right.

The first two need rare input or settings, and the third costs one command.

## Faults in quarry

These are in the `quarry` module at v0.8.1, and the files they lie in are the same on its newest `main`, `9f22aee`.

- **A move leaves an attribute or a doc comment behind.**
  `lym quarry move` takes the attributes above an item only when nothing but attributes and doc comments stands between.
  A plain comment in the run, a comment after `#[cfg(test)]` on its line, or a blank line ends it.
  The attribute stays and then applies to the next item:
  after a move of `#[cfg(test)] // unit tests` with its module, the function below the module is compiled for tests alone.
  Five of six such sources failed; the plain attribute moved right.
  The place is `rustLeadingRun` in `internal/engine/rust.go`; it should read past plain comments and blank lines to an attribute above them.
- **Methods of two inherent impls cannot be told apart.**
  `impl Slot<u8>` and `impl Slot<String>` that each have `empty` both give `Slot.empty`, which is ambiguous.
  A plan can only name the file.
- **An impl on a reference has no names.**
  The `fmt` of `impl Display for &Token` is not found.
- **Items inside a macro call have no names.**
  A static in `thread_local!` is not found, and the plan gate advises checking its spelling.

The last three follow rules quarry states, but `docs/languages/rust-hub.md` does not name them.

## Tried without a fault

- **Layouts:** a virtual workspace in a subfolder, glob members, renamed and inherited dependencies,
  a proc-macro crate behind a build dependency, a deleted crate,
  and an edit of `rust-toolchain` or `.cargo/config.toml` above the workspace.
- **Results:** `should_panic`, a test that returns an error, aborts or exits with 3, a shared `tests/common/mod.rs`,
  a custom harness that answers `--list`, a crate with no test, control bytes and invalid UTF-8 in the output,
  a test that passes on a retry, `flaky-result = "fail"` alone, a version with build metadata,
  and `NEXTEST_PROFILE`, `CARGO_TARGET_DIR` and forced color in the environment.
- **Names:** generic and trait impl methods, associated constants and types, unions, statics, type aliases, raw identifiers,
  inline modules, macros, `async`, `unsafe` and `extern "C"` functions, and the `safe` items of the 2024 edition,
  with Create, Rename and re-sign cards over many of them.
- **Farm:** crates sent by lym built offline under the cargo home the farm makes, with lock versions 3 and 4,
  two versions of one crate, a build script and build metadata in a version.
- **Formatting:** an inner `#![rustfmt::skip]`, CRLF line ends, a syntax error, an `ignore` list, generated files,
  a `rustfmt.toml` that names another edition, and a package that names none. lym left each as `cargo fmt` did.

## Not tried

- A run on a real farm, and Rust builds that need more than a C compiler, such as openssl, cmake or another linker.
- `lym config preset rust` run in a hub made from an empty repository. The guide's steps were read,
  and its build and tier were run in a test hub whose config the test wrote.
- Tests that hang, nextest's `terminate-after`, and children a test leaves behind.
- `required-features`, nightly toolchains, custom targets, symlinked sources, git submodules as members, and Windows.
- Red-first, which does not judge Rust, and drift between a plan and renamed Rust code.
- A mixed-language hub with Rust in it.

Three suspicions were read in the code and not shown:

- `lym rewrite` takes a changed doctest for a change of comments alone. `doctest-removal-as-comment` holds that fault for Python.
- A toolchain file that only adds components or targets does not make the farm provision again.
- The skill `scribe:rust-code`, which the preset gives to agents, tells them to test with `cargo test`, which the preset's guard refuses.
  The skill is kept in another repository.
