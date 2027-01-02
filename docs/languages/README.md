# Languages

lym learns everything that differs by language from its language table, `internal/langtable/languages.yaml`,
which is embedded in the lym binary and holds one row per language.
A hub lists its languages in `gate.languages`, each a row's name mapped to what the hub declares for that language:

```yaml
languages:
  go: {}
  python:
    build:
      command: uv venv --relocatable --allow-existing .venv && uv export --frozen --no-emit-workspace --format requirements-txt --output-file .venv/requirements.txt && uv pip sync --allow-empty-requirements --python .venv/bin/python .venv/requirements.txt
      timeout_min: 10
```

- No language is the main one, and their order means nothing.
- A language may stand on the list before any tier is of it.
- A hub that lists none is a hub of the `none` row alone.
- A hub neither overrides a row nor adds one: only a lym release changes the table.
- A tier names its language in `gate.tiers.<tier>.scoper`, and may leave it out only while the list holds one.
  A config with a tier that names none of several, or one that is not listed, does not load.
- A tier's build step is `gate.languages.<language>.build`, or its own `gate.tiers.<tier>.build`.
- `covers` joins only tiers of one language.
- A `gate.yaml` with the older `gate.scoper` and `gate.build` still loads, and the next reconcile rewrites it.

## Another language, or no code

lym works on a repository in a language the table has no row for, such as C++, and on one that holds only text.
Tasks are discussed, planned, written, reviewed and landed as in any other hub.

Such a project goes without:

- the check of a plan's symbols against the code; plan cards name files by path, and lym checks that they exist;
- the narrowing of tests: a tier runs whole on any change that is not of [inert](#inert-files-a-test-may-read) files alone;
- the check that a bug fix's new test fails on the base: the gate passes such a test unjudged, as for Rust;
- the formatting of changed files, bar files of a language in the table, such as a Python script.

A new hub lists no language, so it needs no language setup.
A plan in it with no `language:` is of the `none` row, which has no glyph checks.
A task whose code is in a language of the table gets those checks when its plan names it, such as `language: python`,
so say so in the task.
What is left to decide is the hub's tests:

- **Tests whose command can write a JUnit XML file.**
  Declare a tier from the prime with counter `junit` and results `junit`,
  and put `{results_file}` in its command where the file's path goes:

  ```
  lym config gate --set 'tiers.tier0={command: "./run-tests --xml {results_file}", timeout_min: 20, counter: junit, results: junit}'
  ```

  The run fails when the command exits non-zero, writes no file,
  writes XML of another format than JUnit's, or exits 0 over a file that records a failure.
  A test the file marks as skipped with type `todo` counts as skipped, also when it failed.
  A runner that lets a mark in the source focus one test, as jest and mocha do with `.only`, leaves the others unrun,
  so make the command refuse the mark, as mocha's `--forbid-only` does.
- **A check that reports no count, such as a build, a linter or a spelling check.**
  Give it counter `exit-code` and no results: exit code 0 passes and any other fails.

  ```
  lym config gate --set 'tiers.tier1={command: "make lint", timeout_min: 10, counter: exit-code}'
  ```

  Tests whose command writes no JUnit XML file can run so too.
  A failed run then shows the last lines of the output instead of the failed tests' names.
- **Tests one of the languages' own runners runs.**
  A tier may take any counter of the [kinds table](#kinds), whatever the code's language, such as `pytest`.
- **Nothing to run.**
  Declare no tier, and the gates run their lints alone.

## What a change runs in each language

A computed, `--base` or `--card` gate call derives one scope per language of the tiers it lists,
and hands each tier its own language's targets alone.
Each changed file counts for the tiers of a language by the first of these rules that fits it:

1. A file `gate.inert_paths` matches counts for no tier, unless [a test may read it](#inert-files-a-test-may-read).
2. A file `gate.tiers.<tier>.input_paths` matches runs that tier whole.
3. A file in the folder of another tier is skipped by a tier whose folder lies beside that one,
   as [below](#a-file-in-another-tiers-folder) says.
4. A file the language's row can place narrows the tiers to the tests it reaches.
   The `go` and `rust` rows place every file under a package or crate directory, whatever its language;
   the other rows that narrow place their own source files alone.
5. A source file of another language of the hub is skipped.
   A row that lists no source extension, such as `none`, skips none.
6. Any other file runs the tiers whole.
   A Markdown file under no package selects nothing for the `go` row,
   unless it is one that `gate.inert_paths` matches and [a test may read](#inert-files-a-test-may-read),
   which runs the tiers whole.

- What a language's tools write selects nothing under rules 3 to 6: untracked files under its `tool_paths`,
  and for `python` also `.pyc` files and files in any virtual environment.
  For `rust` only the `tool_paths` at the worktree root and the workspace root count.
- A tier left with no file runs nothing.
  A tier whose command takes no targets runs whole when any file is left.
- A `--card` call of a `go` tier runs the packages that hold the cards' targets,
  so a target in a directory with no Go source gives the tier none.
- Rule 5 misses a test that starts a program of another language or reads its source,
  and rule 4 a test that reads a data file of a package it does not import.
  Name such files in the tier's `input_paths`, whose patterns match as those of `gate.inert_paths` do:

  ```yaml
  tiers:
    tier4:
      scoper: python
      input_paths: ["schema/*.json", "cmd/export/*.go"]
  ```

- A gate key of scope `all`, such as the landing gates, runs its tiers whole and so catches what the rules miss,
  bar a tier it narrows, such as one that sets `gate.tiers.<tier>.diff_only`.
  In such a narrowed diff rules 3 and 5 do not apply.
- A `lym gate test` call with no target, no words after `--` and no flag that picks tiers or a scope runs tier 0,
  and beside it the lowest tier of each other language and folder the change touches.
  It never adds a manual tier, `tier3` or a tmux tier, and names what it adds on stderr.
- A call with explicit targets runs only the listed tiers whose language the targets hold code of,
  and every listed tier when they hold code of no declared tier's language.
  In a hub that tests several languages, a tier whose language the worktree holds no code of is skipped.
- A passing call names on stderr the changed source and build configuration files of the hub's languages
  that no tier it ran tests,
  with the call that tests them.

### Inert files a test may read

A file that `gate.inert_paths` matches counts all the same, also at the landing gates, in two cases:

- It lies in a test folder, and only a pattern without a slash, such as `*.md`, matches it.
  A test folder is one with a word that opens with `test` in its path, such as `crates/a/tests` or `Lib.Tests`.
  To keep such a file inert, add a pattern with a slash, such as `docs/testing/*`.
- Code of one of the hub's languages names it, whatever pattern matches it:
  by a string literal that holds its path from the code file's folder, as in `include_str!("../README.md")`,
  or by a `//go:embed` pattern.
  A literal that holds a slash, such as `docs/table.md`, may start from any folder above the code file.

Bound: a test that reads an inert file is skipped when only that file changes
and it names the file by a path put together at run time, through a project file alone,
or by a bare file name from another folder than the code file's, such as the project root.

### A file in another tier's folder

A tier's folder is its `dir`, and two folders lie beside each other when neither holds the other.
A changed file in the folder of a tier beside this one counts for no test of this one when:

- it is a source or build configuration file of this tier's language, and the other tier is of that language too;
- or it is any other file, such as a data file.

It counts after all when something in this tier's folder names it:
a path with `..` or a symlink that leads to it or to a directory above it,
or, for a file that is no source of this tier's language, its own base name.
It also counts when one of the row's `workspace_files`, such as a `go.work`, lies in a directory above both.
A row that lists no source extension skips none, and neither does a tier whose `dir` is the worktree root.

The call prints a line for each file it skips so.
Name a file the rules miss in the tier's `input_paths`:

- one whose path a test builds as it runs, with neither `..` nor the file's name in its text;
- one a C# project references through a `Directory.Build.props` or `Directory.Build.targets` above it.

A tier's counter may belong to a language the hub does not list, such as `pytest` in a hub of Go alone.
Such a tier runs whole on any change that is not inert, and the call names the language to list and the scoper to set.

What else differs between the hub's languages:

- The gate steps a row adds, such as Go's guard tests, act on the tiers of that row alone.
- `lym gate red-first` runs once per language of the changed tests, through the gate key's tiers of that language.
  A red test of one language is enough for the check to pass.
  With none red, a refusal in one language fails the check,
  and changed tests of a language it cannot judge pass the gate, whatever the others showed.
  Such a language is one whose row has the red-first kind `none`, or one the gate key lists no tier of.

## Setting up a hub of several languages

Run each command from the hub's prime.

1. Set the first language up by its hub doc, such as [go-hub.md](go-hub.md) or [python-hub.md](python-hub.md).
   A language with no preset needs its `gate.languages` entry and tiers set before step 2,
   since a preset makes its language the only one of a hub that has none yet.
2. Run `lym config preset <language>` for each further language.
   - The language joins `gate.languages` with any build of its preset and gets a tier that names it,
     and the call prints the tier.
   - Each gate key that runs the hub's lowest tier, itself or through a tier that covers it,
     then lists the new tier too, bar keys of scope `marked` and `harden-live`.
   - The other languages' builds, tiers and gate scopes stay, bar that a tier with no scoper now names one.
   - `gate.refuse_raw`, `lenses.lens_set`, `language.skills` and the rename lists gain the language's entries.
   - A preset's single-value keys of other modules, such as `shuttle.deny_python`, act on the whole hub.
3. Point the new tier at the language's tests, as below.
4. Check `gate.inert_paths` by hand, since no preset changes it for a further language.
   A path belongs there only when no language's tests read it.
5. Name in each tier's `input_paths` the files its tests read that another language owns.

A preset run again writes the same tier anew, so set the keys of steps 3 and 5 again after it.
A tier made manual since is left as it is, and the run adds another.

A further language with no preset, such as `dotnet`, is set by hand after its hub doc:
its `gate.languages` entry with its build, a tier with its `scoper`, that tier's number in the gate keys' `tiers`,
and its entries in `lenses.lens_set`, `language.skills` and `gate.refuse_raw`.
Take no `tier3` for it, which is kept for a billed tier.
The second language makes every tier name its own, so set both in one call:

```
lym config gate --layer default --set 'languages.dotnet={}' --set tiers.tier0.scoper=go
```

### In separate folders

Give the tier and its build the language's folder as `dir`, which must exist in the prime.
The tier's `all_targets` are then relative to that folder.
For a Python project in `tools` whose tier is `tier1`:

```
lym config gate --layer default --set tiers.tier1.dir=tools --set languages.python.build.dir=tools --set tiers.tier1.all_targets=tests
```

When the first language has a folder of its own, set the `dir` of its tiers and build the same way.
A farm run sends the dependencies of the `uv.lock`, `package-lock.json` or `Cargo.lock`
of the workspace the tier's or build's folder belongs to,
and outside a workspace, of the nearest one in that folder or above it.
Bound: the toolchain is the one that resolves where the tier and its build run,
and the tier stays on this machine when the two differ, or when the farm neither holds nor is provisioned with it;
the hub's other languages still take theirs from the worktree root.

### Mixed in one folder

Leave the tiers and builds with the same `dir`, and set each tier's `all_targets` to the directories that hold its tests.
The `go` and `rust` rows also place a file of another language under one of their package or crate directories,
so such a change runs that package's or crate's tests too.
Name a file both languages read, such as a schema, in the `input_paths` of the tiers whose tests read it
when it lies where one of those rows would place it.

## What a row holds

A row has a `name`, a `files` group, a `gate` group, an optional `plan` group, an optional `raw_runs` group,
an optional `test_forms` group, an optional `session` group, an optional `preset`, a `machine` block,
and either a `farm` block, a `farm_from` naming the row whose block it uses, or neither.
`internal/langtable` parses it and refuses an unknown key.
Every extension is a dot followed by lowercase letters and digits.

The `files` group:

- `source_extensions`: the language's source files; no two rows share one.
- `runner_extensions`: other files the test runners run, such as `.js` for TypeScript.
  A tier of the row that takes targets runs nothing in a repository with no file of either list.
- `component_extensions`, optional: files that hold a script of the language beside markup, such as `.vue` for TypeScript.
  A row that narrows by import reads the imports of the files of all three lists,
  and a change to a file of the last two still runs its tiers whole.
- `fixture_dirs`: directories whose files tests read by path.
- `tool_paths`: directories the language's tools write to.
- `shell_guard_extensions`: files the shell guard refuses a shell write to,
  beside markdown, YAML, TOML and shell sources in every hub.
- `script_interpreters`: commands that run a script of the language, such as `python3`.
  The top-level `unrowed_script_interpreters` key names those of languages no row holds.
  In a hub whose rows all list source extensions, the shell guard refuses a run session
  every interpreter of either list that none of the hub's rows lists.
- `workspace_files`: base names of files that join projects in several folders into one build.
- `build_config`: build configuration files, by `base_names` and `extensions`.
  A landing's merge fixer may not change them, nor `Makefile` or `gate.yaml`,
  and a farm run's write to one never comes back.
- `fix_cap`, optional: further files a landing's merge fixer may not change, which no gate scope or red-first check reads.
  `config` names configuration files by `base_names`, in any letter case, and `extensions`, such as `global.json`.
  `config_name_suffixes` names further configuration files by lowercase suffixes of their base names,
  in any letter case, such as `.lock.json`.
  `test_dir_extensions` names files that count as tests under a directory named for tests, such as `.razor`.
  `inline_test_pattern` is a regular expression that matches in a source file that holds tests beside its code,
  such as a Rust file with a `#[cfg(test)]` module.
  The cap counts such a file as a test file when the pattern matches it before or after the fix.
- `path_bound_build`, optional: the folders the language's tools build for one place, such as a virtual environment.
  `lym hub move` names each one that still holds the hub's old path, in a hub of any language.
  `marker` is a file that stands directly in every such folder and in no other.
  `files` are the glob patterns, from the folder, of the files that hold the path,
  and `before_path` a regular expression for what stands right before a path that matters, when not every path does.
  `remake` holds the `command` that makes a deleted folder anew in the directory above it,
  and the base name, `folder`, of the folder it makes.
  The command is named only for a folder of that name, and only when the file `beside` stands in that directory;
  a folder of another name is deleted whole only when it holds nothing but what was built.

The shell guard and the fixer cap read these lists from every row, so a row adds refusals and never removes one.
The shell guard also reads the rows of the hub's languages, for the interpreters its sessions may call
and for [the raw test runs](#the-raw_runs-group) it refuses.

The `gate` group:

- `scope`: the scope kind, which narrows a computed, `--base` or `--card` gate call to targets.
- `own_as_diff`: runs a gate key of scope `own` as `diff`.
- `card_as_diff`: runs a `--card` call as the diff scope.
- `test_unit`: what a narrowed share selects, as in "the scope selected no test class".
- `red_first`: the red-first kind.
- `red_first_shared_build`: a red-first check needs the shared build of its tiers first.
- `build_cache`: the build cache kind.
- `extras`: the gate steps the language adds.
- `counters`: the counter kinds that read the language's test runners; no two rows list one.
  `junit` and `exit-code` read any command's run, so no row lists them.
- `narrowing`: the `extension` and `fixture_dir` a narrowed gate is trusted over.

A row chooses no test command, counter or result format for a hub:
those are `gate.tiers.<tier>.command`, `.counter` and `.results`.

## The plan group

A plan's overview names its row in `language:`, by the row's name or its glyph alphabet's name,
so `language: csharp` names the `dotnet` row.
A plan with no `language:` names the `none` row in a hub that lists no language, and the `go` row in any other.
A plan may change code of several rows; `contracts/specs/loom-plan-spec.md` says how each ref is judged.

- `glyph_alphabet`: quarry's name for the alphabet a plan's refs parse in; without one, glyph checks are off.
- `test_files`: the test files, by `name_suffixes`, `name_prefixes` and `dir_suffixes`.
  The landing's fixer cap reads them; a row without patterns reads every path as a test file.
  Whatever the patterns, the cap also counts as a test file a code file, or a file `fix_cap.test_dir_extensions` names,
  under a directory with the word test, tests, spec or specs in its name, such as `MyApp.Test` or `__tests__`,
  a source file that `fix_cap.inline_test_pattern` matches before or after the fix,
  a `.feature` file in any directory,
  and a snapshot file: `*.verified.*`, `*.approved.*`, `*.received.*`, `*.snap` and everything under `__snapshots__`.
- `kind`: the plan kind.
- `formatter`: rewrites a source file to canonical formatting.
  Once a run's row that writes code has passed its gates, lym formats each file the task branch changed
  and commits the rewrite.
  It leaves these files as they are: those under a `testdata` directory,
  those the project's ruff, prettier or Biome config excludes,
  and C# files their `.editorconfig` marks with `generated_code = true`.
  prettier and Biome run from the worktree root, so only the `.prettierignore` and the Biome 1 config there count.
  Biome 2 also applies a nested config, and ruff applies the config nearest each file.
  ruff runs from the `.venv` beside the nearest `pyproject.toml` above the file that has ruff in it,
  else from the worktree root's `.venv`,
  and from PATH only for a project with no `.venv` beside any `pyproject.toml` above the file.
  `lym config gate --set format=false` turns formatting off.
  lym ships no verb that formats a file on demand, so use the language's own tool, such as `gofmt`.
- `import_remover`: removes unused imports while `gate.unused_imports.remove` is true; off by default.
  [dotnet-hub.md](dotnet-hub.md#unused-imports) sets it up.
- `comments`: tells comments from code for `lym rewrite`.

## The test_forms group

A run lists the tests a change removes, the skips it adds and the assertions it drops,
and holds on a removed test or a new skip that no `Loosened-Check:` trailer names.
This group says how the language spells them, in regular expressions that match line by line
over source whose comments and string contents are blanked and whose quotes stand.
A row with source files has the group.

- `reader`: the test reader kind, which tells the code apart from comments and strings and finds where a test ends.
- `in_any_source_file`: the test runner finds a test in any source file, as xUnit and cargo do.
  Without it, only the files `test_files` and `file_suffixes` name are read.
- `file_suffixes`, optional: how the paths of further test files end, whose extensions `source_extensions` does not hold,
  such as `.test.js` for TypeScript.
- `declaration`: the head of a test, with its name in the group `name`.
- `skips`: what keeps one test from running or from failing, inside the test or among its attributes or decorators.
- `group_skips`: what does so for a class, a module or a `describe` block; every test in it counts as skipped.
- `assertions`: what fails a test.

Files under a `fixture_dirs` directory of any row are not read, nor those under a `tool_paths` directory of their own row.

What the patterns do not see:

- A table row, a `t.Run` subtest or a `[InlineData]` case that goes while its test stays.
- A test file that neither `source_extensions` nor `file_suffixes` holds, such as F#, Visual Basic or `.razor`.
- A skip in a helper or fixture the test calls, a build constraint that leaves the file out,
  and a skip whose condition widens.
- A bare Go `Skip()` on a test value of another name than `t`, `tt`, `tb`, `st`, `sub`, `f` or `c`.
- A TypeScript context `skip` taken out of the context, whose only argument is a bare name or a call, such as `skip(isCI)`.

## The raw_runs group

The shell guard refuses an agent each command `gate.refuse_raw` lists, and this group says how else such a command is typed.
The guard reads the group of each of the hub's languages, and each key may be left out:

- `launchers` are the commands that run the program named after them, such as `uv run`.
  A listed command behind one is refused too.
- `value_options` are the options of the launchers and test runners whose value is the next word, such as `--with`.
  The guard steps over any option after a launcher and between the words of a listed command,
  and over a `+toolchain` word, but over an option's separate value only when the option is named here.
- `harmless_options` are the options with which a listed command is let through, such as `--help`.
  They count only among the unquoted words after the listed command.
- `example_target` is a target of the language as a `lym gate test` call names it, such as `crates/x`.
  The refusal shows it in an example of the call to run instead.

A listed `python` also stands for `python3` and `python3.12`, by the row's `script_interpreters`.

## The session group

`session.settings` are `NAME=value` environment entries every agent session of a hub exports
when the row is one of its languages.
Of two languages that set one name, the earlier row in the table wins,
and a hub's `env.vars` value of the same name wins over both.
A value opening with `~/` is a path under the home directory.
[typescript-hub.md](typescript-hub.md) says what the `typescript` row's settings guard against.

`session.skills` are the skills that serve the language alone.
A run that takes the hub's `language.skills` leaves out those of each language its task does not touch,
judged by its committed change, decision record and plan.
A skill no row names always loads, and so does the whole list when none of it serves a touched language.
Bound: a writer whose task names files of one language and needs a change in another starts without the other's skills.

## The preset

A row's `preset` is the hub config `lym config preset <language>` writes into the hub's default layer from the prime.
It maps each config module to its dotted keys and values, as `lym config <module> --set` takes them.
A scalar is spelled unquoted, or as a `|-` block where YAML cannot hold it so.
Each module is one committed write, and a write its loader refuses stops the verb there,
so a preset holds only values every hub of the row may take.

## The machine block

A row's `machine` block lists the programs a hub of the language needs on PATH,
which `lym machine setup` checks.
Each program has:

- `name` and `docs`, a link to its install page.
- At most one route: `apt`, a Debian package, or `install`, a shell command with its `bin_dir` under home.
- `requires`, for a program with no route: the hub fact it must meet, left to the operator.
- `probe` and `probe_env`, optional: arguments and environment to run a found program with;
  a failed probe reads as missing.

## The farm group

A row with a `farm` block is a farm language, whose tier runs a gate farm takes.
A row with `farm_from` runs on the farm as the row it names, as `none` names `go`.
A row with neither keeps its tier runs on this machine.
The farm gets the toolchain and system packages of each farm language the hub lists,
and `gate.farm.toolchains` names further farm languages its tests need.
A farm server of an older `lym` than the hub's refuses a language its table lacks, naming it.

The `farm` block:

- `toolchain`: the toolchain kind.
- `programs`: the programs a run finds on PATH; the first reports the version.
- `version_pattern`: a toolchain version a farm keeps a distribution of.
- `program_path`: the first program's path inside a distribution.
- `run_settings`: `NAME=value` entries every command of a farm run gets,
  with `{home}`, `{temp}`, `{root}` and `{toolchain}` placeholders.
- `go_flags`: appended to `GOFLAGS`.
- `command_option`: an `option` added to the commands' calls of the first program,
  for the `subcommands` that take it and not beside a built file with a suffix in `except_files`;
  a run's record names the command without it.
- `prebuilds`: a run may ask for its program under test to be built once, before its commands.
- `system_packages`: OS packages the farm machine needs, which the script `lym peer start` prints installs.
- `dependencies`: the dependency kind.

## Kinds

What a row cannot say as data sits behind a kind.
`internal/langtable` declares each concern's closed set of kinds,
and the package that owns the concern holds one registry of the code behind each.

| Concern | Kinds | Registry |
|---|---|---|
| scope | `whole`, `go-packages`, `dotnet-projects`, `python-test-files`, `typescript-test-files`, `rust-crates` | `scopeKinds` in `internal/gatecli/scopekind.go` |
| red-first | `none`, `go-overlay`, `dotnet-checkout`, `python-checkout`, `typescript-checkout` | `redFirstKinds` in `internal/gatecli/redfirst.go` |
| gate extras | `none`, `go` | `goExtrasByKind` in `internal/gateslot/language.go` |
| build cache | `none`, `go` | `trims` in `internal/buildcache/buildcache.go` |
| farm toolchain | `go-env`, `dotnet-sdk`, `uv-python`, `node-dist`, `rustup` | `hubToolchains` in `lymnet/farmcaller/language.go`; `serverToolchains` in `lymnet/farmserve/language.go` |
| plan | `none`, `go`, `csharp`, `python` | `planKinds` in `internal/planparser/plankind.go` |
| formatter | `none`, `go-format`, `ruff-format`, `node-package` (prettier, else `biome format`, whichever `package.json` declares), `dotnet-whitespace`, `rustfmt` | `formatters` in `internal/sourceformat/format.go` |
| import remover | `none`, `dotnet-style` | `removers` in `internal/unusedimports/remover.go` |
| comments | `none`, `go`, `csharp`, `python`, `typescript`, `rust` | `commentReaders` in `internal/rewriteengine/comments.go` |
| test reader | `go`, `csharp`, `python`, `typescript`, `rust` | `syntaxes` in `internal/lostchecks/mask.go` |
| farm dependencies | `none`, `go-sum`, `nuget-lock`, `uv-lock`, `npm-lock`, `cargo-lock` | `dependencyLayouts` in `lymnet/farmlang/layout.go`; `hubDependencyKinds` in `lymnet/farmcaller/language.go`; `serverDependencyKinds` in `lymnet/farmserve/language.go` |
| counter | `go-json`, `vstest`, `pytest`, `vitest`, `nextest`, `junit` (any command's JUnit XML file at `{results_file}`), `exit-code` (counts no test) | `counterKinds` in `internal/gatecli/counterkinds.go` |

## Adding a language

1. The row in `languages.yaml`, with a kind that fits each concern it names; `whole` and `none` narrow or run nothing.
2. A new kind for each concern no declared one fits, as [below](#adding-a-kind).
3. For plans with glyphs, the quarry alphabet and test-file patterns;
   a new alphabet also needs its entry in `alphabetCodes` in `internal/planglyph/alphabet.go`.
4. A counter kind, unless a declared one reads the test runner, listed in the row's `counters`.
   A runner that writes JUnit XML can take `junit` at first, which cannot run one named test of a `tier3` not billed.
5. A lens set under `internal/lenses/sets/`, named for the row or its glyph alphabet, which `lenses.lens_set` picks.
6. A hub doc under `docs/languages/` covering the scoper, build step, tiers, red-first and farm.
7. The row's `preset`, holding the doc's config, named in `TestApplyPreset` in `internal/configcli`.
8. The row's `machine` block, `session.skills` and `test_forms`, with a case per form in `internal/lostchecks`' tests.
9. For a farm language, a `farm` block and its facts in `ShippedFarmLanguages` in `lymnet/testkit/netkit/languages.go`.

## Adding a kind

Add a name to its concern's list in `internal/langtable` and an entry to that concern's registry.
A test fails while a declared kind has no entry.
A farm kind has a registry in each farm package that holds code for it,
and a new farm toolchain or dependency kind is also named in `lymnet/farmlang/farmlang.go`.
