# Setting up a Python hub

This guide sets a hub up so that:

- a card, batch or diff gate tests only the pytest files a change reaches;
- red-first judges a `bug` run on the base's code;
- the farm can take the tier runs.

lym's side of a Python hub is the language table's `python` row in `internal/langtable/languages.yaml`.
The hub's side is its `gate.yaml`, `language.yaml`, `lenses.yaml` and `shuttle.yaml`.
The operator or the hub's orch sets them from the prime, and lym writes them only when asked, through the preset below.
lym supports pytest as the one runner, and uv with its `uv.lock` for farm runs.
A project that must be built or installed to be imported, such as one with C extensions, is outside this setup.

## The preset

`lym config preset python`, run from the hub's prime, writes this guide's setup into the hub's config:

- `gate.languages` with the build step, the `tier0` tier, `gate.gates.weave` at scope `diff`;
- `gate.inert_paths` and `gate.refuse_raw`;
- `lenses.lens_set`;
- `language.skills`, `language.rename_tools` and `language.rename_checks`;
- `shuttle.deny_python` false.

The other gate keys keep the template's tiers and scopes,
which are the ones [below](#inert-paths-and-gate-keys) recommends.
Each key the preset names replaces the value the hub file held, and each module's write is committed as a `--set` is.
The tier's `gate.tiers.tier0.all_targets` is `tests`; set it to the directories that hold the project's tests.
The preset sets no farm key, since a hub sends tier runs to a farm only once [the farm](#the-farm) is paired.
In a hub that has another language it adds a tier instead,
as [the languages page](README.md#setting-up-a-hub-of-several-languages) says.

## The python scoper

A computed, `--base` or `--card` scope of a tier of the `python` row is the pytest test files a change can reach.
A tier is of that row when `gate.languages` lists `python` alone or the tier's `scoper` names it.
`internal/pythonimpact` reads Python's imports, and `internal/importimpact` derives the test files from them,
from Python source alone.
It runs no interpreter and reads no pytest configuration.
A test file is a `.py` file named `test_*.py` or `*_test.py`, pytest's default.
The derivation reads every `import` and `from ... import` statement of a file, wherever it stands and `lazy` or not,
and the string items a statement assigns to `pytest_plugins` or hands to a method of it, such as `append`.
It also reads the names in the `__all__` of an `__init__.py` as imports of the package's submodules,
since `from package import *` loads them.
It resolves a relative import against the importing file's directory.
A module `a.b.c` names every file whose path ends in `a/b/c.py` or `a/b/c/__init__.py`.
It names its parents `a.b` and `a` likewise, since importing a submodule runs its packages' `__init__.py`.
The closure starts from the changed `.py` files and adds every file that imports one in the set.
A test file in the closure is selected, and a `conftest.py` in it selects every test file in its directory and below.
A narrowed tier run renders `{targets}` as the selected files' paths relative to the tier's `dir`.
A `--card` scope starts from the files and modules the plan's cards name.

A change the derivation cannot reason about runs whole, naming the reason on stderr:

- a changed path neither inert nor a `.py` file, such as `pyproject.toml`, `uv.lock`, `pytest.ini` or a data file;
- a changed `.py` file outside the tier's `dir`;
- a base that is empty or no ancestor of HEAD, or a read of git or the source that fails.

A diff whose paths are all inert is the empty scope, and one that selects no test file runs no test.
In a hub of several languages, a changed source file of another one is skipped, as [the languages page](README.md#what-a-change-runs-in-each-language) says.
So is a file in [another tier's folder](README.md#a-file-in-another-tiers-folder) that nothing in the tier's own names.
A tier that a gate key of scope `all` narrows runs whole on such a file instead.
The scope `own` runs as scope `diff`.

Bound: the closure misses

- a module named only in a computed string, such as `importlib.import_module`;
- a plugin entry point;
- a file a test reads by path;
- a test file outside pytest's default names.

Two source roots holding a module of the same dotted name select the tests of both, which costs time and misses none.
The landing gates run the whole suite, which catches what the closure misses.

## The virtual environment and the build step

Each worktree keeps one `.venv`, made by `gate.languages.python.build` with uv,
and every tier reaches it through `gate.tiers.<tier>.shared_build` set to true.
The `.venv` holds the lock's third-party packages and never the project itself,
so the project's modules import from the tree a run runs in.
pytest finds them through its `pythonpath` setting:

```toml
[tool.pytest.ini_options]
pythonpath = ["src"]
```

The build step makes a movable `.venv` and installs the lock's export without the project:

```yaml
languages:
  python:
    build:
      about: make the worktree's .venv from uv.lock, without the project
      command: uv venv --relocatable --allow-existing .venv && uv export --frozen --no-emit-project --format requirements-txt --output-file .venv/requirements.txt && uv pip install --python .venv/bin/python -r .venv/requirements.txt
      timeout_min: 10
```

`--frozen` reads the lock as it stands, with no resolution.
`--no-emit-project` leaves the project's own line out, so the install needs no build backend.
`uv pip install` from the export installs offline from a farm's wheel directory.
`uv sync` and `uv run` would not, since they take each package from the address the lock names.
`--relocatable` lets a farm's kept build run its `.venv` from another run directory.
The `.venv` holds pytest only when the lock does, so keep pytest in a development group of `pyproject.toml`.

Keep the tool output out of git:

```
.venv/
__pycache__/
.pytest_cache/
```

The python row's `tool_paths` name the same three directories,
so a file in them that git does not track is no change of the scope.
A farm's stray-file check counts a new file there unless git ignores it.

## Tiers

A tier runs `.venv/bin/python -m pytest`, never a venv script,
with `gate.tiers.<tier>.counter` pytest and `gate.tiers.<tier>.results` junit:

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

After a whole run the call names on stderr the directories of test files under the tier's `dir`
that no declared tier's `all_targets` hold, with the `lym config gate` call that adds them.
For a path that holds a space, the line names the key to change instead.

`gate.tiers.<tier>.results` junit makes the gate put `--junit-xml=<file>` at the front of the `{args}` words.
The gate then reads the run's counts and failed tests from that file.
A call whose own words hold `--junit-xml` or `--junitxml` is refused, since the gate owns the option.
pytest's exit code 5, no tests collected, reads as a pass, also when a module skipped itself whole.
The tier fails when its command exits 0 over a file that records a failure,
as `coverage run -m pytest {targets} {args}; coverage report` can.
A tier chooses its tests with pytest markers in its command, such as `-m "not slow"` above.
A tier whose markers select none of a narrowed scope's tests passes with zero tests.
On this machine the call then names the share's files on stderr.
A unittest or doctest suite runs through pytest's own collection.

## Red-first

Under the python scoper `lym gate red-first` runs the test functions the diff adds or changes, by node id.
It runs them in a checkout of the merge base.
A test function is one named `test*` at module level, in a class named `Test*`,
or in a class with a base whose name ends in `TestCase`, such as `unittest.TestCase`.
A fixture is none, and neither is a function in a class pytest skips for its constructor,
or in a class or module whose body last sets `__test__` to False.
The checkout keeps the head's text of:

- each changed test file and `conftest.py`;
- each changed file in a test-side directory.

A test-side directory is one whose name ends in `tests` or is `__snapshots__`, with every directory below it.
Every other changed file keeps the base's text.
The worktree's `.venv` is linked into the checkout, so red-first runs no build step there.
The tier needs `{targets}` in its command and `gate.tiers.<tier>.results` junit.
When neither the worktree root nor a tier's `dir` holds a `.venv`,
as in a fresh worktree whose tiers ran only on the farm,
the check first runs each distinct build step of the key's tiers that run the tests,
once in the worktree, on this machine, and then links.
A tier's step is its own `gate.tiers.<tier>.build`, or else `gate.languages.python.build`.
When some of those directories hold a `.venv`, it runs only the own build of each such tier
whose `dir` holds none while the worktree root holds none either.
It fails with exit 1 when a build fails, or when no directory holds a `.venv` after the builds.
It fails so too when the hub declares no build step to make one, and names the build to declare.
The check runs no build step in the checkout itself, whatever a tier's `shared_build` says.

Bound:

- The base runs with the head's dependencies, since the checkout uses the worktree's `.venv`.
- A named test's file that fails to import on the base counts red, and stops the other files' named tests from running.
- The checkout lacks every file git ignores, such as a local settings file.
  A test that fails on the base runs once more there with every change in place,
  and reads unjudged, not red, when it does not pass.
- A change only to a fixture or helper names no test, so red-first finds none.
- A unittest case whose base has another name than `*TestCase` is seen only when its own name opens with `Test`.
- A `Test*` class that inherits its constructor is still named to pytest, which skips the class,
  so the run may judge no test.
- A conditional `__test__` line or constructor is not seen, so the function is still named.
- A conditional fixture leaves an earlier test of its name in place, so that test is still named.
- A source module in a test-side directory keeps the head's text.
  The fix then runs on the base, and red-first refuses the run.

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

A landing key may list more tiers than the card keys, such as one without the `-m "not slow"` marker.

## Refusing raw test runs

```yaml
refuse_raw: ["pytest", "python -m pytest"]
```

With `gate.refuse_raw` listing them, the shell guard refuses an agent's raw pytest run.
It steers the agent to `lym gate test`.

## Skills, rename tools and Python in agent sessions

A Python hub's code-writing and reviewing roles load the Python skills through `language.skills`.
`language.rename_tools` names rope as the hub's structure-aware rename tool and the uv invocation that runs it.
`language.rename_checks` holds a command that proves the invocation runs on this machine:

```yaml
skills: [scribe:python-code, scribe:python-testing]
rename_tools:
  - For a Python symbol, rename it with rope through `uv run --no-project --with rope python <script>` from the worktree root, one rope rename per symbol pair.
rename_checks:
  - uv run --no-project --with rope python -c "import rope"
```

`uv run --no-project --with rope` runs Python with rope in a cached environment of uv's own,
so rope needs no install, and neither `pyproject.toml` nor `uv.lock` changes.
Before a Weaver batch holding a symbol Rename pair begins, each check runs from the worktree root.
A check that exits non-zero refuses the batch, naming the command and its output.
The run then stops before an agent is told to run a tool this machine cannot run.
An empty `language.rename_checks` list runs no check,
and the batch goes ahead with a warning that the tool was not checked.

`shuttle.deny_python` refuses `python` and `python3` in an agent's shell commands, which a Python hub's agents need.
Set it to `false` in the hub's `shuttle.yaml`.
The gate's own pytest runs are no agent shell command, so the setting never reaches them.

## The farm

A Python hub's tiers run on a gate farm set up as [gate-farm.md](../guides/gate-farm.md) describes, with the farm user `lymfarm`.
A Python tier of a hub of several languages goes to the farm the same way,
with its CPython and its wheels, and needs no `gate.farm.toolchains` entry.
A hub that does not list `python` in `gate.languages` may name it in `gate.farm.toolchains`;
its runs get the CPython alone, with no wheels.

The farm's toolchain is a uv-managed CPython.
The farm listener resolves it once, as it starts, in the hub's anchor worktree:
the interpreter `uv python find` prints there, followed through its links to the install below `uv python dir`.
So the anchor worktree must hold the `.venv` that the build step makes.
It must be made from a CPython that `uv python install` installed.
A system Python is no toolchain a farm can be sent, and the listener then provisions none.
The listener sends the farm that install with this machine's `uv` in its `bin`.
The toolchain's version is the interpreter's with uv's appended, such as `3.12.7+uv0.13.9`,
so a new CPython patch or uv version provisions again.
A farm run sets:

- `UV_OFFLINE`;
- `UV_PYTHON_DOWNLOADS=never`;
- `UV_PYTHON` at the sent interpreter;
- `UV_CACHE_DIR` in the run's temp directory;
- `UV_FIND_LINKS` at the `uv-lock` dependency kind's wheel directory, below `deps/uv-lock` among the caches the run sees.

A run's dependencies are the registry packages of its `uv.lock` that an install on the farm reaches.
That is the `uv.lock` of the folder the tier or its build runs in, or else the nearest above it in the worktree.
The install starts from the project and follows each dependency edge whose marker holds on Linux,
on this machine's architecture, for the toolchain's CPython.
The edges of every extra and development group of the project are included,
and so are the development groups of a workspace root that is no project itself.
A dependency's extras are followed as the lock's edges ask.
A package locked only for Windows, or a second version locked for another CPython, is no dependency.
lym fetches each package's wheels from the URLs `uv.lock` names and checks each against the lock's SHA-256.
It keeps them in `.lym/farm/fetched/uv-lock` in the hub, and sends a farm those it lacks.
A hub that kept them in `.lym/farm/wheels` fetches them again once, since a gate call removes that directory.
Of a package's wheels it sends those whose tags fit the farm:
a `py3` wheel, the toolchain's own `cpXY` wheel,
or a `pyNM` or stable-ABI `abi3` one of the same major version and no newer minor version,
for platform `any` or a `manylinux` or `linux` platform of the machine's architecture.

The farm never reaches PyPI.

Bound: a wheel whose `manylinux` level needs a newer glibc than the farm's fails the farm's build,
so the farm machine's glibc must be at least as new as the wheels'.
The pytest JUnit file comes back from the farm when it is at most 32 MiB.
A larger one leaves the farm attempt with no verdict, and the tier runs again as after any attempt with none.

These keep a Python tier run on this machine, naming the reason on stderr:

- no readable `uv.lock` in the tier's folder or above it, or one of another `version` than 1;
- a reached package from a git source or a URL, or one with no wheel that fits the farm, such as an sdist-only package;
- a reached package from a local folder of wheels, such as one `find-links` names, or from a path outside the worktree;
- a tier or build command with `uv sync` or `uv run`, when the lock reaches a registry package;
  `uv run` with `--no-sync` or `--no-project` installs nothing from the lock and may go to the farm;
  the way forward is the [build step above](#the-virtual-environment-and-the-build-step)
  and a tier command that runs `.venv/bin/python -m pytest` or `uv run --no-sync pytest`;
- a worktree whose toolchain cannot be read, as one with no `.venv` or whose interpreter is no uv-managed CPython;
  the line names the build command that makes the `.venv`, and it prints on an `auto` call as on a `farm` one;
- a worktree whose toolchain is neither the one the listener provisions nor one the farm holds,
  such as a `.venv` made from another CPython patch or uv version than the anchor's;
  the line names both versions, and the way forward is to remake the worktree's `.venv` as the anchor's,
  or, to move the hub to the worktree's, to rebuild the anchor's;
- an anchor worktree whose toolchain the listener could not read, as one with no `.venv`;
  the line names that and the build command that makes the `.venv`.

Bound: a `uv sync` or `uv run` inside a script the command calls is not seen, so that run goes to the farm and fails there.
The setting `UV_NO_SYNC` is not read either, so pass `--no-sync` in the command.

The listener drains once the anchor's toolchain resolves to another version than the one it provisions,
so the next gate call starts a listener that provisions the rebuilt one.

A uv-managed CPython is self-contained.
No uv document states that one runs from a directory other than its install's, as the farm's toolchain directory is.
When it does not, or a `.venv` does not run from a kept build's copy, the farm's build or tier command fails.
It fails with the interpreter's error and no test run, and the gate reads that as a failed tier.
`beam.gate_host: local` keeps every call's runs on this machine,
as does `gate.tiers.<tier>.farm` false on each Python tier.
Both are set from the prime, and `--host local` keeps one call's runs here.
