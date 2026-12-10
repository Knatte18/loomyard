# Verdict: discussion-raddle-recipe

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | high | yes | B:F1 full | D9 skip-if-present keeps the old stored proposal and part records after a D8 return and re-approval |
| A | F2 | MEDIUM | defect | medium | yes | B:F6 partial | D8 return starts a new session while the old output file exists, which shuttle refuses or which a kept approval ends at once |
| A | F3 | MEDIUM | defect | medium | yes | - | Board draft rule makes promoted and filed tasks draft, so "released in one write" is impossible |
| A | F4 | MEDIUM | defect | medium | yes | B:F4 full | D9 step 2 stores part records before step 3 creates the entries, and StoreDecisionRecord refuses an absent entry |
| A | F5 | MEDIUM | defect | low | yes | B:F16 full | No done marker for step 3, so a crash retry's re-check fails on its own slugs |
| A | F6 | MEDIUM | defect | low | yes | B:F5 full | raddle_auto_approve is read live, so a mid-run flip skips the hash match |
| A | F7 | MEDIUM | defect | low | yes | B:F15 partial | D8 judges new entries by dates, but a promote keeps a note's dates, so a promoted note passes unseen |
| A | F8 | MEDIUM | defect | low | yes | B:F11 full | D8 counts an entry gone from the board as landed, though remove and rename are not landing |
| A | F9 | MEDIUM | defect | low | yes | - | D6 refuses a pruned weighed dependency at approval that D8 says passes |
| A | F10 | MEDIUM | defect | medium | yes | B:F7 full | Auto mode stores no cold proposal, yet D9 step 1 and D14 use one |
| A | F11 | MEDIUM | defect | medium | yes | B:F14 partial | Usage files have no committer, D13 names no source after teardown, record-only runs are undefined |
| A | F12 | MEDIUM | defect | low | yes | B:F2 full | Codex token split left as an open risk the repo settles, and D12 never gives Codex a UsageReader |
| A | F13 | MEDIUM | convention | - | yes | B:F19 full | PATTERN-run-usage-record text contradicts D12 and D13 |
| A | F14 | LOW | docs | - | yes | - | "Forks included" in D12 is ambiguous against the support log |
| A | F15 | LOW | defect | low | yes | - | D7 states no outcome for a hash mismatch at Raddle-File |
| A | F16 | LOW | defect | low | yes | B:F8 full | No waiting notice after a D8 return |
| A | F17 | LOW | defect | low | yes | B:F10 full | D2's one-recipe bound breaks by dropping the sketch label in a separate write |
| A | F18 | LOW | defect | low | yes | - | A slug filed and pruned can be filed again, so the raddle store matches two proposals |
| A | F19 | LOW | defect | low | yes | - | D11's sent-marker is per pawl run and not tied to a successful post |
| A | F20 | LOW | docs | - | yes | B:F20 full | A stencil requirement sits in Open risks, not in D4 |
| A | F21 | LOW | convention | - | yes | B:F17 partial | D9's bound rests on code facts no Constraint cites |
| B | F1 | BLOCKING | defect | high | yes | A:F1 full | Stale store and part records are skipped on retry after a filing-time return |
| B | F2 | MEDIUM | defect | low | yes | A:F12 full | Codex token split left as an open risk, and Codex has no UsageReader |
| B | F3 | MEDIUM | defect | medium | yes | - | D13's `prices` key duplicates the engine's MessagePricer and loses the one-hour cache-write rate on session totals |
| B | F4 | MEDIUM | defect | medium | yes | A:F4 full | Part records have no path into the board store before the entries exist |
| B | F5 | MEDIUM | defect | low | yes | A:F6 full | The auto-approve key's read time is unbounded, and Raddle-File never re-runs D6 |
| B | F6 | MEDIUM | defect | medium | yes | A:F2 partial | An approval survives a D8 return, so an unchanged file files with no new approval |
| B | F7 | MEDIUM | defect | medium | yes | A:F10 full | No cold proposal exists in auto mode |
| B | F8 | MEDIUM | defect | low | yes | A:F16 full | The waiting notice is not repeated after a return |
| B | F9 | MEDIUM | defect | medium | yes | - | Marking the entry done at step 3 hides later halts from the board |
| B | F10 | MEDIUM | defect | low | yes | A:F17 full | D2's bound breaks when the sketch label is dropped |
| B | F11 | MEDIUM | defect | low | yes | A:F8 full | Gone from the board is treated as landed |
| B | F12 | MEDIUM | defect | medium | yes | - | No check that the parts together carry every PATTERN change of the Sketch |
| B | F13 | MEDIUM | defect | low | yes | - | The cost fit ignores whether a run started from a stored record |
| B | F14 | LOW | defect | low | yes | A:F11 partial | Record-only runs have no size record for the fit |
| B | F15 | LOW | defect | low | yes | A:F7 partial | The re-check misses existing entries that gain a module label |
| B | F16 | LOW | defect | low | yes | A:F5 full | No done marker for step 3 |
| B | F17 | LOW | defect | low | yes | A:F21 partial | Uncited facts, and a done entry with notify_on_land survives Prune, contrary to D9 |
| B | F18 | LOW | defect | low | unsure | - | The raddle store's route to origin is unstated |
| B | F19 | LOW | convention | - | yes | A:F13 full | PATTERN-run-usage-record text overreaches |
| B | F20 | LOW | docs | - | yes | A:F20 full | A stencil requirement is filed as an Open risk |

## Review A

Review A alone found these valid medium-impact defects.
F3 shows from `internal/boardengine/doc.go` that a promoted or filed task is draft after the write, so D2 and D9 cannot release in one write.
F11 shows that batten's run commit pathspec in `internal/battencli/commitstatus.go` holds no `_lym/usage/` path, and that D13 names no source after teardown.
All of its findings hold.
Review B rejected the draft-rule point, but the board's own doc comment supports A.

## Review B

Review B alone found these valid medium-impact defects.
F3 shows D13 adding a second price table beside the engine's `MessagePricer`, which prices per message and so keeps rates a session total loses.
F9 shows `SetRunStatus` skipping a done entry, so a halt after step 3 never shows on the board.
F12 shows D6 checking decision, criterion and risk coverage but not PATTERN-change coverage.
F6 is a medium defect that A covers only in part.
F18 is unsure, since the record places the store beside `board.json` and does not say how it is committed.
All other findings hold.

A: 21 findings; defects holding: high 1, medium 5, low 11; 0 do not hold.
B: 20 findings; defects holding: high 1, medium 6, low 10 (plus 1 unsure); 0 do not hold.
