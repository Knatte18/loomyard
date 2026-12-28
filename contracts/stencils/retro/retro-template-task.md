## Goal

Audit the landed runs below from their records and transcripts,
and propose changes to lym's agent environment, most severe first.

{{template "audit-fragment-outcome"}}

## The runs

The runs landed after {{.from}} and up to {{.until}}:

{{.runs}}

## 1. The figures

Run each of these once from the repository root, before you read anything else:

- `{{.tools_dir}}/retro.sh .scratch/retro {{.run_slugs}}`
  writes `figures.md` and the tables behind it into `.scratch/retro`.
  Its header names each table and column.
- `tools/tokencount/tokencount.sh -out .scratch/retro/tokencount.md {{.run_slugs}}`
  writes each run's cost per segment and part.

The files they write are scratch files: commit none of them.
When a script fails, say so in the report with its error, and work from the figures the others gave.

## 2. The reading

{{template "audit-fragment-reading"}}

Answer each question for the runs, with the moment that shows the answer:

- Which producer's turns or cost stand out against its median, and what in the session made it so?
- Which serial single lookups could have shared a turn, and which instruction failed to batch them?
- Which commands did a guard refuse, and what led the agent to try them?
- Which verify gate failures went to a fixer or back to the writer, and could a check have caught the fault earlier?
- Which review findings recur across runs or rounds, and of which kind?
- Which instruction had no effect: a sentence the sessions broke, or one they never needed?
- Where did an agent search for something it should have been told: a path, a command, a format?

## 3. The proposals

Route each proposal by the fault it fixes:

{{template "audit-fragment-routing"}}

## 4. The report

Write `{{.report_dir}}/report.md`, and keep the directory's name as it is:
the next `lym retro` reads its stamp from it.
The report holds:

- the runs and the window above;
- the figures that matter to a proposal, copied from `figures.md` and `tokencount.md`, which the reader does not have;
- the proposals, most severe first, each with its severity, route, file and moment;
- the questions above that the runs gave no answer to, one line each.
