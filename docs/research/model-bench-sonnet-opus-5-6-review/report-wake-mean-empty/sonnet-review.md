---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    origin: lens:code-scope
    location: internal/reportengine/weeks.go:158
    summary: The wake mean still adds the parent-review and alignment wakes that only older records hold, so older and newer weeks are not comparable
    fix: "In fillWakes (internal/reportengine/weeks.go) add only the batten source's Total to total, such as total += run.Wakes[SourceBatten].Total inside the inMean block, and drop the per-source addition in the loop over run.Wakes, which keeps filling w.Wakes for every source. Rewrite the comments that state the old rule to say the mean counts batten wakes alone: the Week doc (WakesPerRun) and the fillWakes doc in weeks.go, and the two wake-mean lines under Weekly aggregates in internal/reportengine/doc.go. In internal/reportengine/weeks_test.go rename the wake-mean row and change its expected mean from 2 to 1 (3 runs, 2 wake runs), and change the W02 value in TestRenderMarkdown from 3.00 to 1.00; the per-kind wantWakes map stays. Unverified: that the edited assertions still fail once the code they cover is broken."
---

The change makes `wakes_per_run` non-empty for weeks of newer runs, and the tests call passed.
One finding stands: what the mean counts.

`lym gate test` (diff scope): tier0 ran 8500 passed, 0 failed, 189 skipped; the guard runs of tier0 and tier1 passed.
No other tier was run.

### [MEDIUM] The mean mixes source sets across weeks

**Location:** `internal/reportengine/weeks.go:158`

**Issue:** The decision record's idea is to "take the mean over the sources runs still have".
`fillWakes` admits a run on the batten source but then adds every source the run holds.
An older run that holds parent-review or alignment records adds their wakes, and a newer run cannot hold either.
The report's question is whether wakes per run fall, and under this rule the weekly mean can fall only because those two records stopped being written.

Current runs do still ask the parent orch (`internal/burlerengine/parentreview.go`), in a record the report does not read.
So older weeks count parent asks that newer weeks leave out.
Reading that newer record is outside this task.

The writer's summary gives a reason for keeping the old wakes: they did wake the orch.
That is true of a single run, but it does not make the weeks comparable.
The per-kind `Wakes` table keeps those wakes visible under the fix.

## Rejected

- The new `doc.go` line saying the two sources exist only in older runs' records is history in a comment: it states a constraint of the data that explains the counting rule, and nothing in the current code writes either record the report reads.

Focus points with no finding:

- Holding the batten source is equivalent to `row.Wakes[SourceBatten] != nil`, and a run without it has unknown batten wakes, so leaving it out is right.
- The changed tests fail against the old `fillWakes` by hand trace, tell batten-only counting and runs without batten apart from the chosen rule, and keep the former per-kind and lacking-count assertions.
- No comment or report wording outside the edited lines still describes the old mean.
