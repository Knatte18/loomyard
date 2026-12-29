# Languages

lym learns everything that differs by language from its language table, which holds one row per language.
The table is `internal/langtable/languages.yaml`, embedded in the lym binary.
A hub lists its languages in `gate.languages`, each a row's name mapped to what the hub declares for that language:

```yaml
languages:
  go: {}
  python:
    build:
      command: uv venv --relocatable --allow-existing .venv && uv export --frozen --no-emit-project --format requirements-txt --output-file .venv/requirements.txt && uv pip install --python .venv/bin/python -r .venv/requirements.txt
      timeout_min: 10
```

None of them is the main one, and their order means nothing.
A language may stand on the list before any tier is of it.
A hub that lists none is a hub of the `none` row alone.
A hub neither overrides a row nor adds one: only a lym release changes the table.

A tier names its language in `gate.tiers.<tier>.scoper`, one the list holds.
It may leave the name out only while the list holds one language.
In a hub of several, a config with a tier that names none, or one that is not listed, does not load.
A tier's build step is its language's `gate.languages.<language>.build`,
or one of its own in `gate.tiers.<tier>.build`.
`covers` joins only tiers of one language.

A `gate.yaml` from an earlier lym names one language in `gate.scoper` and holds one `gate.build`.
lym reads such a file as the list, and the next reconcile rewrites it,
so each tier keeps its language, its build and its tests.

## Another language, or no code

lym works on a repository in a language the table has no row for, such as C++, and on one that holds only text.
Its tasks are discussed, planned, written, reviewed and landed as in any other hub.

Such a project goes without these:

- **The check of a plan's symbols against the code.**
  Its plan cards name files by path, and lym checks that those files exist.
- **The narrowing of tests to what a change reaches.**
  A tier runs whole on any change that is not of `gate.inert_paths` files alone.
- **The check that a bug fix's new test fails on the base.**
  The gate passes such a test unjudged, as it also does for Rust.
- **The formatting of the files a run changed.**
  A file of a language in the table, such as a Python script, is formatted as in any other hub.

A new hub lists no language, so it needs no language setup.
A plan in it that has no `language:` is of the `none` row, which has no glyph checks.
A task whose code is in a language of the table gets those checks when its plan names the language, such as `language: python`,
so say so in the task.
What is left to decide is the hub's tests:

- **Tests whose command can write a JUnit XML file.**
  Declare `tier0` with `lym config gate` from the prime, with counter `junit` and results `junit`,
  and put `{results_file}` in its command where the path of the file goes:

  ```
  lym config gate --set 'tiers.tier0={command: "./run-tests --xml {results_file}", timeout_min: 20, counter: junit, results: junit}'
  ```

  The gate gives the command a fresh path outside the worktree and reads the file once the command ends.
  It counts the tests and names the failed ones.
  The run fails when the command exits with another code than 0, writes no file,
  writes XML of another format than JUnit's, or exits 0 over a file that records a failure.
  A test the file marks as skipped with type `todo` counts as skipped, also when it failed.
  A runner that lets a mark in the source focus one test, as jest and mocha do with `.only`, leaves the others unrun,
  so make the command refuse the mark, as mocha's `--forbid-only` does.
- **A check that reports no count, such as a build, a linter or a spelling check of a text.**
  Give it a tier with counter `exit-code` and no results.
  Exit code 0 passes and any other fails, and the gate's line for the tier says `no tests counted`:

  ```
  lym config gate --set 'tiers.tier1={command: "make lint", timeout_min: 10, counter: exit-code}'
  ```

  Tests whose command writes no JUnit XML file can run so too.
  A failed run then shows the last lines of the output instead of the failed tests' names.
- **Tests one of the languages' own runners runs.**
  A tier may take any other counter of the [kinds table](#kinds), whatever language the code is in:
  a project whose tests run through pytest takes `pytest`.
- **Nothing to run.**
  Declare no tier. The gates then run their lints alone.

## What a change runs in each language

A computed, `--base` or `--card` gate call derives one scope per language of the tiers it lists,
through that language's row, and hands each tier its own language's targets alone.
Each changed file counts for the tiers of a language by the first of these rules that fits it:

1. A file `gate.inert_paths` matches counts for no tier.
2. A file `gate.tiers.<tier>.input_paths` matches runs that tier whole.
3. A file in the folder of another tier is skipped by a tier whose own folder lies beside that one,
   as [below](#a-file-in-another-tiers-folder) says.
4. A file the language's row can place narrows the tiers to the tests it reaches.
   The `go` and `rust` rows place every file under a package or crate directory, whatever its language.
   The other rows that narrow place their own source files alone.
5. A source file of another language of the hub is skipped.
   A row that lists no source extension, such as `none`, skips none, since its tests may be of any language.
6. Any other file runs the tiers whole.
   A Markdown file under no package selects nothing for the `go` row.

What a language's tools write selects nothing, whichever of rules 3 to 6 would fit it.
For a row that narrows by import, that is a file git does not track under a directory one of its `tool_paths` names,
and for `python` also a `.pyc` file and a file in any virtual environment.
A card's own target under `tool_paths` counts before git tracks it.
For the `rust` row, it is a file under one of its `tool_paths` at the worktree root or the workspace root.

A tier left with no file runs nothing.
A tier whose command takes no targets runs whole when any file is left.

A `--card` call departs from these rules for a tier of the `go` row:
it runs the packages that hold the cards' targets,
so a target in a directory with no Go source gives the tier none, and an inert file inside a package selects that package.
For `input_paths`, a card target that names a symbol counts for every file of its package directory,
and a target whose files are unknown runs every tier of another row than the plan's that declares inputs.

Rule 5 misses a test that starts a program of another language or reads its source,
and rule 4 a test that reads a data file of a package it does not import.
Name such files in the tier's `input_paths`, whose patterns match as those of `gate.inert_paths` do:

```yaml
tiers:
  tier4:
    scoper: python
    input_paths: ["schema/*.json", "cmd/export/*.go"]
```

A gate key of scope `all`, such as the landing gates, runs its tiers whole and so catches what the rules miss,
bar a tier it narrows, such as one that sets `gate.tiers.<tier>.diff_only`.
Such a key narrows each tier through its own language's row, and runs a tier whole whose row narrows nothing.
In a narrowed tier's diff rules 3 and 5 do not apply:
a file in another tier's folder counts,
and a source file of another language that the row cannot place runs the tier whole.

A `lym gate test` call with no target, no words after `--` and none of the flags that pick tiers or a scope runs tier 0,
and beside it the lowest tier of each other language and folder the change touches.
Such a tier is touched too by a changed file that its `input_paths` matches.
A manual tier, `tier3` and a tmux tier are never added.
The call names the tiers it adds on stderr.

A call with explicit targets runs only the listed tiers whose language the targets hold code of,
and names each tier it skips on stderr.
Targets that hold code of no declared tier's language reach every listed tier.
In a hub whose tiers test more than one language,
a tier whose language the worktree holds no code of is skipped under any targets.

### A file in another tier's folder

A tier's folder is its `dir`, and two folders lie beside each other when neither holds the other.
A changed file in the folder of a tier beside this one counts for no test of this one in these cases:

- it is a source or build configuration file of this tier's language, and the tier whose folder holds it is of that language too;
- it is any other file, such as a data file, whatever the language of the tier whose folder holds it.

It counts after all when something in this tier's folder names it.
That is a path with `..` or a symlink that leads to it or to a directory above it,
or, for a file that is no source of this tier's language, its own base name.
It also counts when one of the row's `workspace_files`, such as a `go.work`, lies in a directory above both.
A row that lists no source extension skips none, and neither does a tier whose `dir` is the worktree root.

The call prints a line for a file it skips so.
Bound: a test that builds the path as it runs, with neither `..` nor the file's name in its text, is missed.
Name such a file in the tier's `input_paths`.
Bound: a C# project may also get a reference from a `Directory.Build.props` or `Directory.Build.targets` above it,
which is not read.
Name the referenced files in the tier's `input_paths`.

A tier's counter may belong to another row than the one language its hub lists, such as `pytest` in a hub of Go alone.
Such a tier runs whole on any change that is not inert, and the call names the language to list and the scoper to set.

What else differs between the hub's languages:

- The gate steps a row adds, such as Go's guard tests, act on the tiers of that row alone.
- A repository that holds no code of one language yet gives only the tiers of that language nothing to run.
- `lym gate red-first` runs once per language of the changed tests, through the gate key's tiers of that language.
  A language no changed file may hold a test of is left out.
  A deleted file holds no test, and an inert file counts for no language the check cannot judge.
  A red test of one language is enough for the check to pass.
  With none red, a refusal in one language fails the check,
  and changed tests of a language the check cannot judge pass the red-first gate, whatever the other languages showed.
  Such a language is one whose row has the red-first kind `none`, or one the gate key lists no tier of.
  For a row that lists no source extension, any changed file counts
  that is neither inert nor another language's code or build configuration.

## Setting up a hub of several languages

The steps are the same for two languages or more, and any of them may come first.
Run each command from the hub's prime.

1. Set the first language up by its hub doc, such as [python-hub.md](python-hub.md),
   with its `lym config preset` when it has one.
   A language with no preset needs its `gate.languages` entry and tiers set before step 2,
   since a preset makes its language the only one of a hub that has none yet.
2. Run `lym config preset <language>` for each further language.
   The language joins `gate.languages` with its build and gets a tier that names it, and the call prints the tier's name.
   Each gate key that runs the hub's lowest tier, itself or through a tier that covers it,
   then lists the new tier too, bar `upkeep` and `harden-live`.
   The other languages' builds, tiers and gate scopes stay as they are,
   bar that a tier that left its language out now names it.
   `gate.refuse_raw`, `lenses.lens_set`, `language.skills` and the rename lists gain the language's entries.
   A preset's single-value keys of other modules, such as `shuttle.deny_python`, act on the whole hub.
3. Point the new tier at the language's tests, as below.
4. Check `gate.inert_paths` by hand: no preset changes it for a further language, since it holds for the tiers of every language.
   A path belongs there only when no language's tests read it.
5. Name in each tier's `input_paths` the files its tests read that another language owns,
   as [above](#what-a-change-runs-in-each-language).

A preset run again writes the same tier anew, so set the keys of steps 3 and 5 again after it.
A tier made manual since is left as it is, and the run adds another.

A further language with no preset, such as `dotnet`, is set by hand after its hub doc:
its entry in `gate.languages` with its build, a tier with its `scoper`, that tier's number in the `tiers` of the gate keys,
and its entries in `lenses.lens_set`, `language.skills` and `gate.refuse_raw`.
Take no `tier3` for it, which is kept for a billed tier.
The second language on the list makes every tier name its own, so set both in one call:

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

The build makes what the language installs, such as a `.venv` or a `node_modules`, inside that folder,
and `lym gate red-first` finds it there.
A farm run sends the dependencies of the `uv.lock`, `package-lock.json` or `Cargo.lock`
in the folder the tier or its build runs in, or else of the nearest one above that folder in the worktree.
So several folders may each hold a lock file of one language, and each tier sends those of its own.
Bound: the farm's toolchain is still the one that resolves at the worktree root, not in the folder.
When the first language has a folder of its own too, set the `dir` of its tiers and of its build the same way.

### Mixed in one folder

Leave both tiers and builds with the same `dir`, and set each tier's `all_targets` to the directories that hold its tests.
Each runner picks its own files by name or extension, so two languages' tests may share a directory.
A changed file runs the tiers of its own language.
The `go` and `rust` rows also place a file of another language under one of their package or crate directories,
so such a change runs that package's or crate's tests too.
Name a file both languages read, such as a schema, in the `input_paths` of the tiers whose tests read it
when it lies where one of the rows would place it.

## What a row holds

A row has a `name`, a `files` group, a `gate` group, an optional `plan` group, an optional `session` group,
an optional `preset` and a `machine` block,
and either a `farm` block of its own, a `farm_from` naming the row whose block it uses, or neither.
`internal/langtable` parses it and refuses an unknown key, so a misspelt fact never reads as its zero value.
Every extension is a dot followed by lowercase letters and digits.

The `files` group:

- `source_extensions` are the extensions of the language's source files; no two rows share one.
- `runner_extensions` are the extensions of the other files the language's test runners run, such as `.js` for TypeScript.
  A repository that holds no file of either list has no code to test,
  so a gate tier of the row that takes targets runs nothing there.
  In a hub of several languages, a changed file of either list is skipped by the tiers of the other rows.
- `component_extensions`, which a row may leave out, are the extensions of the files that hold a script of the language
  beside markup, such as `.vue` for TypeScript.
  A row that narrows by import reads the imports of the files of all three lists,
  and a change to a file of the last two still runs its tiers whole.
- `fixture_dirs` are the directories whose files tests read by path.
- `tool_paths` are the directories the language's tools write to, such as a venv or a cache.
  For a row that narrows by import, a file git tracks in such a directory is source.
- `shell_guard_extensions` are the extensions of the files the shell guard refuses a shell write to.
  The guard refuses markdown, YAML, TOML and shell sources in every hub beside them.
- `script_interpreters` are the commands that run a script of the language, such as `python3`.
  Each is a lowercase letter followed by lowercase letters, digits and dashes.
  The table's top-level `unrowed_script_interpreters` key names those of the languages no row holds.
  In a hub whose languages' rows all list source extensions,
  the shell guard refuses a run session every interpreter of either list that none of those rows lists.
  Such a session analyses with lym's verbs, with jq, grep or awk, or with a helper in a language of the repository.
  A hub with a row that lists no source extension keeps every interpreter.
- `workspace_files` are the base names of the files that join projects in several folders into one build.
  A changed file below one counts for the tiers of every folder below it.
  A farm run's write to such a file never comes back.
- `build_config` names the build configuration files of the language, by `base_names` and `extensions`.
  A landing's merge fixer may not change them,
  and the fixer cap refuses `Makefile` and `gate.yaml` in every hub beside them.
  A farm run's write to one never comes back,
  and one counts as the language's own under [A file in another tier's folder](#a-file-in-another-tiers-folder).

The shell guard and the fixer cap read these lists from every row, whatever the hub's languages,
so a row adds refusals there and never removes one.
The shell guard also reads the rows of the hub's languages, for the interpreters its sessions may call.

The `gate` group:

- `scope` is the scope kind: the code that narrows a computed, `--base` or `--card` gate call to targets.
- `own_as_diff` runs a gate key of scope `own` as scope `diff`.
  A row sets it when its scope kind cannot narrow to the changed units alone.
- `card_as_diff` runs a `--card` call as the diff scope, for a scope kind that reads no plan cards.
- `test_unit` names what a narrowed share selects, as in "the scope selected no test class".
- `red_first` is the red-first kind: the code that runs a diff's changed tests of the language on the diff's base.
- `red_first_shared_build` records that the language's tests run from built output,
  so a red-first check needs the shared build of its tiers first.
  A row that leaves it false runs no shared build in the checkout of the base.
- `build_cache` is the build cache kind: the code that finds and trims the language's shared build cache.
  A trim covers the cache of each of the hub's languages.
- `extras` is the gate extras kind: the gate steps the language adds to every call that runs a tier of it.
- `counters` lists the counter kinds that read the language's test runners; no two rows list one.
  The kinds `junit` and `exit-code` read any command's run, so no row lists them.
  The gate tells by it that a tier with no scoper of its own runs another language's tests.
- `narrowing` names the source files a gate narrowed to the row's scope is trusted over.
  It names them by `extension` and `fixture_dir`, and a row without it never trusts a narrowed gate.

A row chooses no test command, counter or result format for a hub:
those stay the hub's `gate.tiers.<tier>.command`, `.counter` and `.results`.
A tier names one counter kind, whatever its language.
`internal/langtable/counters.go` declares the counter kinds, and the kinds table lists them.

## The plan group

A plan's overview names its row in `language:`, by the row's name or by its glyph alphabet's name,
so a plan written `language: csharp` names the `dotnet` row.
A plan with no `language:` names the `none` row in a hub that lists no language, and the `go` row in any other.
No glyph alphabet's name is another row's name, and no two rows share one.
Every reader compares the row a plan names, never the name it is written with.
A plan may change code of several rows under any one `language:`.
Each of its refs is judged by the row of its own file, which the source files its cards name show;
`contracts/specs/loom-plan-spec.md` gives the order.

The `plan` group, each key absent for a language whose plans have none:

- `glyph_alphabet` is quarry's name for the alphabet a plan's refs parse in.
  A row without one turns a plan's glyph checks off.
  The `typescript` row names quarry's `typescript` alphabet, whose unit is a file's repository-relative path:
  a file's self glyph is the file, and a member glyph such as `src/shop/cart.ts#Cart.add` names a declaration in it.
  The `rust` row names quarry's `rust` alphabet, whose unit is a file's repository-relative path too:
  `src/ring.rs#Ring.push` names the method `push` of an `impl Ring` block in `src/ring.rs`.
- `test_files` names the language's test files by `name_suffixes`, suffixes of a file's base name,
  `name_prefixes`, prefixes of a source file's base name,
  and `dir_suffixes`, suffixes of a directory a source file of the language sits under.
  The landing's fixer cap reads the patterns of the row a file is a source file of, or the plan's row's for another file.
  On a run with no plan it reads every row's.
  A row without patterns reads every path as a test file, and adds nothing to every row's.
  Whatever the patterns, the cap also counts as a test file a code file of any row
  under a directory with the word test, tests, spec or specs in its name, such as `MyApp.Test` or `__tests__`,
  and a snapshot file: `*.verified.*`, `*.approved.*`, `*.received.*`, `*.snap` and everything under `__snapshots__`.
- `kind` is the plan kind: the code a plan's refs of the language turn on,
  its checks beside the checks every glyph alphabet shares and the card-target seeds a test scoper starts from.
- `formatter` is the formatter kind: the code that rewrites a source file of the language to its canonical formatting.
  Once the gates of a run's row that writes code have passed, and no agent of the row edits again,
  lym formats each file the task branch changed and commits the rewrite.
  It picks the kind of the row whose source extensions hold the file's extension.
  A failed gate with no cold fixer leaves the files as the agent wrote them,
  so the agent that fixes the failure need not read them again.
  The gate's pass carries over to the formatted tree.
  That step leaves a file of any language under a `testdata` directory as it is.
  It also leaves a file that the project's ruff, prettier or Biome config excludes,
  and a C# file its `.editorconfig` marks with `generated_code = true`.
  prettier and Biome run from the worktree root.
  So prettier's exclusions are those of the `.prettierignore` there, and Biome 1's those of the config there.
  Biome 2 also applies a nested config, and ruff applies the config nearest each file.
  A file in rustfmt's `ignore` list is left alone where rustfmt applies the list, which only a nightly does.
  The files a card gate's cold fixer leaves are formatted before the gate runs again, uncommitted ones in place.
  `lym rewrite check` formats the source files of the block it checks, in place, one block of the hub at a time.
  A hub turns all three off with `gate.format: false`, set by `lym config gate --set format=false`;
  they are on by default.
  lym ships no verb that formats any file on demand:
  such a file is formatted by hand with the language's own tool, such as `gofmt` or `ruff format`.
- `import_remover` is the import remover kind: the code that removes the unused imports of a source file of the language.
  lym runs it just before the formatting, over the same files, while the hub's `gate.unused_imports.remove` is true.
  It is off by default.
  A removal is a lint fix and not formatting, so it stands only once each distinct build step of the language's tiers passes without the imports;
  a removal that does not build is put back.
  [dotnet-hub.md](dotnet-hub.md#unused-imports) sets it up for the `dotnet` row, the one row that names such a kind.
- `comments` is the comment kind: the code that tells the comments of a source file of the language from its code,
  which `lym rewrite` sizes a rewrite and checks a rewritten file by.

## The session group

`session.settings` are the `NAME=value` environment entries every agent session of a hub exports
when the row is one of the hub's languages, each name once.
Of two languages that set one name, the one whose row comes first in the table wins.
A value that opens with `~/` is exported as a path under the user's home directory.
A strand pane exports them ahead of its launch command, under the hub's `env.vars`,
so a hub value of the same name wins.
They reach the commands a session runs, and the children of a gate call on this machine,
which start from the session's environment.
A farm run drops an entry the session holds unchanged.

The `typescript` row sets `npm_config_yes=false` and `npm_config_cache=~/.npm/agent-sessions`.
A fresh task worktree holds no `node_modules` until the gate's build installs the lock,
and npx there would otherwise run whatever registry package bears the name.
With `yes` off npx fetches none unasked,
and the sessions' own cache starts with none.
[typescript-hub.md](typescript-hub.md) states the bounds.

`session.skills` are the skills that serve the language alone.
A session of a run that takes the hub's `language.skills` leaves out those of each language its task does not touch.
The task touches a language when its committed change holds a code or build configuration file of it,
when its decision record or plan names such a file, or when its plan is of the language.
The committed change is the task's own, without what a recorded merge of the parent brought in.
A word of the record or plan names a file when it holds a `/`,
or when it is the base name of a file the worktree tracks, or of one at its root or anchor.
Each session start reads this anew, so a reviewer gets the skills of what the writer changed.
A start that resumes an interrupted session instead names the skills that session was launched with.
A skill no row names, such as a hub's own, always loads.
So does the whole list when none of its skills serves a language the task touches, or when the task cannot be read.
Bound: a writer whose task names files of one language and needs a change in another starts without the other's skills.

## The preset

A row's `preset` is the hub config a new hub of the language starts from, which `lym config preset <language>` writes.
It maps each config module's name to the module's dotted keys and their values,
as `lym config <module> --set` takes them.
A mapping or a list is written whole, as one flow YAML value.
A key whose value is one scalar spells it unquoted, since a config set reads its bare text,
and the table refuses a quoted one.
Where YAML cannot hold the text unquoted, as an empty string or a text opening with `{`,
it is a `|-` block scalar.
The verb writes the modules into the hub's default layer from the prime, in the preset's order.
Each module is one committed write.
A module's write that its loader refuses stops the verb there,
so a preset holds only values every hub of the row may take.
In a hub that has another language the same preset is written as tiers beside the other's,
as [the setup above](#setting-up-a-hub-of-several-languages) says.
A value that depends on the project, such as `gate.tiers.<tier>.all_targets`,
is a common default the operator then sets.
The `python`, `typescript` and `rust` rows hold one each.
Each holds the setup its hub doc gives, [python-hub.md](python-hub.md), [typescript-hub.md](typescript-hub.md)
or [rust-hub.md](rust-hub.md).

## The machine block

A row's `machine` block lists the programs a machine needs on PATH for a hub of the language.
`lym machine setup` checks those of each of a hub's languages.
A language that needs no program, such as `none`, has an empty list.
Each program has:

- `name`, the program looked up on PATH, and `docs`, the link to its install page.
- At most one route: `apt`, a Debian package, or `install`, a shell command,
  with `bin_dir`, the directory under the home directory where the command puts the program.
- `requires`, for a program with no route: the hub fact it must meet.
  `lym machine setup` prints it and leaves it to the operator.
  The `go`, `dotnet`, `node` and `npm` programs have no route, since apt's versions do not serve every hub.
- `probe`, optional: the arguments a found program is run with;
  a found program whose probe fails reads missing.
  The copy in `bin_dir` is probed when one is there.
  A probe runs in the root directory, so no project file of the caller's directory steers it.
- `probe_env`, optional: `NAME=value` entries added to the environment of the probe's run.
  `rustfmt` sets one so that rustup 1.28.1 or later installs no toolchain during its probe.

The table refuses a program with both routes, one without `docs`, an `install` without `bin_dir`,
one with no route and no `requires`, an `apt` value that is no Debian package name,
and a `probe_env` entry that is not `NAME=value`.
It accepts a row without the block, and a test fails while a shipped row lacks it.
The farm block's `programs` and `system_packages` stay apart:
they name what a farm run executes and what a farm machine installs.

## The farm group

A row that owns a `farm` block is a farm language: a gate farm takes its tier runs.
A row with `farm_from` runs on the farm as the row it names, with that row's block, as `none` names `go`.
`farm_from` must name a row that owns a block.
A row with neither keeps its tier runs on this machine.
The farm gets the toolchain and system packages of each farm language the hub lists,
and `gate.farm.toolchains` names the further farm languages its tests need.

The `farm` block:

- `toolchain` is the toolchain kind.
- `programs` are the toolchain's programs a run finds on PATH;
  the first is the one that reports its version.
- `version_pattern` is the regular expression of a toolchain version a farm keeps a distribution of.
- `program_path` is the slash path of the first program inside a distribution.
- `run_settings` are the `NAME=value` entries every command of a farm run gets.
  A value may hold `{home}` and `{temp}`, the run's own directories, and `{root}`, the directory of the caches the run sees.
  It may also hold `{toolchain}`, the program the run uses.
- `go_flags` are appended to `GOFLAGS` of every command of a farm run.
- `prebuilds` lets a farm run ask for its program under test to be built once, before its commands.
- `system_packages` are the OS packages the farm machine needs for a hub whose farm runs the language.
  The peer link carries them into the peer setup script that `lym peer start` prints, which installs them,
  and the farm's lacking-package line names `lym peer start`.
- `dependencies` is the dependency kind.

The `python` row's block is one example: its `run_settings` set uv offline, `UV_PYTHON` through `{toolchain}`
and `UV_CACHE_DIR` inside `{temp}`.
Its `uv-lock` dependency kind's settings set `UV_FIND_LINKS` at the kind's own wheel directory among those caches.
[python-hub.md](python-hub.md) sets up a hub of the `python` row, its gate, red-first and farm.
The `typescript` row's block holds the `node-dist` toolchain and the `npm-lock` dependency kind,
and `run_settings` that set npm offline.
[typescript-hub.md](typescript-hub.md) sets up a hub of the `typescript` row, its gate, red-first and farm.
The `rust` row's block holds the `rustup` toolchain and the `cargo-lock` dependency kind,
a `run_settings` entry that sets cargo offline,
and the C compiler and library a test binary links with as `system_packages`.
[rust-hub.md](rust-hub.md) sets up a hub of the `rust` row, its gate and farm.

The farm server reads the table built into its own binary and runs exactly the rows that own a block.
A farm server of an older `lym` than the hub's refuses a language its table lacks, naming the language.

## Kinds

What a row cannot say as data sits behind a kind.
`internal/langtable` declares each concern's closed set of kinds,
and the package that owns the concern holds one registry of the code behind each, keyed by kind.
A test fails on a row's extension or build configuration name spelled as a literal anywhere else,
bar the exemptions listed in `internal/langtable/literalscan_enforcement_test.go`.

| Concern | Kinds | Registry |
|---|---|---|
| scope | `whole` narrows nothing; `go-packages`, `dotnet-projects`, `python-test-files`, `typescript-test-files` and `rust-crates` narrow to the Go packages, .NET test projects and classes, pytest test files, vitest test files or Cargo workspace crates a change reaches, the last with the crates depending on them | `scopeKinds` in `internal/gatecli/scopekind.go` |
| red-first | `none` leaves the tests unjudged; `go-overlay` runs them under an overlay of the base's production files; `dotnet-checkout` runs them in a checkout of the base; `python-checkout` runs them by node id in a checkout of the base, with the worktree's `.venv` linked in, and judges each tier run from its JUnit file; `typescript-checkout` runs the changed test files in a checkout of the base, with the worktree's `node_modules` linked in, and judges each vitest tier run from its JUnit file; both build in the worktree first when it holds no linked directory, and run no shared build in the checkout while the row's `red_first_shared_build` is false; each of the three checkout kinds runs the tests that fail on the base once more in a checkout with every change in place, and leaves a test unjudged when it does not pass there, as one that reads a file git ignores | `redFirstKinds` in `internal/gatecli/redfirst.go` |
| gate extras | `none` adds no step; `go` adds the guard step, the `//lym:only` markers, the comment lint of the row's source files and the carry-over of a green package entry | `goExtrasByKind` in `internal/gateslot/language.go` |
| build cache | `none` keeps no cache; `go` trims the go command's build cache | `trims` in `internal/buildcache/buildcache.go` |
| farm toolchain | `go-env` reads the toolchain `go env` names and keeps its build cache on the farm; `dotnet-sdk` reads the SDK `dotnet --version` names, sends that one SDK and, of the rest of the root, only the entries a .NET install consists of, installed workloads included, and sets `DOTNET_ROOT` from the program a run uses; `uv-python` reads the uv-managed CPython install the interpreter `uv python find` prints resolves into, and sends it with this machine's `uv` in its `bin`; `node-dist` reads the official Node.js tarball two levels above the resolved `node`, keeps a system node, a version manager's shim or another layout local, and sends `node` and npm's package alone, with `npm` and `npx` written as scripts that run npm's own files with that `node`; `rustup` reads the rustup toolchain directory `rustc --print sysroot` names, keeps a system rustc local, and sends it without its documentation and standard library source, with this machine's `cargo-nextest` in its `bin` | `hubToolchains` in `lymnet/farmcaller/language.go`; `serverToolchains` in `lymnet/farmserve/language.go` |
| plan | `none` runs no check of its own and seeds a `--card` scope through the plan kind of the tier's row, or, for a row whose kind is `none` too, from the files a card names by path or by a glyph whose unit is a source file of that row; `go` runs the checks that read Go source or the Go toolchain, the method signature check among them; `csharp` rebinds a re-signed C# member to its minted glyph, and a re-sign draws a batch boundary; `python` runs no check of its own and seeds a `--card` scope from the Python files and modules a card names | `planKinds` in `internal/planparser/plankind.go` |
| formatter | `none` ships no formatter; `go-format` rewrites a Go file to its go/format form in-process; `ruff-format` runs `ruff format` from the `.venv` beside the nearest `pyproject.toml` above each file that has ruff in it, else from the worktree root's, and from PATH for a project when no `pyproject.toml` above the file has a `.venv` beside it; `node-package` runs prettier, else `biome format`, whichever the worktree's `package.json` declares, from its `node_modules`, and nothing when it declares neither; `dotnet-whitespace` runs `dotnet format whitespace` in folder mode; `rustfmt` runs `rustfmt` from PATH over the crates `cargo metadata` names, in each crate's edition, and rewrites a file only when `cargo fmt` would | `formatters` in `internal/sourceformat/format.go` |
| import remover | `none` removes nothing; `dotnet-style` runs `dotnet format style` for `IDE0005` alone, once per project that holds one of the files | `removers` in `internal/unusedimports/remover.go` |
| comments | `none` reads no comment; `go` reads Go with the standard library; `csharp`, `python`, `typescript` and `rust` read their language by its tree-sitter grammar | `commentReaders` in `internal/rewriteengine/comments.go` |
| farm dependencies | `none` names none; `go-sum` sends the module versions of the go.sum of each module of the worktree into the farm's module cache; `nuget-lock` sends the NuGet packages that the lock and assets files of the projects a run reaches name, and those of their command-line tool references, with what the packages of a restore without a lock file depend on, into the farm's global packages folder; `uv-lock` sends the wheels that fit the farm of the registry packages an install from the run's `uv.lock` reaches, fetched from the lock's URLs, into the farm's flat wheel directory; `npm-lock` sends the registry tarballs of the run's `package-lock.json` that an install on the farm takes, fetched from the lock's URLs and checked against its SHA-512, into an npm cache's content directory by digest, and gives each run its own npm cache linked to it; `cargo-lock` sends the crates.io crates of the run's `Cargo.lock`, fetched from crates.io, checked against the lock's SHA-256 and unpacked, into a cargo directory source, and gives each run a cargo home whose config replaces crates.io with links to the crates of the run's `Cargo.lock` that the farm holds whole | `dependencyLayouts` in `lymnet/farmlang/layout.go`; `hubDependencyKinds` in `lymnet/farmcaller/language.go`; `serverDependencyKinds` in `lymnet/farmserve/language.go` |
| counter | a hub's tier names the kind, and a row lists those of its test runners; `go-json` reads `go test -json` events; `vstest` reads VSTest's console summaries, or its TRX files with `results: trx`; `pytest` and `vitest` read the JUnit XML file their tier asks for with `results: junit`; `nextest` reads the JUnit XML file cargo-nextest writes with `results: junit`, under a profile the gate declares in a tool config file, which a farm run's request carries for the farm to write; `junit` reads the JUnit XML file any command writes at `{results_file}`, with `results: junit`; `exit-code` goes by any command's exit code and counts no test | `counterKinds` in `internal/gatecli/counterkinds.go` |

## Adding a language

1. The row in `languages.yaml`: its files facts, and for each concern a row names, the kind that fits.
   The kinds `whole` and `none` serve a concern where no kind narrows or runs anything for the language.
2. A kind per concern, each in that concern's registry, unless a declared kind fits:
   scope, red-first, gate extras, build cache, plan, formatter, import remover, comments
   and, for a language a farm runs, a toolchain kind and a dependency kind.
   [Adding a kind](#adding-a-kind) says how.
3. A language whose plans carry glyphs names the alphabet quarry supplies for it, and its test-file patterns.
   A new alphabet also needs its entry in `alphabetCodes` in `internal/planglyph/alphabet.go`:
   how a head's owner reaches quarry, how a rename and a re-sign head are derived and judged,
   how a rejected handle is worded, how comments are told from code,
   and what keeps a declaration's lines from moving on their own.
   A test fails while an alphabet the table names has none.
4. A counter kind, in `internal/langtable/counters.go` and `counterKinds` in `internal/gatecli/counterkinds.go`,
   when no declared counter of a language reads the language's test runner.
   The row lists the counter in `counters`.
   A language whose runner can write a JUnit XML file needs none at first: its tiers may take `junit`,
   which cannot run one named test of a `tier3` that is not billed.
5. A lens set: a language layer of the review lenses, a file under `internal/lenses/sets/`
   named for the row by its name or its glyph alphabet's name.
   A hub picks it with `lenses.lens_set`, alone by its name or in a list with those of the hub's other languages.
   In a list each layer's lenses cover only files of its row's source extensions.
   A test fails while a row that lists source extensions has none.
6. A hub doc under `docs/languages/`, such as [python-hub.md](python-hub.md), that sets a hub of the row up.
   It covers the scoper, the build step, the tiers, red-first and the farm.
7. The row's `preset`, holding the doc's config so `lym config preset` writes it.
   `TestApplyPreset` in `internal/configcli` names each row with a preset and checks the hub config it writes.
   It also adds every preset to a hub of each row of the table, with no edit for a new row.
8. The row's `machine` block, naming the programs a hub of the row needs on this machine.
9. The row's `session.skills`, naming the skills that serve the language alone, the ones its preset lists among them.

A language a farm runs also needs a `farm` block,
and its facts in `ShippedFarmLanguages` in `lymnet/testkit/netkit/languages.go`.
The hub then lists the row in `gate.languages`, and each tier of the language names it in `gate.tiers.<tier>.scoper`.
The row works beside every other with no further code: the gate's tests judge a change in a hub of each row of the table
that holds a tier of every row.

## Adding a kind

A new kind is a new name in its concern's list in `internal/langtable`,
and a new entry in that concern's registry.
Each registry's package holds a test that fails while a declared kind has no entry.
A farm kind's code spans both ends of a farm run, so it has a registry in each farm package that holds code for it.
A new farm toolchain or dependency kind is also named in `lymnet/farmlang/farmlang.go`.
