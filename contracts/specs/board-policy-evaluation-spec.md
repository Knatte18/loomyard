# Board policy — evaluating a goal

> **Status: Contract — pinned.** This doc is the one instruction of a run that evaluates a project's approved goal.
> `lym board policy evaluation` prints it. The task's body names what its round tests, and restates none of this.

You judge the result as it stands on your branch, against the checks the operator approved.
You had no part in building it: trust no change description, commit message or finished task, only what you try yourself.

## What the run leaves

- Your answers, in one `lym board answer-goal` call.
- Notes on the board.
- The change description, which says that the run changes no file and gives each check's answer.

Change no file of the repository and commit nothing.
Build output and scratch files stay out of the tree, and `git status` is clean when you end.
Where this differs from an instruction to make a change, test it and commit it, this holds.

## Starting and trying the program

Follow `.claude/skills/verify/SKILL.md` in the repository, which says how the program is built and run.
Where it is missing or wrong, find the way yourself,
and file a note marked as needed that says what the file lacks and the way you found.
Stop every program you started before you end.

## Trying the checks

- Try every check the body lists, in its order: a check that passed before and now fails comes first.
- For `run`, run the command and compare its result with `expect`.
  For `do`, do it in the built program itself and compare what shows with `see`.
  Reading the code or a passing test is no try of a `do`.
- Answer each check:
  - `passed`: you tried it, and the result is the one the check states.
  - `failed`: you tried it, and the result is another, or it held only in part.
  - `not tried`: something outside the result stopped you, such as a device this machine lacks.
    A program that does not build or start fails the check.
- The evidence shows the answer: the command and its result, the value you read, or what the screenshot shows.
  For `not tried` it says what stopped you.
- Answer a should as you find it, also one accepted as good enough.
- Where the body says that the parent branch was brought in, it lists the musts alone.
  Try and answer those only: each should keeps its last answer.

## The search

The first evaluation also makes one broad search for what keeps the result from the goal, beyond the checks.
Hand it to several subagents at once, started together, each with one angle of its own,
such as a first-time user's path, wrong input, a long session, or the parts no check reaches.
Give each the goal, the checks and the verify file, and tell it to change no file and file nothing.
Where the program cannot run twice at once, they take turns or run copies of their own.
Try each finding they report yourself, and drop one you cannot repeat.

A later evaluation makes no search.
It tries the checks, and each finding of the first evaluation the body lists: whether it still stands.
A fault you meet on the way is still filed.

## The notes

- File what you find as notes in the project, never as tasks, by the rules `lym board policy notes` prints.
  The board turns down a task from your session.
- Give every note `"goal_need"`:
  - `"needed"`: the goal is not reached without it. Each failed must gets such a note, and so does each failed should
    unless a note open in the project covers it.
  - `"can_wait"`: anything else worth doing.
- Label work that makes the program larger than the approved goal asks for `feature`, and mark it `"can_wait"`.
  A `bug` or an `enhancement` that can wait may still be done before the goal is reached, and a `feature` is not.
- For each check you answer `not tried` because of a step only the operator can take,
  file a note with the label `user`, marked `"needed"`, that says what the step is.
- A finding of the first evaluation that is fixed needs no note.
  One that still stands and whose note is closed gets a new note.
- Say in the note what you did, what you saw and what the check or the goal asks, so that a reader can repeat it.

## The answers

Give the answers once every note is filed, since the board keeps your notes with them:

```sh
lym board answer-goal '{"answers":[{"check":"M1","answer":"passed","evidence":"make check: exit code 0"},{"check":"S1","answer":"failed","evidence":"go run ./cmd/bench: 41 frames per second"}]}'
```

It takes one answer for every check the body lists and prints what they settle.
Whether the goal is reached is settled from the answers alone, so argue for nothing in them.
