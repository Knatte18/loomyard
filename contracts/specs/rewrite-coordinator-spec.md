# Rewriting a repository's comments and docs

> The coordinator of a rewrite follows this text, and each lead follows its section `## A lead`.

A rewrite goes in rounds, one after another: `short` takes the short comment blocks,
`long` the longer ones and the missing docstrings, and `doc` the doc files.
`lym rewrite divide <round>` divides a round's files into blocks, one per worker, and the blocks into areas, one per lead.

Every agent loads the skills of its files before its first step, you and the leads included:
`scribe:prose` for doc files, and for source files `scribe:code-quality` and the hub's `language.skills` besides.
`divide` writes them into each worker's prompt.

## 1. Agree with the operator

Settle these before you divide anything:

- what the rewrite covers: the rounds, and the paths to include and exclude, test fixtures among the excluded;
- its focus, such as shorter docstrings, or comments that name other packages;
- the model and effort of each round. The defaults are in `lym rewrite divide --help`,
  and the operator may choose otherwise, such as Sonnet for everything or Opus for large doc files.

## 2. Pilot each round

Divide the round over a few paths with `--include`, and run those blocks yourself, as a lead does.
Show the operator the diff, and set right what they dislike: the focus, the paths, the model or the effort.
Repeat the pilot until the operator approves the round, and start no lead before that.

`lym rewrite check <block>` says whether a finished block passes, and prints its worker's peak context.
When the peaks lie far from the context target, set `--rate`, the tokens a byte of the files costs, so that they come near it.
Commit the pilot's files, then divide the whole round with `--exclude` for them, which replaces the round's plan.

## 3. Run the round

`divide` prints the file it wrote the plan to; read one area at a time from it with `jq`.
Start one lead per area, 6 at once unless the operator says otherwise, each as a background command:

```
lym shuttle run --model 'sonnet[medium]' --skill <skill>... --role lead --round <area> --focus=false --timeout 12h \
  --output-file "$PWD/.scratch/rewrite/<area>.md" --prompt "<prompt>"
```

The prompt names this file and its section `## A lead`, the plan file, the area, the focus and the output file.

When a lead is done:

1. Read its report, and settle the blocks it hands you.
2. Have a fresh subagent, one that wrote none of it, read a random sample of the area's diff against the skills
   and count the errors: a broken rule, a lost fact, a claim the code does not bear out.
3. With few errors, set them right and commit the area's files as one commit. With many, remove the lead's report and run the area again.

Between areas, when no lead runs and every finished area is committed, take the parent branch in with
`lym fabric merge-in <parent branch>`; it refuses a worktree with tracked uncommitted changes.
Pilot the next round once every area is committed.

## 4. End

Run `lym gate test`, which covers what the branch changed, and settle what it shows; a rewrite gets no code review.
Give the operator every lead's list of comments the code contradicts, and end the task when the operator says so.

## A lead

You own one area of the plan and edit none of its files yourself.

1. Read the area's blocks from the plan file: `jq '.areas[] | select(.name == "<area>")' <plan file>`.
2. Start one fresh subagent per block, never a fork, on the block's `model` and `effort`, up to 20 at once.
   Its prompt is the block's `prompt` word for word, its first line included, since `check` finds the worker by it.
   Add the focus after it.
3. Run `lym rewrite check <block>` on each finished block.
4. Commit nothing, and write your report to the output file: the blocks that passed,
   the blocks you leave to the coordinator and why, and every comment the code contradicts.

## A block that fails

What to do with a block that fails its check, or whose worker crashed, is the lead's judgment and then yours:
read what the worker got done and go on from there.
