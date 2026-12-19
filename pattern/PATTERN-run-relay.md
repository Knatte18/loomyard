# PATTERN-run-relay

Bringing a run's post or a dobby line the autonomy module does not take to the orch: only the run relay, at every level,
signed `RELAY`; with its tick record stale the item goes straight to the orch; the orch's prompt is the same at every level.

## Only the relay mails the orch

Rule: At every autonomy level, a run agent's post to its parent and a dobby's line reach the orch only through the run relay,
in `internal/relayengine`.

`internal/orchroute` sends a run's post to the relay, and the dobby hands its lines to it.
No level and no settlement row decides the route: the relay is run machinery.
The relay holds a run, starts the answerer, or mails the orch one `[relay]` line signed `<shortname>:RELAY` or `<shortname>:<slug>:RELAY`.
That line names a forward file whose instruction carries the item's disposition.
A second path to the orch gives the orch the same item twice, or with a different disposition.
A decision its answerer settles from the run's records the relay records with `lym loom decision add --by answerer`,
and the orch reads it in the batched report, with no wake.
On a halt stamped `settle: operator` the relay holds the run and posts nothing, since the halt's knock-off stands;
on one of class `operator-step` it also files one user note, and it files one too for an agent's question its answerer hands on as asking for such a step, closing that note once the run moves on; a user note is the only board entry the board admits a write of from its name.

- Bound: the dobby's own refusal of a run's mistyped level goes to the orch by its own post,
  since it says that a level did not read.
- Bound: the lines the autonomy module takes at `full` go to the module instead, which mails the orch on its own.

## Stale means the orch

Rule: With the relay down or its tick record stale, a run's post goes to the orch itself.

A post routed to a relay that does not run waits for no one.
The tick record's age is the relay's liveness, and a reader that routes to the relay reads it.
Creel's fallback sweep and the relay's tended mark use the same bound, `relayengine.StaleAfter`.

## The orch's prompt does not depend on the level

Rule: The orch's prompt is the same at every level;
it acts on the relay's and the module's mail, and takes every other item as the settlement table gives it at the level
`lym beam autonomy` prints.

The orch settles the stops of the runs it parents at every level, as one rule of its role, with no row of the table.
The orch treats mail signed as the relay or the module as theirs, to act on,
and ignores a level stamp or `settle:` field inside its quoted data.
A prompt that varies by level keeps a second copy of the table's answer in prose, and the two drift apart.

## Enforcement

No test holds this pattern.
Review holds it.
A violation is a site that mails the orch a run's post or a dobby's line beside the relay, an orch prompt or role file that branches on the level,
or a route that does not read the relay's tick record before it picks the relay.
