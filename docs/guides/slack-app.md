# The Slack app

Each machine that runs a Slack relay has its own Slack app, `lym-<machine>`.
The app holds a bot token and an app-level token, and no user token.
The bot makes and joins the channels itself, so the operator never adds it to a channel by hand.

![An example with an invented task, in two parts.
When you are away from the desk, you write in Slack to the orch, the agent you mostly talk to:
let old reports get the Export button too.
The orch answers there that it has made a task of it, and the work goes on.
Once Slack is set up, each orch gets a channel of its own when you turn on its slack button.
What you write there counts as if typed at the machine, and tells the orch that you are away.
Between two of your machines, mail between the orchs goes first over the link between the machines.
Slack carries it when there is no link, or when the link has not delivered it in two minutes,
and only once you have approved each machine for the other in Slack and both orchs have their slack button on.](../architecture/figures/slack.svg)

## Manifest

Create the app from this manifest, with `<machine>` replaced by the machine's name:

```yaml
display_information:
  name: lym-<machine>
features:
  bot_user:
    display_name: lym-<machine>
    always_online: true
oauth_config:
  scopes:
    bot:
      - channels:history
      - channels:join
      - channels:manage
      - channels:read
      - chat:write
      - chat:write.customize
      - users:read
settings:
  event_subscriptions:
    bot_events:
      - message.channels
  org_deploy_enabled: false
  socket_mode_enabled: true
  token_rotation_enabled: false
```

The app-level token's scope is not part of a manifest;
it is chosen when the token is made.

## Steps

1. Create the app from the manifest above at `https://api.slack.com/apps`, under Create New App, From a manifest.
2. Install the app to the workspace.
3. Copy the bot token (`xoxb-…`) from the app's OAuth & Permissions page.
4. Make an app-level token on the app's Basic Information page, under App-Level Tokens,
   with the scope `connections:write`, and copy it (`xapp-…`).
5. Run `lym slack login` from the operator's terminal and give both tokens in one run.
   On a terminal it prompts for each token with echo off;
   otherwise it reads both from standard input, split at white space.
6. Run `lym slack setup --operator <user-id>` in each hub with the operator's Slack member id.
7. Press the `slack` button on the status bar of each orch that is to use Slack.
   The button is off until then, and no relay starts while every orch's button is off.

`lym slack login` stores both tokens in `slack.json` in lym's credential directory,
`lym-credentials` under lym's per-user state directory:
`$LYM_STATE_HOME/lym/lym-credentials` when `LYM_STATE_HOME` is absolute,
else `$XDG_STATE_HOME/lym/lym-credentials` when that is absolute,
else `~/.local/state/lym/lym-credentials`,
or `%LOCALAPPDATA%\lym\lym-credentials` on Windows.
`lym slack login` refuses a token of any other prefix, and tokens of two different apps.
Replacing a stored token ends the relay of each live hub of the machine;
run `lym slack start` in each to bring it back.

## Pairing two machines

Two machines exchange mail only when each has approved the other's app.
Both apps, `lym-<machine>` for each machine, live in one workspace.

1. Type `%lym status` in an orch channel of each machine; the answer names that machine's app id.
2. On each machine, type `%lym approve <machine>` in an orch channel of that machine, naming the other machine.
   When the other machine's bot is not named `lym-<machine>`, or two bots carry that name,
   type `%lym approve <machine> <app id>` with the app id read from the other machine's `%lym status`.
3. Type `%lym revoke <machine>` in an orch channel to remove an approval.

Update lym on both machines before you rely on long mail between them:
a build that does not know message parts drops a message too long for one Slack post,
and the sender is still told that it was delivered.

An orch channel refuses `%lym approve` and `%lym revoke` for the machine it belongs to;
type the command in a channel of the other machine.

## Relay commands

A message is a command only when it starts with `%lym` and holds nothing but the command.
`%lym away` and `%lym back` say whether you are away from the channel's orch or present at it,
and `%lym status` shows which, with the machine's app id.
`%lym approve` and `%lym revoke` [pair machines](#pairing-two-machines),
and `%lym deploy` [deploys lym](#deploying-from-slack).
The relay answers each in the channel and forwards none to the orch;
a `%lym away` or `%lym back` sends a notice to each orch whose state it changes,
the channel's own and those of the beams below it that inherit their away.
One the relay reads late, after you changed the setting in another way, changes nothing, and the answer says so.
Any other message that starts with `%lym` changes nothing: the relay answers it with the commands there are.
Every other message goes to the orch as written, `lym away` and a sentence with `%lym` later in it included.
While the orch's slack button is off, the relay instead answers such a message in the channel and does not forward it.
It answers a message you wrote before the button went on in the same way.
A message you share into the channel is not forwarded either; only the words you write with it are.
The relay commands need no change to the manifest above.

`%lym away`, `%lym back` and `%lym status` also work without Slack,
typed in an orch's pane or sent to its session through Remote Control.
lym runs the command before the orch sees the message, and the orch passes the answer on.
`%lym approve`, `%lym revoke` and `%lym deploy` work only in Slack.

## Deploying from Slack

You release a deploy of the hub in two messages, in the channel of any of its orchs:

1. `%lym deploy` starts nothing.
   The relay answers with the installed build, the commit a deploy would go to and the landings between them,
   and with the command that confirms that commit.
2. `%lym deploy <commit>` releases the deploy of exactly that commit.
   It is refused when it names another commit than the last answer,
   when it comes more than 15 minutes after that answer, or when another commit has landed since.

The relay takes both only from the operator `lym slack setup` named.

The deploy runs as an action on the board, with the holds and the time limit of the hub's deploy script:
the one script in `action.yaml` that sets both `operator_release` and `replaces_lym`.
The relay releases a draft action of that script when one waits for nothing but its release, and otherwise makes one.
The action fails without starting its script when the prime stands at another commit than the one you confirmed.
The relay posts the result in the channel you confirmed in, and tells the hub's orch that you released the deploy.
A hub with no such script answers that it has none.
Give the command in a channel of the machine that owns the hub's prime, since the hub's actions run there.

Typed in an orch's pane or sent through Remote Control, the command is answered as working only in Slack,
since another program on the machine can write there too.
No lym verb gives an agent the same release.
An agent runs as the same user as the relay, though, and can reach the relay's files and the board's.
So this stops an agent that errs, not one that sets out to forge a release.
