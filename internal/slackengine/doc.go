// Package slackengine is the Slack transport of the hub relay.
// It makes the calls to Slack and reads and writes the records the relay and `lym slack` share.
// Every record and log it writes is private to the user.
// Every record is written through `internal/state`, so a key an older binary does not know survives its rewrite.
// The channels, the operator and the tokens are never config.
// It owns the hub-wide `slack` config module, whose one key is `slack.remind_after_min`.
// It is told its records' paths in a `Geometry`, and it imports no `*cli` package.
//
// `API` calls Slack's Web API over `net/http` alone.
// No error or log line carries the token.
// The app-level token is used only by `OpenConnection`, which opens the Socket Mode connection.
//
// A bridge message is mail between the orchs of two machines, posted in a bridge channel.
// Its first line reads `[lym-bridge] from=<machine>::<name> to=<machine>::<name> id=<id>`.
// A reply adds ` reply-to=<id>` after the id.
// A reply from an orch the answered message was forwarded to also adds ` delivered-to=<name>` after that,
// naming the orch of the replying machine the message was delivered to.
// A message too long for one Slack post is posted in parts.
// Each part has the first line, with ` part=<number>/<count>` at its end.
// It is delivered once every part is there, and a build that does not know the field passes each part as ordinary chat.
// `FormatBridgeMessage` writes the first line, and `ParseBridgeMessage` is its sole parser.
// The bridge delivers a message of an approved peer machine to creel for the orch of its channel, once.
// A message of a machine the operator has not approved waits, with one notice in the channel.
// A message for an orch whose button is off waits without a notice.
// A message creel refuses for its own fault is skipped, with a notice in the channel.
// After any other failed delivery the message waits and is tried again, and the later ones of its channel wait behind it.
// The operator's text in that channel, thread replies included, waits as well.
// No message waits longer than `creelengine.MachineInboundRetention`, seven days from its post:
// it is then dropped, with a notice in the channel that names it.
// Only on a channel the relay has never moved past a message is one it never held dropped without that notice.
// A message whose post to Slack fails holds back the later messages of the same two orchs until the next round.
// A message is written to its post record before creel settles it delivered, so no restart posts it twice.
// A message Slack refuses for itself or its channel is returned to its sender after a fixed number of refusals.
// A Slack answer about the token, the workspace or its service counts toward no return, and the message is tried again.
//
// `FormatKnockOffReminder` and `FormatWaitReminder` write the reminder lines,
// and `ParseReminderLine` is their sole parser.
//
// An orch gets a channel, and its mail and the operator's reach each other, only while its slack button is on.
// Every relay command opens with `%lym` and holds nothing but the command.
// `%lym away`, `%lym back` and `%lym status` concern the channel's orch,
// and `%lym approve` and `%lym revoke` are peer commands.
// `%lym deploy` answers what a deploy of the hub would install and releases nothing.
// `%lym deploy <commit>` releases it once, when it confirms the commit of the last answer within 15 minutes.
// The result goes to the same channel, and the hub's own orch gets one `[slack relay]` notice of the release.
// An agent runs as the same user as the relay,
// so the confirmation stops an agent that errs, not one that sets out to forge it.
// Relay commands are answered in Slack and forwarded to no orch,
// and so is any other message that opens with `%lym`, whose answer lists the commands.
// Every other message of the operator goes to the orch as written, one with `%lym` later in it included.
// Each such message first sets the operator away from that orch, unless it was written before the operator came back.
// A `%lym away` or `%lym back` mails each orch whose state it changes one `[slack relay]` notice.
// One written before the state that stands began changes nothing, and is answered so.
// A message in the channel of an orch whose button is off is answered in Slack and forwarded to no orch,
// and so is one written before the button went on.
// A message the operator shares into the channel is not forwarded, and the answer says so;
// the words written with it are.
// A thread reply under a knock-off post or dobby reminder reaches the orch with that post's first line quoted first.
// So does one that was sent to the channel as well.
//
// `AwayRecord` records, per orch, whether the operator is away from it: on, off, or no value of its own.
// An orch with no value of its own follows the nearest orch above it that has one, so a change there reaches it.
// A value of its own stands against such a change, and no change reaches an orch beside or above the one it is made for.
//
// A post whose first line opens `[operator] knock-off <slug>` mentions the configured operator,
// except a repeat of the same slug and stop key within `slack.remind_after_min`.
// The relay posts each message of its mailbox to the channel of its sender's orch,
// under the sender's name in the form `<machine>::<sender>`.
// It drops the mail of an orch whose button is off.
// A message Slack refuses, or whose channel cannot be made, holds back only the later mail of its own orch,
// and is dropped with a line that names it after a fixed number of refusals.
// A channel a failed local read or write keeps from being made, judged or recorded holds back that orch's mail alone.
// Such a failure drops no message.
// A Slack answer about the token, the workspace or its service ends the read of that mail and counts toward no drop.
// A channel is archived only when its orch retires, not by `lym slack stop` or a button switched off.
package slackengine
