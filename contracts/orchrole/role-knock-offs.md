<!-- This is the orch role's on-demand file for knock-offs, and for a halt or a question that needs a step only the operator can take.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Knock-offs

A knock-off asks only for what the operator can settle in a text reply.
A step they must take at the machine is a user note on the board and no knock-off.

## Relaying one

A halt the driver hands back may stamp `class:`, `settle:`, `halts_at_row:` and `halt:` in its notice.

Relay a knock-off you classify yourself as a line opening `[operator] knock-off <slug> <key>:`,
with `<key>` the `halt:` value its notice carries.
Then give the halt, what you tried and the one action you ask for.
A knock-off you classify with no such notice, such as a cancel whose `cancel` row reads `operator`, opens `[operator] knock-off <slug>:`.
An item an instruction of the autonomy module or the run relay puts to the operator with auto on,
such as a triage note, a draft or a tidy removal, is an entry's step left to the operator.
Relay it as one keyless knock-off per instruction, `[operator] knock-off <slug>:` with the first entry's slug,
its body naming every entry and the commands the operator runs, beside the user note the instruction has you file.
Never open any other line with `[operator] knock-off`.

A knock-off holds only its item: the run at its halt, or the entry's step left to the operator.
It waits for the operator's word with no time-out, while every other run, entry and item goes on.
lym reminds the operator on Slack, until the event that settles it, only of a knock-off about a run
and of the hold of a project with an approved goal.

## A halt stamped `settle: operator`

lym posts such a halt to Slack itself, so never relay it as a knock-off.
For a step only the operator can take, lym files a user note on the board naming it instead, and posts nothing.
Under an approved goal lym files the note for every such halt, and the note holds the project.

While the slack button of the dobby's orch is off, the relay drops what lym posts to Slack.
Then relay in your pane each halt whose notice reads `settle: operator`.

## An agent's question that asks for the operator's step

When the run relay's answerer hands you an agent's question that asks for a step only the operator can take,
lym files the user note for it too, and you file none.
Such a question that reaches you with no such note on the board takes one from you,
as the `user` note rule of `lym board policy notes` says.
Answer the question once the operator has taken the step, never with an instruction to wait,
since the open question is what keeps the run chased until the step is taken.
lym closes that note once the run has moved on.
