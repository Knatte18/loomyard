# Board policy — the levels of a beam

> **Status: Contract — pinned.** This doc is the one statement of what the levels manual, auto and full auto mean, and of how a goal takes one.
> `lym board policy levels` prints it. Every other text points here and restates none of it.

## The three levels

Every worktree with an orch, the prime included, stands at one of three levels, whether or not its project has a goal:

| Level | Auto | Away | Who chooses |
|---|---|---|---|
| manual | off | on or off | the operator |
| auto | on | off | the orch and the autonomy module make every choice the table of `lym beam autonomy` gives them, and ask nothing about it |
| full auto | on | on | the same as at auto, by the same table |

No key stores the level itself: it follows from the worktree's auto and away.
At auto and full auto alike, a cell of the table that reads `operator` still waits for the operator.
Away changes only how the orch and lym reach the operator, such as on Slack.

## Auto and away

- Auto is `beam.autonomy`, and away says that the operator is away from that orch.
- Each is on, off or inherited.
  A new beam inherits both, so it follows the nearest orch above it, the prime's at the top.
  A value set on a beam stands against every change above it, and reaches only the beams below that inherit.
- The status bar of an orch shows an inherited value in brackets, `[auto]` and `[away]`.
  A click on it steps through the values.
- `lym slack away` and `lym slack inherit` run only from the operator's own shell.
  `lym slack back` ends the away, and it also runs in an orch's pane, on the operator's word.
- The operator's message `%lym away` or `%lym back` sets the away of the orch it is written to,
  in the orch's Slack channel, typed in its pane or sent through Remote Control.
  lym runs it, never the orch.
- Only the operator sets either, save as the next section says.
- Away lasts until the operator turns it off, with the button, `lym slack back` or `%lym back`,
  or until the work under a goal ends, as the next section says.
  No other line they type to an orch or send it through Remote Control ends it,
  so they can ask the orch something without stopping anything.
- A message the operator sends an orch in Slack makes them away from it,
  save one that starts with `%lym`, which does only what its command says.

## With a goal

A goal says when a project is done, and the level says who drives it.
The operator chooses the level with the approval of the goal, and full auto is the default:

- `lym board approve-goal '{"slug":"<slug>","level":"auto"}'` takes it.
- A goal interview asks for it, and its record states it under `## Level`.

`lym beam start-goal <slug>` sets the auto and the away of that level on the beam itself.
The beam then follows no change above it, so the operator's return to the prime leaves it at its level.
The approval is the operator's word for both values, and nothing else lets an agent turn either on.

When the work under the goal ends, the beam's dobby turns both auto and away off for the beam:
the goal is reached, a limit is reached, the approval is withdrawn or the project is done.
A project that waits for the operator while its work is under way keeps both.
Only the operator turns them on again, with `lym beam start-goal <slug>` once the work may go on.
