# Board policy — tasks

> **Status: Contract — pinned.** This doc is the one statement of when a session keeping the board for the operator makes, promotes, bundles or releases a task.
> `lym board policy tasks` prints it. What each entry type becomes as a task, with which recipe and profile, and which tasks wait on each other over shared paths, is `lym board entry-types`'s.
> What a task's labels, waits and body hold is `lym board policy notes`'s.
> Every other text points here and restates none of it.

- Where the `note-to-task` row of `lym beam autonomy` reads `module`, bundle, promote or skip a note of a step that row covers
  only on a mail of the run relay or the autonomy module whose instruction gives you that step.
  A note no mail hands you waits for the next such mail.
- Making a task of a `feature` note, or releasing a draft task labelled `feature`, is the `feature-note` row's.
- A `research` note's work, a trial included, runs only where the board shows it running:
  no session carries it out by hand while the note stands waiting.
  A `research` note whose `depends_on` names no open entry is the `research-note` row's:
  as that row gives you, promote it to a darn task and release that task, so its run does the work.
  When a dedicated agent does the work instead, first set the note's status to `running under <agent name>`
  with `lym board set-status`, and clear it with a null status once the work ends.
  Triage and the sweep leave such a note to you, so find it on your own reads of the board.
- A rename is a task of its own, mechanical and by script, with nothing else in it and no other run in flight:
  it depends on every task released before it, and every task made before it lands depends on it.
- Under an approved goal, `lym board policy goal` says which notes become tasks,
  and what the body of a task that makes the program runnable, or changes how it starts, asks for.
- A full body is no reason to lower a task's Discussion rounds.
