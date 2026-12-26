<!-- This is the test-economy rule: what lym adds to scribe's `testing` skill on the tests a change adds, keeps or merges,
     and what a review raises about them.
     A rule the skill states is not repeated here.
     It is the rule's one statement in the shipped stencils, and it holds for every repository.
     It ships for a brief to include by name, with no pipeline,
     and for a review rubric to point at; neither restates it.
     Go gives the darn writer's prompt this fragment for a run that may change more than its report.
     It declares no marker and no engine block. -->

## Test economy

The `scribe:testing` skill says what to test, how much, and when a case gets a row or a test of its own.
These rules add to it:

- A case is critical when a break in it lands wrong code, loses data, or corrupts a record or run state.
  Only such a break is a costly mistake in the skill's sense.
- The change description names each new top-level test function or test file, and the area no test of its package covered.
- Where the gate counts tests, a package whose top-level test functions and subtests outnumber the merge base's fails it.
  A row added to a table counts nothing.
  A new test the skill admits passes once `lym gate baseline raise <package> --reason <why>` states why.
- One broad test may reach many refusals.
  A test that calls only a refusal's error constructor does not reach the refusal.
- No test asserts the static prose of a stencil, spec, doc or other text: reading the text judges its wording.
- A test never takes its expected value from a helper it shares with the code under test.
- A review fix adds a test only when the finding is a coverage gap:
  a case that broke before or is critical, with no test that catches its break.
  For any other finding it corrects the existing test that asserted the wrong thing.

A review raises these, each naming what grounds it:

- A redundant test is a finding that names the existing test already covering its behaviour, so it is fixed by folding or deleting;
  a vague "seems redundant" is no finding.
- Narrow tests one broad test could hold are a finding that names the broad test to merge them into,
  or the test that already catches what one to drop pins.
- A test that the skill or the rules above do not admit is a finding that names the rule it breaks.
- A finding that asks for a test names the table-driven test or flow it extends;
  one that asks for a new top-level test function names why no test of its package covers the area.
- A finding of a missing test names the case that broke before or is critical, and is never BLOCKING.
