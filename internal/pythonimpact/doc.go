// Package pythonimpact derives the pytest test files that a `lym gate test` run over a Python tier must cover.
// It serves the `python` scoper, is told absolute paths and resolves no cwd.
// The derivation starts from a diff's changed files, or from the files and modules a plan's cards seed.
// ChangedTests names the test functions a diff adds or changes, which red-first runs on the diff's base by node id.
//
// It reads Python source itself, with no interpreter, and reads no pytest configuration.
// The lexer drops comments and the text of every string literal, the nested literals of f-strings included.
// It follows line continuations and bracketed lines.
// It reads every `import a.b` and `from a.b import c` statement anywhere in a file, nested blocks included.
// It also reads the string items of a `pytest_plugins` assignment, each split at commas.
// A relative import resolves against the importing file's directory.
//
// An imported module `a.b.c` names every file whose worktree-relative path ends in `a/b/c.py` or `a/b/c/__init__.py`.
// Its parents `a.b` and `a` name their files too, since importing a submodule runs its packages' `__init__.py`.
// A relative import also names the `__init__.py` of the tier's `dir`.
// `from a.b import c` also names `a.b.c`, in case c is a submodule.
// A path suffix that several files spell names them all.
// So the rule needs no source root, and it holds for src and flat layouts.
// The files matched are the scanned ones and the changed `.py` paths the working tree no longer holds.
// So a file that still imports a deleted or renamed module names its old path.
//
// The closure starts from the changed `.py` files.
// It adds every scanned file that imports a file in it, until nothing changes.
// A test file is a `.py` file named `test_*.py` or `*_test.py`, pytest's default.
// A test file in the closure is selected.
// A `conftest.py` in the closure selects every test file in its directory and below.
//
// DeriveDiff diffs a base to the working tree, untracked files included.
// It first drops the paths a Python tool writes.
// Those are a `.pyc` file and a path under a `.venv`, `__pycache__` or `.pytest_cache` directory.
// A path under a directory holding `pyvenv.cfg` is one too.
// It drops the inert paths next, and a change left empty is the empty scope.
// A non-empty change that selects no test file sets NoTestFile.
// It returns the Whole scope, with the reason, when:
// the base is empty or is not an ancestor of HEAD;
// a changed path is neither inert nor a `.py` file, such as `pyproject.toml` or `uv.lock`;
// a changed `.py` file lies outside the tier's `dir`;
// or a git read, the scan or a source read fails.
// The scan reads the tier's `dir` and skips the tool output directories, `.git`, `_lym`, `.lym` and `.scratch`.
// Git runs through `impactset` only, and the package spawns nothing else.
// A cancelled ctx is the one error, checked before each git read.
//
// DeriveCards starts the closure from `planparser.CardPythonSeeds` instead, and reads no git.
// A seed's file is a changed file; a seed's dotted module names every scanned file an absolute import of it names.
// It drops an inert seed file, and seeds left empty are the empty scope.
// It returns the Whole scope, with the reason, when a seed names neither a file nor a module.
// It does so too when a seed's file is not a `.py` file or lies outside the tier's `dir`.
// It does so too when a seed's module names no scanned file, or when the scan fails.
//
// ChangedTests reads the changed test files of two trees through readers the caller gives, and reads no git.
// A test is a function named `test*` at module level or in a class named `Test*`, as pytest collects by default.
// A test changed when the base lacks it or the tokens of its definition, decorators included, differ.
// The lexer finds a definition's end by the column its logical lines open at.
// Bound: the defaults name the tests even where pytest's configuration collects other names.
// A test class with `__init__`, which pytest skips, still counts.
//
// Bound: the closure misses a module named only in a computed string, such as one `importlib.import_module` takes.
// It also misses a plugin entry point, a file a test reads by path, and a test file outside pytest's default names.
// The whole gates catch those.
// Two source roots that hold a module of one dotted name both match, which costs time and misses no test.
package pythonimpact
