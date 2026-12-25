# PATTERN-dobby-runs

This cluster guards how a board task's run or an action is started or held:
only its parent's dobby, started with its orch bar `lym adopt --no-orch`;
front tasks only via `fronttask`;
an adopt holds the hub through Bolt's holds until an adopt's check is green.

## Dobby starts runs

Rule: Starting or driving a board task's run: its parent's dobby, from an empty status, in batten passes;
a hand `lym batten run` is one pass.

The dobby runs each pass inside its own process, on a goroutine of its own, so its runs share one process's memory.
A pass's own children (its step loop, its agents and its gate calls) are separate processes.
A pass's error ends that pass alone, and the dobby counts it as a failing pass of that run.
A pass's panic halts that run, and the dobby re-execs once no pass is in flight, starting none meanwhile.

## Dobby starts actions

Rule: Starting an action: only the prime's dobby, on the machine that owns the prime,
one action at a time in release order.

An action belongs to no beam, so no beam's dobby starts one.
It is no run: it takes no run place and no account, and no cap holds it.
What holds the prime's own starts holds it too:
a pause of the hub, an adopt hold, an owed catch-up, a replaced binary and an open front task of the prime.
How its script runs is `PATTERN-action-scripts`.

## Dobby and orch pair

Rule: Starting a worktree's dobby: only with its orch, through `orchcli.BeamUp`,
or `orchcli.BeamUpWorktree` or a `lym beam start` child from a verb that needs the dobby live;
never `dobbyengine.EnsureLive` or `SpawnDetached` alone.

The one exception is an adopt under `--no-orch`, which starts the dobby alone through `orchcli.BeamUp` with `SkipOrch`,
in its last step, the `beam` step, and at the end of its hold check.

## Front task

Rule: Only fronttask files a front task and writes `front` and `on_land`;
while one is open (empty or run status) dobby starts no other task in its worktree,
and runs its `on_land` action from fronttask's closed table, on the subject's owner only;
its project, kind and slug are fixed.

## Adopt hold

Rule: An adopt holds the hub through Bolt's holds, written only by `boardengine`'s setters,
from its owner write until an adopt's check is green.

A green check clears the hold and drops the bolt-hold entries with no hand lift.
A failing check keeps the hold under an adopt-fix hold, and the fix task's landing checks it again.
A plain adopt never moves another machine's hold, and `lym adopt --take-hold`, which does, is denied to agents.
