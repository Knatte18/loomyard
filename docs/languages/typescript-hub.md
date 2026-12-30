# Setting up a TypeScript hub

This guide sets a hub up so that a card, batch or diff gate tests only the vitest files a change reaches,
red-first judges a `bug` run on the base's code, and the farm can take the tier runs.
The hub's side is its `gate.yaml`, `language.yaml`, `lenses.yaml` and `shuttle.yaml`,
which the operator sets from the prime.
lym supports one setup: an npm project tested by vitest,
with a `package-lock.json` at the worktree root or in the folder the tier and its build name as `dir`.

## The preset

`lym config preset typescript`, run from the hub's prime, writes this guide's setup into the hub's config,
replacing the value of each key it names.
Set `gate.tiers.tier0.all_targets`, which it writes as `src tests`, to the directories that hold the project's tests.
It sets no farm key.
For a hub that has another language, see [the languages page](README.md#setting-up-a-hub-of-several-languages).

## The typescript scoper

A computed, `--base` or `--card` scope of a tier of the `typescript` row is the vitest test files a change can reach,
derived from the imports in `.ts`, `.tsx`, `.mts` and `.cts` source, `tsconfig.json` `paths` and `baseUrl` included.
It runs no compiler and no vitest, and reads no vitest configuration.

- Imports are also read from `.js`, `.jsx`, `.mjs`, `.cjs`, `.vue` and `.svelte` files,
  but a change to such a file itself runs the tier whole.
- `vi.importActual(...)` and `vi.importMock(...)` count as imports.
  `import.meta.glob(...)` imports every file below the directory its pattern names before a wildcard.
- A test file is one whose name ends in `.test` or `.spec` and a source extension.
- A narrowed run takes only the files that a filter of the tier's `all_targets` matches,
  and a tier left with none counts as one whose change selects no test.
  A narrowed run names on stderr each changed file for which the tier runs no test, and the call that runs the tier whole.
- A tier whose files would make the command too long for the system runs whole, naming the reason on stderr.

A change runs whole, naming the reason on stderr, in cases such as:

- a changed `package.json`, `tsconfig.json`, `vitest.config.*`, `vite.config.*` or `vitest.workspace.*`;
- a changed file below a `__mocks__` directory;
- a tier's `tsconfig.json` chain that extends a package or names an unreadable file;
- another `tsconfig*.json` in or below the tier's `dir` that sets `paths` or `baseUrl`;
- a `package.json` at the worktree root, in the tier's `dir` or below it that sets `imports` or `workspaces`,
  sets both `name` and `exports`, or has a `file:` or `link:` dependency;
- a `package.json` below the tier's `dir` that sets `main`, `module` or `exports`.

In a hub of several languages, see also [what a change runs](README.md#what-a-change-runs-in-each-language)
and [a file in another tier's folder](README.md#a-file-in-another-tiers-folder).

Bound: the scope misses a file reached only through a computed specifier or a vitest `setupFiles` entry,
a file that only a file below a `__mocks__` directory imports, a file a test reads by path,
a test file outside those names,
a file named by the `src` attribute of a component's `<script>`,
a file reached only through a file of another extension, such as `.astro` or `.mdx`,
and an alias declared only in Vite's `resolve.alias`.
It reads the files below the tier's `dir` alone, so it also misses an import chain that leaves `dir` and comes back.
The landing gates run the whole suite, which catches these.

## The install and the build step

Each worktree keeps one `node_modules`, made by `gate.languages.typescript.build` from `package-lock.json`.
Every vitest tier reaches it through `gate.tiers.<tier>.shared_build` set to true;
without it a tier gets no `node_modules` on the farm and fails there.
The build installs the lock and then type checks, since vitest strips types:

```yaml
languages:
  typescript:
    build:
      about: install the lock into node_modules when it changed, then type check
      command: "{ [ -f node_modules/.package-lock.json ] && [ ! package-lock.json -nt node_modules/.package-lock.json ] && [ -z \"$(find . -name node_modules -prune -o -name package.json -newer node_modules/.package-lock.json -print)\" ]; } || npm ci --ignore-scripts && if npx tsc --showConfig | grep '^    \"references\": ' >/dev/null; then npx tsc -b --force; else npx tsc --noEmit; fi"
      timeout_min: 10
```

Keep the guard in front of `npm ci`:
`npm ci` removes `node_modules`, which a concurrent gate call of the worktree may be reading.
The guard skips the install while neither `package-lock.json` nor any `package.json` outside `node_modules`
is newer than the last install.
Every `package.json` is in it so that one out of step with the lock, a workspace member's included,
fails `npm ci` on this machine as it does on the farm.
`--ignore-scripts` keeps every package's install script from running,
so a package that needs one, such as a native module, does not work.
Keep `typescript` and `vitest` in the project's dependencies.

The type check reads the `tsconfig.json` of the build's folder.
When that config has `references`, as in Vite's template, the check is `npx tsc -b --force`,
which checks the referenced projects too.
Without `--force`, TypeScript 5 skips a project whose own files did not change,
also when an installed dependency's types did.
`tsc -b` writes a `.tsbuildinfo` file for each project,
and JavaScript and declaration files for a project without `noEmit`:

- Set `noEmit` in the root config and in each project that only a root with `"files": []` references.
- A project referenced by a config that has files of its own must be `composite` and may not set `noEmit`.
  Give it an `outDir`, or the JavaScript lands beside its source, where vitest can load it in the source's place.
- Add the `outDir`, such as `**/dist/**`, to `test.exclude` in the vitest configuration,
  beside vitest's own defaults (`configDefaults.exclude`), since vitest 5 otherwise also runs the compiled tests there.
- Keep these files out of git, as below, since a new `.d.ts` file git does not ignore counts as a changed source file.

Agent sessions export `npm_config_yes=false` and `npm_config_cache=~/.npm/agent-sessions`,
so that npx runs no registry package the project does not hold.
A fresh task worktree holds no `node_modules` until its first gate call,
so `npx tsc` fails there with `canceled`; a session type checks by running a gate call.

Bound:

- The sessions' cache starts empty, so the first install on a machine downloads every package again.
- It replaces a cache location an npmrc file sets; an `npm_config_cache` in `env.vars` moves it,
  and npx then runs whatever that cache holds under `_npx`.
- A package a session fetches with `npx --yes` stays in the cache, and a later bare npx runs it.
- A bare npx of a tool the project does not hold fails in a session, such as one that starts an MCP server.
- npx still runs a tool installed globally, or in a `node_modules` above the worktree.
- The guard also counts a `package.json` a build writes, such as one `tsc -b` copies into an `outDir`,
  so every build of such a project installs again.
- The guard compares modification times,
  so a workspace member's folder moved with `mv`, or added with its old times kept, does not make it install,
  and the lock left out of step then fails only in a fresh worktree or on the farm.
- A change of `package-lock.json` or a `package.json` while another gate call of the worktree runs
  reinstalls under that call, so its tests fail,
  and a red-first check then running can pass falsely.
  Run the gate again once the install ends.
- `tsc -b --force` writes the output of a project without `noEmit` again in every build,
  so a vitest run of a concurrent call of the worktree that reads it can find a file half written, and fail.

A tier run on the farm installs in the farm's tree, so it leaves the worktree with no `node_modules`.

Keep the tool output out of git:

```
node_modules/
coverage/
.vitest/
*.tsbuildinfo
dist/
```

`dist/` stands for the `outDir` of the projects `tsc -b` writes output for.
A tracked file in a folder of one of these names, such as `src/coverage`, is source.
Then anchor the ignore pattern, as in `/coverage/`, so a new file there can be added.

## Tiers

A tier runs vitest through `npx`, with counter `vitest` and results `junit`.
Its `dir` is vitest's root:
the directory that holds the vitest configuration, or `package.json`'s when none does.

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

- `all_targets` are filters that vitest matches against test file paths.
  After a whole run the call names on stderr the directories of test files that no tier's filters match,
  with the call that adds them, or the key to change for a path that holds a space.
- A call whose own words hold `--outputFile` is refused, since the gate owns the option.
- A narrowed share the include globs do not match passes with zero tests, and a call on this machine names its files.
- A whole run that finds no test fails, unless the tier's `dir` holds no file named as a test, as in a new project.
- A leftover `it.only` fails the run, since the gate sets `--allowOnly=false`.
  To focus a test, name it with `-t` after `--`.
  A call whose `-t` or `--testNamePattern` matches no test in any tier it runs fails.
- The tier fails when its command exits 0 over a JUnit file that records a failure.
  From vitest 5 on that file records unhandled errors too,
  so `dangerouslyIgnoreUnhandledErrors` does not keep them from failing the tier.
- vitest writes no reason for a skipped test,
  so one that skips on the farm for a program the farm lacks is not run again on this machine.
- A tier with more than one invocation stays on this machine.

## Red-first

`lym gate red-first` runs, in a checkout of the merge base,
the test files the diff adds or changes and the working tree still holds,
once per tier of the gate key that holds `{targets}` and has counter `vitest`, over the files under its `dir`.
A test file counts as changed too when it imports a changed test-side file, directly or through others,
such as a helper that holds a table of cases.

The checkout keeps the head's text of each changed test-side file:
a test file, or any file under a directory named `test`, `tests`, `__tests__`, `__snapshots__` or `__mocks__`.
It keeps the head's text too of a changed source file elsewhere that serves tests alone, such as `src/test-utils.ts`:
a word of its path opens with `test`, and only test-side and other such files import it.
When the diff changes no other production code, such a file is what the diff fixes, and it takes the base's text.
Production code there is a source file that is neither test-side nor such a file,
or another file that is not test-side, inert, Markdown or another language's code or build configuration.
Every other changed file keeps the base's text.
No type check judges the base.

The checkout gets a `node_modules` with a link to each package of the worktree's,
at the worktree root, in each tier's `dir` and beside every tracked `package.json`.
A package that is a link to a folder of the worktree, as npm makes for a workspace member,
leads to the checkout's own folder, so a test that imports the member runs the base's code.
When the worktree has no `node_modules`, the check first runs the build step in the worktree.
It fails with exit 1 when a build fails or leaves no `node_modules`,
or when the hub declares no build step, in which case it names the build to declare.

A failed test case or suite of a changed file is red, and a changed file no test case ran is unjudged.
A tier run with no readable JUnit file fails the check.
A run that fails with no failed test, as for an unhandled rejection, may still show the bug:

- It makes every changed file it ran red when a test case names each changed file under the tier's `dir`.
- It judges none of them when it held a test file the change does not touch.
- The run with every change in place follows this rule only for the files that the rule made red on the base.
  It also takes the changed files that such a run on the base held without running a test of them.

Bound:

- A test file that fails to load may read unjudged, as when a new test imports a module only the fix adds.
- A tier whose vitest root differs from its `dir`, through a config `root`, `test.projects` or a workspace file,
  reads unjudged.
- A workspace member whose entry point is a file git ignores, such as one below `dist/`, has none in the checkout.
  A test that imports it reads unjudged.
- A third-party package that imports a workspace member gets the worktree's, so it runs the head's code.
- The checkout lacks every file git ignores, such as a local settings file.
  A test file that is red on the base runs once more there with every change in place,
  and reads unjudged, not red, when it does not pass.
- A change that only edits old tests which still pass on the base reads green.
- A test file does not count as changed for a helper its import reaches only through a workspace package's name,
  through a `package.json` `imports` subpath,
  or through a `tsconfig` file other than the root `tsconfig.json` and the files it extends.
  Nor does it for a vitest `setupFiles` entry, which no test file imports.
- A tree in which an import may stay unresolved has no file that serves tests alone:
  one with a `tsconfig` file that sets `paths` or `baseUrl`,
  other than the root `tsconfig.json` and the files it extends,
  or one whose `package.json` sets `workspaces` or `imports`.
  A helper outside the test directories takes the base's text there, and a test that needs its change counts as red.
  What a package's configuration sets, for a `tsconfig` file that extends it, is not read.

## Inert paths and gate keys

`gate.inert_paths` lists glob patterns of files no test reads; the preset sets `["*.md", "docs/*"]`.
A matched file in a test folder, or one that code names, [counts all the same](README.md#inert-files-a-test-may-read).
The preset sets `gate.gates.weave` to scope `diff`, and the template's other keys keep the whole suite
to the landing gates.

## Refusing raw test runs

The preset sets `gate.refuse_raw` to `["vitest", "npx vitest", "npm test", "npm t", "npm run test"]`,
so the shell guard refuses an agent's raw vitest run and steers it to `lym gate test`.
It refuses one through `npm exec`, `pnpm` or `yarn` too,
and lets one with `--help` or `--version` after the listed command pass.
`npm run test:<name>` is refused with `npm run test`, whatever the script runs.

Bound: a `package.json` script of any other name that runs vitest passes, unless the list names it.
So do `npm tst`, `npm run-script test`, `pnpm test`, `yarn test`, `pnpm run test`, `yarn run test`,
and `pnpm run` or `yarn run` before `vitest`.

## Skills

The preset sets `language.skills` to `[scribe:typescript-code, scribe:typescript-testing]`.

## Lenses and rename tools

The preset sets `lenses.lens_set` to `typescript`, the TypeScript layer of the review lenses.
To set it by hand, from the prime:

```
lym config lenses --layer default --set lens_set=typescript
```

A hub of several languages lists their sets, as in `--set 'lens_set=[go, typescript]'`.

No rename tool ships for TypeScript.
`language.rename_tools` stays empty, so a plan with a symbol Rename pair is refused.
A hub that wants one lists it there with the command that runs it, as [python-hub.md](python-hub.md) does for rope.

## The farm

A TypeScript hub's tiers run on a gate farm set up as [gate-farm.md](../guides/gate-farm.md) describes,
with the farm user `lymfarm`.
A hub that does not list `typescript` in `gate.languages` may name it in `gate.farm.toolchains`.

The farm gets the `node` and npm of the official Node.js Linux distribution on the `PATH` of the hub's gate calls:
a tarball from nodejs.org, or the node nvm or fnm installs from one.
A system node under `/usr` or `/usr/local` or a version manager's shim cannot be sent.
The farm machine shares the hub's architecture.

A run sends the registry tarballs of its `package-lock.json`, which this machine fetches;
the farm never reaches a registry.
The build step's `npm ci` installs there offline, and the call's later runs there reuse a passing build's tree.

These keep a TypeScript tier run on this machine, naming the reason on stderr:

- no readable `package-lock.json`, or one of `lockfileVersion` 1:
  the lock is the one at the root of the npm workspace that lists the tier's folder,
  and outside a workspace the nearest in the folder or above it;
- a `package-lock.json` git ignores, since the farm would not be sent it;
- a lock entry from git, a file or any source other than an `https` registry URL, or one with no SHA-512 integrity;
- a link in the lock to a folder outside the worktree, such as a `file:../shared` dependency;
- a registry that refuses a tarball's fetch as unauthorized or forbidden, since the gate fetches with no credentials;
- a `node` that cannot be sent.

A JUnit file over 32 MiB leaves the farm attempt with no verdict.
Keep runs here with `beam.gate_host: local`, or `gate.tiers.<tier>.farm` false on each vitest tier,
both set from the prime, or `--host local` for one call.
`--host farm`, and an `upkeep` gate call with no `--host`, override both.
