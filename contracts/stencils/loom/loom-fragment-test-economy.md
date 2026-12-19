<!-- This is the test-economy rule: which tests a change adds, keeps or merges, and what a review raises about them.
     It is the rule's one statement in the shipped stencils, and it holds for every repository.
     It ships for a brief to include by name, with no pipeline,
     and for a review rubric to point at; neither restates it.
     It declares no marker and no engine block. -->

## Test economy

The repository keeps few broad tests that catch most breaks, never a test for every corner.
A test exists for a behaviour, not for a symbol, and no two tests cover the same behaviour.

- A broad test drives a module's public surface, its exported API, a CLI verb or a file contract,
  through many behaviours, branches and refusals, and asserts what each one produces.
  An unexported helper is tested through the surface that uses it.
- A fix or a new case becomes a row in an existing table-driven test or flow,
  or an assertion in an existing test of that behaviour.
  A new top-level test function or test file comes only when no test of its package covers the area,
  and the change description names it and that area.
- Where the gate counts tests, a package whose top-level test functions and subtests outnumber the merge base's fails it.
  A row added to a table counts nothing.
  A new test the rule above admits passes once `lym gate baseline raise <package> --reason <why>` states why.
- Many items of one kind, such as refusals, rows, verbs or keys, share one table-driven or contract-level test, never one test each,
  and that test need not hold a row for every item.
- A case gets a test or a row of its own only when it broke before or guards something critical.
  Critical means a break that lands wrong code, loses data, or corrupts a record or run state.
  Any other case, branch, refusal or key is caught by a broad test or goes untested.
- One broad test may reach many refusals.
  A test that calls only a refusal's error constructor does not reach the refusal.
- No test asserts the static prose of a stencil, spec, doc or other text: reading the text judges its wording.
- A test takes its expected value from a literal, a worked example or the spec,
  never from the code under test, a helper it shares or the same formula.
- A review fix adds a test only when the finding is a coverage gap:
  a case that broke before or guards something critical, with no test that catches its break.
  For any other finding it corrects the existing test that asserted the wrong thing.

A review raises these, each naming what grounds it:

- A redundant test is a finding that names the existing test already covering its behaviour, so it is fixed by folding or deleting;
  a vague "seems redundant" is no finding.
- Narrow tests one broad test could hold are a finding that names the broad test to merge them into,
  or the test that already catches what one to drop pins.
- A test the rule above does not admit is a finding that names the rule it breaks.
- A finding that asks for a test names the table-driven test or flow it extends;
  one that asks for a new top-level test function names why no test of its package covers the area.
- A missing test for a single case, branch, refusal or key is no finding, unless that case broke before or guards something critical;
  the finding it then raises is never BLOCKING.
