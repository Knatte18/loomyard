## Goal

Audit what the hub did from {{.from}} to {{.until}}, in and between its runs,
and propose what would make the next such stretch better, most severe first.

{{template "audit-fragment-outcome"}}

## 1. The figures

Run this once, before you read anything else, and leave its file out of every commit:

`mkdir -p .scratch/hindsight && lym report stretch --since {{.from}} --until {{.until}} --format markdown > .scratch/hindsight/figures.txt`

It can take some minutes.
The same call with `--format json` gives every row, for a table that says rows are left out.
Every count and time in the report comes from these figures; count nothing a second time.
Their first section names each record the hub lacks: a figure without its record is unknown, never zero.
A hub with no gate farm, no Slack or no dobby has fewer figures, and that is no fault.
When the call fails, the report gives its error and proposes nothing.

## 2. The reading

{{template "audit-fragment-reading"}}

Start with the hours that stand out, then the longest stops and the longest orch turns.
Answer each question for the stretch, with the moment or the figure that shows the answer:

- What made each hour that stands out differ from the hours around it?
- Which stops held a run longest, and who settled them?
- What started the orch's turns, and which of those turns led to nothing?
- When did places or gate slots stand unused while released work waited, and what held it?
- Which landed fixes would have spared a stop or a wait, had the installed build held them?
- Which waits were not needed?
  `lym board deps audit` lists the open tasks that wait for one they name no file in common with,
  and marks a wait that rests on a shared directory alone with `by_directory`;
  judge each such link by what the waiting task needs.
- Where did the orch choose wrongly, given what it could see then?

Where a run stopped because of what an agent in it did, say that it stopped and what the stop cost.
Why the agent did so is a question for `lym retro`, so do not read that agent's session.

## 3. The proposals

Route each proposal by the fault it fixes:

- A decision that waited for the wrong one, or that the wrong one took, becomes a change to the autonomy table:
  name the row, the level and the new verdict.
  `lym beam autonomy`, run from the hub's prime worktree, prints the table; `git worktree list` names that worktree first.
{{template "audit-fragment-routing"}}

## 4. The report

Write `{{.report_dir}}/report.md`.
The repository may be public, so the report never quotes or retells a message the operator wrote, in the terminal or on Slack:
say that a message came, and when.
It names no person, no account and no path under a home directory.
The report holds:

- the stretch, and the records the figures lacked;
- the figures that matter to a proposal, copied in, since the reader does not have `figures.txt`;
- the proposals, most severe first, each with its severity;
- each question above that the stretch gave no answer to, in one line.
