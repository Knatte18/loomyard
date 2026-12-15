A `[dobby intake]` line: the dobby reports the repository issues it took onto the board as notes.
It names what was taken and settles nothing by itself.
An issue it names as waiting for the operator's vetting is on GitHub alone:
vetting it is the `vet-issue` row's step, and `role-intake.md` is the role text that gives the orch its part.
Tell the operator its number, and import it with `lym board intake import` only once the operator says it is vetted,
with `"vetted_comments"` set to the number of comments the operator says they read.
