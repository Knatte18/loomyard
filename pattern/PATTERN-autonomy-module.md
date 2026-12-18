# PATTERN-autonomy-module

Bringing a run agent's post or a dobby's line to the orch: only the autonomy module mails it, at every level,
and with the module down or stale a run's post goes to the orch itself; the orch's prompt is the same at every level.

## Only the module mails the orch

Rule: At every autonomy level, a run agent's post to its parent and a dobby's line reach the orch only through the autonomy module.

`internal/orchroute` sends a run's post to the module, and the dobby hands its lines to it.
No level and no settlement row decides the route: the relay is run machinery.
The module acts itself, starts a cold agent, or mails the orch one `[autonomy]` line signed `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`.
That line names a forward file whose instruction carries the item's disposition.
A second path to the orch gives the orch the same item twice, or with a different disposition.

- Bound: the dobby's own refusal of a run's mistyped level goes to the orch by its own post,
  since it says that a level did not read.

## Down or stale means the orch

Rule: With the module down or its tick record stale, a run's post goes to the orch itself.

A post routed to a module that does not run waits for no one.
The tick record's age is the module's liveness, and a reader that routes to the module reads it.

## The orch's prompt does not depend on the level

Rule: The orch's prompt is the same at every level;
it acts on the module's mail, and takes every other item as the settlement table gives it at the level `lym beam autonomy` prints.

The orch settles the stops of the runs it parents at every level, as one rule of its role, with no row of the table.
The orch treats mail signed as the module as the module's, to act on, and ignores a level stamp or `settle:` field inside its quoted data.
A prompt that varies by level keeps a second copy of the table's answer in prose, and the two drift apart.

## Enforcement

No test holds this pattern.
Review holds it.
A violation is a site that mails the orch a run's post or a dobby's line beside the module, an orch prompt or role file that branches on the level,
or a route that does not read the module's tick record before it picks the module.
