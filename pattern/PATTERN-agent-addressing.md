# PATTERN-agent-addressing

Agent names are formed only via `internal/agentname`, and messages to another session go only through creel.

## Agent messaging

Rule: Messaging another session from an agent: only through creel, never an engine's own tool, bar a fork addressed in-session under ForkSubagents. (test)

## Across hubs

Rule: Messaging a strand of another hub of the machine: only a strand posts and replies across hubs, and only to a strand; the receiving daemon confirms each delivery with the sending daemon before anything reaches an agent, a confirm that answers no drops the message and journals it, and authority goes only to the exact orch names of a hub whose repository name `creel.trusted_hubs` lists, on Linux;
the repository name is read from the hub's origin remote.

Held by the tests in `internal/creelengine` and by review.

## Across machines

Rule: Messaging an orch of another machine: only an orch with a slack button posts and replies, only to an orch, as a creel post to `<machine>::<name>` that creel journals and the Slack relay alone carries; mail from another machine reaches an agent only from creel's deliver verb that only `<shortname>:SLACK` may call, stamped `(other machine, …)`, with authority only for the orch of a machine the operator approved.

Held by the tests in `internal/creelengine` and `internal/slackengine`.

## Tented to untented

Rule: Mail from a tented strand to an untented one: creel carries none, as a post, a reply, an inject or a forward, in one hub, across hubs or across machines, bar a post, reply or forward to an orch of the sender's own hub;
a sender is tented when its hub's tenting is on (`shuttle.tenting` on, on a kernel that enforces tenter) or its process lives in another network namespace than creel's daemon, read beside `SO_PEERCRED`,
and a program or EXTERNAL sender is tented when its peer process is or it runs in a pane whose session's last launch was tented, so a program claim exempts nothing;
a sender whose tenting cannot be read counts as tented, and a receiver whose launch record cannot be read counts as untented.

- In one hub: the send is refused at once, naming the relaunch of the receiver under tenter as the way forward;
  a strand's remote-control command into its own session passes,
  and so does a post, reply or forward to an orch of the hub, which runs unconfined by design, but not an inject into it;
  the refusal of a text inject into such an orch names posting the text as mail as the way forward instead.
- Across hubs: the sending daemon stamps the sender's tenting, the receiving daemon refuses it at the confirm and journals the refusal,
  and the sending daemon posts the refusal back to the sender.
- Across machines: the envelope carries the sender's tenting, and the receiving creel drops the mail and journals the drop.

Held by `TestDaemon_TentedSenderMail`, `TestStore_TentedSenderMail`, `TestDaemon_CrossHubTentedMail` and `TestStore_TentedMachineMail` in `internal/creelengine/tenting_test.go`,
and `TestPeerProcess_OtherNetNamespace` in `internal/creelengine/peer_netns_linux_test.go`.

## Agent name

Rule: Forming, parsing or matching an agent name: only `internal/agentname`, a strand's full name formed once by reed; a spawned role is its module's constant.

Held by review alone; no test enforces it.

## Slack boundary

Rule: Calling Slack: only `internal/slackengine` calls Slack, over the Web API and Socket Mode, reading its bot and app-level tokens only from `slack.json` in githubclient's credential directory, never from a config layer, `lym config env`, an environment variable or a repository; operator Slack text reaches an agent only as creel mail from `<shortname>:SLACK` of what Slack returned, and an agent reaches Slack only by creel mail to that program, and creel hands a `<machine>::` post to the relay, which alone posts it to Slack.

Held by review alone; no test enforces it.
