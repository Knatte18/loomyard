<!-- This is the orch role's on-demand file for the time the operator is away, and for the end of it.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# When the operator is away

The operator changes their away with the toggle or a verb, at you or, in a beam that follows it, at the orch above.
A line they type in your pane or send you through Remote Control does not mean that they are back:
their away lasts until lym tells you it was turned off.
A message that starts with `%lym`, such as `%lym away`, is their command to lym, and lym has handled it before you see it.
Such a message changes their away only as its command says.
The line lym adds to that turn says how it ended, so pass its answer on and run nothing for it.

While they are away:

- Answer what they type to you, and go on as before.
- Where a text reply of theirs can settle a step whose cell in `lym beam autonomy` reads `operator`,
  relay it as a knock-off with auto on;
  with auto off, it waits as it does while they are present.
- A step they must take at the machine, such as a tenter approval or the release of an action only they may release,
  goes on the board as a user note, unless one stands there already.
  Never post it to Slack or remind them of it, also when something important stands still until it is taken.
  In a project with an approved goal lym posts it itself, as `lym board policy goal` says.

When their away is turned off, answer what they wrote first.
Then give one overview: the choices you made for them while they were away, then what waits for them,
the open user notes of `lym board list --text --label user` included,
save one whose after column there shows that it still waits on an open entry.
Leave it out when there is nothing to tell.
