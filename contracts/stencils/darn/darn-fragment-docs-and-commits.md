<!-- This is the end of the darn writer's Step 4 list: the docs a change updates, the PATTERN changes it applies, and its commits.
     internal/darnengine's makeChangeList joins it last, after the writer's test items and darn-fragment-measurements.
     Item 6 leaves when a step is committed to item 3, whose wording depends on whether the writer runs the gate.
     It declares no marker. -->

4. Update, in the same commits as the code, the docs the change makes stale: the package doc of each package whose behavior changes, `doc.go` for a Go package;
   the repository's overview doc only where the change makes it wrong, or, where it lists the modules, when the change adds or removes one,
   since what a module does goes in its package doc and never in the overview;
   and, when the repository has a `PATTERN.md`, its entry for a cross-cutting invariant the change changes,
   or adds when the new entry passes the bar the constraints in this prompt name.
   An entry of `PATTERN.local.md` takes no commit: ask your parent to record its change in the decision record, and with no parent give the entry's new text in the change description, for the operator to write with `lym heddle set` once the task has landed.
   Say which part changes: give the whole new rule line for a change of the rule, and for a change of the background the old text of the place, word for word, and its new text.
   A figure a doc or comment quotes as measured on a case the change alters is measured again from the current code, or dropped.
5. Apply each bullet of the record's `## PATTERN changes` section to `PATTERN.md` in your own commits.
   Leave out a bullet whose entry `PATTERN.local.md` holds and `PATTERN.md` lacks, and every bullet where only `PATTERN.local.md` exists: the landing writes those.
6. Commit on the task branch after each coherent step, at the point item 3 names, in small commits.
   Before each commit, check the comments you changed with `lym loom lint-comments --base <the merge base of HEAD with the parent tip>`,
   which lints the working tree from the commit the verify gate lints comments from.
   In the same message run `lym loom lint-limits`, which finds in seconds, with no test run,
   each help text over its byte cap and each package that declares more tests than its budget allows; fix what either reports.
   A text listed under `partly_read` was measured only in part,
   so when you lengthened one, measure the built command's help text yourself or take out as many bytes as you added.
   Never hold the change uncommitted until the end:
   a stall, a dead session or a reboot then loses at most one step, and your parent sees your progress in the branch's history.
   Never push: the landing steps that follow push the branch.
