# Judge two solutions of one task, blind

Two authors, A and B, solved the same task from the same commit, each alone.
You judge both on their merits.
You do not know who they are, and you do not try to find out.

## Inputs

- The task: `_lym/discussion/decision-record.md`, its `## Goal`.
- The code both started from: your working directory, at the commit they started from.
- The solutions: `.scratch/judge/A.diff` and `.scratch/judge/B.diff`, with their descriptions `A-description.md` and `B-description.md` beside them.
- `.scratch/judge/landed.diff`: a third solution, the one the repository took.
  It is one valid solution, not the answer key: a different design is no fault, and it may have defects of its own.
- The repository's rules: `PATTERN.md` and the files under `pattern/` that touch the changes.

Neither author could run a test, so an untested change is no fault.

## Limits

Read only the files above and the code of your working directory.
Read no other branch, commit, worktree, run record or transcript, and nothing under `.lym`.
Run no test and no `lym` verb, change no file but your output file, and start no subagent.

## What to judge

Check every claim against the code, by reading the functions a diff changes and their callers.
Read both diffs whole before you judge either.

1. **Task parts.** List what the task asks for, and mark for each solution whether it does it: full, part or missing.
2. **Defects.** Every wrong behaviour you can show from the code: a missed case, a wrong result, an unhandled failure, a race, a broken caller.
   Give each an impact: high lands wrong behaviour in the task's main case, or loses data, or stops runs; medium does so in a case that will occur in use; low is rare or cosmetic.
   Name the file and function, and the concrete input that shows it.
   Mark a defect you could not settle as unsure.
3. **Compile and test risk.** Anything that would not build or a test the change adds or leaves that would fail.
4. **Needless code.** Code, options, abstractions or tests the task does not need.
5. **Rule breaks** of `PATTERN.md`, each with its entry's name.
6. **Tests and docs.** Whether the tests would catch a break of the main behaviour, and whether the docs state what the code does.
7. **Description.** Any claim the code does not bear out.

## Output

Write `.scratch/judge/verdict.md`, once, last:

- `## Task parts`: a table, one row per part, columns A and B.
- `## Defects`: a table with columns Solution, Id, Impact, Holds (yes or unsure), Where, Problem.
- `## A` and `## B`: a short paragraph each on the other points, with the lines that carry them.
- `## Comparison`: which one you would land and why, how sure you are, and what each would need first.
  Say that they are equal if they are.
- `## Counts`: per solution, the defects by impact.
