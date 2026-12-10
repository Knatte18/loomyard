# Verdict: discussion-push-retry-not-halt

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | high | yes | B:F3 full | Nothing orders the board `done` after the parent push; `MarkTaskDone` pushes synchronously today |
| A | F2 | BLOCKING | defect | medium | yes | B:F1 full | A local landing cannot return done offline: owner reconcile and `ReadParentTips(true)` need origin |
| A | F3 | BLOCKING | defect | medium | yes | B:F2 full | A parent ahead of origin halts the next landing Stuck in `syncParent` |
| A | F4 | BLOCKING | defect | medium | yes | B:F15 full | D9 evaluates ignore rules from a tree, which git cannot do, and the case is unpinned |
| A | F5 | MEDIUM | defect | medium | yes | B:F4 full, B:F8 partial | A refused target leaves the ledger, so the all-clear and the bar misreport; the past-the-merge read flips |
| A | F6 | MEDIUM | defect | medium | yes | - | Protected-branch, archive and adopter-first cases of `pushParent` have no owner once the push leaves Finalize |
| A | F7 | MEDIUM | defect | medium | yes | - | D3 removes the entry that D2 uses to keep the last attempt, so the interval is lost |
| A | F8 | MEDIUM | defect | low | yes | B:F17 full | D7 reflog bound is unpinned and leaks both ways |
| A | F9 | MEDIUM | defect | medium | yes | B:F16 partial | D9 reaches nested repositories, and a resume has no way to find the merge commit |
| A | F10 | MEDIUM | defect | medium | yes | B:F11 partial | D1 keeps tender and hubreconcile board pushes synchronous though they are detached spawns |
| A | F11 | MEDIUM | convention | - | yes | - | No `Review:` criterion names the PATTERN background edits |
| A | F12 | MEDIUM | docs | - | yes | B:F18 partial | Records-before-code constraint is stated for every target but the landing target pushes code first |
| A | F13 | LOW | defect | low | yes | - | A branch with no tracking ref has no owed rule |
| A | F14 | LOW | docs | - | yes | B:F22 partial | D7 names a path set by reference to another entry's description |
| B | F1 | BLOCKING | defect | medium | yes | A:F2 full | Local landing waits on origin, contradicting the Goal and the D5 criterion |
| B | F2 | BLOCKING | defect | medium | yes | A:F3 full | A parent ahead of origin halts the next landing Stuck |
| B | F3 | BLOCKING | defect | high | yes | A:F1 full | Board write spawns the board sync, so `done` can reach origin before the parent push |
| B | F4 | BLOCKING | defect | medium | yes | A:F5 full | A refused target leaves the ledger and the hub reads as pushed |
| B | F5 | BLOCKING | defect | high | yes | - | The driver cannot hold the run lock between steps; its recheck exits as running-elsewhere, the driver lock is `DriverLock` |
| B | F6 | MEDIUM | defect | medium | yes | - | A crash between the local merge and the owed record loses the owed tip on resume |
| B | F7 | MEDIUM | defect | medium | yes | - | The records commit can reach origin before the parent |
| B | F8 | MEDIUM | defect | medium | yes | A:F5 partial | "Owes a landing push" is undefined for a refused push |
| B | F9 | MEDIUM | defect | medium | yes | - | A waiting run with an empty ledger never triggers the summary |
| B | F10 | MEDIUM | defect | medium | yes | - | D13 never removes a pair with pushes off, against D11 |
| B | F11 | MEDIUM | defect | medium | yes | A:F10 partial | D1 sorts push paths wrongly, tender spawns listed as synchronous and other sites missing |
| B | F12 | MEDIUM | defect | medium | yes | - | The pusher's `PushUntilLanded` and transport backoff break the once-per-interval rule |
| B | F13 | MEDIUM | defect | medium | yes | - | The step writes the halt note for a transient stop before the driver waits |
| B | F14 | MEDIUM | defect | medium | yes | - | A beam parent branch gets two pushers, the pair target and the landing target |
| B | F15 | MEDIUM | defect | medium | yes | A:F4 full | D9 ignore evaluation from a tree has no git read |
| B | F16 | MEDIUM | defect | medium | yes | A:F9 partial | D9 misfires on a fast-forward base and the resume's earlier clean check |
| B | F17 | MEDIUM | defect | low | yes | A:F8 full | D7 reflog bound unpinned, and the refusal has no way forward |
| B | F18 | MEDIUM | docs | - | yes | A:F12 partial | The declared PATTERN text contradicts D1's synchronous exceptions |
| B | F19 | MEDIUM | test | - | yes | - | Issue #238 has no red-first test |
| B | F20 | LOW | docs | - | yes | - | Permanent faults that read as network-class are not decided |
| B | F21 | LOW | docs | - | yes | - | D7 presents existing classification as new work |
| B | F22 | LOW | docs | - | yes | A:F14 partial | Other `updateRemoteBranch` callers are left unsettled |
| B | F23 | LOW | defect | low | yes | - | D8 does not say which pusher an owed prime push starts |
| B | F24 | LOW | docs | - | yes | - | The hand-commit reproduction needs a local commit |
| B | F25 | LOW | docs | - | yes | - | D9 removes ignored files that are not build output without saying so |
| B | F26 | LOW | convention | - | unsure | - | Open risk 1 is a writer's choice routed to the parent |
| B | F27 | NIT | docs | - | yes | - | D2 counts two keys while the record adds three |

## Review A

Every high- and medium-impact defect A found, B also found, except the three below.
A alone found the protected-branch, archive and adopter-first cases of `pushParent` left without an owner (F6).
A alone found that D3 removes the ledger entry holding the timing D2 relies on (F7).
A alone found that D9 can remove an ignored nested repository (F9, partial).
Every finding holds.

## Review B

B alone found these valid defects.
The run-lock wait in D6 cannot work, since the driver's recheck exits when it finds the run lock held (F5, high).
The crash gap between the merge and the owed record (F6).
The records commit reaching origin before the parent (F7).
The summary never covering a waiting run with an empty ledger (F9).
D13 contradicting D11 when pushes are off (F10).
The retry loops that break the interval (F12).
The halt note written by the step (F13).
Two pushers on a beam parent (F14).
B:F26 is a judgement call and is marked unsure.
Every other finding holds.

A: 14 findings; defects holding: high 1, medium 8, low 2; findings that do not hold: 0.
B: 27 findings; defects holding: high 2, medium 14, low 2; findings that do not hold: 0 (1 unsure).
