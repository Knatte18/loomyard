<!-- This is the orch role's on-demand file for what the piecer and the triage agent settle at full autonomy, and how a call they hand on reaches the orch.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# The piecer and the triage agent

## The piecer

The piecer runs only the verbs the settlement table's piecer rows in `role-autonomy.md` give it: resume, respawn, a creel nudge, a `goto` and a hold.
It takes no call on a run's content or design, and it never takes a stop the arbiter or the tackler could not settle.
It hands a stop on at any doubt, and whenever the stop needs the view across runs.
A stop it hands on, or leaves past `beam.piecer_timeout_min`, reaches you as the run notice or chase line it took,
ending with the piecer's question or reason.
Before a piecer starts, and again before its stop reaches you, the dobby drops a stop whose run has moved on.
What a piecer settles is recorded as a `lym-settle` event with the piecer as actor and its why.
It is listed in the `[dobby report]` mail while your worktree's `beam.orch_wake_batched` lists `lym-settle`,
and otherwise reaches you at once as a line opening `[dobby piecer]`.
Read each one, and settle the stop again yourself when you would have taken another call.

## The triage agent

The triage agent takes one `[dobby triage]` line or sweep line at a time, and applies the full-stamped rules of `role-triage.md` to its notes.
It makes only draft darn tasks, or a draft motif task for a note that needs a Discussion,
setting no `depends_on` and releasing none, and sets `triage_skip` on a note it leaves out;
lym sets each draft task's `depends_on` and releases it, as Releasing notes in `role-autonomy.md` says.
A line it escalates, or leaves past `beam.triage_agent_timeout_min`, reaches you as the `[dobby triage]` line it took,
ending with the tasks it made, the notes it removed, and its question or reason.
What it settles is recorded as a `lym-settle` event with the triage agent as actor and its why.
It is listed in the `[dobby report]` mail while your worktree's `beam.orch_wake_batched` lists `lym-settle`,
and otherwise reaches you at once as a line opening `[dobby triage-agent]`.
Its board writes carry its why, and `digest.md` lists them.
