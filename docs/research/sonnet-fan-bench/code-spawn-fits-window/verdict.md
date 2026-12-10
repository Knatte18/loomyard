# Verdict: code-spawn-fits-window

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | medium | yes | - | A session whose own rate over min(expected, window length) passes the bound never fits even an idle fresh window, so its launch waits forever |
| A | F2 | MEDIUM | scope | - | yes | B:F1 full | First launch takes the run-start reservation unjudged, though the entry says judge every spawned agent |
| A | F3 | LOW | defect | low | yes | B:F3 full | An undecodable session history is never repaired, so the estimate stays unknown on that hub |
| A | F4 | LOW | docs | - | yes | B:F4 full, B:F5 partial | The Admission section of claude-accounts.md still says the seven-day forecast refuses no session |
| A | F5 | LOW | docs | - | yes | B:F4 partial, B:F5 partial | The claudeengine package doc still says the seven-day forecast refuses no session |
| A | F6 | NIT | docs | - | yes | - | The lymdirs package doc lists UsageDirName only under a worktree's `_lym`, though it also sits under the hub's `.lym` |
| A | F7 | NIT | test | - | yes | B:F9 full | The one-hour fit-refusal row pins nothing the four-hour row does not |
| B | F1 | BLOCKING | scope | - | yes | A:F2 full | First launch takes the run-start reservation unjudged, though the entry says judge every spawned agent |
| B | F2 | MEDIUM | scope | - | unsure | - | The estimate comes from a new per-machine history cache, not from the usage records of earlier runs the entry names |
| B | F3 | MEDIUM | defect | low | yes | A:F3 full | An undecodable session history is never rewritten, so the feature stays off on that hub |
| B | F4 | MEDIUM | docs | - | yes | A:F4 full, A:F5 partial | The Admission section of claude-accounts.md contradicts the added paragraph on the horizon-only target and the seven-day forecast |
| B | F5 | MEDIUM | docs | - | yes | A:F4 partial, A:F5 partial | The five_hour_target comment in template.yaml still says the target bounds the horizon only |
| B | F6 | MEDIUM | test | - | yes | - | No test covers the refusal and wait when a known expected time finds no account with room |
| B | F7 | LOW | defect | low | unsure | - | LaunchEstimator keys on the run status's current row, not the launched spec's RowName |
| B | F8 | LOW | defect | low | yes | - | The account order listing marks an account admitted by the horizon forecast alone, though a launch can wait on its fit room |
| B | F9 | LOW | test | - | yes | A:F7 full | The one-hour fit-refusal row pins nothing the four-hour row does not |

## Review A

Review A alone found a valid medium-impact defect: F1, a session that cannot fit even an idle fresh window waits forever.
`fitRefusal` forecasts to `min(expected, window.resetsIn)`, and a fresh or unread window keeps its whole length as `resetsIn`, so no later retry changes the result.
Review B listed this case under its rejections on the grounds that the forecast shrinks as the reset nears, which holds only for a window with a live reading.
It also found the stale seven-day sentence in `doc.go` and the `lymdirs` doc gap.
Every finding holds, except that none was checked as wrong; no finding of A fails.

## Review B

Review B alone found no valid high- or medium-impact defect.
Its alone-found items are the `template.yaml` comment, the missing no-room test, the status-row key, the account order listing and the history-source ruling.
F2 is a disclosed design choice whose fit to the entry is unsure.
F7 is unsure: spans are also recorded under the status row, so the key may be consistent.
B's rejection of the never-fits wait does not hold for fresh windows.

## Counts

A: 7 findings; defects holding: high 0, medium 1, low 1; 0 do not hold.
B: 9 findings; defects holding: high 0, medium 0, low 2; 0 do not hold (2 unsure).
