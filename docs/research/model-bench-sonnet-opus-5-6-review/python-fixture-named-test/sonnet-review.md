---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: design
    location: internal/pythonimpact/changedtests.go:304
    summary: A Test class with a plain base named *TestCase, such as BaseTestCase, now drops its nested Test classes, which pytest collects and the code at the review base named
    fix: "In internal/pythonimpact/changedtests.go, keep the `TestCase` suffix for deciding that a class is a test class, but apply the no-nested-classes rule of testClasses only to a class with a base whose last name is exactly `TestCase` or `IsolatedAsyncioTestCase` (named constants, carried by a second field of openBlock). Rewrite the testClasses comment and the ChangedTests sentence `Nested test classes count too, but not inside a class with such a base.` to match. That pytest collects the nested test under a plain base is read from its collection rules, not run."
    origin: lens:code-correctness
  - id: F2
    severity: LOW
    class: consistency
    location: internal/pythonimpact/lex.go:35
    summary: The comments say pytest_plugins is read from an assignment only, but the shared string reader now also reads the strings handed to a method such as pytest_plugins.extend
    fix: "Say that the string items are read from a `pytest_plugins` assignment or method call, at internal/pythonimpact/lex.go:35, in the readPytestPlugins comment at internal/pythonimpact/lex.go:154 and at internal/pythonimpact/doc.go:11."
    origin: lens:code-affected-set
  - id: F3
    severity: NIT
    class: design
    location: internal/pythonimpact/changedtests.go:214
    summary: A test redefined later by a fixture of the same name is still named, though pytest sees only the fixture and the ChangedTests comment says the last definition counts
    fix: "In openFunction in internal/pythonimpact/changedtests.go, when a collected function whose name opens with `test` has a fixture decorator, delete the entry of s.definitions with the same classes and name. No open block holds an index into s.definitions there, since a collected position has no function block on the stack."
    origin: lens:code-correctness
  - id: F4
    severity: NIT
    class: consistency
    location: docs/languages/python-hub.md:149
    summary: The hub guide says `__test__ = False` skips the functions of a class, and leaves out that at module level it skips every test of the file
    fix: "In docs/languages/python-hub.md, replace the sentence at line 149 with: A fixture is none, and neither is a function in a class pytest skips for its constructor, nor one in a class or module that sets `__test__ = False`."
    origin: lens:code-affected-set
---

The diff builds all four sections of the task.
No `PATTERN` violation and nothing that blocks was found.

`lym gate test` over the diff scope from the review base passed: tier0 with 0 failures, and the guard runs of tier0 and tier1.
It ran no other tier1 test, so it says nothing about the `internal/gatecli` red-first tests.
The two `internal/gatecli` tests the task quotes are not in the diff.
I raise nothing for that: the behavior they check is decided in `internal/pythonimpact`, whose table rows cover it.

### [LOW] Nested classes under a plain `*TestCase` base are no longer named

**Location:** `internal/pythonimpact/changedtests.go:304`

**Issue:** Take `class TestApi(BaseTestCase):` holding `class TestGet:` with `def test_x`, where `BaseTestCase` is no unittest class.
Both class names open with `Test`, so the code at the review base named the test.
`testClasses` now answers that it is not collected, because the outer class counts as a unittest case and is not innermost.
Red-first then leaves that added test unjudged.

### [LOW] Comments still limit `pytest_plugins` to assignments

**Location:** `internal/pythonimpact/lex.go:35`

**Issue:** `readStringItems` now treats `(` as opening a value, so `pytest_plugins.extend([...])` and `.append("x")` give items too.
Three comments still speak of an assignment alone.

### [NIT] A fixture that redefines a test leaves the test named

**Location:** `internal/pythonimpact/changedtests.go:214`

**Issue:** With `def test_a()` followed by `@pytest.fixture def test_a()`, the second definition is skipped and the first stays in the list.
pytest then finds no such test.
A linter flags the redefinition, so the input is unlikely.

### [NIT] The hub guide omits the module-level `__test__`

**Location:** `docs/languages/python-hub.md:149`

**Issue:** The code and the `ChangedTests` comment skip a module that sets `__test__ = False`; the guide names only a class.

## Rejected

- A `__test__ = False` or `__init__` under `if` or `try` marks its class or module as skipped: the condition cannot be known without an interpreter, and a wrong skip leaves that scope's tests unjudged, while naming a test pytest does not collect makes it run none of them.
- A later `__test__ = True`, or a second class of the same name, does not clear the skip mark: both inputs are contrived.
- The method-call reading of `pytest_plugins` is unrequested scope: it follows from the one reader both variables share, it only selects more tests and the change description states it; the stale comments are F2.
