# Refusal contract: every refusal names its way forward

> **Status: Contract — kept on landing.** This doc defines the way forward a refusal names, the classes a refusal falls in, and which refusals get a test of their own; `PATTERN-refusal-way-forward` names the modules it binds.
> The refusal messages themselves live in the code, each ending in its `way forward:` clause; this doc lists no refusal.
> It is plain markdown, not registered in `contracts/specs/specs.go`.

## What a way forward is

A refusal has a way forward when its message names one of these:

1. a `lym` verb that makes progress from the refused state;
2. a transition the run takes by itself: a re-step, the next Master retry, a failure ladder rung;
3. a plain `git` command in a checkout the message names, when that work is the operator's and no `lym` verb covers it.

A way forward never names a command the agents' settings deny (`PATTERN-refusal-way-forward` holds the list);
when a step needs one, lym performs it itself, as `lym webster reset` does.

Hand-editing a lym-owned state file (`state.json`, `status.json`, `seed.json`, report files) never counts,
and neither does a code fix plus a deploy.
Waiting for a lock holder counts when the message names how to see the holder (`status`).
A way forward may name a `lym fabric` verb that the role guard refuses from a task session.
When a task session can reach that refusal, the way forward ends with the clause:
`; a session lym refuses the verb from reports status: FAILED and the orch runs it`.
The message carries it as a trailing `way forward: <verb | transition | git command>` clause.
A message that names its way forward in its own wording instead of the trailing clause keeps that wording.

## Classes

Every refusal sits in one class, and the class fixes its disposition.

| Class | Meaning | Disposition |
|---|---|---|
| correctness halt | proceeding could land wrong code, forge a judgment, or corrupt run state | halt; the message names the way forward |
| policy guard | steering or hygiene; proceeding lands nothing wrong | warn and record; never halt |
| transient | a condition that clears by itself or by a named action: lock held, merge in progress, I/O | halt without mutating state; the message names the retry |
| wiring guard | nil deps, an invalid producer list, empty paths; unreachable from any on-disk state a run can produce | fail loud; no reaching test |

A validation verb's findings envelope, such as `lym webster validate`'s, is that verb's verdict, not a refusal.
A test run that ends in go's own exit code is not a refusal either.

## Reaching tests

Refusals are tested broadly, never one test per refusal.
A broad test drives a verb through the states a run produces and asserts the message of each refusal it meets, way forward included;
one table-driven test may reach many refusals.
A refusal gets a test or a row of its own only when it broke before, or when it guards something critical:
a correctness halt whose miss would land wrong code, lose data or corrupt a record or run state.
A refusal no test reaches is never a blocking review finding.
Two kinds of refusal take no reaching test at all:

- a transient raw I/O failure (`stat`, `mkdir`, `read`, `write`, `rename`, `remove`) propagated with its context;
- a fail-loud wiring guard, which no on-disk state a run can produce reaches.
