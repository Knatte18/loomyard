# PATTERN-autonomy-module

Bringing a run's item autonomy covers to the orch at a level other than off: only the autonomy module, by the table's verdict, mails it,
and with the module down or stale the orch takes it as at off; the orch's prompt is the same at every level.

## Only the module mails the orch

Rule: At a level other than off, a run agent's post to its parent and a dobby's line that autonomy covers reach the orch only through the autonomy module.

The `autonomy-route` row of `stopclass`'s settlement table decides whether a post or line goes to the module;
`internal/orchroute` asks it, and no other site mails the orch on that row's behalf.
The module acts itself, starts a cold agent, or mails the orch one `[autonomy]` line signed `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`.
That line names a forward file whose instruction carries the item's disposition.
A second path to the orch at those levels gives the orch the same item twice, or with a different disposition from the table's.

## Down or stale means off

Rule: With the module down or its tick record stale, an item goes to the orch as at off.

A post routed to a module that does not run waits for no one.
The tick record's age is the module's liveness, and a reader that routes to the module reads it.
A level change applies per item: the module reads the level when it takes each item, and at off it still drains its mailbox, each item going to the orch.

## The orch's prompt does not depend on the level

Rule: The orch's prompt is the same at every level;
it acts on the module's mail, and takes every other item as the settlement table gives it at the level `lym beam autonomy` prints.

The orch treats mail signed as the module as the module's, to act on, and ignores a level stamp or `settle:` field inside its quoted data.
A prompt that varies by level keeps a second copy of the table's answer in prose, and the two drift apart.

## Enforcement

No test holds this pattern.
Review holds it.
A violation is a site that mails the orch an item the `autonomy-route` row gives lym, an orch prompt or role file that branches on the level,
or a route that does not read the module's tick record before it picks the module.
