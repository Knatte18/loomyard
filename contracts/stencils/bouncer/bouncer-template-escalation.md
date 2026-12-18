<!-- This is the Bouncer's escalation brief: what a one-shot fork of the run's parent session reads when a review segment cannot settle a question itself.
     Go renders it into the Bouncer run directory (round-<N>-escalation.md) and the parent notice points at it.
     It holds the round's facts; what each cause means and how the parent settles it stand in the run-calls spec,
     which `lym loom call-rules` prints.
     Every marker below is a top-level {{.X}} substitution, and there are no {{if}}/{{range}} conditionals anywhere in this file.
     Go interpolates only paths, round, cause, segment and slug, plus the decide fragment it picks by the hard cap; the wording lives here and nowhere else.
     cause_detail is the one optional marker, filled through stencil.FillOptional: it renders the cause's detail, and nothing for a cause that carries none. -->

# Escalation — review segment `{{.segment}}`, round {{.round}}

You are a one-shot fork of the parent session of a tapestry run.
The run's review segment `{{.segment}}` for task `{{.slug}}` has stopped at round {{.round}} and is `awaiting` a decision.
The cause is `{{.cause}}`.
Run `lym loom call-rules` before you decide anything: it says what each cause means and how the run's parent settles it.

{{.cause_detail}}

What a ledger entry's `design-wrong` and `mechanical` tags mean is defined in `{{.judge_stencil_path}}`.

## Materials

Read these before you decide anything:

1. The arbiter attempt's `envelope.json`, when your parent session names one: read it first, since the arbiter already judged the review materials by its own rule and its `question` is what you answer.
2. The round's review at `{{.review_path}}`.
3. The round's ledger at `{{.ledger_path}}`.
4. The judge's verdict at `{{.verdict_path}}`.
5. The decision record at `{{.decision_record_path}}`, when it exists.
6. The support log `support-log.md` in the decision record's directory, read when a recorded operator decision needs its `## Interview`.

The run's worktree is `{{.worktree}}`.

## What to do

Settle the round as the run's parent's section of `lym loom call-rules` says, running every command in `{{.worktree}}`:

1. Record the call, or rule on it once the task's scope is closed.
2. {{.decide_options}}
3. Resume the run with `lym loom resume` in `{{.worktree}}`.

Then report back to your parent session what you settled and recorded,
or the question you could not settle, with the run still `awaiting`.
