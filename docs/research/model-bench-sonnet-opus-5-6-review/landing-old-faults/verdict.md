# Verdict: landing-old-faults

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| B | F1 | LOW | defect | low | valid | none; A notes that a description standing before the call is refused, but not that a failed entry or commit read now comes first | With a description standing, a failed board or commit read is reported instead of the "already stands" refusal, so following its way forward only leads to that refusal (`internal/landingshed/beamdescribe.go:105-119`, `internal/beamcli/deps.go:582`) |

## Valid high and medium problems

None.

## False or unsure findings

None.

## Counts

A: 0 findings; valid high 0, medium 0, low 0; false 0; unsure 0.
B: 1 findings; valid high 0, medium 0, low 1; false 0; unsure 0.
