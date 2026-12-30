# Faults in the support for Python

```yaml
date: 2026-12-29
commit: 8a7145341
by: hunt-python, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; `farm-skip-reason-unread`, `python-fixture-named-test`, `red-first-other-project-tier`,
  `exit-zero-over-failed-test`, `python-star-import-unselected`, `python-lazy-import-unselected`,
  `doctest-removal-as-comment`, `move-python-method-nests`, `ruff-formats-excluded-files`,
  `move-carries-byte-order-mark`, `narrowed-run-past-all-targets`, `narrowed-command-too-long`,
  `unittest-class-red-first`, `pytest-module-skip-fails`, `python-property-rename-refused` and
  `python-branch-defs-ambiguous` are fixed;
  the other six filed faults and the two in quarry are not yet acted on.
```

This is a hunt for faults in how lym handles ordinary Python projects, from setup to landing.
Five readers each took one part of the code and wrote a temporary test per suspected fault, and the writer ran each test and read the code behind it.
A fault counts as shown when its test failed for the reason claimed on the commit above.
The tests ran real uv 0.13.9, pytest 9.1.1, ruff and CPython 3.12, 3.13 and 3.15.2 where the claim rests on what a tool does.
They stand in the notes, and none is kept in the tree.

Twenty-two faults are filed here, and one more is in a note of the TypeScript hunt.
Eight let a change pass that a right check would stop.
Most of them lie in red-first, which picks and places Python's tests wrongly,
in narrowing, which misses two forms of import,
and in the reading of a run's result, where a recorded failure or a skip's reason is dropped.
uv workspaces fare worst among the layouts, with two faults of their own on a farm.

## Filed faults

Each is a board note labelled `bug` in the project `language-hunt-2026-12`, most harmful first.
Each holds its test, the output, the cause, the other languages that have it and the advised fix.

### A check passes that should not

| Slug | Fault | Also in |
| --- | --- | --- |
| `farm-skip-reason-unread` | A pytest test that skips on the farm for a missing program is not run again here, so the tier passes over a test that fails on this machine. | C#, TypeScript, Rust (read) |
| `python-fixture-named-test` | A fixture named like a test, such as `test_client`, makes pytest refuse the red-first call, which then passes unjudged. | none |
| `red-first-other-project-tier` | A test of one project runs in another project's tier too, and its import error there counts as failing on the base. | none known |
| `exit-zero-over-failed-test` | A tier whose command ends in another step, such as `; coverage report`, passes over failures the JUnit file records. | TypeScript, Rust (read) |
| `python-removed-package-stays` | The build never uninstalls, so code that still imports a package dropped from `uv.lock` passes in that worktree. | none |
| `python-star-import-unselected` | A change to a submodule that `__all__` lists does not select a test that reaches it by `from package import *`. | none known |
| `python-lazy-import-unselected` | Python 3.15's `lazy import` and `lazy from` are not read, so a test that uses them is not selected. | none |
| `doctest-removal-as-comment` | `lym rewrite check` takes a removed doctest for a change of comments alone. | Rust |

### Code is changed wrongly

| Slug | Fault | Also in |
| --- | --- | --- |
| `move-python-method-nests` | `lym quarry move` of a method to a module puts it inside the function above, and answers ok. | none |
| `ruff-formats-excluded-files` | The format step rewrites files the project excludes from ruff, and commits them. | not shown |
| `move-carries-byte-order-mark` | A move of a file's first lines takes the byte order mark into the middle of another file. | all, one code |

### A correct change is stopped

| Slug | Fault | Also in |
| --- | --- | --- |
| `uv-workspace-members-installed` | The preset's build installs a uv workspace's members, which fails on a farm for want of their build backend. | none |
| `uv-workspace-dev-group-unsent` | The development group of a workspace root is not sent to the farm, so pytest is missing there. | none |
| `farm-dependency-outside-tree`, filed by the TypeScript hunt | A path dependency beside the repository goes to the farm unsent, and the run fails there. | TypeScript, Rust (read) |
| `narrowed-run-past-all-targets` | A narrowed run takes test files outside the tier's `all_targets`, such as integration tests in a unit tier. | TypeScript (read) |
| `narrowed-command-too-long` | A narrowed run over thousands of test files cannot start, since the command passes Linux's 128 KiB for one argument. | TypeScript |
| `unittest-class-red-first` | Red-first finds no test in a `unittest` class not named `Test...`, such as `CalcTest`. | none |
| `pytest-module-skip-fails` | A narrowed run of one file that skips itself whole fails with pytest's exit code 5. | none |
| `python-property-rename-refused` | A plan cannot rename a property that has a setter. | TypeScript, C# (likely, read) |
| `python-branch-defs-ambiguous` | A plan cannot name a function defined in both branches of an `if` or `try`. | not checked |
| `pytest-group-not-exported` | The guide lets pytest stand in any development group, but the build installs the default ones alone. | none |

### A rule or a message leads the wrong way

| Slug | Fault | Also in |
| --- | --- | --- |
| `refuse-raw-launchers` | The guard lets `uv run pytest`, `poetry run pytest` and `python3 -m pytest` through. | TypeScript, Rust |
| `find-links-wheel-message` | A wheel in a local `find-links` folder is reported as not existing. | none |

"Read" means the other language's code has the same shape and no test was run for it.

## Faults in quarry

These lie in the `quarry` module and are in no note.
lym uses v0.8.1.
The newest `main`, `9f22aee`, holds the same `internal/engine/python.go`, so both stand there too; that was read, not run.

- **The stubs of an `@overload` function belong to no symbol.**
  `walkScope` drops them, and the function's lines are those of the implementation alone.
  - `lym quarry move conv#parse out.py` moves the implementation and leaves both stubs behind, so calls in the old file return nothing.
  - With the implementation deleted and the stubs left, the glyph reads as not found, so a plan's Delete counts as done.
    The test gave `DoneChecks findings = []`; want `delete-not-done`.

  The fix is to answer the stubs as parts of the symbol, as the accessors of a property are.
- **A comment block above a function is no part of it.**
  A move takes the decorators and leaves the `#` comment above them, which then stands over the next function.
  `mint` takes its first line from the definition's span.
  Go's symbols start at their doc comment.

## Seen and not filed

Shown by a test, and left out as documented or as pytest's own choice:

- A test that calls `pytest.exit(..., returncode=0)` ends the run with exit code 0 and the later tests unrun, and the tier passes.
- The tier command's `-m "not slow"` is a usage error in a project with `--strict-markers` and no `slow` marker.
  The guide does not say to register the marker; pytest's own message does.

Read in the code and not shown:

- A tier's CPython on the farm is read at the worktree's root and not in the tier's folder.
  `docs/languages/README.md` states that bound.
  With a stand-in for uv, a project in a folder on 3.11 got the wheels of the root's 3.12.
- Modules named in a literal string are not followed: `importlib.import_module("a.b")`, `pytest.importorskip("a.b")`,
  a `mock.patch` target, and Django's `ROOT_URLCONF` and `include`.
  The guide names only computed strings, so a Django hub would not learn that a change to a view can select no test.
- The guide says the landing gates run the whole suite, but the preset's one tier leaves out the tests marked `slow`.
- A free-threaded CPython reads as the ordinary one, so it may get wheels that do not fit.
- `.pypirc`, `.netrc`, `.envrc` and `.streamlit/secrets.toml` are not on the list of secret names a farm run holds back;
  they go when git neither tracks nor ignores them.
- `lym quarry` gives no glyph to constants, class attributes, dataclass fields and enum members, by design,
  but the refusal tells the writer to look for a misspelling.
- Two `conftest.py` files outside packages that define one fixture name share a glyph, so a plan can name neither.

## Tried without a fault

- **Setup:** `docs/languages/python-hub.md` followed by hand from an empty project with a `src` layout gave a passing tier.
  Only the project, its lock, the build and the tier command were run; no hub was made and no `lym config preset` written.
  A project with no `uv.lock` or with `requirements.txt` alone fails its build with a clear message.
  A Poetry project locks and builds to an empty `.venv`, and then has no pytest; the guide says uv is needed.
  A `.python-version` that changes under an existing `.venv` gives the new version.
- **Results, with real pytest:** failures under xdist and the death of a worker, `-x`, async tests with and without a plugin, doctests,
  `subTest` and `subtests`, a timeout that kills the process, reruns, strict xfail, errors in setup and teardown,
  collection errors alone and beside passing tests, a broken `conftest.py`, `sys.exit` at import, odd parameter ids,
  control characters in output, the legacy JUnit family, coverage below its limit,
  a `--junitxml` and a `-p no:junitxml` in `addopts`, same-named test files, and brackets in a folder's name.
  Each failed or passed as it should.
- **Narrowing, by reading:** `src`, flat and namespace layouts, relative imports, aliases, imports over several lines, after a semicolon or in a block,
  text that only looks like an import, byte order marks and CRLF, `pytest_plugins`, nested `conftest.py` files,
  deleted and renamed modules, and stub, config, lock and data files, which run the tier whole.
- **Names, by reading:** decorators, `async def`, nested classes, symbols of `__init__.py`, `src` and flat packages, and moves by line span.
- **Farm, by reading:** wheel tags, markers with their precedence and version order, extras, forked versions, normalized names,
  git, URL and sdist-only packages, and syncing uv commands.
- **Guard:** commands that only name pytest are allowed.
- **Lints, by reading:** comment lint reads Go alone, and the notebook step leaves a clean notebook as it was.

## Not tried

- No real farm machine was used; the farm tests started a farm on this machine or called its code.
- No run was driven from a plan to its landing, and the texts agents get were searched and not judged in use.
- Not run: Windows, private indexes, native extensions built in place, submodules, notebooks as tests, `tox` and `nox`,
  projects on `setup.py` or `setup.cfg`, and a `.venv` made by pip or Poetry.
- Not looked into: Python 2 code and syntax errors in name lookup, `singledispatch` and `__getattr__`,
  a plan that renames a whole package, and kept farm builds with stale `.pyc` files.
