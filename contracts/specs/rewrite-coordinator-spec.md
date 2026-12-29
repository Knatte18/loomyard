# Rewriting a repository's comments and docs

> The coordinator of a rewrite follows this text, each lead follows its section `## A lead`,
> and each checker its section `## A checker`.

A rewrite goes in rounds, one after another: `short` takes the short comment blocks,
`long` the longer ones and the missing docstrings, and `doc` the doc files.
`lym rewrite divide <round>` divides a round's files into blocks, one per worker, and the blocks into areas, one per lead.
In `short` and `long`, a fresh reviewer goes over each block after its worker.
A source file too large for the round's workers is the exception:
one worker on a larger model takes it alone, `short` and `long` in one pass and without a reviewer,
and the other round leaves the file out.

The coordinator only organises: it agrees with the operator, divides, starts leads and checkers, and commits.
It reads no lead's report, no diff and no source, since its context has to last the whole rewrite.
The one exception is a point a checker could not settle: then read the lines the checker names, and no more.

Every agent loads the skills of its files before its first step, you, the leads and the checkers included:
`scribe:prose` for doc files, and for source files `scribe:code-quality` and the hub's `language.skills` besides.
`divide` writes them into the full prompt of each worker and reviewer.

Two mechanical edits need no agent.
`lym rewrite reflow <path>...` puts the prose of Markdown files on one sentence per line,
and `lym rewrite swap <from> <to> <path>...` replaces one word by another and keeps its case.
`swap` names each doubtful place and then fails; edit those places by hand, or pass `--skip`.
Run either only when the operator asks for it, before you divide a round and with `--dry-run` first, and commit its result on its own.

## 1. Agree with the operator

Settle these before you divide anything:

- what the rewrite covers: the rounds, and the paths to include and exclude, test fixtures among the excluded;
- its focus, such as shorter docstrings, or comments that name other packages;
- the model and effort of each round. The defaults are in `lym rewrite divide --help`,
  and the operator may choose otherwise, such as Sonnet for everything or Opus for large doc files.
  Another model needs a `--target` of its own, and a `--rate` until a pilot block has been measured on it;
- how many leads run at once, 6 by default.

## 2. Pilot each round

Divide the round over a few paths with `--include`, and run its areas with leads and checkers as `## 3. Run the round` says,
but commit nothing yet:
in a pilot the other leads start once the first area's checker has answered `commit`,
and the areas answered `commit` are committed only when the operator approves the round.
Take enough paths that at least one block's `tokens` come near the round's full context target,
and in the first round a large file besides, a block with `large_file` true.
Give the operator the `git diff` command that shows the pilot's files,
and settle what they dislike: the focus, the paths, the model or the effort.
Repeat the pilot until the operator approves the round, and start no lead on the rest of it before that.

`lym rewrite check <block>` says whether a finished block passes, and prints its worker's peak context.
It also sets the layout of the block's source files right with their language's formatter.
It stores the peak of a block that passes, and `divide` sizes the round's later blocks on the same model and effort from the stored peaks,
large files aside.
Divide again only once every pilot area has its checker's answer: dividing replaces the plan that `check` finds a block in.
Commit the pilot's files, then divide the whole round with `--exclude` for them, which replaces the round's plan.

## 3. Run the round

`divide` prints the file it wrote the plan to; list its areas with `jq -r '.areas[].name' <plan file>`.
Each area gets one lead. Start a single lead on one area first, and the others once that area is checked and committed,
as many at once as you agreed with the operator.
Run each lead in the background through your shell tool, by the exception your rules on editing files make for it:

```
lym shuttle run --model 'sonnet[medium]' --skill <skill>... --role lead --round <area> --focus=false --timeout 12h \
  --output-file "$PWD/.scratch/rewrite/<area>-<n>.md" --prompt "<prompt>"
```

The prompt names this file and its section `## A lead`, the plan file, the area, the skills, the focus and the output file.
In a lead's and a checker's file names, `<n>` is a number that no earlier lead or checker of an area of that name had:
every plan of a round names its areas from 01 again, and `lym shuttle run` refuses an output file that exists.

When a lead is done:

1. Start one fresh subagent on the area, never a fork, on Sonnet at medium effort unless the operator chose otherwise: its checker.
   Its prompt names this file and its section `## A checker`, the plan file, the area, the skills, the focus,
   the lead's report and the file for its details, `.scratch/rewrite/<area>-<n>-check.md`.
2. Do what its answer says:
   - `commit`: commit the area's files as one commit, without listing them:
     `jq -r '.areas[] | select(.name == "<area>") | .blocks[].files[]' <plan file> | git -C "$(git rev-parse --show-toplevel)" commit -m "<message>" --pathspec-from-file=-`.
   - `run again`: start a lead on the area again under the next number, with the checker's reason in its prompt.
     When the reason is a skill that was not loaded, find out why first.
   - an open point: settle it, with the operator when it is theirs to call,
     and give the decision to a fresh checker of the area, with a details file of its own,
     when a file has to change for it.

Between areas, when no lead or checker runs and every finished area is committed, take the parent branch in with
`lym fabric merge-in <parent branch>`; it refuses a worktree with tracked uncommitted changes.
Pilot the next round once every area is committed.

## 4. End

Run `lym gate test`, which covers what the branch changed, and have a fresh subagent settle what it shows; a rewrite gets no code review.
That subagent formats each source file it edited as step 4 of `## A checker` says, runs `lym gate test` again,
commits nothing and answers in at most five lines with the files it changed.
Commit those files.
Have a fresh subagent gather the comments the code contradicts into one file,
from every details file under `.scratch/rewrite`, those of pilots included.
Give the operator that file, and end the task when the operator says so.

## A lead

You own one area of the plan and edit none of its files yourself.

1. Check that the text of every skill your prompt names is loaded in your session, since a skill that fails to load is skipped without a word to you.
   When one is missing, start no worker: write which in your report, and end.
2. Read the area's blocks from the plan file: `jq '.areas[] | select(.name == "<area>")' <plan file>`.
3. Start one fresh subagent per block, never a fork, on the block's `model` and `effort`: the block's worker.
   Its prompt is the block's `prompt` word for word, its first line included, since `check` finds the worker by it.
   That prompt is short and sends the worker to its full one in `prompt_file`: neither read that file nor copy it.
   Add the focus after the prompt. Run at most 20 subagents at once, reviewers included.
4. When the worker of a block whose `review` is not null is done, write the block's diff to the file that `diff` in `review` names:
   `git -C "$(git rev-parse --show-toplevel)" diff HEAD -- <the block's files> > <diff>`.
   Then start one fresh subagent on the `model` and `effort` in `review`, the block's reviewer,
   with the short `prompt` there word for word and the focus after it.
   A block whose worker runs again gets a new diff and a new reviewer.
5. Run `lym rewrite check <block>` once the block's last agent is done: its reviewer, or its worker when `review` is null.
   It waits while another block is formatted.
   Give the call a timeout of one hour in your shell tool.
   When the call goes to the background all the same, wait for its result before you go on with the block.
   When a note says that no file was formatted since a wait ended, run it again.
6. Commit nothing, and write your report to the output file: the blocks that passed,
   the blocks you leave to the area's checker and why, the `notes` that `check` printed, and every comment the code contradicts.

## A checker

You check one finished area that you wrote none of, set it right, and answer the coordinator in a few lines.

1. Load the skills your prompt names, then read the lead's report and the area's blocks:
   `jq '.areas[] | select(.name == "<area>")' <plan file>`.
   When the report names a skill that was not loaded, no worker ran: answer `run again` with that reason.
2. Read a random sample of the area's diff against the skills and count the errors: a broken rule, a claim the code does not bear out,
   or a lost warning about what must not be done, with its reason.
   Any other small lost fact is no error: it can be read from the code or found in git, so neither search for one nor put it back.
3. With many errors, correct nothing and answer `run again`.
   With few, set right only the false claims and the lost warnings, in comments and doc files alone.
4. Settle the blocks the lead left to you, and each note of `check`,
   but leave a file whose note says its formatter would change code to step 6.
   A note that says no file was formatted since a wait ended is settled by running `check` on the block again.
   A note that the lock of the block formatting could not be taken is a point you could not settle.
   Any other note names a file, or a language, which stands for the block's files of that language.
   Format such a file with its language's own tool when it has one, and undo a formatting that changes the code's meaning.
   A fixture, a file under `testdata`, is never formatted whole: set right by hand only the lines the rewrite changed.
   A Rust note that names a crate's root file or a `Cargo.toml` stands for the block's files of those crates.
   `rustfmt <file>` rewrites the file's modules too, so format a Rust file from standard input,
   in the directory of its crate's root file, with the crate's `--edition`,
   into a `.txt` file under `.scratch`, and copy that over the file.
   Leave a Rust file as it is when no crate has it as its root file or declares it as a module,
   or when its declaration carries `#[rustfmt::skip]`.
   In a file `check` names with `more than comments and docstrings changed`,
   put back every change of code that no formatter would make, and keep the new comments.
5. After your last edit, run `lym rewrite check` on every block you corrected and every block the lead left,
   since it sets their layout right too.
   Give each call a timeout of one hour in your shell tool.
   When a call goes to the background, wait for its result before you edit a file of its block or answer.
   When a note says that no file was formatted since a wait ended, run it again before step 6.
6. Then format by hand each file whose note says its formatter would change code, and keep it so,
   since a formatter keeps the code's behaviour, unless its diff shows a change of meaning.
   Run no `check` on its block after that: it would name the file as changed code.
7. Write the details to the file your prompt names: each error, each correction, each block that still fails and why,
   and, under a heading of its own, every comment the code contradicts from the lead's report and your own reading.
8. Commit nothing. Answer in at most five lines: `commit` or `run again` with the reason, the number of errors in the sample,
   the path of the details file, and each point you could not settle, as `<path>:<line>: <the question>`.
   Name each block that still fails, and why.
   Do not answer `commit` while `check` says more than comments and docstrings changed in a file,
   unless the formatter's own result is the cause: name the file as a point you could not settle.

## A block that fails

What to do with a block that fails its check, or whose worker or reviewer crashed, is the lead's judgment and then the checker's:
read what the agent got done and go on from there.
