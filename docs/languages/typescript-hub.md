# Setting up a TypeScript hub

This guide sets a hub up so that a card, batch or diff gate tests only the vitest files a change reaches,
red-first judges a `bug` run on the base's code, and the farm can take the tier runs.
lym's side of a TypeScript hub is the language table's `typescript` row in `internal/langtable/languages.yaml`.
The hub's side is its `gate.yaml`, `language.yaml`, `lenses.yaml` and `shuttle.yaml`.
The operator sets them from the prime, and lym writes them only when asked, through the preset below.
lym supports one setup: an npm project tested by vitest,
with a `package-lock.json` at the worktree root or in the folder the tier and its build name as `dir`.
Another package manager or test runner is outside this setup.

## The preset

`lym config preset typescript`, run from the hub's prime, writes this guide's setup into the hub's config:
`gate.languages` with the build step, the `tier0` tier, `gate.gates.weave` at scope `diff`, `gate.inert_paths`,
`gate.refuse_raw`, `lenses.lens_set` and `language.skills`.
The other gate keys keep the template's tiers and scopes,
which are the ones [below](#inert-paths-and-gate-keys) recommends.
Each key the preset names replaces the value the hub file held, and each module's write is committed as a `--set` is.
Set the tier's `gate.tiers.tier0.all_targets`, which the preset writes as `src tests`,
to the directories that hold the project's tests.
The preset sets no farm key, since a hub sends tier runs to a farm only once [the farm](#the-farm) is paired.
In a hub that has another language it adds a tier instead,
as [the languages page](README.md#setting-up-a-hub-of-several-languages) says.

## The typescript scoper

A computed, `--base` or `--card` scope of a tier of the `typescript` row is the vitest test files a change can reach.
A tier is of that row when `gate.languages` lists `typescript` alone or the tier's `scoper` names it.
`internal/typescriptimpact` reads the imports, and `internal/importimpact` derives the test files from them.
It runs no compiler and no vitest, and reads no vitest configuration.
The row's source files are `.ts`, `.tsx`, `.mts` and `.cts`, and a `.d.ts` file is a `.ts` file.
Imports are also read from `.js`, `.jsx`, `.mjs`, `.cjs`, `.vue` and `.svelte` files,
so a changed source file selects a test that reaches it through one of them.
A change to such a file itself runs the tier whole.
A test file is one whose name ends in `.test` or `.spec` and a source extension, vitest's default.
The derivation reads the string specifiers of `import ... from`, `export ... from`, a side-effect `import '...'`,
and the literal first argument of `import(...)`, `require(...)`, `vi.importActual(...)` and `vi.importMock(...)`.
A file that calls `import.meta.glob(...)` imports every file below the directory its pattern names before a wildcard.
A relative specifier resolves as TypeScript's `bundler` module resolution does,
and a bare specifier that matches a `paths` pattern of the tier's `tsconfig.json` resolves through its targets.
With `baseUrl` set, a bare specifier also resolves against it.
A bare specifier that names no file either way is a package.
The closure starts from the changed source files and adds every file that imports one in the set.
A test file in the closure is selected.
A narrowed tier run renders `{targets}` as the selected files' paths relative to the tier's `dir`.
A `--card` scope starts from the files the plan's cards name by path or by a glyph, whose unit is the file's path.

A change the derivation cannot reason about runs whole, naming the reason on stderr, as in these cases:

- a changed `package.json`, `tsconfig.json` or runner configuration,
  which is `vitest.config.*`, `vite.config.*` or `vitest.workspace.*`;
- a changed file below a `__mocks__` directory;
- a `tsconfig.json` chain of the tier that extends a package or names a file the reader cannot read;
- a `tsconfig*.json` in the tier's `dir` or below it that sets `paths` or `baseUrl`, beside the tier's own chain;
- a `package.json` at the worktree root, in the tier's `dir` or below it that sets `imports` or `workspaces`,
  sets both `name` and `exports`, or has a `file:` or `link:` dependency;
- a `package.json` below the tier's `dir` that sets `main`, `module` or `exports`.

A diff whose paths are all inert is the empty scope, and one that selects no test file runs no test.
In a hub of several languages, a changed source file of another one is skipped, as [the languages page](README.md#what-a-change-runs-in-each-language) says.
So is a file in [another tier's folder](README.md#a-file-in-another-tiers-folder) that nothing in the tier's own names.
A tier that a gate key of scope `all` narrows runs whole on such a file instead.
The scope `own` runs as scope `diff`.

Bound: the closure misses a file reached only through a computed specifier or a vitest `setupFiles` entry,
a file that only a file below a `__mocks__` directory imports, a file a test reads by path, a test file outside the row's names,
a file named by the `src` attribute of a component's `<script>`,
a file reached only through a file of another extension, such as `.astro` or `.mdx`,
and an alias declared only in Vite's `resolve.alias`.
The landing gates run the whole suite, which catches what the closure misses.

## The install and the build step

Each worktree keeps one `node_modules`, made by `gate.languages.typescript.build` with npm from `package-lock.json`.
Every vitest tier reaches it through `gate.tiers.<tier>.shared_build` set to true.
The build installs the lock and then type checks:

```yaml
languages:
  typescript:
    build:
      about: install the lock into node_modules when it changed, then type check
      command: "{ [ -f node_modules/.package-lock.json ] && [ ! package-lock.json -nt node_modules/.package-lock.json ] && [ ! package.json -nt node_modules/.package-lock.json ]; } || npm ci --ignore-scripts && if npx tsc --showConfig | grep '^    \"references\": ' >/dev/null; then npx tsc -b --force; else npx tsc --noEmit; fi"
      timeout_min: 10
```

Gate calls of one worktree with different words run side by side,
and `npm ci` removes `node_modules` before it installs.
The guard in front of `npm ci` therefore skips the install while neither `package.json` nor `package-lock.json`
is newer than `node_modules/.package-lock.json`, which npm writes as it installs.
So a call whose `package.json` and lock did not change keeps the installed `node_modules`,
and never deletes the packages a concurrent call of the worktree reads.
`package.json` is in the guard so that a `package.json` out of step with the lock
fails `npm ci` on this machine as it does on the farm.
`--ignore-scripts` keeps every package's install script from running.

The type check sits in the build because vitest strips types, so a type error fails no test.
It reads the `tsconfig.json` of the build's folder, so keep `typescript` and `vitest` in the project's dependencies.
When that config has `references`, as in Vite's template, the check is `npx tsc -b --force`,
which checks the referenced projects too.
Without `--force`, TypeScript 5 skips a project whose own files did not change,
also when an installed dependency's types did.
Otherwise it is `npx tsc --noEmit`, which follows no reference.

`tsc -b` writes a `.tsbuildinfo` file for each project it checks, also one with `noEmit`,
and JavaScript and declaration files for a project without `noEmit`.
Set `noEmit` in the root config and in each project that only a root with `"files": []` references,
as in Vite's template.
A project referenced by a config that has files of its own must be `composite` and may not set `noEmit`,
so give it an `outDir`:
without one, the JavaScript lands beside its source, where vitest can load it in the source's place.
Ignore these files in git, as below, since a new `.d.ts` file git does not ignore counts as a changed source file.

vitest 5 skips only `node_modules` and `.git` by default,
so a test file in a project with an `outDir` can also run as its compiled copy,
and the copy of a deleted test stays.
Add the `outDir`, such as `**/dist/**`, to `test.exclude` in the vitest configuration,
beside vitest's own defaults (`configDefaults.exclude`).

Every agent session of the hub exports `npm_config_yes=false` and `npm_config_cache=~/.npm/agent-sessions`,
the `typescript` row's session settings, so that npx runs no registry package the project does not hold,
within the bounds below.
With `yes` off npx fetches no package unasked, but it runs one an earlier npx left under `_npx` in its cache,
so sessions use a cache of their own, which starts with no such install.
A fresh task worktree holds no `node_modules` until its first gate call runs the build:
there `npx tsc` fails with `canceled`, rather than running the unrelated `tsc` package.
A session type checks its work by running a gate call, whose build installs the lock and type checks.

Bound: the sessions' cache starts empty, so the first install on a machine downloads every package again.
It also replaces a cache location an npmrc file sets.
An `npm_config_cache` in `env.vars` moves it, and npx then runs whatever that cache holds under `_npx`.

Bound: a package a session fetches with `npx --yes` stays in the sessions' cache,
and a later bare npx of its name runs it.

Bound: a bare npx of a tool the project does not hold fails in a session even when `~/.npm` already holds it,
as for an MCP server started that way.
`npx --yes` fetches it into the sessions' cache.

Bound: npx still runs a tool installed globally, or in a `node_modules` of a directory above the worktree.

Bound: a change of `package-lock.json` or `package.json` while another gate call of the worktree runs
reinstalls under that call.
The install removes the `node_modules` the running call reads, so its vitest tiers fail.
A red-first check running then can read a test file that fails to load as red, so the check can pass falsely.
Run the gate again once the install ends.

Bound: `tsc -b --force` writes the output of a project without `noEmit` again in every build,
also in one of a concurrent call of the worktree.
A vitest run that reads that output meanwhile can find a file half written, and fail.

Bound: a vitest tier without `gate.tiers.<tier>.shared_build` set to true gets no `node_modules` on the farm,
and fails there.

A tier placed on this machine runs the build in the worktree, which makes the `node_modules` the tiers read.
A tier placed on the farm runs it in the farm run's tree instead, as [the farm](#the-farm) describes,
so the worktree gets no `node_modules` from that call.
On a hub whose vitest tiers run on the farm,
the worktree's `node_modules` comes from red-first's own build in the worktree,
or from a tier run placed on this machine.

Keep the tool output out of git:

```
node_modules/
coverage/
.vitest/
*.tsbuildinfo
dist/
```

`dist/` stands for the `outDir` of the projects `tsc -b` writes output for.
The typescript row's `tool_paths` name the first three directories, at any depth.
A file in one that git does not track is no change of the scope.
A farm's stray-file check counts a new file there unless git ignores it.
A file git tracks there is source, such as one in a folder `src/coverage`:
a change to it selects the tests that import it.
A new file there counts once it is added to git,
so anchor the ignore pattern, as in `/coverage/`, when a source folder shares the name.
A card's own target counts before it is added.

## Tiers

A tier runs vitest through npm's `npx`, with `gate.tiers.<tier>.counter` vitest and `gate.tiers.<tier>.results` junit.
Its `dir` is vitest's root:
the directory that holds the vitest configuration, or `package.json`'s directory when none does.

```yaml
tiers:
  tier0:
    about: the vitest suite
    command: npx vitest run {targets} {args}
    all_targets: src tests
    counter: vitest
    results: junit
    shared_build: true
    dir: .
    timeout_min: 20
```

`gate.tiers.<tier>.all_targets` is what a whole run puts in `{targets}`,
as filters that vitest matches against test file paths.
List the directories that hold the project's tests.
After a whole run the call names on stderr the directories of test files that no declared tier's filters match,
with the `lym config gate` call that adds them.
For a path that holds a space, the line names the key to change instead.

`gate.tiers.<tier>.results` junit makes the gate put `--reporter=default --reporter=junit --outputFile.junit=<file>`
at the front of the tier's `{args}`, so vitest writes the JUnit file and keeps its console output.
The gate then reads the run's counts and failed tests from that file.
A call whose own words hold `--outputFile` is refused, since the gate owns the option.
A narrowed scope's invocation also gets `--passWithNoTests`,
so a share the tier's include globs do not match passes with zero tests.
On this machine the call then names the share's files on stderr.
A whole run that finds no test passes only while the tier's `dir` holds no file named as a test,
as in a new project; otherwise it fails, since its targets then match none of the test files.

The gate also puts `--allowOnly=false` there, so a leftover `it.only` fails the run.
vitest by itself refuses the mark only where `CI` is set.
A call that focuses a test names it with `-t` after `--` instead.

The tier fails when its command exits 0 over a JUnit file that records a failure,
as a command that runs a report step after vitest can.
Bound: from vitest 5 on, that file records unhandled errors too,
so `dangerouslyIgnoreUnhandledErrors` does not keep them from failing the tier.

Bound: vitest writes no reason for a skipped test into the file,
so a test that skips on the farm for a program the farm lacks is not run again on this machine.

A tier with more than one invocation stays on this machine.

## Red-first

Under the typescript scoper `lym gate red-first` runs, in a checkout of the merge base,
the test files the diff adds or changes and the working tree still holds.
It runs them once per tier of the gate key that holds `{targets}` and has counter `vitest`.
A tier takes the changed files under its `dir`, relative to it, and a tier whose `dir` holds none runs nothing.

The checkout keeps the head's text of each changed test-side file:
a test file, or any file under a directory named `test`, `tests`, `__tests__`, `__snapshots__` or `__mocks__`.
Every other changed file keeps the base's text.
The worktree's `node_modules` is linked into the checkout, from the worktree root and from each tier's `dir`.
When neither the worktree root nor a tier's `dir` holds a `node_modules`,
as in a fresh worktree of a hub whose vitest tiers run on the farm,
the check first runs each distinct build step of the key's tiers that run the tests,
once in the worktree, on this machine, and then links.
A tier's step is its own `gate.tiers.<tier>.build`, or else `gate.languages.typescript.build`.
When some of those directories hold a `node_modules`, it runs only the own build of each such tier
that has a changed test file under its `dir`, while neither that `dir` nor the worktree root holds one.
A build that fails, or builds that leave no directory with a `node_modules`,
fail the check with exit 1 and name the way forward.
So does a hub that declares no build step to make one, and the check names the build to declare.
The check runs no build step in the checkout itself:
the row's `red_first_shared_build` is false, so the shared build does not run there and `tsc` never judges the base.

The tier's JUnit file names each test case's `classname` and each test suite from vitest's root.
The check joins each name to the tier's `dir` before it matches it with the diff's worktree-relative paths.
The judgement runs in order:

1. A tier run that wrote no readable JUnit file judged none of its tests, and the check fails.
2. A failed or errored test case of a changed file, or a test suite of it that records a failure or an error, is red.
3. A changed file no test case ran is unjudged.
4. Any other run is green.

Bound: a test file that fails to load reads unjudged when vitest records it
neither as a test case nor as a failing suite.
So a fix whose new test imports a module only the fix adds may read unjudged.

Bound: a tier whose vitest root differs from its `dir`, through a config `root`, `test.projects` or a workspace file,
gets no judged red-first.
Its names do not match the joined paths, and the check reads unjudged and names vitest's root as the cause.

Bound: the checkout lacks every file git ignores, such as a local settings file.
A test file that is red on the base runs once more there with every change in place,
and reads unjudged, not red, when it does not pass.

Bound: a test file that only edits old tests which still pass on the base reads green, as on any kind.

## Inert paths and gate keys

`gate.inert_paths` lists glob patterns of files no test reads, as on any hub:

```yaml
inert_paths: ["*.md", "docs/*"]
```

The recommended keys keep the whole suite to the landing gates:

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

## Refusing raw test runs

```yaml
refuse_raw: ["vitest", "npx vitest"]
```

With `gate.refuse_raw` listing them, the shell guard refuses an agent's raw vitest run
and steers the agent to `lym gate test`.

## Skills

A TypeScript hub's code-writing and reviewing roles load the TypeScript skills through `language.skills`,
after the skills their own roles name:

```yaml
skills: [scribe:typescript-code, scribe:typescript-testing]
```

The scribe plugin ships them, beside its Go, Python and C# sets:
one for TypeScript code and its TSDoc comments, and one for vitest tests.

## Lenses and rename tools

`lenses.lens_set: typescript` picks the TypeScript language layer of the review lenses.
It replaces the base entries named `error-handling`, `test-gaps`, `performance`, `api-design` and `concurrency`
with TypeScript's.
The key is a guard key of the base file, set from the prime:

```
lym config lenses --layer default --set lens_set=typescript
```

A hub of several languages lists their sets, as in `--set 'lens_set=[go, typescript]'`.

No rename tool ships for TypeScript.
`language.rename_tools` stays empty, which means no tool, so a plan with a symbol Rename pair is refused.
A hub that wants one lists it there with the command that runs it, as [python-hub.md](python-hub.md) does for rope.

## The farm

A TypeScript hub's tiers run on a gate farm set up as [gate-farm.md](../guides/gate-farm.md) describes,
with the farm user `lymfarm`.
A TypeScript tier of a hub of several languages goes to the farm the same way.
A hub that does not list `typescript` in `gate.languages` may name it in `gate.farm.toolchains`.
Either hub's other runs get Node and npm too, with the tarballs of the worktree's lock.

The farm's toolchain is an official Node.js Linux distribution, the `node-dist` kind.
The farm listener reads it from the `node` program on `PATH` where the hub's gate calls run,
followed through its links to the distribution two levels above it.
Put on `PATH` the `bin` directory of an official tarball from nodejs.org, or the node that nvm or fnm installs from one.
A system node under `/usr` or `/usr/local`, a version manager's shim,
or a directory not laid out as the tarball is no toolchain a farm can be sent.
The toolchain's version is what `node --version` prints, such as `v20.11.1`.
The farm is sent `node` and npm's package alone.
`npm` and `npx` are written there as scripts that run npm's own files with that `node`.
The farm machine shares the hub's architecture.

A run's dependencies are the registry tarballs of its `package-lock.json`, of `lockfileVersion` 2 or 3,
that an install on the farm takes.
That is the `package-lock.json` of the folder the tier or its build runs in,
or else the nearest above it in the worktree.
These are the entries installed below a `node_modules` directory at any depth,
bar links, packages that another package's tarball bundles,
and packages whose `os`, `cpu` or `libc` excludes Linux with glibc on the hub's architecture.
lym fetches each tarball from the URL the lock names, checks it against the lock's SHA-512,
keeps it in `.lym/farm/fetched/npm-lock` in the hub, and sends a farm those it lacks.
The farm never reaches a registry.
Each run gets its own npm cache, named by `npm_config_cache`, whose content directory links to the farm's tarballs.

The farm runs no install step of its own.
A tier with `shared_build` set to true runs its build step in the farm run's tree,
and its `npm ci` installs offline from the run's npm cache.
`npm_config_offline` is true in every farm run.
The farm keeps the tree a passing build left, so the call's later runs there skip the build.

Bound: the build runs `npm ci --ignore-scripts`, on the farm as locally.
So a package that needs an install script does not work, such as one that builds a native module or downloads a binary.

These keep a TypeScript tier run on this machine, naming the reason on stderr:

- no readable `package-lock.json` in the tier's folder or above it, or one of `lockfileVersion` 1;
- a lock entry from git, a file or any source other than an `https` registry URL, or one with no SHA-512 integrity;
- a link in the lock to a folder outside the worktree, such as a `file:../shared` dependency;
- a registry that refuses a tarball's fetch as unauthorized or forbidden,
  since the gate call fetches with no credentials;
  the line names the lock entry and the registry's host;
- a worktree whose `node` is no `node-dist` toolchain, which the line names with the way forward.

The vitest JUnit file comes back from the farm when it is at most 32 MiB.
A larger one leaves the farm attempt with no verdict, and the tier runs again as after any attempt with none.
`beam.gate_host: local` keeps every call's runs on this machine,
as does `gate.tiers.<tier>.farm` false on each vitest tier.
`--host farm`, and an `upkeep` gate call with no `--host`, override both.
The two settings are set from the prime, and `--host local` keeps one call's runs here.
