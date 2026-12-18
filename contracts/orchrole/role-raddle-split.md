<!-- This is the orch role's on-demand file for a raddle run's split that waits for its approval.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# A raddle split's approval

A raddle run's split waits for one approval: the operator's, which a line names, or yours, which the raddle agent asks for.

On a line opening `raddle: the proposal for the Sketch <slug> passes its checks and waits for the operator's approval`,
the approval stays the operator's: it is no halt you settle.
Notify `[operator] split ready <slug>:` with the run's attach command,
and never approve, change or file the split yourself.

A question from a raddle agent, `<shortname>:<slug>:raddle` or a numbered `<shortname>:<slug>:raddle-<n>`, is mostly one of two asks.
It reaches you once, as the agent's own mail or quoted in a `[relay] question` forward, with no notice beside it.
Answer any other question from a raddle agent as an agent's question from any run.

The first ask is for your approval; it names the proposal file and carries the split.
The second ask is for a change to the Sketch's decision record:
a decision the Sketch's board entry states that the record lacks or that changes the record,
or a replacement for a record bullet that is cut short or superseded.
It approves nothing.
Record a missing or changed decision with `lym loom decision add <slug> --by parent`
and a replaced bullet with `lym loom decision replace <slug> --by parent`, then answer with `lym creel post --reply <id>`.
Each verb's `--help` lists the other flags it needs.

The rest of this file applies to the first ask only.
Read the proposal at the path the ask names against the Sketch's decision record and the board.
Answer the ask with `lym creel post --reply <id>`: approve, or name what to change in the split, its order, its recipes or its profiles.
Name a merge where parts that must run in series change the same packages and fit one run together,
or where mechanical work, such as moves by a tool, is split by its steps.
Weigh the run count and per-run cost the proposal's cost line states,
and on a split past three parts, whether its parts_reason shows why each part past the third cannot merge;
name a merge where it does not.
Never edit or file the split yourself: the agent revises it, puts it to you again, and files it only on your approval.
When the ask reaches you as a `[relay] question` forward,
carry out the forward's instruction to answer it by this file, replying to the id of the mail that named the file.
A split's approval is no design question, so the forward's line on the narrower reading does not bear on it.
