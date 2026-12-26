# PATTERN-test-only-code

A function only tests call lives in a `_test.go` file or a test-support package, never in a production file.

- Every function of a production file is reachable from a `main` package of the module, under `cmd/` or `tools/`,
  unless it sits in a test-support package, as `testSupportPackages` lists them.
  This covers the network module `lymnet` too.
- What the tests of one package share lives in a `_test.go` file of that package.
  `export_test.go` exposes it to the external test package; a method may move there too.
- What the tests of several packages share lives in a kit, per `PATTERN-test-isolation`.
  It stays in its production file only when no kit can hold it,
  because it reads its package's own state or writes a record its package alone writes;
  it then takes a `testOnlyCodeAllowed` entry naming the tests that use it.
- A test runs a CLI module in process through `clihelp.Execute(<module>.Command(), out, args)`
  or `clihelp.ExecuteIn(<module>.Command(), cwd, out, args)`, never through a wrapper the module keeps for it.
- A function only a Windows or darwin build calls sits in a file only that platform compiles.

## Enforcement

`cmd/lym/testonlycode_linux_test.go` runs `deadcode`'s analysis,
and fails on each production function that no `main` package and no test-support function reaches.
A `testOnlyCodeAllowed` entry admits one, its reason naming the tests it serves or what reaches it unseen;
an entry that matches no unreachable function fails the guard.

The guard carries `//lym:only darn-guards upkeep`, and every hub of this repository declares `gate.gates.darn-guards`,
since a marker naming a key `gate.gates` does not hold refuses the gate.
No card, batch or landing gate runs it, so a card may add a function that only a later card calls.
The guard passes of Darn-Write and Weave run it before Code-Review,
and the upkeep run on the main branch turns each function it names into a board note.

- Bound: the analysis reads the Linux build alone.
  A function that only a Windows file calls fails the guard until it moves into a Windows-only file.
  Review catches a function of a Windows-only file that only tests call.
- Bound: a function reached only through reflection, `go:linkname` or a lookup by name takes an allowlist entry.
- Bound: a package that neither a `main` nor a test-support package imports is outside the analysis,
  so a production package of the root module that only tests import passes.
  Review catches it.
- Bound: a generic function, or a method of a generic type, of a test-support package is no root,
  so a production function only it calls takes an allowlist entry.
- The guard skips generated files and unexported methods with no parameters, results or body,
  which only mark a type as a member of a closed interface.
