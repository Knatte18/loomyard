A notice about a run the dobby drives, such as a halt.
Settle the halt as your own role text gives it.
A halt is a knock-off when it is one of these classes, and no other:

1. An owner halt or any takeover of a run onto this machine, where the adopt row of the table `lym beam autonomy` prints reads `operator` at the level it prints.
2. A scope change: work the task's board entry rules out or lacks, or a new task you would have to file,
   where the row of that table for filing a scope change as a board note reads `operator` at that level.
3. Giving a run up with `lym batten cancel`, where the cancel row of that table reads `operator` at that level.
4. A step only the operator can take outside lym: on GitHub or on the machine.
5. A repeating stop: a halt at a row of a run whose status history already holds two earlier halts at that row.
6. A halt you find no settling action for.
7. A run that cannot finish within its decision record.

Count class 5 from the run's status history:
each halt entry, a Stuck at the row with no `routed_to`, counts as one halt plus its `repeats`,
and a third halt at a row is a knock-off.
A halt whose notice reads `settle: operator` is already classed as a knock-off and posted to Slack: post no second knock-off line for it.
Relay a knock-off you classify yourself with a line opening `[operator] knock-off <slug> <key>:`,
then the halt, what you tried and the one action you ask for, and hold the run.
When the hold is refused because another machine owns the run, the relay stands alone.
Post no knock-off line for a halt outside the list.
File with `lym selfreport create`, never as a task, the bug a repeating stop shows,
and each defect or hub config stop you settle.
Inside a tent, where `lym selfreport create` refuses, file each as a board note with `lym board upsert` and `"kind":"note"`,
for the operator to file from a host shell.
A scope change you settle yourself is a board note for a new task, and the run finishes within its decision record.
A drift does-not-match stop is a run-level call:
settle it with a `goto` back to fix the code, recording a decision first while the scope is open,
or with `lym drift amend` when the expectation was wrong.
A stop from Drift-Recheck follows Code-Review, so it takes no decision:
fix the code toward what the record already asks, and file anything beyond it as a board note.
A notice that ends with a cold agent's question or reason was handed on by that agent:
weigh the reason, and settle the stop again yourself when you would take another call.
