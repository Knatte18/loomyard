# Whether a list of changed symbols would have caught missed defects

```yaml
date: 2026-12-26
commit: 80fa3f383
by: changed-symbols-review-check, darn writer on claude-opus-5-6
status: declined
outcome: >-
  declined; the changed-symbol list for review prompts is not built:
  of 18 defects that reviewers missed, it would have pointed clearly at none and come near two,
  and in both of those the reviewers already had the place in front of them.
```

[tsa-quarry-2026-10-24](quarry/tsa-quarry-2026-10-24/report.md) proposes, as its idea 3,
that a review prompt list the symbols the diff changes.
This study asks whether such a list, with where each symbol is used, would have pointed at defects that reviews let through.
It reads records only; nothing was built and no review was run again.

## Answer

No.
A yes needed several clear cases, and there is none.

| Would the list have pointed at the defect? | Defects |
|---|---|
| Yes, clearly | 0 |
| Near it, at a place the reviewers already had | 2 |
| No | 16 |

Three things explain it:

- **Most defects sit inside the code the diff shows.**
  In 9 of the 18 the fault is in the logic of a function the landing wrote or rewrote.
  A list of names and uses sends the reviewer to other places.
- **The rest are seldom joined by a changed symbol.**
  They run through a record, a reason text, another process, a race,
  or an unchanged function or limit that the new code relies on.
- **Reviewers already make this search.**
  The `code-affected-set` lens (`internal/lenses/template.yaml`) asks for everything that calls, reads or asserts
  each signature, output, key, message, file shape or behaviour the diff changes.
  The fork pre-read (`contracts/stencils/burler/burler-fork-reading.md`) asks for the callers and callees of each changed symbol.
  The first round of 16 of the 17 landings below ran that lens; `pytest-counter` ran no lenses.

The list would not be short either.
A rough count over 15 of the 17 landings gives 18 to 177 changed functions, types, constants and variables
in non-test Go, with a median of 63, before any use is listed.

## The two near cases

**`534f80fae`, a deadlock between two file locks.**
`orch-account-reserve` made `admitAndReserve` read the account file.
Its two callers, `ReserveAccount` and `ReserveLaunchRoom`, hold the session ledger's lock at that point,
while settling a worktree's row takes the two locks in the other order.
The list would have named `admitAndReserve` and both callers.
The review had them: its affected-set lens marks both callers as covered,
and the review itself rejects a finding there, noting that the call "takes an extra read under the ledger lock"
and that "the failure path is sound".
What it lacked was the other lock order, in code that no changed symbol names as a lock.

**`03c507f52`, a parked run read as a failed spawn.**
`parked-run-state` made `lym loom start` refuse a parked run without a refusal kind,
so batten's `childSpawnError` took the refusal for a failed spawn.
The list would have named `childStartArgs`, whose one use stands ten lines above the call of `childSpawnError`.
The diff changes that same line, so the reviewers had the place already.

## The 18 defects

The landing is the one whose review missed the defect.

| Fix | Landing | Defect | List? | Why |
|---|---|---|---|---|
| `534f80fae` | `orch-account-reserve` | Two locks taken in opposite orders | Near | See above |
| `03c507f52` | `parked-run-state` | A parked child read as a failed spawn | Near | See above |
| `40c57f3e1` | `usage-limit-wait` | An ended wait is lost when another writer saves the record | No | The other writers call `updateRelaunchRecord`, which the diff left unchanged; a round-3 fix check listed them and saw no gap |
| `895a67e2a` | `loom-stop-races` | The arbiter's own verbs are refused, since its marker is written too late | No | The new check reads a marker file whose writer the diff left unchanged; the affected-set lens had opened that file |
| `ef0b80b14` | `stale-branch-baseline-halt` | A merge note put first in a gate's reason hides the failure | No | `terminalGateStop` reads the reason text and uses no changed symbol |
| `4403ead51` | `full-tackler-arbiter` | The run watch reports a stop the arbiter still holds | No | The watch and the arbiter meet only in the run's records |
| `34a40766b` | `pytest-counter` | A large results file overflows the relay buffer | No | The limit, `RunBufferBytes`, was unchanged, and the diff shows the function that applies it |
| `42084e2a7` | `tenter-bump-v0-12-0` | Writes into tenter's private home count as host writes | No | The cause is the new behaviour of an outside tool |
| `8f03d9513` | `release-sign-install` | A deploy fails when `main` moves during it | No | A race on `HEAD` |
| `34a40766b` | `pytest-counter` | A FIFO at the results path hangs a farm run | No | Inside the new `resultsFileChunks` |
| `6f9bb4e7f` | `landing-queue-batch` | A batch gate that judged no code blames a run | No | Inside the new bisection |
| `9b2622f77` | `hub-event-writers` | Values of the machine and local config layers reach a pushed record | No | Inside the new `ConfigChangeDrafts` |
| `528af50ab` | `hub-view-frame` | A foreign clone is taken for the hub's prime | No | Inside `PrimeOfHub`, moved word for word; the lens had listed its callers |
| `c3d5a1d59` | `autonomy-core` | One failing message blocks the mailbox for good | No | Inside the new `readMailbox` |
| `4b4e69462` | `full-arbiter-rulings` | A granted extra round past the cap cannot run | No | Inside the new `GrantedRounds` and its sum in `atHardCap` |
| `f3b1ea605` | `dobby-intake-triage` | An early return drops an owed triage line | No | Inside the new `intakeStep` |
| `c0179e05d` | `fabric-core-pull-replay` | A pull walks the whole history while it holds two locks | No | A cost inside the rewritten read |
| `f9ec04981` | `kde-desktop-placement` | A window is placed from the wrong desktop, and full desktops keep extra windows | No | Inside the new `StandInAnchor` and the planner |

## What reviewers saw and let go

Four more defects came up in the search and are left out above, because the review had already described them:

- `bbbe8a2af`: round 1 of `dobby-pause-lift-resume` raised it as a MEDIUM decision finding.
- `700ce25f2`: round 2 of `budget-finding-farm-draining` described it under what it saw and did not raise.
- `f3b1ea605`, its lost verdict: a round-1 lens of `autonomy-two-levels` described the ordering and called it "Not reachable in practice".
- `34a40766b`, its deleted tree store: the check of the round-1 fix of `farm-over-private-net` described it as LOW and self-healing.

With `534f80fae` and `40c57f3e1`, that makes 6 of 22 defects where a reviewer or fixer had the right place and judged it harmless,
or had the defect and left it.
A list that points at places helps with none of them.

## How the defects were chosen

- The pool is the 291 commits on `main` since 2026-10-26 whose subject reads like a fix,
  the 11 commits that name a `Root-Cause`, and the bug entries the fixes came from.
- The landing at fault was found by `git blame` on the lines a fix changed, and by the landing the fix or its bug entry names.
  Blame alone misses a landing that broke code it never touched, where a list of uses would help most,
  so the messages and entries were searched for those cases in particular.
- A case is kept when the landing has an archived review, the fix corrects a defect rather than a chosen limit,
  and the cause is known.
  `5dfac8240` is left out because its fix calls the cause suspected and not confirmed.

## Limits

- The commits the reviewers read no longer exist.
  The landed commit stands in for them, so it also holds what the review's own fixes changed.
- Each landed diff was read at the faulty code, its changed symbols and their uses, not line by line.
- One reader made the judgements, knowing each defect.
  That favours the list: a place looks more telling once the defect is known.
- The 18 are cases that could be traced, not a random sample, so the shares do not carry over to all defects.
- The study does not test whether a list would save reviewers search time.
