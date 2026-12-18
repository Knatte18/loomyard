# Implementer contract: what tapestry's implementer row takes and delivers

> **Status: Contract — pinned.** This doc pins what every implementer that runs tapestry's implementer row takes in and delivers, so the rows after it never depend on which implementer ran.
> Durable reference doc — kept, not deleted on landing.
> How one implementer reaches these shapes is that implementer's own spec, such as [webster-spec.md](webster-spec.md).

## The row

Tapestry's implementer row, the recipe's Weave row, is built by the `Implementer` engine.
Its name is the act every implementer does, so it does not change with the implementer that runs it;
the board status and the batten overview show that implementer beside it, as `Weave · Weaver`.
The overview lists the batches under it from the run-plan state every implementer records:
each batch's cards, whether it has run, runs or waits, how long it took, and how many are left.
So every implementer stamps a batch record's start when it begins the batch and its end when the batch turns terminal.
The engine builds the implementer that the `arras.implementer` key names.
The row reads that key through its `implementer_setting: arras.implementer`.
The key is settable per task through `run_settings`,
and a value outside the closed implementer table in `internal/shedrecipe` refuses when the recipe builds.
Every implementer builds the same row with the same edges, so which implementer runs never skips or enters a row.

| Value | Implementer |
| --- | --- |
| `webster` | One long-lived Merriam session forking one implementer per execution batch ([webster-spec.md](webster-spec.md)). |
| `weaver` | One Go row that forms each batch from the remaining cards and runs it as one cold strand per attempt, climbing the `weaver.ladder` model ladder, with a journal. |

A run never switches implementer with work half built.
Once either implementer holds a begun batch, it is the run's active implementer, whatever the setting says.
A run whose two implementers both hold begun batches is refused, and the refusal names how to end the run you do not mean to keep.

## In

- The approved plan: the flat card list under `_lym/plan/`, read through `internal/planparser`.
  That package is the plan format's sole parser ([loom-plan-spec.md](loom-plan-spec.md)).
- The task branch, checked out in the task's worktree, with the plan committed on it.

How the cards are grouped into units of work is the implementer's own call, configured by the implementer's own config:
each names a `batcher.yaml` profile under its `batch_profile` key, `webster.batch_profile` and `weaver.batch_profile`.
Webster's template names `wide` and weaver's names `dag`.
Both group cards that touch the same code, out of plan order where no card dependency forbids it.
`wide` prices each batch at its position in the session a webster fork inherits,
and `dag` prices each one as a cold session.
Each implementer groups only the cards that remain outside a begun batch.
The plan writer writes a flat plan and never groups its cards.

## Out

- **Commits on the task branch** that build the plan, leaving a clean tree.
  Each implementer's agent builds a card by the `implementer-fragment-card` stencil,
  and writes the batch report fields the `implementer-fragment-report-fields` stencil names, ahead of its own.
  The implementer never pushes: the landing rows push the branch.
  Once the row reports Done, Go may add one commit that formats the changed source files.
- **A durable run directory** of the implementer's own under `_lym/`, holding its state file and run record.
  An implementer may commit its run directory and the plan directory during the run, and still never pushes.
  Go commits the directory once the row reports Done.
  Webster's is `_lym/webster/`, holding `state.json`, `outcome.yaml` and `summary.md`.
  Weaver's is `_lym/weaver/`, holding `state.json`, `journal.md`, `summary.md` and `outcome.yaml`.
- **The plan-conflict record** at `.lym/implementer/plan-conflict.md`, a path both implementers write.
  It belongs to no implementer, so a reroute to plan review finds a conflict whichever implementer refused.
- **An outcome**, returned as the row's shed outcome:

| Outcome | Meaning | Route |
| --- | --- | --- |
| Done | The plan is built and the plan-level verify passed. | `on_done` to `Drift-Verify`. |
| Stuck with a reroute | The implementer refused the approved plan with a new plan-conflict record for plan review. | `on_reroute` to `Plan-Burler-Review`, within shed's reroute cap. |
| Stuck | Any other fault, its reason naming the way forward. | Shed's stop chain: rule table, tackler, arbiter, then parent. |

A Stuck reason follows [refusal-spec.md](refusal-spec.md).
A fault in the implementer's own config is a Stuck the operator fixes before re-stepping the row.
A `batcher.yaml` that does not resolve, or a `batch_profile` naming no profile in it, is such a fault.

## See also

- [webster-spec.md](webster-spec.md) — the `webster` implementer's own cross-module contract.
- [shed-recipe-spec.md](shed-recipe-spec.md) — the recipe rows and the registry the `Implementer` engine sits in.
