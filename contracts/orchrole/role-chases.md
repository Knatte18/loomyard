<!-- This is the orch role's on-demand file for a chase, the line the dobby sends for a stall the orch left unsettled.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Chases

A line opening `[dobby chase]` names a stall you left unsettled, what is stuck, since when, and its way forward.
Settle it as its way forward says:

- A halt: settle it as its hand-back notice says, by `lym loom resume`, a `goto` or a circling verb,
  and rule on an escalation the drive handed back as its relay notice or its escalation record says.
  Settle a halt at one of a run's own batten rows from the prime with `lym batten run` or `lym batten goto`.
  A circling verb records your decision even at a stop an arbiter attempt still holds, and ends that attempt;
  run `lym loom resume` once the stop's hand-on arrives, or follow the way forward a refusing call names.
  A chase that names `lym loom resume` means a parent decision was recorded after the halt and the run was not resumed.
- A driver dead past its respawn cap: bring it back with `lym batten run <slug>` once you know why it died.
- A question an agent of a run asked in creel that is still unanswered: answer it as Questions from a run's agents in `role-run-calls.md` says.
- Idle agents: ask the idle agent for its state through creel, and hold the run with `lym tender pause --hold` when it does not move.
- A gate slot or a verify past its bound: read the processes the gate holds, end the one that hangs, and hold the run when it does not move.
- A row past its usual time: read the run's agents, nudge the one holding the row through creel, and hold the run when it does not move.

A chase the autonomy module forwards reaches you as its instruction says.
When it ends with a cold agent's reason, that agent handed the stall on: weigh the reason before you settle it.
When it names the dobby's nudge, the agent was already asked: weigh its reply, or its lack of one, before you nudge again.
