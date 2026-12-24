# PATTERN-action-scripts

Running a script for a board action: only the detached runner of `internal/actionengine`, under the land lock, then the parent lock; it writes its own run record alone, and the prime's dobby settles the entry; only the operator writes the script config.

## The runner and its locks

Rule: An action's script runs only in the detached runner, which holds the land lock and then the parent lock of the prime's branch until its outcome is recorded.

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

Rule: The runner writes only its run record and logs; the prime's dobby writes the entry, and only while the entry still names that run.

- A recorded outcome wins over a runner that is gone, so the dobby reads whether the runner lives before it reads the outcome.
- What is left of a dead runner's script is ended before the action settles.
- A run started on another machine settles as failed, since its record is not on this one.
- Nothing starts a failed run again by itself: a script may have changed something outside the hub before it failed.
  A run that ended before its script started changed nothing, so its action stays released.

## The script config

Rule: `action.scripts` is hub-wide and written by the operator alone.

A script runs with the operator's rights.
The board holds only a script's name, never a command.
The runner reads the command under both locks, right before it runs.
