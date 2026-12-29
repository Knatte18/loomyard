# Bug hunt: where lym can wait for ever

```yaml
date: 2026-12-28
commit: fb6988314
by: weak-waits-forever, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; the thirteen filed weaknesses are fixed, and these unfiled ones stand:
  after one failed accept a farm listener serves no more calls though its socket stays open;
  a landing counts the orch as told of an outage even when the notice fails;
  `cargo metadata` and `go list` run with no bound on their wait;
  and so do children started in `internal/loomcli`, `internal/machinecli` and `internal/pairteardown`.
```

lym has thirteen places where a wait or a retry has no end, or one so late that a run or a hub stands still.
Each was shown by a failing test and is filed as a bug note; most of them also tell nobody.
The worst is in the dobby: while origin does not answer, it stands still for 30 minutes at a time,
for every run it drives.

The hunt looked for one kind of weakness through all of the code:
a wait on something that goes silent without closing, work that repeats without getting further,
and one slow item that holds up all the others.
Ten readers each took one part of the code and listed candidates.
The writer read the code of each candidate named below as filed, wrote its test and judged it.

## Filed weaknesses

Ranked by harm, most harmful first.
Each is a board note labelled `bug`, and holds the test, its output, the cause and the advised fix.

| Slug | Weakness |
| --- | --- |
| `origin-down-stops-dobby-tick` | The dobby's Bolt pull sleeps the machine's wait on origin's host in the dobby's own loop, up to 30 minutes at a time, so no run gets a pass, starts or lands. |
| `draft-stops-run-deadline` | A line the pane does not take, after a usage limit's reset or an API error in a skill load, is tried again past the run's deadline and nobody is told. |
| `reed-op-lock-hung-tmux` | No tmux call has a deadline, so a server that does not answer blocks the call and the worktree's operation lock for ever. |
| `panic-holds-all-passes` | After one run's pass panics, no other run gets a pass until the last pass in flight ends, up to 6 hours. |
| `outage-wait-ignores-pause` | A landing whose gate judges nothing gates again for ever under the parent lock, and a pause does not end it. |
| `unread-run-stops-dobby-untold` | One run with a damaged record fails the whole run listing at every tick, and only the dobby's log says so. |
| `host-wait-under-hub-lock` | The hub's reconcile sleeps the same host wait under the hub lock; the stencil seed before ordinary commands sleeps it too. |
| `farm-hold-silent-listener` | A farm listener that never answers a hold blocks the peer service's restart, with the other hubs held meanwhile. |
| `slack-post-blocks-all-orchs` | One orch whose Slack channel name is taken by a private channel stops the posts of every orch, 24 hours per message. |
| `slack-dial-no-deadline` | The Socket Mode upgrade has no deadline, so a silent server stops all inbound Slack messages on the machine. |
| `board-lock-behind-git-signer` | A board commit that waits on the user's signing program holds the board's write lock, and the writes behind it wait without a word. |
| `hibernate-unread-trigger-untold` | A hibernate request whose run status does not decode waits for ever, with a Debug log line alone. |
| `gh-token-bound-outlived` | The 5-second bound on `gh auth token` does not hold when `gh` is a wrapper, since no `WaitDelay` is set. |

Limits of what was shown:

- `origin-down-stops-dobby-tick` and `host-wait-under-hub-lock` ran the real pull over real git with a fake clock.
  The host was marked unreachable in the wait record, and no network was used.
- `slack-post-blocks-all-orchs` ran over the package's in-memory workspace.
  That Slack hides a private channel from the search follows from the channel type lym asks for,
  and was not tried against Slack.
- `host-wait-under-hub-lock` names the stencil seed too,
  and `gh-token-bound-outlived` three more commands without a `WaitDelay`.
  Those were read and not run.
- `unread-run-stops-dobby-untold` and `hibernate-unread-trigger-untold` need a damaged file,
  which lym's own writes do not leave.

No weakness was shown and left unfiled.

## Suspicions not shown

None of these has a note.

Read in the code by the writer:

- `internal/slackengine/bridgein.go`, `handleEnvelope`:
  a refused `bots.info` stops the bridge channel at one message for up to 7 days.
  It needs Slack to refuse for good, as for a removed bot, and how Slack answers then was not checked.
- `internal/impactset/guards.go`, `ModuleGuardTests`:
  runs `go list` with no context, so the gate's 10-minute bound on its first steps does not reach it.
  No real way to make `go list` hang was found.
- `lymnet/farmlisten/socket.go`, `serveSocket`:
  after one failed accept, the listener stops taking gate calls while its socket stays open.
  A gate call that connects then would wait; making a real accept fail was not tried.
- `internal/landingshed/finalize_outage.go`:
  the orch is counted as told of an outage even when the notice fails.
  A test would need a notifier made to fail.
- `internal/parentlock/store.go`, `tryAcquire`:
  a waiter's ticket counts for as long as its process lives.
  A landing step killed while its loop lives on could leave a ticket that blocks the queue;
  no path that does so was found.
- `lymnet/farmserve/update.go` and `sharedrelease.go`:
  a shared release that arrives whole and cannot be put in place is tried again at each later read.
  Each try holds new runs until the active ones end;
  it needs an install directory that refuses the swap, and was not run.
- `internal/rustimpact/workspace.go`:
  `cargo metadata` runs with no `WaitDelay`, so a child that a wrapper leaves behind can outlive its context.
  It was found late and not run.

Reported by a reader and not checked further:

- `internal/gatecli/farmattempt.go:726` and `lymnet/farmlisten/lease.go`:
  the upload of a run's tree to a farm has no deadline of its own.
- `internal/dobbyengine/loop.go`: an error that `Deps.Tick` returns every time keeps every run owed a full pass.
- `internal/loomcli/hardenwiring.go` and `raddlewiring.go`: children whose output is read with no `WaitDelay`.
- `internal/landingshed/finalize_pr.go:192`:
  an owed push of the parent is marked as a network failure whatever failed.
- `internal/machinecli/start.go:509` and `internal/pairteardown/sandboxclear.go:44`: child processes with no bound.
- `internal/sheddriver/driverules.go:354`: a step stopped by the network is taken again with no cap.
- `internal/battencli/looparm.go` and `wire.go:1207`:
  a batten loop has no idle watchdog, and its bootstrap child no timeout.

Two older reports name faults that no longer stand.
The Slack retry in `docs/research/cleanup/code-cuts-2026-12/cuts-board-messages.md`
has a window for each message since `e4b90329a`.
The dependency fetch of `farm-dep-fetch-no-deadline` in `docs/research/bug-hunt-gate.md` now has a bound.

## What was read

The ten readers were given the packages that hold daemons, runs, sessions, git, mail, gates, the farm and the board.
They searched them for waits, retries, loops, locks and child processes, and read the code around the hits;
no part was read line by line throughout.

The packages given to no reader are mostly parsers, config, layouts, linters and developer tools.
The writer searched them for the same shapes in one pass and read the hits in shipped code,
but not those in `cmd/testtiming` and `tools/`, which a person runs and watches.
The test support in `internal/testkit`, `internal/hubforge`, `internal/gitkit`, `internal/farmlive`
and `lymnet/testkit` was not searched.

The readers only searched these parts, so a wait of an unusual shape can still hide there:

- **Gate:** `gatecore` and `testcost`;
  `impactset`, `dotnetimpact`, `buildcache` and `testcover` outside their child processes and loops.
- **Farm server:** the language, sandbox, storage, mode, unit and release files of `farmserve`;
  `farmcore` and `farmlang`.
- **Farm caller and peers:** `peerengine`, `netdirs` and `jsonkeep`;
  most of `farmcaller`, `peercli`, `machinecli`, `machinesetup` and `fswatch`; part of `lymrelease`;
  `meeting.go` and `signal.go` of `peerservice`.
- **Dobby:** the notice, watch, stall, knock-off, piecer, reflect, triage, intake and tidy files of `dobbyengine`;
  `tendercli`, `triageagent`, `operatoragent`, `stopclass` and `pawlengine`;
  most of `tenderengine` and `intakeagent`.
- **Sessions:** the stop, hold, relaunch, account and gate files of `shuttleengine`;
  most of `claudeengine`, `codexengine` and `reedcli`;
  `render`, `shuttleengines`, `rowsession`, `claudecli`, `shellguard`, `termwindow` and `statuspane`.
- **Mail and Slack:** `creelcli`, `orchcli` and `slackcli`;
  part of `creelengine`, `slackengine`, `relayengine` and `orchengine`.
- **Git and records:** `dotgit` and `gitmark`;
  parts of `fabricengine`, `fabriccore`, `fabriccli`, `gitrepo`, `pairteardown`, `pushledger`, `hubgeom` and `lymtemp`.
- **Loom and landing:** `loomengine`, `loomcore`, `runplan`, `selfreportcli`, `selfreportengine` and `landingwait`;
  most of `loomcli`, `loomshed`, `mergeresolve`, `hubissues` and `pullrequest`; parts of `landingshed`.
- **Shed, batten and drift:** `burlercli`, `burlerengine`, `shedrecipe`, `shedarbiter`, `shedworktree`,
  `weavercli` and `driftcli`; the files of `beamcli` that are not the dobby's.
- **Board and the rest:** `boardcli`, `adoptcli`, `configsync`, `heddlecli`, `stencilstore`, `cleanupcli`,
  `hardenshed`, `rewritecli`, `samplerengine`, `reportengine`, `reportcli`, `quarrycli`, `ideengine`, `clihelp`,
  `preflight`, `languageconfig` and `retroengine`; `boardengine` outside its writes.

## Places found sound

Found by the readers; the writer did not check them a second time.

- **Gate:** the waits for a gate slot, the release of a farm lease, the tier and build children,
  the prebuilt binary, the verify lines, the wait for a cold fixer, the choice of a farm and the dependency fetches.
- **Farm and peers:** the silence bound of a farm connection, socket deadlines, the kill of a runner, spools,
  the scheduler, kept builds, the handshakes, SSH links, relays, release fetches and toolchain programs.
- **Dobby:** the lym children it runs, which have 10 minutes and a `WaitDelay`; its mail and GitHub clients;
  action scripts; the cache trim and the daily jobs, which run beside the tick; the grace loop of a pause.
- **Sessions:** the startup probe, the waits for any run and for forks, the remote-control wait,
  the re-send after an API error, the wait for room on an account, the status bar, the clipboard, plugin hooks,
  usage reads and seat joins.
- **Mail and Slack:** Slack's API calls, the hello and the pings, mail calls, mail to other machines,
  poison mail and the relay's children.
- **Git and records:** remote git, with a deadline, a stall limit and a `WaitDelay`; the pusher's retries;
  teardown locks; pull request listing.
- **Loom and landing:** the wait for a batch, the watch for runs that join it, merge retries,
  merges of a moved parent, conflict and fixer caps, the park wait, the run lock's handshake
  and the wait for a parent review.
- **Shed, batten and drift:** the child loop, its watchdog and waits, the end of run processes, drift captures,
  the Weaver engine and the pass children.
- **Board and the rest:** the holders of the board's write lock, apart from a signing program;
  the retries of owner writes; event appends; the hub view; the confirmation of a hibernate.
