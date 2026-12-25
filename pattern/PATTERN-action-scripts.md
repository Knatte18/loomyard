# PATTERN-action-scripts

Running or stopping an action script:
only `internal/actionengine`'s detached runner runs it, under land, then parent lock, writing only its run record;
only `lym action stop` ends it;
the prime's dobby settles it, reporting each state once;
only the operator writes the config.

## The runner and its locks

Rule: An action's script runs only in the detached runner,
which holds the land lock and then the parent lock of the prime's branch until its outcome is recorded.

- The order is fixed: the land lock first.
  No code takes the land lock while it holds a parent lock, so the two waits never block each other.
- Under both locks no landing moves the prime, so the script runs at the commit the record names.
  A script that moves HEAD itself is a failed one.
- The prime lock is held for the pull alone.
- The waits and the effects on the prime are those of batten's Land row:
  `battenshed.PrimeWaits` and the exported effects in `internal/battencli/primeeffects.go`.
  Neither side has a copy of its own.
- The runner has a scope of its own and stands under the hub in the run-process registry.
  An end of one subject's processes spares it, since a script cut off half-way leaves its work half done.

## The run record

Rule: The runner writes only its run record and logs;
the prime's dobby writes the entry, and only while the entry still names that run.

- A recorded outcome wins over a runner that is gone, so the dobby reads whether the runner lives
  before it reads the outcome.
- What is left of a dead runner's script is ended before the action settles.
- A run started on another machine settles as failed, since its record is not on this one.
- Nothing starts a failed run again by itself: a script may have changed something outside the hub before it failed.
  A run that gives way before its script starts, as to a pause, changed nothing, so its action stays released.
- The success of a script with `replaces_lym` settles once the dobby runs the installed binary,
  so what waited for the new version starts from a dobby that runs it.
  Half an hour bounds that wait, and a dobby that cannot re-exec does not wait at all; its report asks for a restart.

## The stop

Rule: Only `lym action stop` ends a running action: it writes the stop mark into the run record, then ends the runner.

- The mark comes first, and the runner reads it under the record's lock as it records its outcome.
  A stopped run is thus never on record as a success, an exit code or a run that never started.
- An outcome already on record stands, and the stop is refused.
- The stop writes no board: the dobby settles the action as failed, naming the caller.
- The operator and an orch may stop an action, and a run's agent may not.

## The reports

Rule: The prime's dobby tells of each settled action and each draft that waits only for its release once,
through the run relay.

A failed action or a forgotten draft whose script has `operator_release` also gets a user note on the board, and no Slack post.
The relay files that note, and closes it once the action moves on.
It holds none of the script's output, which may hold secrets and stays on the machine.

## The script config

Rule: `action.scripts` is hub-wide and written by the operator alone.

A script runs with the operator's rights.
The board holds only a script's name, never a command.
The runner reads the command under both locks, right before it runs.
