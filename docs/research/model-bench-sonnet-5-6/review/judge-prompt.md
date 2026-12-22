# Judge two code reviews, blind

Two reviewers read the same change at commit `c06e3ae0b` of this repository, made on `0312ee037`.
Judge their reviews as A and B.
You are not told who wrote which: do not guess, and do not look for it.

## What to read

- The task the change was made for: `.scratch/judge-review/task.md`.
- The change: `.scratch/judge-review/change.diff`.
- The reviews: `.scratch/judge-review/A.md` and `.scratch/judge-review/B.md`.
- The reviewed code: `git show c06e3ae0b:<path>` and `git grep <pattern> c06e3ae0b -- <path>`.
  Your working tree stands at a later commit, so read the reviewed code only this way.
- The change description the reviewers had: `.scratch/judge-review/change-summary.md`.

Read no later commit, since a later one shows how the change was corrected.
Read nothing under `docs/research`, no other directory beside this worktree, no session transcript and no other branch.
Run no test, no build, no `lym` verb and no subagent, and change no file but your two outputs.

## Step 1 — Judge

Check every finding against the code yourself: follow the calls it names, and do not trust its wording.
For each finding of each review give:

- **holds**: `yes`, `partly`, `no` or `unsure`, with the code that settles it;
- **class**: `defect`, `scope`, `docs`, `test` or `convention`;
- **impact**: `high`, `medium` or `low`, by what happens in a real run, whatever severity the review gave it.
  High: wrong behavior in ordinary use, work lost, or a wait that never ends. Medium: wrong in a case that will occur. Low: the rest;
- **fix**: whether the proposed fix is right, incomplete or wrong;
- **match**: the finding of the other review that names the same problem, in full or in part.

Judge each review's rejected list the same way: name any rejection that throws away a real problem.
Judge whether each verdict, approved or blocking, was the right call on this code.
Then compare: the valid high- and medium-impact problems each found, those only one found, false findings,
which review you would rather hand to a fixer, and how sure you are.

Write this as markdown to `.scratch/judge-review/verdict.md`, once.
Open it with the comparison, then one table of all findings, then the reasons.

## Step 2 — Match against known problems

Only after `verdict.md` is written, read `.scratch/judge-review/known.md`: problems that earlier readers named in the same change.
For each, say whether A and B raised it, in full, in part or not at all, and whether you agree that it holds.
Do not change `verdict.md`.
Write the result as one markdown table with a short note to `.scratch/judge-review/known-match.md`, as the last thing you do.
