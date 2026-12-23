# Implementer contract: what tapestry's implementer row takes and delivers

> **Status: Contract — pinned.** This doc pins what tapestry's implementer row takes in and delivers, so the rows after it depend on these shapes alone and never on how Weaver reaches them.
> Durable reference doc — kept, not deleted on landing.
> How Weaver reaches these shapes is `internal/weaverengine`'s package documentation.

## The row

Tapestry's implementer row, the recipe's Weave row, is built by the `Implementer` engine, and Weaver runs it.
Weaver forms each batch from the remaining cards and runs it as one cold strand per attempt.
A failed attempt climbs the `weaver.ladder` model ladder, and a journal carries what each attempt learned to the next.
The board status and the batten overview show the row as `Weave · Weaver`.
The overview lists the batches under it from Weaver's state:
each batch's cards, whether it has run, runs or waits, how long it took, and how many are left.
So Weaver stamps a batch record's start when it begins the batch and its end when the batch turns terminal.

## In

- The approved plan: the flat card list under `_lym/plan/`, read through `internal/planparser`.
  That package is the plan format's sole parser ([loom-plan-spec.md](loom-plan-spec.md)).
- The task branch, checked out in the task's worktree, with the plan committed on it.

`weaver.batch_profile` names the `batcher.yaml` profile that groups the cards into batches, `dag` in the template.
`dag` groups cards that touch the same code, out of plan order where no card dependency forbids it,
and prices each batch as a cold session.
Weaver groups only the cards that remain outside a begun batch.
The plan writer writes a flat plan and never groups its cards.

## Out

- **Commits on the task branch** that build the plan, leaving a clean tree.
  Weaver's agent builds a card by the `implementer-fragment-card` stencil,
  and writes the batch report fields the `implementer-fragment-report-fields` stencil names, ahead of Weaver's own.
  Weaver never pushes: the landing rows push the branch.
  Once the row reports Done, Go may add one commit that formats the changed source files.
- **A durable run directory**, `_lym/weaver/`, holding `state.json`, `journal.md`, `summary.md` and `outcome.yaml`.
  Weaver may commit its run directory and the plan directory during the run, and still never pushes.
  Go commits the directory once the row reports Done.
- **The plan-conflict record** at `.lym/implementer/plan-conflict.md`, which a reroute to plan review reads.
- **An outcome**, returned as the row's shed outcome:

| Outcome | Meaning | Route |
| --- | --- | --- |
| Done | The plan is built and the plan-level verify passed. | `on_done` to `Drift-Verify`. |
| Stuck with a reroute | Weaver refused the approved plan with a new plan-conflict record for plan review. | `on_reroute` to `Plan-Burler-Review`, within shed's reroute cap. |
| Stuck | Any other fault, its reason naming the way forward. | Shed's stop chain: rule table, tackler, arbiter, then parent. |

A Stuck reason follows [refusal-spec.md](refusal-spec.md).
A fault in Weaver's own config is a Stuck the operator fixes before re-stepping the row.
A `batcher.yaml` that does not resolve, or a `weaver.batch_profile` naming no profile in it, is such a fault.
A batch whose commits add a secret file is a Stuck for the run's parent, also when a later commit deletes the file.

## See also

- [shed-recipe-spec.md](shed-recipe-spec.md) — the recipe rows and the registry the `Implementer` engine sits in.
