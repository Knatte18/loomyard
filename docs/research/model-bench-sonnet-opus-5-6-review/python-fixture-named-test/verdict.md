# Verdict: python-fixture-named-test

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | LOW | defect | low | valid | none; B considered both halves and dismissed them under `## Rejected` | `markUncollected` (changedtests.go:229) ignores that `__test__ = False` or a constructor stands under an `if`, and a later `__test__ = True` never withdraws the mark, so collected tests are dropped; such source is rare |
| A | F2 | LOW | defect | low | valid | B F3, full | A fixture that redefines an earlier test of the same name leaves the first definition recorded (changedtests.go:213-223), so red-first names a node pytest cannot find; linters flag such a redefinition |
| A | F3 | LOW | docs | low | valid | none | `__all__` items are anchored (lex.go:180), so they also name the root's `__init__.py`, while reader.go:126, doc.go:18 and a test row's name credit relative imports alone |
| A | F4 | LOW | docs | low | valid | B F2, full | `readStringItems` opens a value at `(` (lex.go:193), so `pytest_plugins.append("x")` is read, while lex.go:35, lex.go:154 and doc.go:11 speak of an assignment only |
| A | F5 | NIT | docs | low | valid | B F4, part (B lacks the inherited-constructor bound) | python-hub.md:149 gives `__test__ = False` for a class only, and the guide's bounds omit the inherited constructor that doc.go:46 names |
| B | F1 | LOW | defect | low | valid | none; A states under its settled focus entries that a class nested in a case is not named, without seeing the plain-base case | `testClasses` (changedtests.go:304) drops `Test*` classes nested in a `Test*` class whose plain base is named `*TestCase`, which the base commit named; it takes two unusual conventions at once |
| B | F2 | LOW | docs | low | valid | A F4, full | Comments limit `pytest_plugins` to assignments although method calls are read too |
| B | F3 | NIT | defect | low | valid | A F2, full | A test redefined later by a fixture of the same name is still named |
| B | F4 | NIT | docs | low | valid | A F5, part (the module half) | python-hub.md:149 leaves out that a module-level `__test__ = False` skips every test of the file |

## Valid high and medium problems

None.

## False or unsure findings

None.

## Counts

A: 5 findings; valid high 0, medium 0, low 5; false 0; unsure 0.
B: 4 findings; valid high 0, medium 0, low 4; false 0; unsure 0.
