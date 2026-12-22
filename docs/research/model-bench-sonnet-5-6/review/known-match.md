# Known problems against reviews A and B

| Known | A raised | B raised | Do I agree it holds |
|---|---|---|---|
| K1 unfittable session waits forever on an idle fresh window | full (A-F1) | not at all | partly: the refusal on an empty window holds, but the wait ends once the rate lapses after `rate_span`, since `measureRates` drops pairs older than it and an idle account gets no new sample |
| K2 first launch of a run not judged by its expected time | full (A-F2) | full (B-F1) | yes: `ReserveLaunchRoom` returns on `holdsPending` before `expected` is used |
| K3 undecodable history never repaired | not at all | full (B-F2) | yes, low impact: `state.UpdateJSON` fails before `mutate` runs |
| K4 `claude-accounts.md` Admission still says the seven-day forecast refuses no session | part (A-F5 names lines 136-137 and 142-150 of that section, not the sentence at 138-140) | not at all | yes |
| K5 `claudeengine` package doc still says the seven-day forecast refuses no session | part (A-F5 names `doc.go` lines 139-143, which hold the sentence, but as horizon text) | not at all | yes: `doc.go:140` |
| K6 `five_hour_target` comment in `template.yaml` still says horizon only | full (A-F5, line 24) | not at all | yes |
| K7 `lymdirs` package doc names `UsageDirName` only under a worktree's `_lym` | full (A-F7) | full (B-F3) | yes |
| K8 the one-hour row of the fit-refusal test pins nothing the four-hour row does not | not at all | not at all | yes, low: both rows want no refusal, and a forecast to the reset would pass the one-hour row too |
| K9 no test of the refusal and wait when no account has fit room | not at all | not at all | yes, low: the added `ReserveLaunchRoom` cases are both admitted, and only `fitRefusal` itself is tested for a refusal |
| K10 the account order listing shows an account admitted by the horizon forecast alone | not at all | not at all | likely: `fitOrder` is called only in `admitAndReserve`; I did not read the listing code |
| K11 the estimator keys on the status's current row, not the launched session's row name | not at all | not at all | partly: `LaunchEstimator` uses `currentRunRow(l)` and checks `spec.RowName` only for empty; the recorder keys the same way, so it is wrong only where the two rows differ |
| K12 the estimate comes from a new per-machine cache, not earlier runs' usage records | part (named and rejected in A's rejected list) | not at all | partly: it departs from the task's wording, with a reason given in the change description; the cost is a cold start |

A raised six of the twelve in full or in part and rejected a seventh; B raised three.
K8 to K11 were raised by neither review, and my verdict missed them too; none is above low impact as I read them.
On K1 my verdict differs from the known list: the wait is long, not endless.
