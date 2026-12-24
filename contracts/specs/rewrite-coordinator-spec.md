# Rewriting a repository's comments and docs

> The coordinator of a rewrite follows this text, and each lead follows its section `## A lead`.

A rewrite goes in rounds, one after another: `short` takes the short comment blocks,
`long` the longer ones and the missing docstrings, and `doc` the doc files.
`lym rewrite divide <round>` divides a round's files into blocks, one per worker, and the blocks into areas, one per lead.
In `short` and `long`, a fresh reviewer goes over each block after its worker.
A source file too large for the round's workers is the exception:
one worker on a larger model takes it alone, `short` and `long` in one pass and without a reviewer,
and the other round leaves the file out.

Every agent loads the skills of its files before its first step, you and the leads included:
`scribe:prose` for doc files, and for source files `scribe:code-quality` and the hub's `language.skills` besides.
`divide` writes them into the prompt of each worker and reviewer.

## 1. Agree with the operator

Settle these before you divide anything:

- what the rewrite covers: the rounds, and the paths to include and exclude, test fixtures among the excluded;
- its focus, such as shorter docstrings, or comments that name other packages;
- the model and effort of each round. The defaults are in `lym rewrite divide --help`,
  and the operator may choose otherwise, such as Sonnet for everything or Opus for large doc files.
  Another model needs a `--target` of its own, and a `--rate` until a pilot block has been measured on it;
- how many leads run at once, 6 by default.

## 2. Pilot each round

Divide the round over a few paths with `--include`, and run those blocks yourself, as a lead does.
Take enough paths that at least one block's `tokens` come near the round's full context target,
and in the first round a large file besides, a block with `large_file` true.
Show the operator the diff, and set right what they dislike: the focus, the paths, the model or the effort.
Repeat the pilot until the operator approves the round, and start no lead before that.

`lym rewrite check <block>` says whether a finished block passes, and prints its worker's peak context.
It stores the peak of a block that passes, and `divide` sizes the round's later blocks on the same model and effort from the stored peaks,
large files aside.
Check every pilot block before you divide again: dividing replaces the plan that `check` finds a block in.
Commit the pilot's files, then divide the whole round with `--exclude` for them, which replaces the round's plan.

## 3. Run the round

`divide` prints the file it wrote the plan to; read one area at a time from it with `jq`.
Each area gets one lead. Start a single lead on one area first, and the others once every block of that area passes its check,
as many at once as you agreed with the operator.
Run each lead in the background through your shell tool, by the exception your rules on editing files make for it:

```
lym shuttle run --model 'sonnet[medium]' --skill <skill>... --role lead --round <area> --focus=false --timeout 12h \
  --output-file "$PWD/.scratch/rewrite/<area>.md" --prompt "<prompt>"
```

The prompt names this file and its section `## A lead`, the plan file, the area, the skills, the focus and the output file.

When a lead is done:

1. Read its report, and settle the blocks it hands you.
   When it names a skill that was not loaded, no worker ran: find out why, remove the report and start the lead again.
2. Have a fresh subagent, one that wrote none of it, read a random sample of the area's diff against the skills
   and count the errors: a broken rule, a claim the code does not bear out,
   or a lost warning about what must not be done, with its reason.
   Any other small lost fact is no error: it can be read from the code or found in git, so neither search for one nor put it back.
3. With few errors, set right by hand only the false claims and the lost warnings, and commit the area's files as one commit.
   With many, remove the lead's report and run the area again.

Between areas, when no lead runs and every finished area is committed, take the parent branch in with
`lym fabric merge-in <parent branch>`; it refuses a worktree with tracked uncommitted changes.
Pilot the next round once every area is committed.

## 4. End

Run `lym gate test`, which covers what the branch changed, and settle what it shows; a rewrite gets no code review.
Give the operator every lead's list of comments the code contradicts, and end the task when the operator says so.

## A lead

You own one area of the plan and edit none of its files yourself.

1. Check that the text of every skill your prompt names is loaded in your session, since a skill that fails to load is skipped without a word to you.
   When one is missing, start no worker: write which in your report, and end.
2. Read the area's blocks from the plan file: `jq '.areas[] | select(.name == "<area>")' <plan file>`.
3. Start one fresh subagent per block, never a fork, on the block's `model` and `effort`: the block's worker.
   Its prompt is the block's `prompt` word for word, its first line included, since `check` finds the worker by it.
   Add the focus after it. Run at most 20 subagents at once, reviewers included.
4. When the worker of a block whose `review` is not null is done, write the block's diff to the file that `diff` in `review` names:
   `git -C "$(git rev-parse --show-toplevel)" diff HEAD -- <the block's files> > <diff>`.
   Then start one fresh subagent on the `model` and `effort` in `review`, the block's reviewer,
   with the `prompt` there word for word and the focus after it.
   A block whose worker runs again gets a new diff and a new reviewer.
5. Run `lym rewrite check <block>` once the block's last agent is done: its reviewer, or its worker when `review` is null.
6. Commit nothing, and write your report to the output file: the blocks that passed,
   the blocks you leave to the coordinator and why, and every comment the code contradicts.

## A block that fails

What to do with a block that fails its check, or whose worker or reviewer crashed, is the lead's judgment and then yours:
read what the agent got done and go on from there.
