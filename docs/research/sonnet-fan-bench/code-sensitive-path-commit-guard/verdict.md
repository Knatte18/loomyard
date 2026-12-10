# Verdict: code-sensitive-path-commit-guard

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | high | yes | B:F1 full | Master's batch_failed rung runs recover-batch; the batch-start reset is refused while run.lock is held, so the secret stays in history |
| A | F2 | BLOCKING | defect | medium | yes | - | AddedFilesBetween diffs net trees, so a secret added then deleted within the batch passes |
| A | F3 | BLOCKING | convention | - | unsure | - | New tests skip t.Parallel without naming shared state |
| A | F4 | MEDIUM | defect | medium | yes | B:F2 full | Correctness-finding path returns before the secret check, and recover-batch keeps the secret |
| A | F5 | MEDIUM | test | - | yes | B:F4 full | No test covers hub-added patterns through the real wiring |
| A | F6 | LOW | defect | low | yes | B:F5 full | Doc and way forward say reset leaves the file on disk; reset removes it, so the delete step is a no-op |
| A | F7 | LOW | test | - | yes | - | Untouched-index guarantee of a refused Commit is unasserted |
| A | F8 | LOW | test | - | yes | - | NewPathsIn empty-pathspec early return is unpinned |
| A | F9 | LOW | test | - | yes | - | Secret check independence from a NEEDS_PARENT report is unpinned |
| A | F10 | LOW | test | - | yes | - | ShippedPatternWinsOverAdded row uses the same string, so it cannot fail |
| B | F1 | BLOCKING | defect | high | yes | A:F1 full | Master stencil answers batch_failed with recover-batch and forbids other resets, so the reset never runs |
| B | F2 | MEDIUM | defect | medium | yes | A:F4 full | Correctness-finding path skips the secret check |
| B | F3 | MEDIUM | defect | low | yes | - | A parent merge-in's added files count as the batch's additions and can fail the batch in a loop |
| B | F4 | MEDIUM | test | - | yes | A:F5 full | wireHub's secret_paths loader into record-batch is untested |
| B | F5 | LOW | defect | low | yes | A:F6 full | Way forward names a delete the reset already did; doc comment is false |
| B | F6 | LOW | defect | low | yes | - | A staged secret file stays in the index after deletion, so the refusal repeats |
| B | F7 | LOW | defect | low | unsure | - | Matching is case-sensitive, so .ENV and Credentials.json pass |
| B | F8 | LOW | test | - | yes | - | TestLoadSecretPathMatcher rows repeat the matcher table |
| B | F9 | LOW | test | - | yes | - | Narrow secretpath tests belong in the table test |

Review A found the valid medium-impact defect that a secret added and deleted inside one batch passes the net-tree diff.
All its defect findings hold.
The t.Parallel finding is a convention claim I could not fully confirm.

Review B found no high- or medium-impact defect that A lacks.
Its merge-in finding holds as a rare edge, and its staged-index finding holds as low.
The case-sensitivity finding is unsure, since the board entry names the patterns literally.

A: 10 findings; defects holding: 1 high, 2 medium, 1 low; 0 findings do not hold.
B: 9 findings; defects holding: 1 high, 1 medium, 3 low; 0 findings do not hold.
