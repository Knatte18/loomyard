# PATTERN-hub-events

The hub's event record and its web log are recorded only via `internal/hubevents`, their sole parser and writer,
under the board's write lock.
The record is in the Bolt checkout, the one checkout every machine of the hub shares.
The `internal/hubevents` package doc describes the lines, `digest.md`, replay and retention.

## Where an event is written

- An event is written where the change it reports is made, so no caller can forget it:
  the board's write section for every board write that changes an entry,
  the board's pulls and pushes for a replay's losses,
  and any other verb or program at the one call site that makes the change it reports.
- A run's own status writes make no event: `Board.SetRunStatus` and the pulled writes outside the write section.
- A config change is one event per changed key, written by the program that rewrote the file, never by `configengine`.
  An event of the machine or local layer never names a value.
- A program with no strand of its own, such as a dobby or hubreconcile, names itself as the actor.
- A web search or page fetch goes to the web log, not the event record:
  an engine's before-tool hook runs `lym shuttle hook-web` in the background,
  so the call never waits on the log and a failed append never blocks it: the hook is a log, never a barrier.

## A why on every call

A verb that writes an event takes an optional why: a `why` key in a board verb's payload,
`--rationale` on `lym loom decision add`, and `--why` on every other verb.
The why is one line on the event and is stored nowhere else.
A call without one records an empty why.

## Appends

- A caller that already holds the board's write lock appends with `AppendHeld`.
  Every other caller appends with `Append`, which waits at most five seconds for the lock.
- A failed append fails no verb: the verb goes on as if it had succeeded.
  `Append` also returns the error, and a caller may act on it without failing.
- `hubevents.Replayer` is registered wherever the board's replayer is.

## Bounds

- Clocks of a hub's machines may differ: the record orders by each line's own time and corrects no skew.
- Event text may quote an outsider's issue: the record is data for the operator, and no agent acts on it.

Review alone holds the rule; no test enforces it.
