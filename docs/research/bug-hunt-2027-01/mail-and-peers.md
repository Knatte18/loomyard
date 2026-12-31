# Fault hunt: messages and work lost, doubled or late between agents, Slack and machines

```yaml
date: 2026-12-31
commit: c65337f8f
by: hunt-mail-and-peers, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Work and messages can still be lost in silence between agents, Slack and machines.
Twenty-seven faults were shown by a failing test, and each is filed.
Four do the most harm:

- A farm connection lost at the end of a run leaves a pass with part of its output missing.
- A farm run's copied-back files overwrite an edit made while it ran.
- Mail to another machine is given up over a fault that passes.
- A landing's notice of work left for the parent is dropped with the landing's own pair.

One kind of mistake comes back in several of them:
one side counts a message as delivered or settled, and nobody tells the sender when the other side then drops it.

## How it was done

Nine readers went through the code by area and reported candidates.
Each candidate below was then read again in the code and tried in a temporary test, run through `lym gate test`.
The tests use the modules' own rigs.
Those between hubs, between machines and with a farm speak the real protocol over real sockets.
Those of Slack run against the package's fake Slack, and those of the run relay hand it mail the test tagged itself.
The tests stand in the notes and not in the repository.

No real peer or Slack channel was touched, and no mail went to a live agent.
The first test run of the hunt, of `internal/slackengine` alone, did go to the hub's own farm,
since the gate chooses it by default.
Every later run was held to the local machine.

What Slack itself does was never tried.
Two faults rest on it: `long-bridge-message-cut` on the page for `chat.postMessage`,
and `slack-shared-message-dropped` on general knowledge of the form of a shared message.

## Faults filed

Ranked by harm, most harmful first.
Each is a board note labelled `bug` under the project `harness-checkup`,
with the test, its failing output, the place and an advised fix.

Work or a message is lost, or passes wrongly:

| Slug | What happens |
| --- | --- |
| `farm-lost-at-end-cuts-output` | A farm lost after a run's end frame gives a finished result with the rest of the output dropped. |
| `farm-copy-back-over-an-edit` | A file the farm run wrote replaces the worktree's file, also when that was edited during the run. |
| `passing-fault-returns-mail` | Every error of the receiving daemon counts as a final refusal, so the mail is never tried again. |
| `long-bridge-message-cut` | A bridge message Slack splits is delivered as its first part, and the sender is told it arrived. |
| `landing-notice-lost-at-teardown` | The notice of work left for the parent carries the run's tag, and the pair's removal drops it. |
| `clock-back-over-midnight-rereads` | After a clock step back over midnight UTC and a restart, read mail is handed out again. |
| `old-slack-orders-forwarded` | A message written while every Slack button was off is forwarded as an order at the next press. |
| `reply-to-forwarded-post-lost` | The orch's reply to a post the run relay forwarded is thrown away. |
| `shared-shortname-mail-unsettled` | Delivered mail comes back as undelivered when two hubs share a shortname. |
| `held-bridge-mail-ages-out` | Bridge mail held on the receiving machine is dropped after seven days without a word. |
| `slack-shared-message-dropped` | A message shared into an orch's channel is neither forwarded nor answered. |
| `external-reply-lost-on-fault` | A failed second write leaves a reply stored that its caller is never given. |

A run, an agent or a machine stands still:

| Slug | What happens |
| --- | --- |
| `shared-shortname-farm-cut` | Two hubs with one shortname end each other's farm connection and its runs. |
| `farm-update-hold-lost` | An update begun while another is given up never goes in until the farm server restarts. |
| `returned-question-holds-asker` | A question returned to its asker keeps the wait standing and holds the asker's turn end. |
| `other-hub-mail-ended-untold` | Mail that ends unread in another hub is not reported, and a wait on it never ends. |
| `undelivered-question-stays-open` | A question nobody can receive still counts as open and holds the asker. |
| `half-installed-release-not-sent` | A machine whose install broke off reports the new serial, so no peer sends the release again. |
| `stalled-inject-holds-the-ring` | A line that cannot be typed keeps an idle agent from being woken for its mail. |
| `read-from-wait-spins` | A wait for one sender's mail loops without a pause while other mail is unread. |

A message leads the wrong way:

| Slug | What happens |
| --- | --- |
| `relay-wraps-lym-requests` | lym's review requests reach the orch as quoted data it is told not to act on. |
| `withdrawn-inject-typed` | A line taken back while creel looks at the pane is typed all the same. |
| `retention-drops-open-question` | A read question with no answer is forgotten after seven days, with no notice. |
| `bridge-mail-overtakes` | A later bridge message overtakes one whose post failed. |
| `late-slack-back-ends-away` | An old `%lym back` read late ends an away the operator set since. |
| `slack-broadcast-loses-quote` | A thread answer also sent to the channel reaches the orch without the knock-off it answers. |
| `held-notice-of-ended-agent` | The orch is told of a held agent an hour after the agent ended. |

Several need a narrow window or a rare state, and their notes say so:
`farm-lost-at-end-cuts-output`, `farm-update-hold-lost`, `withdrawn-inject-typed`, `external-reply-lost-on-fault`,
`half-installed-release-not-sent`, `held-notice-of-ended-agent` and the two on a shared shortname.

## Shown but not filed

- A release whose probe was interrupted is not sent again while the link lasts.
  The package doc of `lymnet/peerservice` states it: "It sends a serial once on a link."
  Between two machines that stay up, the older build then runs on until the link drops.
- A bridge message with a field this build does not know is passed without a word, as ordinary chat is.
  No such field was found that a build in use lacks.
  A notice that asks for an update of lym would cover the day one is added.

## Suspected and refuted

- Mail claimed at a tool boundary seemed lost when the hook wrote it and then exited 1.
  Claude Code's page on hooks says that valid JSON is applied on other exit codes too.
- A Slack answer in a thread older than a day is not read after a reconnect.
  That is on purpose, and a test in `internal/slackengine/inbound_test.go` holds it.

## Tried without a fault

These were read for the fault named, and nothing was found; no new test was made for them.

- Creel's journal: a torn last line, a failed write, reuse of ids, and a stop while old days are dropped.
- The mail flag: it follows the pool after each write and is set right at start.
- A daemon that is replaced: waits come back, and a post is not stored twice.
- Mail between hubs and machines: a link that drops after the other side stored a message gives no second copy,
  over a link between machines, over Slack, and across a restart.
- Slack coming in: an event delivered twice, a reconnect, a hand-over between relays,
  a message too long to forward, which is answered, and a stop between a message and its cursor.
- Slack going out: a rate limit keeps an orch's mail in order,
  and a bridge post whose answer was lost is stored once by the receiver.
- Links between machines: two links at once, a link half open, a link replaced, and a release cut off in the middle,
  which a new link sends whole.
- A release that arrives during a run: the drain takes one signal, and a second release changes nothing.
- A machine that sleeps, or a clock that jumps, delays the return of undelivered mail by at most the running timer.
- Farm calls: a caller that dies, a listener that is killed, a farm that restarts between lease and run,
  a farm lost before the run's end, and a runner that dies.
  Each ends with no verdict or another run, never a pass.
- Two callers at one farm: each run has an id of its own on its lease,
  and kept builds and data files are put in place whole.
- The run relay: a read that is not acknowledged, a failed read counted to its limit,
  and an answer replayed after a restart.

## What was not tried

- A live Slack workspace, a real peer and a live agent.
- A receiver that compacts, comes back under a new name or sits in a dialog: read in part, with no test.
- What an orch does when it reads a wrapped review request.
- A whole landing, whose notice was traced from its sender to the drop.

These were read in part or not at all, so nothing is said of them:

- `internal/creelengine`: `identity.go`, `daemonlog.go`, `hubs.go` and the per-system peer files.
- `internal/slackcli` beyond its hooks, buttons and away verbs, and whether two machines can share one Slack app.
- `lymnet/farmwire`: framing, multiplexing, pairing and the proof of a peer.
- `lymnet/farmlisten`: `channel.go` and `state.go`.
- `lymnet/farmserve`: the storage roots, the sandbox, the probes,
  and what a clean-up of the disk root takes under a run.
- `lymnet/farmcaller`: provisioning and most of the files for each language.
- `internal/gatecli`: the choice of farm and peer, the throttle, and the start and stop of the listener.
- `internal/gateslot`: its farm files.
- `lymnet/peerservice`: the local network, multicast and WSL files, read for clocks and lost retries alone.
- Programs that send mail beside the run relay: the orch watcher, the dobby's notices, `pawlengine`,
  and the notices of `battencli` and `loomcli` other than those named here.
