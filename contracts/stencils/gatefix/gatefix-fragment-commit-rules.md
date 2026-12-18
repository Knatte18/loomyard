<!-- This is what every gate fixer that commits its fixes does: the commit's subject and trailer,
     committing before a wider check, the failures such a check shows that are not its own, and a clean worktree.
     The job body of each such fixer includes it after its own rules, with no pipeline.
     It declares no marker and no engine block. -->

- Commit each fix with normal git from your working directory, with the subject `fix: <summary>`, where `<summary>` says what the fix repairs.
  Never commit a path under `_lym`.
- A fix that departs from a PATTERN entry because the entry forbids the way the failures call for records the departure as a `Pattern-Departure:` trailer in that `fix:` commit, in the shape the `## Pattern-Departure trailer` section of `loom-plan-spec.md` defines.
- Commit each fix before you run a wider check: the gate judges only the committed tree, and a fix left uncommitted when your time runs out is lost to it.
- A failure a wider check reports that the report does not list, and that your own edits did not cause, is not yours to fix:
  name it in your reply, with its test or file, and do not chase it: fix the listed failures and any your edits caused, then write your reply.
- Leave the worktree clean: no uncommitted change may remain when you end your work.
