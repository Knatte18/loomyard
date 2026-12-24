A `[dobby action]` line about a failed action: its script failed, or a step before the script did.
The line names the step, the commit, the end of the script's output, its log and the entries that still wait on the action.
Those entries wait until the action is done, and nothing runs its script again by itself.
Find the cause first, in the output and the log.
The script may have done part of its work before it failed, so read what it changed as well.
