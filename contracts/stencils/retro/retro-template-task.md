## Goal

Audit the landed runs below from their records and transcripts,
and propose changes to lym's agent environment, most severe first.
The figures count every run; you read at most {{.close_runs}} of them closely.

{{template "audit-fragment-outcome"}}

## The runs

The {{.run_count}} runs covered, landed after {{.from}} and up to {{.until}}:

{{.runs}}

Landings of that time whose run is unknown, and so not in the list: {{.unknown_landings}}.

## 1. The figures

Run this once from the repository root, before you read anything else:

`{{.tools_dir}}/retro.sh .scratch/retro --from <file>`

`<file>` is your decision record, the file this text stands in: the script takes the runs from the list above.
Give the call a timeout of 30 minutes; it reads hundreds of runs in some minutes and prints the time it took.
It writes `figures.md` and the tables behind it into `.scratch/retro`, and its header names each table and column.
Read `figures.md` whole, and take what a cut table leaves out from the `.jsonl` file it names, with `jq`.

## 2. The runs to read closely

Choose at most {{.close_runs}} runs from the figures.
Most of them stand out: start from `Runs that stand out` and from the outliers of the producers,
and take runs that stand out for different reasons.
Two or three are ordinary, from `Ordinary runs`, so that a habit every run shares is seen too.
When that is as many as the runs covered, read them all.
Note the reason for each choice as you make it: the report gives it.

Then run `tools/tokencount/tokencount.sh -out .scratch/retro/tokencount.md <slug>...` once over the chosen runs.
It writes each one's cost per segment and part.

What the two scripts write are scratch files: commit none of them.
When a script fails, say so in the report with its error, and work from the figures the other gave.

## 3. The reading

{{template "audit-fragment-reading"}}

Spread the moments over the chosen runs.
Answer each question for the runs, with the moment that shows the answer,
and say from the figures how many of all the runs it holds for, where they tell:

- Which producer's turns or cost stand out against its median, and what in the session made it so?
- Which serial single lookups could have shared a turn, and which instruction failed to batch them?
- Which commands did a guard refuse, and what led the agent to try them?
- Which verify gate failures went to a fixer or back to the writer, and could a check have caught the fault earlier?
- Which review findings recur across runs or rounds, and of which kind?
- Which instruction had no effect: a sentence the sessions broke, or one they never needed?
- Where did an agent search for something it should have been told: a path, a command, a format?

## 4. The proposals

Route each proposal by the fault it fixes:

{{template "audit-fragment-routing"}}

## 5. The report

Write `{{.report_dir}}/report.md`, and keep the directory's name as it is:
`lym retro` tells from the names of these directories where the next retro starts,
and a `retro-named-` one does not move that start.
The report holds:

- the window above, how many runs the figures count, not the list of them, and how many landings had an unknown run;
- each run read closely, with the reason it was chosen;
- the records that were missing, from `Missing records` in `figures.md`: each kind, how many runs lack it and which;
- the figures that matter to a proposal, copied from `figures.md` and `tokencount.md`, which the reader does not have;
- the proposals, most severe first, each with its severity, route, file and moment;
- the questions above that the runs gave no answer to, one line each.
