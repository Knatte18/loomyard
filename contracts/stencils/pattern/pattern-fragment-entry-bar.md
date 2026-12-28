<!-- This is the bar a new PATTERN entry passes, its one statement in the shipped stencils.
     It holds for every repository with a PATTERN.md or a PATTERN.local.md.
     The designer and implementer directives and the Discussion-Review and Code-Review rubrics point at its deployed file,
     and the orch role and the arbiter's repair verbs name it,
     so only a session that adds or judges an entry reads it.
     It declares no marker and no engine block. -->

## A new PATTERN entry earns its place

Every session that writes or judges code pays for each entry, and a long list hides the rules that matter most.
An entry a change adds to `PATTERN.md` or `PATTERN.local.md` passes all three parts:

- breaking the rule would be costly to undo;
- a careful writer who had not read the entry could plausibly break it;
- there was a real alternative that the rule turns down.

The text of an entry that fails goes in the package's doc, or in the failure message of the test that enforces it.

Two kinds of entry are not measured:

- one the operator asked for, when the decision record or the task's text says so, never on a guess;
- one that is only reworded, shortened or merged with another.

A review raises each entry that fails as a finding.
It names which part failed and why, in one sentence, and its fix moves the text as above.
