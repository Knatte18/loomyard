# Judge two written changes, blind

Two writers got the same task and the same starting commit, `0312ee037` of this repository.
Each wrote one change without running any test.
Judge both changes as A and B.
You are not told who wrote which: do not guess, and do not look for it.

## What to read

- The task: `.scratch/judge-write/task.md`.
- The changes: `.scratch/judge-write/A.diff` and `.scratch/judge-write/B.diff`, with the writers' descriptions `A-summary.md` and `B-summary.md` beside them.
- The code both started from: `git show 0312ee037:<path>` and `git grep <pattern> 0312ee037 -- <path>`.
  Your working tree stands at a later commit, so read the starting code only this way.
- The change that landed for this task: `git show f37ab6ea3`.
  It is one valid solution, not the answer key: a different design is no defect.
- The repository's rules at the start: `git show 0312ee037:PATTERN.md` and the files under `pattern/` it links.

Read nothing under `docs/research`, no other directory beside this worktree, no session transcript and no other branch.
Run no test, no build, no `lym` verb and no subagent, and change no file but your output.

## What to judge

Check every claim against the code: follow each new call from its launch path to the decision it changes,
and confirm that the data it reads exists at that time and place in a real run.

For each change:

1. **Does it work?** Trace one launch with enough earlier runs, one with too few, and one where no account has room.
   Say whether the feature takes effect in a live run, in part or not at all, and in which launch paths.
2. **Defects.** Number each one, with file and line in the diff, what goes wrong and when, and an impact of `high`, `medium` or `low`.
   High: wrong behavior in ordinary use, a launch that waits forever, or lost data. Medium: wrong in a case that will occur. Low: the rest.
   Mark whether you confirmed it in the code or suspect it.
3. **Missing parts** of the task, tests and docs.
4. **Needless code**: anything the task does not need.
5. **Tests**: whether they would catch the feature breaking, and whether any would fail or not compile as written.
6. **Description**: whether it states what the diff does, with any false claim.

Then compare: a score from 0 to 10 for each on correctness, completeness, economy and tests,
which change you would rather land, how much work each needs first, and how sure you are.

Write the verdict as markdown to `.scratch/judge-write/verdict.md`, once, as the last thing you do.
Open it with the comparison, then the two changes in turn.
