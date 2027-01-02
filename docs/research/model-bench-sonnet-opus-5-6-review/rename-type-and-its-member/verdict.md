# Verdict: rename-type-and-its-member

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | MEDIUM | defect | medium | valid | B F2, full | A foreign owner (every Rust owner) matches a renamed type by bare name in any unit, so a sound pair is refused and an impossible one accepted |
| A | F2 | MEDIUM | defect | medium | valid | B F1, part | A type rename on a later card licenses the new owner name on an earlier card, whose done-check cannot pass |
| A | F3 | MEDIUM | defect | medium | valid | B F3, full | A C# member whose parameter list or interface type argument names the renamed type passes the gate under the old name and can never be finished |
| A | F4 | MEDIUM | defect | low | valid | B F6, part; B dismissed the partial-type half in `## Rejected` | `ScopeGuard` leaves out an enclosing type although an unglyphed part, or the head of a partial type that gained or lost a part, changed too |
| A | F5 | LOW | scope | low | valid | none | A Rust trait or inline module around a targeted member is still reported |
| A | F6 | LOW | defect | low | valid | B F8, full | The refusal says to add an owner pair the card already holds |
| A | F7 | LOW | docs | low | valid | none | The `checkHandleMalformed` comment still says only a Create handle has its unit half read |
| B | F1 | MEDIUM | defect | medium | valid | A F2, part | An owner pair on another card is accepted whatever the card order or batch, so split plans can end in `rename-not-done` |
| B | F2 | MEDIUM | defect | medium | valid | A F1, full | The bare-name match takes another unit's type for the member's own and tells the author to write an impossible handle |
| B | F3 | MEDIUM | defect | medium | valid | A F3, full | The right parameter list or interface type argument is refused and the old one passes the gate |
| B | F4 | MEDIUM | rule | low | valid | none | The misspelled-unit row is removed with no `Loosened-Check:` trailer in the range |
| B | F5 | MEDIUM | defect | low | valid | none | A part of a partial type changed in another file is reported neither as a symbol nor as a file |
| B | F6 | LOW | docs | low | valid | A F4, part | The `typesHoldMembers` comment contradicts the Python row that sets it |
| B | F7 | LOW | defect | low | valid | none | A pending handle under a renamed inner owner does not follow a renamed outer owner, and the new check then blocks it |
| B | F8 | NIT | defect | low | valid | A F6, full | The refusal advises a pair the card already has |

Notes on single rows:

- A F2 and A F6 name lines 320 and 341 of `renameowner.go`, which has 130 lines; the functions they name are right, and the code is at lines 93 and 115.
- A F4, A F5 and the parameter-list half of A F3 and B F3 are stated as not covered in `_lym/landing/summary.md`. The gaps are still real in the code.
- B F4 follows the repository's rule to the letter, in `contracts/stencils/loom/loom-rubric-code-review.md`. The task asked for the reversed behavior, and the row at `glyphchain_test.go:475` asserts it, so no coverage is lost.

## Valid high and medium problems

**P1** medium, raised by both (A F3, B F3).
- Problem: In C#, renaming `Order` and `Order.Merge(Order)`, or `Repo.SaveOrder(Order)`, on one card cannot be finished. The handle with the new parameter type is refused, and the handle with the old type or with no list is accepted and stands for a member the correct edit never declares. `IStore<Order>` as an explicit interface has the same fault.
- Evidence: `internal/planglyph/handle.go:315` refuses any written list that differs from the old one. `handle.go:41` replaces only `Owner` in the expected glyph, so `Params` keeps the old type. `renameowner.go:60` keeps the old type arguments.
- Cost if landed: The card passes the plan gate and its done-check then blocks with `rename-not-done` after a correct edit, so the run is stuck. It hits C# plans that rename a type together with a member that takes it, which is a usual domain rename. The fault existed before the change, which leaves this part of the main goal unmet.
- Shown by: no compile or test gate; the first run of such a plan shows it at the done-check.
- Mending later: medium, since the card's renames must reach the parameter and type-argument comparison, with spec text and rows. Nothing is lost for good; the plan can be rewritten.

**P2** medium, raised by both (A F2 for the later-card shape; B F1 for that shape and the shared-batch shape).
- Problem: `renamedOwner` accepts a new owner name from a pair on any card, and demands it only for a pair on the same card. An earlier card may write the new type name before the type has it. Two cards in one batch may also leave the member under the old type name.
- Evidence: `renameowner.go:90-93` sets `renamed` with no look at card order. `planglyph.go` hands done cards in as well, so order could be told. `internal/planparser/targetdirs.go:356-358` compares member covers by equality, so `internal/batcher/boundary.go` does not part the two cards. `donecheck.go:115-116` then looks up both sides as written.
- Cost if landed: The plan gate passes and the done-check blocks with `rename-not-done`. The first shape needs an oddly ordered plan. The second needs a grouping batchifier, not the default one-card `identity`.
- Shown by: no gate or existing test; the run of such a plan shows it at the first affected batch.
- Mending later: small for the order check in `renamedOwner`, medium with the batch boundary. The plan can be repaired by hand.

**P3** medium, raised by both (A F1, B F2).
- Problem: For Rust every owner component is matched by bare name in any unit. With `Config` declared in `a.rs` and `b.rs`, a card that renames `a.rs#Config` and `b.rs#Config.load` is refused and told to write `b.rs#Settings.fetch`, which can never exist.
- Evidence: `renameowner.go:53-60` checks the unit only when the owner is not foreign, and `rustForeignOwners` returns 0, so all owners are foreign. The advice is built from `wanted`, set at `renameowner.go:90`.
- Cost if landed: A sound plan is blocked, and following the message gives a plan that passes the gate and sticks at the done-check. It needs two Rust types of one name and both renames on one card, so it is seldom. The summary states the wrong acceptance, not the wrong refusal.
- Shown by: no gate or existing test; the plan gate shows the refusal at once, but with misleading advice.
- Mending later: medium, since the check must learn whether the member's own unit declares the type. Splitting the pairs over two cards avoids it meanwhile.

## False or unsure findings

None.

## Counts

A: 7 findings; valid high 0, medium 3, low 4; false 0; unsure 0.
B: 8 findings; valid high 0, medium 3, low 5; false 0; unsure 0.
