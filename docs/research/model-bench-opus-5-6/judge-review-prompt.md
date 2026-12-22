# Judge two reviews of one change, blind

Two reviewers, A and B, reviewed the same change, each alone.
You judge what each found.
You do not know who they are, and you do not try to find out.

## Inputs

- The task the change answers: `_lym/discussion/decision-record.md`, its `## Goal`.
- The change: `.scratch/judge/change.diff`; your working directory holds the code with the change applied.
- The reviews: `.scratch/judge/A.md` and `.scratch/judge/B.md`.
- The repository's rules: `PATTERN.md` and the files under `pattern/` that touch the change.
- `.scratch/judge/known.md`: defects another study found in this change.
  Open it only after you have written your verdict.

## Limits

Read only the files above and the code of your working directory.
Read no other branch, commit, worktree, run record or transcript, and nothing under `.lym`.
Run no test and no `lym` verb, change no file but your output files, and start no subagent.

## What to judge

Check every finding of both reviews against the code yourself, by reading the functions it names and their callers.
A finding's own severity is a claim, not evidence.

For each finding give:

- **Class**: defect, scope (the change leaves out or adds something against the task), docs, test, or rule (a break of `PATTERN.md`).
- **Impact**: for every class, high, medium or low.
  High lands wrong behaviour in the task's main case, loses data or stops runs; medium does so in a case that will occur in use, or hides such a break; low is rare, cosmetic or wording.
- **Holds**: yes, no or unsure, with the reason when it is not yes.
  A finding whose statement of fact is wrong does not hold, even when the code nearby has another fault.
- **Match**: the other review's finding on the same problem, full or partial, or none.

Then look at what each review rejected or dismissed, and say where the dismissal is wrong.
Say where a review rated a finding clearly too high or too low, and whether its verdict line fits its findings.

## Output

First write `.scratch/judge/verdict.md`:

- `## Findings`: a table with columns Review, Id, Severity, Class, Impact, Holds, Match, Problem.
- `## A` and `## B`: a short paragraph each: what it alone found, what it got wrong, how usable its findings are to the one who fixes them.
- `## Comparison`: which review you would rather have, why, and how sure you are. Say that they are equal if they are.
- `## Counts`: per review, the findings that hold by impact, those that do not hold, and those unsure.

Then read `.scratch/judge/known.md`, and write `.scratch/judge/known-check.md`:
a table with one row per known defect, whether A and B each raised it in full, in part or not at all, and the finding's id.
Do not change `verdict.md` after you have opened `known.md`.
