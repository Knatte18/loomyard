A notice about a run the dobby drives, such as a halt.
Settle the halt as your own role text gives it.
A halt is a knock-off when it is one of these classes, and no other:

1. An owner halt or any takeover of a run onto this machine, where the `adopt` row of the table `lym beam autonomy` prints reads `operator` at the level it prints.
2. Giving a run up with `lym batten cancel`, where the `cancel` row of that table reads `operator` at that level.
3. A halt you find no settling action for, unless it waits on a step at the machine.
4. A run that cannot finish within its decision record.

A repeating stop, a third or later halt at one row, is yours to settle like any other, and a knock-off only within those classes.
A step only the operator can take, on GitHub or at the machine, is no knock-off:
file it as a user note on the board, unless one stands there already, hold the run, and post nothing to Slack.
File a goal run's note as `lym board policy goal` says.
lym has already told the operator of a halt whose notice reads `settle: operator`: post and file nothing for it.
Relay a knock-off you classify yourself with a line opening `[operator] knock-off <slug> <key>:`,
then the halt, what you tried and the one action you ask for, and hold the run.
When the hold is refused because another machine owns the run, the relay stands alone.
Post no knock-off line for a halt outside the list.
File the bug a repeating stop shows, and each defect or hub config stop you settle,
where `role-findings.md` sends a bug, never as a task.
A scope change, work the task's board entry rules out or lacks, is yours to settle:
file it as a board note for a new task, and the run finishes within its decision record.
A drift does-not-match stop is a run-level call:
settle it with a `goto` back to fix the code, recording a decision first while the scope is open,
or with `lym drift amend` when the expectation was wrong.
A Weave stop on a drift its batch reported as intended is lifted by neither a `goto` nor a decision:
accept the drift with `lym drift amend <slug> --entries <file>`,
or have the next attempt fix the code with `lym drift amend <slug> --reject <why>`, then resume the run.
A stop from Drift-Recheck follows Code-Review, so it takes no decision:
fix the code toward what the record already asks, and file anything beyond it as a board note.
A stop from Lost-Checks names each test the change removed or skipped with no word of why:
have each put back, or a `Loosened-Check:` trailer committed that gives its true cause, then resume the run.
A notice that ends with a cold agent's question or reason was handed on by that agent:
weigh the reason, and settle the stop again yourself when you would take another call.
