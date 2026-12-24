# PATTERN-agent-addressing

Agent names are formed only via `internal/agentname`, and messages to another session go only through creel.

## Trust and relay

Rule: Messages across hubs carry the receiving daemon's confirmation with the sending one;
messages across machines go orch to orch over a peer link that carries mail to the machine,
and through the Slack relay otherwise.

The clauses are the Across hubs and Across machines sections below.

## Agent messaging

Rule: Messaging another session from an agent: only through creel, never an engine's own tool,
bar a fork addressed in-session under ForkSubagents. (test)

## Across hubs

Rule: Messaging a strand of another hub of the machine:
only a strand posts and replies across hubs, and only to a strand.
The receiving daemon confirms each delivery with the sending daemon before anything reaches an agent,
and a confirm that answers no drops the message and journals it.
Authority goes only to the exact orch names of a hub whose repository name `creel.trusted_hubs` lists, on Linux;
the repository name is read from the hub's origin remote.

Held by the tests in `internal/creelengine` and by review.

## Across machines

Rule: Messaging an orch of another machine:
only an orch of the hub or of a beam posts and replies, and only to an orch.
It does so over a link that carries mail to the machine without Slack,
and otherwise with its slack button on and Slack set up.
The message is a creel post to `<machine>::<name>` that creel journals and one of two carriers takes:
the peer service over a link to that machine whose two sides take mail, and the Slack relay otherwise.
The relay also posts a message still pending two minutes after its post.
Mail from another machine reaches an agent only from creel's deliver verb,
which only `<shortname>:SLACK` and `<shortname>:PEER` may call.
It is stored once whichever carrier brings it, and stamped `(other machine, …)`.
It has authority only for the orch of a machine the operator named as trusted,
by `lym approve` for the relay and by `lym peer join --trust-orch` for a link, never by a peer link alone.

The Slack relay stays the route that reaches every machine, such as one outside the tailnet or one whose link is down.

Held by the tests in `internal/creelengine`, `internal/creelcli` and `internal/slackengine`,
by `TestStore_MachineInbound` for which carrier's mail is trusted,
by `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice` for what a link carries,
and by `TestMachineMail_TheStandInAnswersAsTheCarrierDoes` in `cmd/lym`.

## Agent name

Rule: Forming, parsing or matching an agent name:
only `internal/agentname`, a strand's full name formed once by reed;
a spawned role is its module's constant.

Held by review alone; no test enforces it.

## Slack boundary

Rule: Calling Slack: only `internal/slackengine` calls Slack, over the Web API and Socket Mode.
It reads its bot and app-level tokens only from `slack.json` in githubclient's credential directory,
never from a config layer, `lym config env`, an environment variable or a repository.
Operator Slack text reaches an agent only as creel mail from `<shortname>:SLACK` of what Slack returned,
and an agent reaches Slack only by creel mail to that program.
Creel hands a `<machine>::` post to the relay, which alone posts it to Slack.

Held by review alone; no test enforces it.
