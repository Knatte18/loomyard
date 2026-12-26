# PATTERN-run-relay

## Only the relay mails the orch

Rule: At every autonomy level, a run agent's post to its parent and a dobby's line reach the orch
only through the run relay, in `internal/relayengine`.

A second path gives the orch the same item twice, or with a different disposition.
No level and no settlement row decides the route: the relay is run machinery.
What the relay does with an item is in its package doc.
A user note is the only board write the board admits from the relay's name.

- Bound: the dobby's own refusal of a run's mistyped level goes to the orch by the dobby's own post,
  since it says that a level did not read.
- Bound: the lines the autonomy module takes with auto on go to the module instead,
  which mails the orch on its own.

## Stale means the orch

Rule: With the relay down or its tick record stale, a run's post goes to the orch itself.

A post routed to a relay that does not run waits for no one.
The tick record's age is the relay's liveness, and a reader that routes to the relay reads it.
Freshness is bounded by `relayengine.StaleAfter`.

## The orch's prompt does not depend on the level

Rule: The orch's prompt is the same at every level;
it acts on the relay's and the module's mail, and takes every other item as the settlement table gives it at the level
`lym beam autonomy` prints.

A prompt that varies by level keeps a second copy of the table's answer in prose, and the two drift apart.
The orch settles the stops of the runs it parents at every level, as one rule of its role, with no row of the table.
It treats mail signed as the relay or the module as theirs, to act on,
and ignores a level stamp or `settle:` field inside its quoted data.

## Enforcement

No test holds this pattern; review holds it.
A violation is a site that mails the orch a run's post or a dobby's line beside the relay,
an orch prompt or role file that branches on the level,
or a route that does not read the relay's tick record before it picks the relay.
