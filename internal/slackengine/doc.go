// doc.go carries the package godoc for slackengine.

// Package slackengine is the Slack transport of the hub relay.
// It holds the only calls to Slack and the files the relay and `lym slack` read and write.
//
// The machine's own files sit in the per-user lym directory `githubclient.CredentialDir` names, shared by every hub:
// the credentials, the socket lock and the peers record (`Peers`).
// The hub's own files sit in its `.lym/slack/` directory, beside the setup file (`Setup`).
// One of them says, per orch, whether the operator is away from it (`Away`).
// It needs no Slack setup, and no change for one orch touches another's state.
// No config template, layer or env file holds the credentials.
// An orch gets a channel, and its mail and the operator's reach each other, only while its slack button is on.
// Every record is written through `internal/state`, so a key an older binary does not know survives its rewrite.
// A directory the package creates is private to the user, and so is each file it writes.
//
// The package is told its `Geometry` and derives no path of its own, and it imports no `*cli` package.
// It also owns the hub-wide `slack` config module, whose one key is `slack.remind_after_min`.
// The channels, the operator and the tokens are never config.
//
// `API` is the Web API client, over `net/http` alone.
// No error or log line carries the token.
// A rate-limited call is a `*RateLimitError`, any other `ok: false` is an `*APIError`,
// and a transport failure or a `5xx` is a plain wrapped error.
// The app-level token is used only by `OpenConnection`, which opens the Socket Mode connection.
//
// A bridge message is mail between the orchs of two machines, posted in a bridge channel.
// Its first line is the envelope: `[lym-bridge] from=<machine>::<name> to=<machine>::<name> id=<id>`.
// A reply has ` reply-to=<id>` added, and the body follows.
// A reply from an orch the answered message was forwarded to also has ` delivered-to=<name>` after the reply-to.
// It names the orch of the replying machine the message was delivered to.
// `FormatBridgeMessage` writes the envelope, and `ParseBridgeMessage` is its sole parser.
//
// # The relay
//
// The machine's one Socket Mode connection is held by the relay that takes the machine's socket lock.
// While no orch of the hub has its button on, no start spawns a relay.
//
// Inbound, the relay hands each message of the configured operator, once, to the orch of the channel as mail.
// Every relay command opens with `lym`: `lym away`, `lym back` and `lym status` are about the channel's orch,
// and `lym approve` and `lym revoke` are peer commands; both kinds are answered in Slack and forwarded to no orch.
// A `lym away` or `lym back` that changes the state mails that orch one `[slack relay]` notice.
// Every other message, a bare `status` or `approve it` included, goes to the orch as written.
// It first sets the operator away from that orch: writing in Slack shows the operator is away.
// A message written before the operator came back sets nothing.
// A message in the channel of an orch whose button is off is answered in Slack and forwarded to no orch.
// A thread reply under a knock-off post reaches the orch with that post's first line quoted first.
// So does a thread reply under a dobby reminder line.
// `FormatKnockOffReminder` and `FormatWaitReminder` write the reminder lines;
// `ParseReminderLine` is their sole parser.
// The thread scan reads the threads of the last 24 hours,
// and an older one whose parent names a knock-off the hub's dobbies hold open, until its end event.
//
// Outbound, the relay posts each message of its mailbox to the channel of its sender's orch.
// It posts each under the sender's name in the form `<machine>::<sender>`.
// It drops the mail of an orch whose button is off.
// A post whose first line opens `[operator] knock-off <slug>` mentions the configured operator.
// The mention makes Slack notify them, whether lym or an orch sent the post.
// A post of the same slug and stop key within `slack.remind_after_min` mentions no one.
// Every other post mentions no one.
// Posting is at least once, and a message Slack accepted is not posted again.
// A record that fails to write stays in memory and is lost when the relay ends,
// so a restart before a good write can post that mail again.
//
// The bridge posts the machine mail creel holds for an orch of another machine in the bridge channel of its pair.
// It also delivers a message of an approved peer machine to creel for the orch of the channel, once.
// A message of a machine the operator has not approved waits, with one notice in the channel.
// A message for an orch whose button is off waits without a notice.
// A message is written to a post record before creel settles it delivered, so no restart posts it twice.
// The peer service's meeting record says which machines an open peer link carries mail to.
// A message to such a machine is left to the link for two minutes after its post, and posted only if still pending then.
// Such a link carries mail without Slack, and creel lets an orch post over it with its button off and no Slack set up;
// the relay posts machine mail itself only for an orch whose button is on, with Slack set up.
// The receiving creel stores a message both routes brought once.
//
// A channel is archived only when its orch retires, never by `lym slack stop` or a button switched off.
// The relay starts through a double fork, so no pane's tree holds it.
// A start made while the operator is away is capped by how long each spawned relay lived,
// so a relay that dies young is not restarted without end.
package slackengine
