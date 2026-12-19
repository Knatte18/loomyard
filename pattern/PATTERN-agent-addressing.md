# PATTERN-agent-addressing

Agent names are formed only via `internal/agentname`, and messages to another session go only through creel.

## Trust and relay

Rule: Messages across hubs carry the receiving daemon's confirmation with the sending one; messages across machines go orch to orch over a peer link that carries mail to the machine, and through the Slack relay otherwise; mail from a tented strand to an untented one is refused bar a post, reply or forward to an orch of the sender's own hub, which `PATTERN-tent-exits` also keeps.

The clauses are the Across hubs, Across machines and Tented to untented sections below.

## Agent messaging

Rule: Messaging another session from an agent: only through creel, never an engine's own tool, bar a fork addressed in-session under ForkSubagents. (test)

## Across hubs

Rule: Messaging a strand of another hub of the machine: only a strand posts and replies across hubs, and only to a strand; the receiving daemon confirms each delivery with the sending daemon before anything reaches an agent, a confirm that answers no drops the message and journals it, and authority goes only to the exact orch names of a hub whose repository name `creel.trusted_hubs` lists, on Linux;
the repository name is read from the hub's origin remote.

Held by the tests in `internal/creelengine` and by review.

## Across machines

Rule: Messaging an orch of another machine: only an orch of the hub or of a beam posts and replies, only to an orch, over a link that carries mail to the machine without Slack, and otherwise with its slack button on and Slack set up, as a creel post to `<machine>::<name>` that creel journals and one of two carriers takes: the peer service over a link to that machine whose two sides take mail, and the Slack relay otherwise, which also posts a message still pending two minutes after its post; mail from another machine reaches an agent only from creel's deliver verb that only `<shortname>:SLACK` and `<shortname>:PEER` may call, stored once whichever carrier brings it, stamped `(other machine, …)`, with authority only for the orch of a machine the operator approved: by `lym approve` for the relay, by `lym peer approve` for a link.

The Slack relay stays the route that reaches every machine, such as one outside the tailnet or one whose link is down.

Held by the tests in `internal/creelengine`, `internal/creelcli` and `internal/slackengine`,
by `TestTwoPeerServicesMeetAndEachRecordsTheOthersOfferAsPending` in `lymnet/peerservice` for what a link carries,
and by `TestMachineMail_TheStandInAnswersAsTheCarrierDoes` in `cmd/lym`.

## Tented to untented

Rule: Mail from a tented strand to an untented one: creel carries none, as a post, a reply, an inject or a forward, in one hub, across hubs or across machines, bar a post, reply or forward to an orch of the sender's own hub;
a sender is tented when its process lives in another network namespace than creel's daemon, read beside `SO_PEERCRED`,
or it runs in a strand's pane, as that strand or as a program or EXTERNAL sender, whose session's last launch was tented, so a program claim exempts nothing;
the hub's `shuttle.tenting` switch alone tents no sender, so the hub's orch, started outside tenter, posts untented;
a sender whose tenting cannot be read counts as tented, and a receiver whose launch record cannot be read counts as untented.

- In one hub: the send is refused at once, naming the relaunch of the receiver under tenter as the way forward;
  a strand's remote-control command into its own session passes,
  and so does a post, reply or forward to an orch of the hub, which runs unconfined by design, but not an inject into it;
  since no orch starts under tenter, the refusal of an inject into such an orch names a post to it as the way forward instead.
- Across hubs: the sending daemon stamps the sender's tenting, the receiving daemon refuses it at the confirm and journals the refusal,
  and the sending daemon posts the refusal back to the sender.
- Across machines: the envelope carries the sender's tenting, and the receiving creel drops the mail and journals the drop.
- Across hubs and machines, the refusal of mail to an orch names a post to the orch of the sender's hub, which carries it on, as the way forward;
  of mail to any other strand, the receiver's relaunch under tenter.

Held by `TestDaemon_TentedSenderMail`, `TestStore_TentedSenderMail`, `TestDaemon_CrossHubTentedMail` and `TestStore_TentedMachineMail` in `internal/creelengine/tenting_test.go`,
and `TestPeerProcess_OtherNetNamespace` in `internal/creelengine/peer_netns_linux_test.go`.

## Agent name

Rule: Forming, parsing or matching an agent name: only `internal/agentname`, a strand's full name formed once by reed; a spawned role is its module's constant.

Held by review alone; no test enforces it.

## Slack boundary

Rule: Calling Slack: only `internal/slackengine` calls Slack, over the Web API and Socket Mode, reading its bot and app-level tokens only from `slack.json` in githubclient's credential directory, never from a config layer, `lym config env`, an environment variable or a repository; operator Slack text reaches an agent only as creel mail from `<shortname>:SLACK` of what Slack returned, and an agent reaches Slack only by creel mail to that program, and creel hands a `<machine>::` post to the relay, which alone posts it to Slack.

Held by review alone; no test enforces it.
