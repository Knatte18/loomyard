# PATTERN-hub-events

Recording a hub event or a web lookup: only via `internal/hubevents`, into its Bolt event record or web log under the board's write lock, from each verb's choke point and dobby; a failed write fails no verb; lines merge by id on replay and drop past `report.event_retention_days`.

Held by review alone; no test enforces it.

## One record per hub

The hub's event record is one JSON-lines file under the Bolt checkout's `_lym`, named in `internal/lymdirs`.
Every machine of the hub sees it, since Bolt is the one checkout they share.
A line holds the time in UTC, a unique id, the machine, the actor, the entry's handle and slug when there is one, the kind, what was done and why.
`internal/hubevents` is its sole parser and writer; a reader keeps the keys it does not know.

## The web log beside it

- The web log is a second JSON-lines file in the event record's directory, named in `internal/lymdirs`:
  one line per web search or page fetch an agent asked its provider for, in the event's form.
  Its kind is `web-search` or `web-fetch`, its what the query or the URL,
  its actor the asking strand, its slug the strand's task and its `session` key the provider's id of the session.
- An engine's before-tool hook runs `lym shuttle hook-web` on each such call, in the background,
  so the call never waits on the log and a failed append never blocks it: the hook is a log, never a barrier.
- `Recorder.AppendWeb` appends it under the same lock, prunes it by the same bound and commits it alone.
  No digest reads it, so web traffic stays out of the event record and `digest.md`.

## Written at the choke point

- An event is written where the change it reports is made, so no caller can forget it:
  the board's write section for every board write that changes an entry, the board's pulls and pushes for a replay's losses,
  and any other verb or program at the one call site that makes the change it reports.
- A run's own status writes make no event: `Board.SetRunStatus` and the pulled writes outside the write section.
- A write made outside lym, such as a hand edit of `board.json`, makes no line.
- A config change is one event per changed key, written by the program that rewrote the file, never by `configengine`.
  An event of the machine or local layer names the module, key and layer and never a value,
  since those layers stay off git and the record is pushed.
- A program with no strand of its own, such as a dobby or hubreconcile, names itself as the actor.

## A why on every call

A verb that writes an event takes an optional why: a `why` key in a board verb's payload,
`--rationale` on `lym loom decision add`, and `--why` on every other verb.
The why is one line on the event and is stored nowhere else; a call without one records an empty why.

## Under the board's write lock

- An append holds the board's write lock and commits the record file and `digest.md`, the rendered day of important events, alone before it releases the lock,
  through fabricengine's commit of a given path list under a held lock.
- A caller that already holds the lock appends with `AppendHeld`; every other caller appends with `Append`,
  which waits at most five seconds for the lock.
- The line's time is stamped under the lock, so a machine's lines stand in time order.
- The append starts the Bolt's pusher, so no verb waits for a push.
- With git off, as `BOARD_SKIP_GIT` sets, the line is written and nothing is committed.

## Never fails its verb

A failed append, such as a missing Bolt checkout or the lock still held when the wait runs out, is logged.
The verb that made the event goes on as if the append had succeeded.
The append also returns its error, and a caller may act on it without failing,
as the dobby posts a batched event's line at once when its append failed.

## Replay and retention

- `hubevents.Replayer` is registered wherever the board's replayer is, so a commit of the record or the web log replays by entry.
  It merges by line id: origin's lines, plus the commit's added lines, less the lines the commit pruned, in time and then id order.
  It also claims `digest.md` and renders it again from the merged record in place of the commit's copy.
- An append that finds a line a day past `report.event_retention_days` drops every line past the bound in the same write.
- Clocks of a hub's machines may differ; the record orders by each line's own time and corrects no skew.
- Event text may quote an outsider's issue: the record is data for the operator, and no agent acts on it.
