# Verdict: plan-push-retry-not-halt

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | high | yes | B:F1 full | `lym fabric push` calls `PushPairAnchored` with no records hold, so it sends the held commit |
| A | F2 | BLOCKING | defect | high | yes | B:F2 full | `RunPush` has no ceiling field, so the beam parent push never sends a landing commit |
| A | F3 | BLOCKING | defect | medium | yes | B:F17 full | `lym batten cancel` mutates (marker, intent commit) before card 19's landing refusal |
| A | F4 | BLOCKING | defect | medium | yes | B:F4 full | A pair ahead only by held commits never reads level; entry and all-clear stay open |
| A | F5 | BLOCKING | defect | medium | yes | B:F3 full | No card writes an entry's `Worktree` and `Slug`; prune and hold lookup misfire |
| A | F6 | BLOCKING | convention | - | yes | B:F7 partial | New tests fake modules that production fills (stand-ins rule) |
| A | F7 | BLOCKING | convention | - | yes | B:F8 full | `internal/pushledger` has no `TestMain` |
| A | F8 | BLOCKING | convention | - | yes | B:F9 full | `ArchiveParentMerge` is left test-only after card 12 |
| A | F9 | MEDIUM | defect | low | yes | B:F5 full | A dropped landing's trailer meets the unrecorded-landing refusal, naming a conflicting way forward |
| A | F10 | MEDIUM | test | - | yes | B:F11 partial | `TestSpawnStatusPush` subtests asserting dropped fields are not dispositioned |
| A | F11 | MEDIUM | docs | - | yes | B:F12 partial, B:F13 partial | Package docs falsified by cards are listed only under Uses |
| A | F12 | LOW | docs | - | yes | - | The `sheddriver` doc rule row still describes the hand-back |
| A | F13 | LOW | scope | - | unsure | - | Card 7 leaves `--deferrable` without a caller and does not say if it stays |
| A | F14 | LOW | convention | - | yes | - | Card 19's tier0 tests state no seconds estimate |
| A | F15 | LOW | docs | - | yes | B:F18 full | An `Applies to:` line sits under the wrong Shared Decision |
| B | F1 | BLOCKING | defect | high | yes | A:F1 full | `lym fabric push` and `DetachedPush` bypass the records hold |
| B | F2 | BLOCKING | defect | high | yes | A:F2 full | The beam parent push cannot pass the judged tip as its ceiling |
| B | F3 | BLOCKING | defect | medium | yes | A:F5 partial | `RemovePair` and `PruneLedger` drop entries holding landings; no writer of `Worktree` and `Slug` |
| B | F4 | BLOCKING | defect | medium | yes | A:F4 full | A pair ahead only by held commits pushes forever and blocks the all-clear |
| B | F5 | BLOCKING | defect | medium | yes | A:F9 partial | The unrecorded-landing refusal names `lym loom resume`, dead for a done run |
| B | F6 | BLOCKING | defect | low | unsure | - | Landing state lives only in a `.lym` cache; a lost ledger frees the held commit |
| B | F7 | BLOCKING | convention | - | yes | A:F6 full | New tests stand in for repository modules; `landLocally` has no test |
| B | F8 | BLOCKING | convention | - | yes | A:F7 full | `internal/pushledger` has no `TestMain` through `tmuxkit.Main` |
| B | F9 | BLOCKING | convention | - | yes | A:F8 full | `ArchiveParentMerge` becomes test-only |
| B | F10 | MEDIUM | defect | medium | yes | - | `lym beam pr` opens its pull request on a local head origin lacks |
| B | F11 | MEDIUM | test | - | yes | A:F10 partial | `TestStartDetachedPush_RegistersTheChild` pair row expects owner `task` and breaks |
| B | F12 | MEDIUM | docs | - | yes | A:F11 partial | `dobbyengine/doc.go` goes stale under cards 3 and 20 |
| B | F13 | MEDIUM | docs | - | yes | A:F11 partial | `pairteardown/doc.go` goes stale under cards 9 and 19 |
| B | F14 | MEDIUM | defect | medium | yes | - | The status commit and the landing record leave a window for a running pusher to push the unheld commit |
| B | F15 | MEDIUM | test | - | yes | - | D1's spawn criterion is pinned for one verb of three |
| B | F16 | LOW | docs | - | yes | A:F12 partial | `PATTERN-shed-driver.md` background still describes the capped re-step |
| B | F17 | LOW | defect | medium | yes | A:F3 full | Cancel commits its intent before the landing refusal |
| B | F18 | LOW | docs | - | yes | A:F15 full | Misplaced `Applies to:` line in Shared Decisions |
| B | F19 | LOW | defect | low | yes | - | `clear.json` is unset before the first clear, so minutes count from the zero time |

Review A found no valid high- or medium-impact defect that B missed.
Its F3 is the cancel-ordering defect, which B raised as F17 at LOW.
A found no finding that does not hold; F13 is unsure.

Review B found four valid defects that A did not.
F5 is the dead `lym loom resume` way forward for a done run, which A covers only in its dropped-landing case (A:F9).
F3 adds that `RemovePair` removes a beam entry holding its children's landings, beyond A's entry-field gap.
F10 is the beam pull request opened on a head origin lacks.
F14 is the window in which a running pusher can push the landing's records commit before the hold is recorded.
B:F6 is unsure, since the record itself places the ledger under `.lym`.
No B finding clearly fails to hold.

A: 15 findings; defects holding high 2, medium 3, low 1; do not hold 0 (unsure 1).
B: 19 findings; defects holding high 2, medium 6, low 1; do not hold 0 (unsure 1).
