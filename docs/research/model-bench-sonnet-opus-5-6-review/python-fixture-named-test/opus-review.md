---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/pythonimpact/changedtests.go#markUncollected
    summary: "A `__test__ = False` or a constructor under an `if`, and a `__test__ = False` that a later `__test__ = True` overrides, still drop every test of the class or module, although pytest may collect them"
    fix: "In `internal/pythonimpact/changedtests.go`, mark only what stands directly in the class or module body. Give `openBlock` the column of its body's first logical line, unset when the block opens, and set it in `testDefinitions` for the innermost open block after `closeBlocks` has run, on decorator lines too; the module's body column is 0. Pass `indent` to `markUncollected` and record nothing when it differs from the body column of the innermost open class, or from 0 when no block is open. Let the last direct `__test__` assignment decide: a direct `__test__ = True` withdraws the mark an earlier `__test__ = False` left for the same class path. Keep the constructor marks in a list of their own, since `__test__ = True` does not make pytest collect a class with a constructor. In the `ChangedTests` doc comment and `doc.go`, say that a conditional `__test__` line or constructor is not seen. Add no new test; the rows of `TestChangedTests` must still pass."
  - id: F2
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/pythonimpact/changedtests.go#openFunction
    summary: "A fixture that redefines an earlier test of the same name in the same scope leaves the test among the definitions, so red-first names a node pytest cannot find"
    fix: "In `openFunction` in `internal/pythonimpact/changedtests.go`, when `collected` holds, the name opens with `testFunctionPrefix` and `hasFixtureDecorator` is true, delete from `s.definitions` the entry for which `sameTest` holds with the same classes and name. The delete shifts no index an open block still needs: `collected` means every open block is a class, whose `test` is -1. Add no new test."
  - id: F3
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/pythonimpact/reader.go:126
    summary: "An `__all__` item is an anchored import, so it also names the `__init__.py` of the tier's `dir`, while the comments give that effect to relative imports alone and a test row's name no longer covers its expectation"
    fix: "Keep the behaviour, which only selects more tests, and correct the text. In `internal/pythonimpact/reader.go`, let the comment above `if imported.Anchored` in `filesOf` say that an anchored import, a relative one or an `__all__` item, counts as running the `__init__.py` of the tree's root. In `internal/pythonimpact/doc.go` line 18, say that a relative import and an `__all__` item also name the `__init__.py` of the tier's `dir`. In `internal/pythonimpact/derive_test.go`, rename the row `TierDirPackage_SelectsTestsImportingItByNameOrRelatively` to `TierDirPackage_SelectsTestsImportingItByNameRelativelyOrThroughAll`, with its expectation unchanged."
  - id: F4
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/pythonimpact/lex.go:154
    summary: "`pytest_plugins` items handed to a method, such as `pytest_plugins.append(\"x\")`, are now read as well, which the task did not ask for and which every description still leaves out"
    fix: "Keep the shared reading in `readStringItems`, since pytest loads such items too, and state it. In the doc comments of `importsOf` and `readPytestPlugins` in `internal/pythonimpact/lex.go`, in `internal/pythonimpact/doc.go` line 11 and in `docs/languages/python-hub.md` line 42, say that the string items a statement assigns to `pytest_plugins` or hands to a method of it, such as `append`, are read."
  - id: F5
    severity: NIT
    class: consistency
    origin: lens:code-affected-set
    location: docs/languages/python-hub.md:149
    summary: "The guide gives `__test__ = False` for a class only, though the code honours it for a module too, and its bounds omit the inherited constructor that `doc.go` names"
    fix: "In `docs/languages/python-hub.md`, let line 149 say that a function is no test in a class pytest skips for its constructor, or in a class or module that sets `__test__ = False`. In the `Bound:` list of the Red-first section, add an item: a `Test*` class that inherits its constructor is still named to pytest, which skips the class, so the run may judge no test."
---

# Code review, round 1

The diff makes each change the board entry asks for: fixtures are left out, `*TestCase` classes are taken,
`__all__` items count as submodule imports, and `lazy` is stepped over.
None of the findings blocks.
F1 and F2 are rare forms of source that red-first still misreads; F3 to F5 are text that the code has outgrown.

`lym gate test` passed over the diff's computed scope: tier0 with 8187 passed, 0 failed and 190 skipped,
the tier0 guards with 190 passed, and the tier1 guards with 2 passed.
It ran no other tier1 test, so the integration tests of `internal/pythonimpact` and `internal/gatecli` were not run.
No pytest was run either: a run session here may start no Python interpreter.
Statements below about what pytest collects rest on knowledge of its collection rules.

### [LOW] A conditional or overridden skip drops collected tests

**Location:** `internal/pythonimpact/changedtests.go#markUncollected`

**Issue:** The scan opens a block only for a class or a function, so a line under `if` counts as standing in the class or module around it.
A module with `if sys.platform == "win32":` over `__test__ = False` loses every test, on every platform.
`turnsCollectionOff` looks for `False` alone, so a later `__test__ = True` in the same body never withdraws the mark.
A dropped test that is the diff's only one gives the "adds or changes no test" exit.
Beside another changed test it goes unjudged without a word.
Before this diff, such a test was named.

### [LOW] A fixture that redefines a test leaves the test named

**Location:** `internal/pythonimpact/changedtests.go#openFunction`

**Issue:** With `def test_client()` followed by a `@pytest.fixture` of the same name, the first definition is already recorded.
The fixture's definition fails the first case of the `switch` and matches no other, so the record stays.
Python binds the name to the fixture, so pytest finds no such test, which is the failure the board entry describes.
The `ChangedTests` doc comment also says that a function defined twice counts with its last definition.

### [LOW] The tier directory's `__init__.py` is reached through `__all__`, and the text does not say so

**Location:** `internal/pythonimpact/reader.go:126`

**Issue:** `readExports` returns anchored imports, and `filesOf` adds the root's `__init__.py` for each anchored import.
Its comment gives a relative import as the reason, and `doc.go` line 18 says the same.
So a change to `app/__init__.py` now selects `flat/test_solids.py`, which imports it neither by name nor relatively, as the row's name says.
This costs time and misses no test, and the board entry accepts a change that "can only select more".

### [LOW] The wider reading of `pytest_plugins` is not described

**Location:** `internal/pythonimpact/lex.go:154`

**Issue:** `readStringItems` opens a value at `(` as well as at `=`, and `readPytestPlugins` shares it.
Items added through `append` or `extend` are therefore plugin imports now, which no section of the board entry asks for.
The effect is right, since pytest loads those plugins, and it can only select more tests.
The doc comments, `doc.go` and the guide still speak of an assignment or a list.

### [NIT] The guide leaves out the module form and one bound

**Location:** `docs/languages/python-hub.md:149`

**Issue:** The guide limits `__test__ = False` to a class, while `markUncollected` also marks the whole module.
`doc.go` names the inherited constructor as unseen, but the guide's list of bounds does not.

## Focus entries settled without a finding

- **Decorators:** called, dotted and stacked fixture decorators are all recognised, in any order. A fixture followed by a test of the same name keeps the test, as Python does. The reverse order is F2.
- **Unittest bases:** dotted and mixed base lists count, and keyword arguments such as `metaclass=` do not. A case nested in a `Test*` class is named with both classes, and a class nested in a case is not named.
- **`lazy`:** the step is taken only when `import` or `from` follows at a statement's start, so `lazy = 1` and `lazy(x)` read as before.
- **`__all__` items that name no submodule:** they resolve to no file of their own. Seeds resolve through the module index and not through imports, so no such item can cause a Whole scope.
- **Tests:** each section has rows in the existing tables. The board entry's two `internal/gatecli` tests were reproductions of what `ChangedTests` decides, and `runPython` only passes its answer on. Rows there would repeat the `TestChangedTests` rows.
- **Commit messages:** their statements agree with the code, and each `Root-Cause:` trailer names a defect the diff removes.

## Rejected

- Raising the `pytest_plugins` change as unrequested scope to be reverted (lens code-scope): merged into F4, since the wider reading matches pytest and a revert would need a second reading mode.
- Keeping `__all__` items from naming the root's `__init__.py` (lens code-affected-set, first of its two fixes): it needs another kind of import for a saving of time alone, so F3 corrects the text instead.
