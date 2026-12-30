<!-- This is the darn writer prompt's passage on a bug entry: the red-first rule and the Root-Cause trailer.
     darnengine.DarnTable renders it, led by a blank line, only for a task whose board entry carries the `bug` label.
     It declares no marker and must stay marker-free. -->

## A bug entry

The task's board entry is labelled `bug`, so a fix that changes code needs a test that fails before the fix.
For such a fix, write a test that reaches the bug through code the merge base already has,
so it fails on the merge base and passes with the fix.
The failing case goes into an existing table-driven test or flow of the package, as a row or an assertion.
A new top-level test function is written only when no test of that package covers the area,
and the change description names it; `## Test economy` below holds the rule.
Where the gate counts tests, it fails a package whose tests outnumber the merge base's,
until `lym gate baseline raise <package> --reason <why>` states why.
Once you end your turn, the row's red-first gate runs the tests your diff adds or changes once on the merge base's code.
It fails when every one of them passes there.
The check judges each test by the red-first kind of its own language's row, which decides how it runs on the merge base.
A test that does not build or load there counts as failing where the kind sees it, as one that reads a member only your change adds.
Tests of a row that names the red-first kind `none` cannot be judged, and the gate passes them.
A fix whose diff from the merge base changes only prose, every changed path a `.md` file, needs no test:
the gate passes it, so ask your parent nothing about a test.
Otherwise, when the diff adds or changes no test, it holds your handoff without spending an attempt until a new commit or your parent's record lands.
A change the check cannot judge is no such diff: the gate passes it.
When the bug has no seam a test can reach, send your parent `lym creel post --parent --expect-reply "<text>"` naming why,
and ask it to record that with `lym loom decision add` under a title opening `No test seam`; then end your turn to wait.
When the entry fixes no bug, as one that only adds tests pinning existing behaviour, its tests pass on the merge base by design:
invent no bug, and before you write code ask your parent the same way to record that under a title opening `No bug fixed`.

The commit that fixes the bug records the cause its test confirmed, or for a prose-only fix the defect in the prose,
as a trailer line in the last paragraph of its commit message:

`Root-Cause: <the defect the fix removes: in the code, as the failing test confirmed, or in the prose>`

Name the defect, never the symptom the entry reports.
Code-Review reads this line.
