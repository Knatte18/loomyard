// Package typescriptimpact derives the vitest test files that a `lym gate test` run over a TypeScript tier must cover.
// It serves the `typescript-test-files` scope kind, is told absolute paths and resolves no cwd.
// Reader is TypeScript's import reader for deriving a diff's or a plan's test files.
//
// It needs no TypeScript compiler.
// No import is read from a comment, or from the text of a string, template or regular expression literal.
// A file imports the string specifiers of `import ... from`, `export ... from` and a side-effect `import '...'`.
// It also imports those of `import(...)` and `require(...)` whose one argument is a literal:
// a string, or a template with no substitution.
// A relative specifier resolves as TypeScript's `bundler` module resolution does:
// the path as written, the path with each of the row's source extensions, and its `index` file.
// The last two are also tried as declaration files, such as `.d.ts`.
// A `.js` ending also tries `.ts` and `.tsx`, `.jsx` tries `.tsx`, `.mjs` tries `.mts` and `.cjs` tries `.cts`.
// The order of the tries is unsettled, so every file a try finds is imported.
//
// A bare specifier matching a `compilerOptions.paths` pattern of the tier's `tsconfig.json` resolves through its targets.
// They resolve against `baseUrl` when set and else against the file that declares `paths`, as a relative one does.
// The reader follows that file's `extends` chain through relative paths; a later entry overrides an earlier one,
// and the extending file overrides them all.
// With `baseUrl` set, a bare specifier also resolves against it.
// Any other bare specifier is a package and imports no file.
// The reader follows the resolution the type check enforces, not vitest's runtime resolution through Vite.
// It reads tsconfig files as JSON with comments and trailing commas.
//
// A test file is one whose base name ends in one of the row's test-file suffixes.
// No file selects every test file below it, and the reader drops no path of its own.
// So the tool output is what git does not track below the row's tool paths, a card's own files aside,
// and a tracked source folder that shares a name with one of them is source.
// The test side of a diff is every test file of the row.
// Every file under a directory called `test`, `tests` or `__tests__` is on it too.
//
// Beside the shared cases, a derivation runs whole, with the reason, when:
// a changed source file is a runner configuration, `vitest.config.*`, `vite.config.*` or `vitest.workspace.*`;
// the tier's `tsconfig.json` chain extends a package or names a file it cannot read;
// a file of that chain spells `${configDir}` in a `paths` target or `baseUrl`;
// any other `tsconfig*.json` in the tier's `dir` or below it, tool output aside, sets `paths` or `baseUrl`;
// or the worktree's root `package.json` sets `imports` or `workspaces`.
// A changed `package.json`, `tsconfig.json` or runner configuration of no source extension runs whole as such.
// The tree's settings turn only a derivation that narrows whole,
// so a change of inert or tool-output files alone stays the empty scope.
//
// Bound: the closure misses a file reached only through a computed specifier or a vitest `setupFiles` entry.
// It misses a file a test reads by path, and a test file outside the row's suffixes.
// It also misses an alias declared only in Vite's `resolve.alias`, which reads as a package,
// and an import Vite resolves to a file TypeScript's resolution does not reach.
// A stray backtick or `/*` that pairs with a later one still hides the imports between them.
package typescriptimpact
