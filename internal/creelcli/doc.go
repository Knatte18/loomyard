// Package creelcli builds the `lym creel` command group over the engine package.
// The engine package documents the design, the protocol and the delivery rules.
// This package connects them to a hub, its worktrees and their agent panes.
// `lym creel --help` lists the group's visible verbs; the hidden ones are `daemon`, `hook-read` and `hook-wait`.
//
// Operator verbs need a hub, so they work only from inside one.
// The first verb of a hub starts its daemon detached; `daemon` is what that spawn runs.
// A process that `agentname.TentEnv` marks as inside a tent starts no daemon, of its own hub or of another:
// it waits a bounded time for one and then refuses with a way forward.
// `HubDaemonAnswers` and `StartHubDaemon` serve a process outside that keeps the daemon there.
// `StopHubDaemon` ends the daemon of a hub that is taken down.
// Every creel verb's stderr carries only creel's own lines.
//
// `PeerMail` carries the machine mail of the peer service to this machine's live hubs.
// It signs as each hub's `<shortname>:PEER` program, and it starts no daemon.
// It takes no letter from a hub that shares its shortname with another hub of this machine.
// Such a hub's orchs are refused a post to another machine.
// Each letter it delivers carries whether this machine trusts the sending machine's orch.
// It refuses only a letter that is itself at fault, and answers an error for every fault that may pass.
// The daemon signals the peer service at each post to another machine, so an open link carries the letter at once.
// Under `go test` the spawn starts nothing and returns `ErrDaemonNotSpawnedUnderTest`.
//
// `read` prints plain text by default, and one JSON envelope line with `--envelope`, for programs.
// The flag is not `--json`, which would shadow the root's global `--json` help flag.
// `read` acknowledges its messages only once its output was written.
//
// `post` stores the message even when the receiver is not live, and prints one `creel: warning: ` line.
// A `post --wait-reply` whose message creel recorded unanswered prints its envelope with `outcome: unanswered`.
// It then exits 1 with a note whose way forward is `lym creel log --id <id>`.
// `post --interrupt` stops the receiver's running turn before posting.
// `--reply` cannot be combined with `--interrupt`, `--expect-reply`, `--wait-reply` or `--parent`.
// A receiver a pause covers is claimed into the pause and interrupted.
// `post --expect-reply` and `--wait-reply` mark the post as expecting a reply.
// A receiver of `post` may be a strand of another hub by its full name.
// Such a post waits a few seconds for that hub's answer.
// It prints a `creel: warning: ` line when the receiver is known to take no mail.
// When that hub answers after the post returned, a `CREEL` notice says so in the warning's place.
// A message still unread there after ten minutes brings one `CREEL` notice if none told of the wait and no reply came.
// A message that ends there undelivered or unanswered brings one `CREEL` notice, unless a reply came.
// After seven days only a message that expects a reply still brings it.
// `post --interrupt`, `inject` and `interrupt` do not accept such a name.
// For such a name, use `lym creel post`.
// `post --parent <text>` takes no receiver and posts to the caller's parent orch.
// The orch is resolved at post time from the caller's worktree.
// A post from a run goes to the run relay of the run's dobby while the relay tends the run's posts.
// The orch is the post's fallback.
// The answer's `receiver` names the relay.
// `inbox` prints the caller's unread counts as `inbox.senders`, a list of `{from, unread}`, and no other key.
//
// `hook-read <engine>` prints the caller's mail as the engine's hook output for the input's event.
// The mail goes to the model as additional context.
// It is acknowledged only once its output was written.
// A call from a subagent or fork prints nothing, so the mail stays for the main thread's next boundary.
// Nothing but the hook's JSON may reach stdout, because the provider parses stdout as JSON.
// After a tool call it exits 0, and 1 when the call ended with an error.
// On a Stop it exits 0 exactly when it wrote mail, and 1 otherwise, an echo alone included.
//
// `hook-wait <engine>` waits while a strand is idle.
// The hook entry's timeout bounds the wait.
// It writes the mail's lines to stderr as the engine's wake output,
// or hands them to an engine that no hook exit wakes.
// It exits with the engine's wake code once it has written the lines and sent the acknowledgement,
// and 0 otherwise.
//
// The daemon creates the creel root and its hub's socket directory, each private to the user with mode 0700.
// It records its hub's shortname, socket path and repository name in the machine record.
// On Linux, `hubs` and every client connect to the socket without following a link there.
//
// `hubs` prints `{"hubs":[{shortname, hub_path, repository, daemon_answers, trusted}]}`.
// It starts no daemon and writes no record.
// A hub with no GitHub repository carries `no_repository` in its place and is never trusted.
// A changed `creel.trusted_hubs` list applies at the next call, with no daemon restart.
//
// `GoClient` is the Go client of creel, so build no creel request by hand.
// `NewProgramClient` returns a client that signs as `<shortname>:<PROGRAM>` and claims no strand.
// `NewStrandClient` returns a client that claims a strand and no program.
// On Linux, a claim of a listed strand made outside any strand pane is refused.
// A command that tenter runs outside a tent for that strand is the exception;
// the refusal is `creelengine.ErrStrandClaimOutsidePane` when every strand's pane is known.
// `WaitInject` returns the outcome of an inject the client queued, a command inject included, once it is known.
// `PendingCommand` returns the command inject to a strand that has no outcome yet.
// `HubPathOf` returns the path of the hub on this machine that recorded a shortname.
// `HubTrusts` reports whether one hub's `creel.trusted_hubs` lists another's repository, on Linux.
// `AwaitsReplyProbe` reports whether a strand awaits the reply to a question it asked.
// It signs as the caller's own non-orch strand when run in that strand's pane, and as a program otherwise.
// `Ask` posts a question that expects a reply.
// `Reply` answers a message as its holder.
// `SettleUnanswered` settles an open question the calling program holds as unanswered.
// `MarkHeld` marks the posts the calling program holds as still tended, which postpones creel's fallback move of them.
// `ReadWait` acknowledges the mail only when the handler returns nil.
// A handler must tolerate a second run for mail it already saw, because a lost connection repeats the read.
//
// `NewHubDelivery` returns the delivery for a hub's strands.
package creelcli
