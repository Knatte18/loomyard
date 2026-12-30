# Setting up a Python hub

This guide sets a hub up so that a card, batch or diff gate tests only the pytest files a change reaches,
red-first judges a `bug` run on the base's code, and the farm can take the tier runs.
The hub's side is its `gate.yaml`, `language.yaml`, `lenses.yaml` and `shuttle.yaml`,
which the operator or the hub's orch sets from the prime.
lym supports pytest as the one runner, and uv with its `uv.lock` for farm runs.
A project that must be built or installed to be imported, such as one with C extensions, is outside this setup.

## The preset

`lym config preset python`, run from the hub's prime, writes this guide's setup into the hub's config.
It replaces the value of each key it names, and sets `shuttle.deny_python` false,
so a Python hub's agents may run `python` and `python3`.
Set `gate.tiers.tier0.all_targets`, which it writes as `tests`, to the directories that hold the project's tests.
It sets no farm key.
For a hub that has another language, see [the languages page](README.md#setting-up-a-hub-of-several-languages).

## The python scoper

A computed, `--base` or `--card` scope of a tier of the `python` row is the pytest test files a change can reach,
derived from the `import` statements and `pytest_plugins` lists of the Python source.
It runs no interpreter and reads no pytest configuration.
A `lazy` import counts, as does a plugin added to `pytest_plugins` by a method such as `append`.
The names in the `__all__` of an `__init__.py` count as imports of the package's submodules.
A test file is a `.py` file named `test_*.py` or `*_test.py`,
and a `conftest.py` the change reaches selects every test file in and below its directory.
A narrowed run takes only the files under one of the tier's `all_targets` paths,
and a tier left with none counts as one whose change selects no test.
A narrowed run names on stderr each changed file for which the tier runs no test, and the call that runs the tier whole.
A tier whose files would make the command too long for the system runs whole, naming the reason on stderr.
A change runs whole, naming the reason on stderr, for:

- a changed path neither inert nor a `.py` file, such as `pyproject.toml`, `uv.lock`, `pytest.ini` or a data file;
- a changed `.py` file outside the tier's `dir`;
- a base that is empty or no ancestor of HEAD, or a read of git or the source that fails.

In a hub of several languages, see also [what a change runs](README.md#what-a-change-runs-in-each-language)
and [a file in another tier's folder](README.md#a-file-in-another-tiers-folder).

Bound: the scope misses a module named only in a computed string, such as `importlib.import_module`,
a plugin entry point, a file a test reads by path, and a test file outside pytest's default names.
It reads the files below the tier's `dir` alone, so it also misses an import chain that leaves `dir` and comes back.
The landing gates run the whole suite, which catches these.

## The virtual environment and the build step

Each worktree keeps one `.venv`, made by `gate.languages.python.build`,
and every tier reaches it through `gate.tiers.<tier>.shared_build` set to true.
It holds the lock's third-party packages and never the project itself or a member of its uv workspace,
so let pytest find the project's modules:

```toml
[tool.pytest.ini_options]
pythonpath = ["src"]
```

In a uv workspace, `pythonpath` lists each member's source folder too, such as `packages/a/src`.

Keep pytest in the group `dev` of `pyproject.toml`, or in one that `tool.uv.default-groups` lists,
since the build installs the default development groups alone.

The build step:

```yaml
languages:
  python:
    build:
      about: make the worktree's .venv from uv.lock, without the project's own packages
      command: uv venv --relocatable --allow-existing .venv && uv export --frozen --no-emit-workspace --format requirements-txt --output-file .venv/requirements.txt && uv pip sync --allow-empty-requirements --python .venv/bin/python .venv/requirements.txt
      timeout_min: 10
```

Keep this form:

- `uv pip sync` from the export installs offline on a farm, which `uv sync` and `uv run` do not.
  It also removes every package the lock no longer names,
  so code that still imports a dropped package fails here as in a fresh worktree.
- `--no-emit-workspace` leaves out the project and every workspace member, so the install needs no build backend.
- `--allow-empty-requirements` lets the sync run when the lock names no package at all.

Bound:

- A path dependency outside the workspace is still installed into the `.venv`,
  and one that must be built fails on the farm.
- A build after a package left the lock uninstalls it under another gate call of the worktree that still runs.

Keep the tool output out of git:

```
.venv/
__pycache__/
.pytest_cache/
```

## Tiers

A tier runs `.venv/bin/python -m pytest`, never a venv script, with counter `pytest` and results `junit`:

```yaml
tiers:
  tier0:
    about: the pytest suite without the slow tests
    command: .venv/bin/python -m pytest {targets} -m "not slow" {args}
    all_targets: tests
    counter: pytest
    results: junit
    shared_build: true
    timeout_min: 20
```

- After a whole run the call names on stderr the directories of test files under the tier's `dir`
  that no tier's `all_targets` hold, with the call that adds them, or the key to change for a path that holds a space.
- A call whose own words hold `--junit-xml` or `--junitxml` is refused, since the gate owns the option.
- No tests collected passes when lym computed the scope, as when the markers select none, or when a module skips itself whole.
  A call whose own targets or words after `--` select no test in any tier it runs fails and names them.
  The words `-v`, `-vv`, `-q`, `-s`, `-x` and `--tb=<style>` pick no test, so they fail nothing on a computed scope.
  A command that exits 0 over a file with no test collected none too, as under `--collect-only`.
  When the markers select none of a narrowed scope's tests, a call on this machine names the files on stderr.
- The tier fails when its command exits 0 over a JUnit file that records a failure,
  as `coverage run -m pytest {targets} {args}; coverage report` can.
- A unittest or doctest suite runs through pytest's own collection.

## Red-first

`lym gate red-first` runs the test functions the diff adds or changes, by node id, in a checkout of the merge base,
once per tier of the gate key.
A tier leaves out a test in [another tier's folder](README.md#a-file-in-another-tiers-folder)
when nothing in the tier's own folder names its file.
A test function is one named `test*` at module level, in a class named `Test*`,
or in a class with a base whose name ends in `TestCase`, such as `unittest.TestCase`.
A fixture is none, and neither is a function in a class pytest skips for its constructor,
or in a class or module whose body last sets `__test__` to False.
A test counts as changed too when a helper, a fixture or a table that it reaches by name changed,
directly or through others, such as a table of `parametrize` rows or the rows a step function loops over.
It may stand in the test's file, in a test-side file that file imports, or in a `conftest.py` above it.

The checkout keeps the head's text of each changed test-side file:
a test file, a `conftest.py`, or a file in or below a directory whose name ends in `tests` or is `__snapshots__`.
It keeps the head's text too of a changed `.py` file elsewhere that serves tests alone, such as `testing.py`:
a word of its path opens with `test`, and only test-side and other such files import it.
When the diff changes no other production code, such a file is what the diff fixes, and it takes the base's text.
Production code there is a source file that is neither test-side nor such a file,
or another file that is not test-side, inert, Markdown or another language's code or build configuration.
Every other changed file keeps the base's text.
The tier needs `{targets}` in its command and results `junit`.

The worktree's `.venv` is linked into the checkout.
When there is none, as in a fresh worktree whose tiers ran only on the farm,
the check first runs the build step in the worktree.
It fails with exit 1 when a build fails or leaves no `.venv`,
or when the hub declares no build step, in which case it names the build to declare.

Bound:

- The base runs with the head's dependencies.
- A named test's file that fails to import on the base counts red, and stops the other files' named tests from running.
- The checkout lacks every file git ignores, such as a local settings file.
  A test that fails on the base runs once more there with every change in place,
  and reads unjudged, not red, when it does not pass.
- A change only to code pytest runs unnamed, such as an autouse fixture or a set-up or teardown function,
  names no test, so red-first finds none.
- So does a change only to a fixture named only in a string, as `usefixtures("rig")` and `getfixturevalue("rig")` name one,
  or to one its decorator gives another name, as `fixture(name="rig")` does.
- A unittest case whose base has another name than `*TestCase` is seen only when its own name opens with `Test`.
- A `Test*` class that inherits its constructor is still named to pytest, which skips the class,
  so the run may judge no test.
- A conditional `__test__` line, constructor or fixture is not seen, so the test it replaces or turns off is still named.
- A source module in one of the directories that keep the head's text brings the fix to the base,
  so red-first refuses the run.

## Inert paths and gate keys

`gate.inert_paths` lists glob patterns of files no test reads; the preset sets `["*.md", "docs/*"]`.
A matched file in a test folder, or one that code names, [counts all the same](README.md#inert-files-a-test-may-read).
The preset sets `gate.gates.weave` to scope `diff`, and the template's other keys keep the whole suite
to the landing gates.
A landing key may list more tiers than the card keys, such as one without the `-m "not slow"` marker.

## Refusing raw test runs

The preset sets `gate.refuse_raw` to `["pytest", "python -m pytest"]`,
so the shell guard refuses an agent's raw pytest run and steers it to `lym gate test`.
It refuses one through `uv run`, `poetry run` or another name of the interpreter, such as `python3`, too.
A call with `--help` or `--version` after the listed command passes.

## Skills, rename tools and Python in agent sessions

The preset sets `language.skills`, and names rope as the hub's rename tool:

```yaml
skills: [scribe:python-code, scribe:python-testing]
rename_tools:
  - For a Python symbol, rename it with rope through `uv run --no-project --with rope python <script>` from the worktree root, one rope rename per symbol pair.
rename_checks:
  - uv run --no-project --with rope python -c "import rope"
```

rope needs no install, and neither `pyproject.toml` nor `uv.lock` changes.
Each `rename_checks` command runs before a batch holding a symbol Rename pair begins,
and one that exits non-zero refuses the batch.
With an empty list the batch goes ahead with a warning.

## The farm

A Python hub's tiers run on a gate farm set up as [gate-farm.md](../guides/gate-farm.md) describes,
with the farm user `lymfarm`.
A hub that does not list `python` in `gate.languages` may name it in `gate.farm.toolchains`;
its runs get the CPython alone, with no wheels.

The farm gets this machine's `uv` and the CPython that `uv python find` prints in the hub's anchor worktree.
So the anchor worktree must hold the `.venv` the build step makes,
from a CPython that `uv python install` installed; a system Python cannot be sent.

A run sends the wheels of the registry packages its `uv.lock` installs on the farm, every extra and group included.
lym fetches them from the URLs the lock names; the farm never reaches PyPI.

- The farm machine's glibc must be at least as new as the wheels' `manylinux` level, or the farm's build fails.
- A JUnit file over 32 MiB leaves the farm attempt with no verdict.

These keep a Python tier run on this machine, naming the reason on stderr:

- no readable `uv.lock`, or one of another `version` than 1:
  the lock is the one at the root of the uv workspace the tier's folder is a member of,
  and outside a workspace the nearest in the folder or above it;
- a `uv.lock` git ignores, since the farm would not be sent it;
- a package the install reaches from a git source or a URL,
  from a local folder of wheels, such as one `find-links` names, or from a path outside the worktree;
- a package the install reaches with no wheel that fits the farm, such as an sdist-only package;
- a tier or build command with `uv sync` or `uv run`, when the lock reaches a registry package.
  Use the [build step above](#the-virtual-environment-and-the-build-step)
  with `.venv/bin/python -m pytest` or `uv run --no-sync pytest`;
  `uv run --no-project` may go to the farm too;
- no readable toolchain, as in a worktree or anchor with no `.venv` or with a CPython uv does not manage;
  the line names the build command that makes the `.venv`;
- a `.venv` where the tier runs of another CPython patch or uv version than the anchor's,
  when the farm does not hold that one:
  remake the worktree's `.venv` as the anchor's, or rebuild the anchor's to move the hub.

Bound: a `uv sync` or `uv run` inside a script the command calls is not seen, so that run fails on the farm.
`UV_NO_SYNC` is not read either, so pass `--no-sync` in the command.

When a uv-managed CPython or a kept `.venv` does not run from the farm's directory,
the tier fails with the interpreter's error and no test run.
Keep runs here with `beam.gate_host: local`, or `gate.tiers.<tier>.farm` false on each Python tier,
both set from the prime, or `--host local` for one call.
