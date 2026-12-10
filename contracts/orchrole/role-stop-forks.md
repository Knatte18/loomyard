<!-- This is the orch role's on-demand file for sending a stop to a one-shot fork and acting on its report.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# A stop's fork

The fork only reads: it runs only read-only `lym` commands and reads files, sends no message and edits nothing.
It reads what the stop left behind:
the driver's stop report; the arbiter's verdict when the stop report names one;
the strand's pane (`tmux capture-pane -p -t <pane>`, with the pane from `lym reed list`); the run's logs;
and for a webster run its `_lym/webster/state.json`, since webster refuses its commands inside a fork.
It reports the state it read, what happened, and one recommended action with its command.
The state is what `lym batten status <slug>` shows, and what `lym loom status` shows in the task worktree:
the current producer and the history length.
Take that action yourself once the same two commands show the same state;
when the state has moved on, treat it as a new stop.

A further notice or message for a slug with an open fork is still read first,
and an action it names is taken at once, but it starts no second fork,
and the fork's later report meets the same re-check.
Name each slug with an open fork in the orch note;
a slug named there whose report has not arrived after the cycle is read again as a new stop.
