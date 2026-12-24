// doc.go carries the package godoc for slackcli.

// Package slackcli is the `lym slack` command.
// It holds the operator's verbs over the hub's Slack relay and the hidden verbs lym runs.
//
// `login` stores the machine's bot token and app-level token, and `setup` the hub's operator.
// Each stores what it was given after Slack confirms it.
// `start` and `stop` bring the relay up and down, and `status` prints what is known of the hub's Slack state.
// `away` and `back` say whether the operator is away from the orch of the worktree they run in.
// They need no Slack setup, change no other orch's state, and mail a change to that orch alone.
// The slack button is each orch's too: `start` starts no relay while no orch of the hub has its button on,
// and `away` starts none while its own orch's is off.
// `stop` keeps the relay down until a start by the operator, changes no away state and archives no channel:
// a channel is archived only when its orch retires.
// The relay reads the credentials without refusing a missing token, since it tells the operator which one is missing.
//
// `relay`, `hook` and `toggle` are hidden.
// `hook` is what an orch session's prompt and turn-end hooks run, and it acts only while the operator is away.
// On a prompt the operator typed it ends the away, and it tells that line from what lym puts in the pane itself.
// A message sent through the provider's remote control does not end it, since its sender is not at the machine.
// A prompt whose origin the provider has not recorded yet is settled at the turn's end or at the next prompt.
// Only a hook call from the orch's pane settles it.
// A Slack message the operator writes meanwhile keeps them away and drops that prompt.
// One whose origin cannot be read ends the away.
// A slash command does not end it, since the hook cannot tell the operator's from one lym or `lym creel inject` typed.
// On any other prompt it hands the session one line saying that the operator is away.
// It never starts a turn, so an idle orch is not woken by it.
// On the end of a main-thread turn it posts the turn's final reply to `<shortname>:SLACK` as the orch.
// The post carries creel's reply mark.
// It does so only when the orch's slack button is on.
// The session must also have read a Slack message of the operator that no earlier turn end took.
// The pane shows every reply.
// `BarLine` computes the Slack state for reed's status bar:
// the slack button and the away state of the orch whose worktree it is told.
// It is empty for a worktree whose orch has neither, so the bar draws no such toggle there.
// `toggle` is what a click on the bar's slack or away toggle runs.
// Switched on, the slack toggle starts this hub's relay, which makes the orch's channel;
// switched off, it leaves the channel and ends this hub's relay once no orch of the hub has its button on.
// The click discards what `toggle` prints.
// A failed toggle is therefore shown on the clicked bar, its pre-run's refusals included, and logged at Warn.
// The trace log exists only in a lym worktree, so a click from a directory that is no worktree is shown on the bar alone.
//
// `login` reads the bot token and the app-level token in one run.
// On a terminal it reads each with echo off; any other input it reads to its end and splits at white space.
//
// Every verb but `status`, `relay` and `hook` first checks which pane its process runs in, with creel's own walk.
// `login` and `setup` refuse any strand's pane, and the other verbs refuse every strand's pane but an orch's.
// A strand must not store the operator's credentials or say whether the operator is away.
// The check lets through a process that sits outside every pane while every live pane process is known,
// so it holds a strand that does not go out of its way to leave its pane, not one that does.
// `hook` acts only as an orch strand, whose creel claim the daemon accepts only from that strand's pane.
//
// The package wires `internal/slackengine` over the hub and holds no Slack call of its own,
// so a test drives each verb over fakes.
//
// `relay` resolves no worktree from its working directory:
// it is told the hub path and the prime's name on its command line.
package slackcli
