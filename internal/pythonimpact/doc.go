// Package pythonimpact derives the pytest test files that a `lym gate test` run over a Python tier must cover.
// It is told absolute paths and resolves no cwd.
// Reader is Python's import reader for a diff's or a plan's test files.
// ChangedTests names the test functions a diff adds or changes.
//
// It reads Python source itself, with no interpreter, and reads no pytest configuration.
// An import statement in a comment or a string literal is not read.
// One continued over several lines by a backslash or an open bracket is read whole.
// It reads every `import a.b` and `from a.b import c` statement anywhere in a file, nested blocks included.
// The `lazy` form of either statement counts the same.
// It also reads the string items a statement assigns to `pytest_plugins` or hands to a method such as `append`.
// Each of those is split at commas.
// The string items of `__all__` in an `__init__.py` count as imports of the package's submodules.
// A star import of the package loads them, and every other import of the package reaches them too.
// A relative import resolves against the importing file's directory.
//
// An imported module `a.b.c` names every file whose worktree-relative path ends in `a/b/c.py` or `a/b/c/__init__.py`.
// Its parents `a.b` and `a` name their files too, since importing a submodule runs its packages' `__init__.py`.
// A relative import and an `__all__` item also name the `__init__.py` of the tier's `dir`.
// `from a.b import c` also names `a.b.c`, in case c is a submodule.
// A path suffix that several files spell names them all.
// So the rule needs no source root, and it holds for src and flat layouts.
// The files matched are the scanned ones and the changed `.py` paths the working tree no longer holds.
// So a file that still imports a deleted or renamed module names its old path.
//
// A test file is one the python row's test-file name patterns name: pytest's default `test_*.py` and `*_test.py`.
// A `conftest.py` in the closure selects every test file in its directory and below.
// The derivation drops a file git does not track below the row's tool paths, a card's own files aside.
// It also drops a `.pyc` file and a path under a directory holding `pyvenv.cfg`, tracked or not,
// and the scan skips such a directory.
// No Python source file forces a whole run of itself; a changed `pyproject.toml` or `uv.lock` does as a non-source path.
// The test side of a diff is a test file of the row, a `conftest.py`,
// and every file under a directory whose name ends in one of the row's test directory suffixes or is `__snapshots__`.
// TestSupport finds the files outside it that serve tests alone, such as a `testing.py` that only tests import.
//
// DeriveCards derives from a plan's card seeds.
// A seed's file is a changed file; a seed's dotted module names every scanned file an absolute import of it names.
// It returns the Whole scope, with the reason, when a seed's module names no scanned file.
//
// ChangedTests reads the changed test files, those the caller names helpers for, and the helpers, of two trees.
// It reads them through readers the caller gives, and reads no git.
// A test is a function named `test*` at module level or in a test class, as pytest collects by default.
// A test class is one named `Test*`, or one with a base whose name ends in `TestCase`, as unittest's does.
// A fixture is no test, whatever its name.
// Nor is a function where pytest collects none.
// That is a class or module whose body last assigns False to `__test__`.
// It is also a class with a constructor and no unittest base.
// A conditional `__test__` line or constructor is not seen.
// A conditional fixture leaves an earlier test of its name in place.
// A test changed when the base lacks it or the tokens of its definition, decorators included, differ.
// What it names outside every function is part of it.
// Such are functions, fixtures, class lines, assignments and import aliases.
// So are those they name in turn, so a row added to a table in a helper changes the tests that reach the helper.
// They are looked for in the test's own file and in the files the caller names for it.
// ChangedHelpers finds those files: the test-side ones a test file imports, and the `conftest.py` files above it.
// Bound: code pytest runs unnamed, such as an autouse fixture, is not followed.
// Nor is a fixture named only in a string, as `usefixtures("rig")` and `getfixturevalue("rig")` name one.
// The same holds for one its decorator gives another name, as `fixture(name="rig")` does.
// Nor is a method no test code names although its class is, as when production code calls it on a fake.
// Bound: the defaults name the tests even where pytest's configuration collects other names.
// A class is judged by its own lines alone, so what it inherits, such as a constructor, is not seen.
// A unittest case whose base has another name than `*TestCase` counts only when its own name opens with `Test`.
//
// Bound: the closure misses a module named only in a computed string, such as one `importlib.import_module` takes.
// It also misses a plugin entry point, a file a test reads by path, and a test file outside pytest's default names.
// Only a whole run covers those.
// Two source roots that hold a module of one dotted name both match, which costs time and misses no test.
package pythonimpact
