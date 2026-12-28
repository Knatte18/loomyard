// doc.go carries the package godoc for slackcli.

// Package slackcli is the `lym slack` command.
// It holds the operator's verbs over the hub's Slack relay and the hidden verbs lym runs.
//
// `login` stores the machine's bot token and app-level token, and `setup` the hub's operator.
// Each stores what it was given after Slack confirms it.
// `start` and `stop` bring the relay up and down, and `status` prints what is known of the hub's Slack state.
// `away` and `back` say whether the operator is away from the orch of the worktree they run in.
// `inherit` takes that value from a beam's orch, which then follows the orch above it, as a new beam's does.
// They need no Slack setup, reach only that orch and those that follow it, and mail each orch they change.
// Only the operator's terminal makes the operator away, since no agent may: every strand is refused `away` and `inherit`.
// The slack button is each orch's too: `start` starts no relay while no orch of the hub has its button on,
// and `away` starts none while its own orch's is off.
// `stop` keeps the relay down until a start by the operator, changes no away state and archives no channel:
// a channel is archived only when its orch retires.
//
// `relay`, `hook` and `toggle` are hidden.
// `hook` is for an orch session's prompt and turn-end hooks.
// A prompt that opens with the operator's sign, `%lym`, is a command to lym and no text to the orch.
// The hook runs an away, a back or a status itself.
// It hands the session one line that names the command and how it ended.
// Such a line ends no away, so an away typed in the pane stands.
// A command taken in Slack alone and an unknown one change nothing, and the line says so.
// A line lym typed never opens with the sign, so no agent gives a command through a pane.
// Otherwise the hook acts only while the operator is away.
// On a prompt the operator typed it ends the away, and it tells that line from what lym puts in the pane itself.
// An away the beam inherited ends for that beam alone, until away is next set above it.
// In a beam with auto on whose goal is approved at full auto, no typed line ends it while the work goes on.
// A message sent through the provider's remote control does not end it, since its sender is not at the machine.
// While remote control is connected, no message taken in during a turn ends it, a typed line included:
// the provider does not tell the two apart there.
// A prompt whose origin the provider has not recorded yet is settled at the turn's end or at the next prompt.
// Only a hook call from the orch's pane settles it.
// A Slack message the operator writes meanwhile keeps them away and drops that prompt.
// One whose origin cannot be read ends the away.
// A slash command does not end it, since the hook cannot tell the operator's from one lym or `lym creel inject` typed.
// On any other prompt it hands the session one line saying that the operator is away.
// It never starts a turn, so an idle orch is not woken by it.
// On the end of a main-thread turn it posts the turn's final reply to `<shortname>:SLACK` as the orch.
// The post is marked as a reply.
// It does so only when the orch's slack button is on.
// The session must also have read a Slack message of the operator that no earlier turn end took.
// The pane shows every reply.
// `BarLine` returns the Slack state for the status bar:
// the slack button and the away state of the orch whose worktree it is told.
// It is empty for a worktree whose orch has neither.
// `toggle` is for a click on the bar's slack or away toggle.
// The away toggle steps through off, on and, in a beam, inherited.
// Switched on, the slack toggle starts this hub's relay, which makes the orch's channel;
// switched off, it leaves the channel and ends this hub's relay once no orch of the hub has its button on.
//
// `login` reads the bot token and the app-level token in one run.
// On a terminal it reads each with echo off; any other input it reads to its end and splits at white space.
//
// A strand must not store the operator's credentials or say that the operator is away.
// The guard on this goes by the pane a process runs in,
// so it holds a strand that does not go out of its way to leave its pane, not one that does.
// Nor does it hold an orch that runs `hook` itself and hands it a made-up prompt.
// `hook` acts only as an orch strand.
//
// The package holds no Slack call of its own,
// so a test drives each verb over fakes.
//
// `relay` resolves no worktree from its working directory:
// it is told the hub path and the prime's name on its command line.
package slackcli
