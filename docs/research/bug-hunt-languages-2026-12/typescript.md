# Faults in how lym handles TypeScript projects

```yaml
date: 2026-12-29
commit: 8a7145341
by: hunt-typescript, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; `ts-scope-misses-package-names`, `ts-scope-misses-vitest-loaders`, `ts-scope-byte-order-mark`,
  `red-first-base-snapshot`, `ts-scope-stops-at-js-and-vue`, `red-first-workspace-packages`,
  `red-first-unhandled-rejection`, `ts-build-skips-references`, `vitest-only-hides-failure`,
  `vitest-no-test-file-yet`, `junit-failing-todo`, `move-splits-const-statement`, `ts-create-without-glyph` and
  `rewrite-drops-jsx-pragma` are fixed;
  the other four filed faults and the three in quarry are not yet acted on.
```

This is a hunt for faults in lym's support for TypeScript, from setup to landing.
Five readers each took one area and wrote tests that assert the right behaviour; the writer ran them and judged each failure.
A fault counts as shown when such a test failed for the claimed reason on the commit above.
The tests ran the real npm, vitest 5.1.2, `tsc` 5.9 and `node --test`, over small projects in temporary directories.
None is kept in the tree; the notes hold what each did and printed.

The worst faults let broken code pass.
The preset's type check looks at no file in the layout Vite's own template makes,
and a leftover `it.only` hides a failing test at every gate, the landing's included.
Four faults in the test scoper make a card, batch or diff gate run no test at all over a change that breaks one;
the landing gates still catch those, since they run the whole suite.
Red-first is the weakest part: in three ordinary situations its answer on a TypeScript change is wrong.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.
"Other languages" is by reading, except where it says shown.

| Slug | Fault | Place | Other languages |
| --- | --- | --- | --- |
| `ts-build-skips-references` | The preset's `npx tsc --noEmit` passes a type error when the root `tsconfig.json` only lists references, and fails correct code that imports a composite project. | `langtable/languages.yaml` | none |
| `vitest-only-hides-failure` | A leftover `it.only` skips a failing test of the same file, and the gate passes. | `gatecli/counterkinds.go` | none |
| `farm-sends-registry-token-file` | An uncommitted `.npmrc`, `.yarnrc.yml`, `.pypirc`, `.netrc` or `nuget.config` is sent to the farm, unlike `.env`. | `secretpath/secretpath.go` | all, shown |
| `ts-scope-stops-at-js-and-vue` | A change reached through a `.js` or `.vue` file selects no test. | `importimpact/derive.go` | none |
| `ts-scope-misses-package-names` | A change reached through a `package.json` name selects no test: `imports` or `workspaces` in the tier's own folder, a `file:` dependency, the package's own name, a folder's `main`. | `typescriptimpact/tsconfig.go` | none |
| `ts-scope-misses-vitest-loaders` | A changed `__mocks__` file, or one loaded by `vi.importActual` or `import.meta.glob`, selects no test. | `typescriptimpact/lex.go` | none |
| `ts-scope-byte-order-mark` | A byte order mark hides a file's first import from the scoper. | `typescriptimpact/lex.go` | none |
| `red-first-workspace-packages` | In an npm workspace the base run loads the fixed package, or the root's version of a nested one, so a true fix is refused and a test that shows no bug counts as proof. | `gatecli/redfirstcheckout.go` | Python's editable installs, a stated bound |
| `red-first-base-snapshot` | The head's test runs against the base's `__snapshots__` file, with both wrong answers. | `typescriptimpact/reader.go` | Python, outside a test folder |
| `ts-build-guard-misses-members` | The install guard passes a workspace member's `package.json` that is out of step with the lock, and `npm ci` in a new worktree fails. | `langtable/languages.yaml` | not checked |
| `move-splits-const-statement` | `lym quarry move` takes the first name out of a `const` or `let` statement over several lines and leaves broken code in both files. | `quarrycli/move.go` | C# refuses it, shown |
| `red-first-unhandled-rejection` | A base run that vitest failed for an unhandled rejection reads green, so a true fix is refused. | `gatecli/redfirsttypescript.go` | none |
| `farm-dependency-outside-tree` | A lock that names `../shared` goes to a farm that lacks the folder. | `farmcaller/npmlock.go` | Python, shown; Rust |
| `farm-npm-bundled-not-sent` | The packages a project lists in `bundleDependencies` are not sent, and `npm ci` on the farm fails. | `farmcaller/npmlock.go` | none |
| `ts-create-without-glyph` | The plan gate accepts a Create of a type literal's, object literal's or `declare global` member, which no finished code can satisfy. | `planglyph/handle.go` | not checked |
| `vitest-no-test-file-yet` | A whole run fails in a project that has source and no test file yet. | `gatecli/junitcounter.go` | not Python, Go or Rust; C# not checked |
| `junit-failing-todo` | A failing `todo` test of `node --test` fails the tier, though Node passes the run. | `gatecli/junit.go` | none |
| `rewrite-drops-jsx-pragma` | The check of a comment rewrite passes the removal of `@jsx` and `@jsxImportSource`. | `rewriteengine/comments.go` | none |

For the scoper faults a real vitest passed before the change and failed after it, while the derivation selected nothing.
The exceptions are `imports` and `workspaces` in the tier's own folder, shown on the derivation alone.
The two npm farm faults were shown on the lock reader and on `npm ci` in a tree and cache like the farm's, and never on a farm.

## Faults in quarry

lym pins quarry v0.8.1.
The tests ran against that version; its newest `main`, `9f22aee`, was read and not run.

- **A static and an instance method of one name have no usable glyph.**
  `class C { static create() {} create() {} }` is legal, and `a.ts#C.create` answers `ambiguous`, so a plan that names either is refused.
  An ambient class beside an ambient function of its name, as `.d.ts` files declare a constructor that needs no `new`, answers the same.
  `typeScriptOneMember` and `typeScriptStatementsMerge` in `internal/engine/typescript.go` are the places, and `main` has not changed them for these forms.
  The fix is to answer `multipart` for both.
- **An `abstract accessor` or `static accessor` field is not found.**
  `abstract accessor b: string` and `static accessor s = 1` answer `not_found`, while `accessor a` and `private accessor p` are found.
  No code on `main` names these fields.
  The likely cause is how the grammar parses the two keywords together, which was not traced.
- **A doc comment above a plain or directive comment does not belong to its declaration.**
  With `/** Sums. */`, then an `// eslint-disable-next-line` line, then the function, `lym quarry move` takes the function alone,
  and the two comments stay behind above whatever comes next.
  Rust does the same with a `//` line below `///`.
  `typeScriptDocComment` and `rustLeadingRun` look at the nearest comment alone, on `main` too.
  The fix is to step back over the adjacent comments.

Two more failures of the pinned version are corrected on `main` and need only a newer pin:
a type alias beside a function of one name answered `ambiguous`,
and a `/** */` comment that trails the line above was taken for the next declaration's.

## Shown and not filed

- `node --test` writes a control character of a test's name into its JUnit file as it is, which is no valid XML.
  A `junit` tier then fails a passing run, and the message names the character's code and the line.
  The fault is Node's.
- `lym quarry move` refuses `A.B` of `namespace A.B {}` with a message about grouped declarations.
  The refusal costs a move by line span and nothing more.

## Tried without a fault

By a run:

- The JUnit files of vitest 1, 2, 3 and 5, with control characters, `]]>`, lone surrogates, emoji, newlines and a name of 20,000 characters,
  and with a test file that fails to load.
- A failing setup file, a failing global setup, a failing `afterAll`, a file with no test, every test skipped,
  `process.exit(0)` and a kill inside a test, a failing type test, and a failure in one of two vitest projects.
- jest with `jest-junit` through the `junit` counter, with a failing `test.each` case and a file that fails to load.
- Targets named `[id]`, `$userId`, `(auth)`, or holding a space, a quote, braces or a star.
- A regular expression after a closing parenthesis, which holds a backtick, before an import.
- Lookup of overloads, get and set pairs, generic and abstract classes, variance and `const` type parameters, `satisfies`,
  `.tsx` arrows, `.mts` and `.cts` files, a default export, a file with a byte order mark and CRLF, and a Next.js route folder.
- Create heads and renames of namespace, class, interface and enum members, decorated fields and default functions.
- A move of a decorated, documented class in a CRLF file.

By reading:

- A deleted or renamed module, a changed `.json`, `.snap` or lock file, `paths` set in another config, and an `extends` without an extension.
- npm aliases, platform lists with negation, several integrity hashes, tarballs from git or a file, and another registry's host.
- The Node version a farm run gets, which is the one a run on this machine gets.
- The formatter with prettier, Biome or neither.

## Not tried

- pnpm and yarn projects, which the guide puts outside the supported setup.
- vitest's browser mode, a test that hangs, `--bail` and retries.
- vitest 4, whose install failed in npm itself twice.
- A run on a real farm machine.
- `lym config preset typescript` on a real hub, and the guide followed from an empty repository as one walk:
  its commands were run one by one, over sample projects.
- A project that switches between Node versions, generated clients, `patch-package`, and packages that need an install script.
- `--card` scopes and several tiers in a running gate, and `rootDirs`.
- Barrel files with `export *` in a plan, drift detection over TypeScript, and a file that parses only in part.
- The wording of the review lenses for TypeScript, beyond a first look.
