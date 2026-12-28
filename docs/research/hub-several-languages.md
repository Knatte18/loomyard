# What it takes for one hub to hold several languages

```yaml
date: 2026-12-25
commit: 120dc8ecb
by: several-languages-research, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  design A was chosen, and tasks 2 and 4 of the list were done (`tier-names-its-language`):
  a tier may set `scoper` and `build`, the hub's languages are derived from its tiers,
  `covers` joins only tiers of one language, each tier line writers read names the tier's language,
  and each distinct build runs once, in the green record, the red-first checkout and the unused-imports check too;
  tasks 1, 3 and 5 were done after them (`gate-scope-per-language`):
  each language of the listed tiers derives its own scope by the five rules, a tier may set `input_paths`,
  a tier with no `scoper` whose counter belongs to another language runs whole,
  and the gate's Go extras, a part of task 6, act on Go tiers under any scoper;
  the rest of task 6, and task 9, were done too (`hub-languages-around-gate`):
  the shell guard, the session settings, the cache trimming and the machine setup report read every language of the hub,
  `lenses.lens_set` may be a list, and a plan's refs are each judged by their own file's language;
  task 8 was done too (`farm-run-tier-language`): a farm run goes in the language of its tier,
  the toolchains and packages a farm is offered are derived from the tiers,
  and an unreadable toolchain or a kept-off row holds back the tiers of that language alone;
  tasks 7 and 10, the last of the list, were done after it (`second-language-setup`):
  the test-first check runs once per language of the changed tests,
  a preset adds a language to a hub that has others as a tier with its own `scoper` and `build`,
  and `docs/languages/README.md` says how to set up a hub of several languages.
```

Let a tier name its own `scoper` and `build`, each defaulting to the hub's,
and let the hub's languages be the set its tiers name.
A hub of one language then sets nothing new and runs as it does today.
Those two keys are not enough alone: three rules must come with them.

- Each tier derives its own targets, and skips a source file of another language of the hub.
- A file that no language of the hub owns still runs a tier whole, unless that tier's own derivation places it.
- What is chosen for the whole hub, such as the shell guard and the session settings, reads every language of the hub.

One fault should be fixed before any of this.
In a hub with `gate.scoper: go`, a pytest tier that takes `{targets}` is handed Go package directories.
It then passes without running the Python tests the change reaches.

## How it was studied

The places come from reading the code at the commit above.
What a hub of two languages gets was tried on two temporary repositories, with three gate calls on each.
They were made by a throwaway test in `internal/gatecli`,
on that package's fixtures and in the test's temporary directory.
The test was deleted afterwards, and the sandbox hub `lyt` was not used.
Every call was `lym gate test --wait --base HEAD --tier 0 --tier 1` over an uncommitted change,
with real `go test`, `dotnet test` and pytest.
A call by gate key, a red-first call and a farm run were not tried; what this report says of them is read from the code.

## What the trial showed

Go and Python, `scoper: go`, both tiers in the root directory, the Python tier over `calc tools`:

| change | Go tier | Python tier | call |
|---|---|---|---|
| `other/other.go` | narrowed to `./other` | given `./other`; found no test | passed |
| `other/other.go` and `tools/app.py` | whole | whole | passed |
| `calc/testdata/cases.txt`, read by both languages | narrowed to `./calc` | given `./calc`; ran only the test beside the Go code | passed |

The third row is a false pass.
`tools/test_cases_file.py` asserts the old content of `cases.txt`, so it would have failed, and it was never run.
The first row passes because the gate takes pytest's exit code 5, no test collected, as a pass.

C# and Python, `scoper: dotnet`:

| change | Python tier's `dir` | C# tier | Python tier | call |
|---|---|---|---|---|
| `Circles/Circle.cs` | `py` | narrowed to the tests of `Circles` | whole: the file "lies outside py" | passed |
| `py/app.py` | `py` | whole: "neither inert nor a .cs file" | whole, for the same reason | passed |
| `Circles/Circle.cs` | the root, as the C# tier's | narrowed | given `Fixture.Tests/Fixture.Tests.csproj` | failed, pytest usage error |

So separate directories are safe and slow in a C# hub, and one shared directory fails.
A Go hub ignores a tier's `dir` when it derives a scope, so separate directories do not help there.

## The four cases

| case | today, scoper `go` | today, scoper `dotnet` | under the recommendation |
|---|---|---|---|
| languages in separate folders | false pass on a Go change; whole on a Python change | whole for the other language | each language narrows alone |
| languages mixed in one folder | false pass | fails when both tiers take targets in one `dir` | each language narrows alone, by file and not by folder |
| a file both languages read | false pass when it lies under a Go package | whole | whole in each language that cannot place it |
| a change to both languages | whole | whole | each language narrows over its own files |

In the `dotnet` column, the last two rows follow from the derivation's rule for any file that is not `.cs`.
The python and typescript derivations have the same rule.

Three settings help today:

- `watch_paths` on the other language's tier, such as `["*.py"]`,
  runs it whole when such a file changed and not otherwise.
  It acts only on a `--gate` call of scope `card`, `diff` or `own`, and shared data files must be listed too.
- A tier command without `{targets}` never gets a wrong target, and runs whole whenever the hub's language has a scope.
- Targets named by hand with `--tier` always work.

Never put the other language's files in `gate.inert_paths`.
A change of inert files alone runs no tier at any key, so the other language's tests would not run at landing either.

## Every place that takes a hub to have one language

"Works", "hand" (works with hand-set targets), "whole" (runs whole) and "fails" say what the second language gets today.
A place that gives the second language nothing, or the wrong thing, counts as "fails".
Nearly every place reads the row through `Config.Language()` in `internal/gateslot/language.go`.

### Choosing and running tests

| place | code | today | what it needs |
|---|---|---|---|
| scope of a change | `scopeKindOf`, `computeScope` in `internal/gatecli` | fails under go; whole or fails under others | one derivation per language of the listed tiers |
| fallback for a foreign file | `derive.go` in `internal/importimpact`, `internal/dotnetimpact`, `internal/impactset` | whole | skip a source file of another hub language |
| target hand-over | `planTierRuns` in `tiers.go` | fails: one share's targets go to every tier with `{targets}` | a tier takes only its own language's share |
| repository without code | `lacksCode` in `nocode.go` | fails: with no code of the hub's row, no `{targets}` tier runs | ask per tier |
| card scope | `cardSeeds` in `scopekind.go` | whole, when the plan's language is not the hub's | seed each language from the card's files |
| tiers listed by a gate key | `gate.gates` | works: a key may list tiers of any language | nothing |
| keys of scope `all` | `all_targets` of each tier | works: landing runs every language whole | nothing |
| Finalize's narrowed tier0 | `NarrowingTrusted`, `narrowedGate` | works: a non-Go file outside `docs/` turns narrowing off | keep the rule; narrow Go tiers only |
| tier1 over edited tests | `withEditedTiers` in `cardtiers.go` | works for Go; must not reach another language's tier1 | only when tier1 is a Go tier |
| `gate.build` | `build.go`, `worktreebuild.go`, `redfirstcheckout.go`, `green.go`, `loomcli/formatstep.go` | hand: chain the builds with `&&`; every shared-build tier waits for all | a build per tier, run once per distinct command and directory |
| test counters | `counterkinds.go` | works: named per tier | nothing |
| failure report's module path | `HubModulePath` in `internal/impactset`, `tierFailedRun` | fails for Go tiers under another scoper | read it for each Go tier |
| test-first check | `redfirst.go`, `redFirstNoTest` | fails: a fix tested in the other language counts as having no test | one check per language of the changed tests |
| guard tests, `//lym:only`, comment lint, package carry, test counts | the Go extras in `internal/gatecli` | fails for Go code under another scoper | turn them on when any tier is Go, over Go tiers only |
| cost baselines and budgets | `budget.go` | works for Go tiers beside others; no other language has any | nothing now |
| raw test commands | `gate.refuse_raw` | works: a list | nothing |

### Around the gate

| place | code | today | what it needs |
|---|---|---|---|
| shell guard, foreign scripts | `foreignscript.go`, `launchguards.go` | fails: a run in a Go hub may not start `python`, even with `shuttle.deny_python` off | allow the interpreters of every hub language |
| shell guard, writes to source files | reads every row | works | nothing |
| session settings | `internal/hubgeom/hubgeom.go` | fails: only the hub row's settings are exported | merge the settings of every hub language |
| farm, run language | `farmLanguage` in `farmroute.go` | hand: name the other in `gate.farm.toolchains` | the tier's language |
| farm, packages | `gateslot.OfferPackages` | works for toolchains that are listed | derive the list from the tiers |
| farm, dependencies | `farmDependencies`, `unversionedToolchain` in `farmchoice.go` | fails for python: the interpreter is sent with no wheels | read the toolchain's version for a language a tier names |
| farm, bar | `farmBar` | fails: an unreadable toolchain of the hub's row keeps every tier at home | bar only that language's tiers |
| farm, kept-off languages | `farmpeer.go`, `internal/peercli` | fails: judged by the hub's row alone | judge by the tier's row |
| build cache trimming | `dobbyprime.go`, `cleanupcli/segments.go` | fails: Go's cache is untrimmed under another scoper | trim for every hub language |
| machine setup | `machinesetup/report.go` | hand: reads the scoper and `gate.farm.toolchains` | read every hub language |
| drift records | `internal/driftengine` | works when one capture command covers both; never narrowed by language | nothing now |
| formatting | `sourceformat` | works: chosen per file | nothing |
| unused imports | `unusedimports` | works per file, but its check runs the one `gate.build` | the build of the file's language |
| code index | quarry | works: resolves each file by its own language | nothing |
| plan language | `glyphref.go`, `languagemismatch.go` | hand: a plan over both must say `language: none`, which turns glyph checks off | judge each glyph by its file's language |
| what writers are told | `TiersValue` in `internal/gateslot/tiers.go` | fails: names one language and tells no tier's | name the hub's languages, and one on each tier line |
| what reviewers are told | `lenses.lens_set` | fails: names one language's lenses | a list, with a lens used only on files of its language |
| skills and rename tools | `language.skills`, `rename_tools`, `rename_checks` | works: lists; every role loads all skills | nothing now |
| new hub setup | `applyPreset` in `internal/configcli/preset.go` | fails: a second preset overwrites the first's scoper, build and tier0 | a way to add a language as new tiers |

## How other tools choose tests

Three tools were read in their official documentation, through page summaries; nothing was run.

| tool | unit | a dependency across languages | a file shared by all |
|---|---|---|---|
| [Nx](https://nx.dev/ci/features/affected) | a task whose declared inputs hold a changed file | inputs and implicit dependencies, declared | a lockfile affects every task by default |
| [Pants](https://www.pantsbuild.org/2.33/docs/using-pants/advanced-target-selection) | a target that owns the file, plus its dependents on request | code is inferred from imports; a data file must be declared | a changed lockfile entry reaches its users |
| [Bazel](https://bazel.build/query/language) | a label, with `rdeps` for what depends on it | only what a build rule declares | not stated on the pages read |

[Pants' page on targets](https://www.pantsbuild.org/2.33/docs/using-pants/key-concepts/targets-and-build-files)
says inference cannot find "dependencies on `resource` and `file` targets".

What fits lym:

- Take from Pants: infer dependencies from each language's own imports, which lym already does.
- Take from Nx: let a tier declare further input files, for what no import shows.
- Leave out a hand-kept graph of targets, as in Bazel.
  Lym needs none, because it can run a tier whole when it cannot place a file, and landing runs everything.

## The designs

### A: a tier names its language

```yaml
scoper: go
tiers:
    tier0: {command: "go test -json {targets} {args}", all_targets: ./...}
    tier3:
        scoper: python
        build: uv sync --locked
        dir: py
        command: "uv run pytest {targets} {args}"
        counter: pytest
```

This is the simplest proposal, a tier's own `scoper` and `build`, with the three rules at the top of this report added.
The hub's languages are derived: `gate.scoper` first, then each other row a tier names.

- Cost to a hub of one language: no key and no changed result.
- For: the tier already holds the command, `dir` and counter, which are its language's.
- For: languages mixed in one folder need nothing more, since files are told apart by extension.
- Against: two tiers of the second language repeat `scoper` and `build`.
  Equal builds in one directory still run once.

### B: the hub lists its languages and tiers point at one

```yaml
languages:
    go: {}
    python: {dir: py, build: uv sync --locked, lens_set: python}
tiers:
    tier3: {language: python, command: "uv run pytest {targets} {args}"}
```

- Cost to a hub of one language: none if `gate.scoper` stays as the short form,
  but then lym has two ways to say the same thing for good.
  Without the short form, every hub's config must be rewritten.
- For: each language's build and lenses stand in one place, and the hub's languages are stated.
- Against: a new level in the config, and a `dir` in two places that can disagree.

### C: one gate config per folder

Each language's folder gets its own gate config with one scoper, and a change runs the config of each folder it touches.

- Cost to a hub of one language: no key, but every reader of the gate config must handle a set of them.
- For: each config stays as simple as today's.
- Against: languages mixed in one folder cannot be expressed.
- Against: slots, gate keys, the farm and the green record belong to the hub,
  so they would need a second, shared config.

### Recommendation

Choose A.
It covers all four cases, and B adds only tidiness at the price of a second way to name a language.
C fails the mixed folder.
If hubs with three or more tiers per language turn out to be common,
B's list can be added later as defaults for A's keys.

The rules for a tier of language L, for each changed file, in order:

1. An inert file counts for no tier, as today.
2. A file the tier declares as a further input runs the tier whole.
3. A file L's derivation can place narrows the tier.
   This keeps Go's rule that any file under a package directory belongs to that package.
4. A source file of another language of the hub is skipped.
5. Any other file runs the tier whole.

Rule 4 can miss a test that starts a program of the other language or reads its source.
Rule 3 can miss a Go test that reads a data file from another package's directory, as it can today.
The declared input covers both, and landing runs every tier whole in any case.
When rule 4 leaves a tier no file, the tier runs nothing.
A tier without `{targets}` runs whole when any file is left.

`covers` must join only tiers of one language, since a run of one cannot stand in for the other's tests.

## The tasks, in order

S is a change within one package, M spans a few packages, and L changes how a central step works across many.

| # | task | size | waits on |
|---|---|---|---|
| 1 | Run a tier whole when its counter belongs to another language than `gate.scoper`, so no tier gets foreign targets | S | – |
| 2 | Add `scoper` to a tier, with its checks, the derived list of hub languages, and a language on each tier line writers read | M | – |
| 3 | Derive one scope per language, with the five rules, `lacksCode` and card seeds per tier; replaces task 1's rule for tiers that name a scoper | L | 1, 2 |
| 4 | Add `build` to a tier: once per distinct command and directory, in the green record, the red-first checkout and the unused-imports check | M | 2 |
| 5 | Add the key for a tier's further input files | S | 3 |
| 6 | Read every hub language in the shell guard, session settings, cache trimming, machine setup and the Go extras | M | 2 |
| 7 | Judge test-first per language of the changed tests | M | 3, 4 |
| 8 | Send each farm run in its tier's language, with that language's dependencies, bar and kept-off check | M | 2, 4 |
| 9 | Make `lenses.lens_set` a list, and judge a plan's glyphs by each file's language | M | 2 |
| 10 | Let a preset add a language to a hub that has one, and write the guide | S | 3, 4 |

Task 1 is worth doing whatever is decided about the rest.
After task 3 a change runs only the tests it reaches in each language; the later tasks remove hand work and gaps.
Task 2 must also change `pattern/PATTERN-language-table.md`, which says a hub names its row through `gate.scoper`.

## Questions for the operator

About the hub on OSL46:

1. Which languages does it hold, and which one does `gate.scoper` name?
2. Are the languages in separate folders, or mixed in one?
3. Which tiers exist, in which `dir`, and do the second language's commands hold `{targets}`?
   If they do and the scoper is `go`, that hub may have false passes now.
4. Is `gate.inert_paths` or `watch_paths` used to steer the second language?
5. Which files do both languages read, and where do they lie?
6. Does a test in one language start a program of the other, or need its build output?
7. What does each language need built first, and how long do the build and each whole tier take?
8. Does it use a farm, and do its Python packages come from a private index?
9. What is most awkward there today: slow gates, refused `python` commands, the test-first check, reviews or setup?

To decide before task 2:

1. Is design A chosen?
2. May a source file of another hub language be skipped before landing, given that landing runs everything?
3. Should task 1 go ahead at once, on its own?

## What could not be found out

- How the hub on OSL46 is set up; that machine and its code were not read.
- How much time narrowing would save, since no real hub of two languages was measured.
- How gate keys, the test-first check, the farm and a whole run behave with two languages when run.
- How Go code behaves under another scoper when run; both trials had Python as the second language.
- What the three tools do with a changed file that nothing declares: the pages read do not say.
