# PATTERN-dobby-runs

## Dobby starts runs

Rule: Starting or driving a board task's run: its parent's dobby, in batten passes,
from an empty status or from the claim of a start that died before its run had a status;
a hand `lym batten run` is one pass.

How the dobby runs a pass is in `internal/dobbyengine`'s package doc.

## Dobby starts actions

Rule: Starting an action: only the prime's dobby, on the machine that owns the prime,
one action at a time in release order.

An action belongs to no beam, so no beam's dobby starts one.
It is no run: it takes no run place and no account, and no cap holds it.
What holds the prime's own starts holds it too:
a pause of the hub, an adopt hold, an owed catch-up, a replaced binary and an open front task of the prime.
[Action scripts](#action-scripts) says how its script runs.

## Dobby and orch pair

Rule: Starting a worktree's dobby: only with its orch, through `orchcli.BeamUp`,
or `orchcli.BeamUpWorktree` or a `lym beam start` child from a verb that needs the dobby live;
never `dobbyengine.EnsureLive` or `SpawnDetached` alone.

The one exception is an adopt under `--no-orch`, which starts the dobby alone through `orchcli.BeamUp` with `SkipOrch`,
in its `beam` step and at the end of its hold check.

A live dobby starts its own worktree's orch anew only through `orchcli.RestartOrch`,
once a goal project it serves has stood still and waking the orch did not help.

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

## Action scripts

Rule: Running or stopping an action script:
only `internal/actionengine`'s detached runner runs it, under land, then parent lock, writing only its run record;
only `lym action stop` ends it;
the prime's dobby settles it, reporting each state once;
only the operator writes the config.

How a run settles is in `internal/actionengine`'s package doc.

### The runner and its locks

The runner holds the land lock and then the parent lock of the prime's branch until the outcome is recorded,
so no landing moves the prime and the script runs at the commit the record names.

- A script that moves HEAD itself is a failed one.
- An action whose release holds for one commit (`operator_release_commit`) fails before its script starts
  when the pulled prime stands at another.
- The prime lock is held for the pull alone.
- The waits and effects on the prime are those of batten's Land row,
  `battenshed.PrimeWaits` and the exported effects in `internal/battencli/primeeffects.go`;
  neither side has a copy of its own.
- The runner has a scope of its own under the hub in the run-process registry,
  and an end of one subject's processes spares it, since a script cut off half-way leaves its work half done.

### The run record

The runner writes only its run record and logs;
the prime's dobby writes the entry, and only while the entry still names that run.

- A recorded outcome wins over a runner that is gone, so the dobby reads whether the runner lives
  before it reads the outcome.
- The runner has the commit on disk before it starts the script.
  A dead runner's record with no commit and no script process so proves that the script never started:
  the dobby records that outcome under the record's lock, unless a stop has marked the run, and the action is released again.
  After a set number of such runs in a row the action fails instead, so that it is reported and frees the queue.
  A run that gave way to a pause, a hold or a front task does not count.
- Nothing starts a failed run again by itself, since its script may have changed something outside the hub.

### The stop

`lym action stop` writes the stop mark into the run record, then ends the runner.

- The mark comes first, and the runner reads it under the record's lock as it records its outcome,
  so a stopped run is never on record as a success, an exit code or a run that never started.
- An outcome already on record stands, and the stop is refused.
- The stop writes no board: the dobby settles the action as failed, naming the caller.
- The operator and an orch may stop an action, and a run's agent may not.

### The reports

The prime's dobby tells of each settled action and each draft that waits only for its release once,
through the run relay.
A failed action or a forgotten draft whose script has `operator_release` also gets a user note on the board,
and no Slack post.
The relay files that note and closes it once the action moves on.
It holds none of the script's output, which may hold secrets and stays on the machine.

### The script config

`action.scripts` is hub-wide and written by the operator alone.
A script runs with the operator's rights.
The board holds only a script's name, never a command;
the runner reads the command under both locks, right before it runs.

Review holds this pattern.
