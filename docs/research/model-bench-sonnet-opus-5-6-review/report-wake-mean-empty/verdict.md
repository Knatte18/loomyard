# Verdict: report-wake-mean-empty

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | MEDIUM | defect | low | valid | none; B considered it and dismissed it (Focus entries, 2) | `fillWakes` (`internal/reportengine/weeks.go:158`) adds parent-review and alignment wakes that only older runs' records hold, while newer runs' parent asks (`internal/burlerengine/parentreview.go`) go unread, so the weekly mean drops partly because of the record change. Low because the rule is documented, the table shows wakes per source beside the mean, older full-source runs were counted the same way before, and the default twelve-week window (`internal/reportcli/cli.go:30`) leaves those weeks behind soon. |

## Valid high and medium problems

None.

## False or unsure findings

None.

## Counts

A: 1 findings; valid high 0, medium 0, low 1; false 0; unsure 0.
B: 0 findings; valid high 0, medium 0, low 0; false 0; unsure 0.
