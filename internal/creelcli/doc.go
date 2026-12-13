// Package creelcli builds the `lym creel` group over internal/creelengine:
// `post`, `inject`, `interrupt`, `forward`, `read`, `inbox`, `log`, `hold`, `release` and `hubs`.
// The hidden verbs are `daemon`, `hook-read` and `hook-wait`.
// The design, the protocol and the delivery rules are documented in internal/creelengine;
// this package wires them to the hub, its worktrees and their agent panes.
//
// Every operator verb resolves the mode from its cwd and refuses a standalone directory, since creel needs a hub.
// Every creel command skips the root pre-run's stencil-seed pass, so a verb's stderr carries only creel's own lines.
// The first verb of a hub starts its daemon detached, and `daemon` is what that spawn runs.
// A process inside a tent starts none, so a verb that finds no daemon there is refused with the way forward.
// A Go caller with no request to send starts the daemon through `StartHubDaemon`.
// A tented verb reaches the strand broker through the dial `BrokerDial` returns.
// The dial's client claims nothing and starts no daemon.
// Under go test the spawn starts nothing and returns `ErrDaemonNotSpawnedUnderTest`.
//
// `read` prints plain text by default and one JSON envelope line with `--envelope`, for programs.
// The flag is not named `--json`, which would shadow the root's global `--json` help flag.
// `read` acknowledges its messages only once its output was written; output that cannot be written leaves them unread.
// A refusal whose JSON envelope cannot be written to stdout writes the error to stderr with the same exit code.
// A success envelope that cannot be written exits 1.
// Every refusal is one `creel: ` line on stderr.
//
// `post` stores the message even when the receiver is not live, and prints one `creel: warning: ` line.
// A `post --wait-reply` whose message creel recorded unanswered prints its envelope with `outcome: unanswered`.
// It then exits 1 with a note whose way forward is `lym creel log --id <id>`.
// `post --interrupt` stops the receiver's running turn before posting; with `--reply` it is refused before any call.
// A receiver a pause covers is claimed into the pause and interrupted;
// an unreadable pause record and another sender's hold refuse it with nothing interrupted or posted.
// `post --expect-reply` and `--wait-reply` mark the post as expecting a reply; with `--reply` they are refused.
// A receiver of `post` may be a strand of another hub by its full name.
// `post --interrupt`, `inject`, `interrupt`, `hold` and `release` refuse such a name, naming `lym creel post`.
// `forward` hands a message from another hub only to a strand of this hub.
// `post --parent <text>` takes no receiver and posts to the caller's parent orch.
// The orch is resolved at post time from the caller's worktree;
// it is refused with a receiver argument or with `--reply`, and when the resolved orch records no strand.
// A post from a run goes to the autonomy module of the run's dobby while the module tends the run's posts.
// The orch is the post's fallback, and the answer's `receiver` names the module.
// Inside a tent `HubStrands` refuses, naming the host shell, since its listing reads reed's tmux server.
// Inside a tent `post --parent` reads no reed:
// it sends the post marked for the parent, and the daemon resolves the receiver from the sender it placed.
// The daemon's resolver, `daemonParentReceiver`, reads a strand sender's worktree from the hub's strand listing.
// It reads an EXTERNAL sender's from its claimed working directory, then applies the same rule as the client.
// The answer's `receiver` is the one the daemon resolved.
// `inbox` prints the caller's unread counts as `inbox.senders`, a list of `{from, unread}`, and no other key.
//
// `hook-read <engine>` is what a strand's tool-boundary and Stop hooks run.
// It claims the caller's mail through the daemon and prints it as the engine's hook output for the input's event.
// The mail goes to the model as additional context; it is acknowledged only once its output was written.
// A call from a subagent or fork claims and prints nothing, so the mail stays for the main thread's next boundary.
// Stdout stays empty on every refusal, because the provider parses the hook's stdout as its JSON.
// After a tool call it exits 0.
// On a Stop it exits 0 exactly when it wrote mail, and 1 otherwise, an echo alone included.
//
// `hook-wait <engine>` is the idle waiter a strand's hook holds open; the hook entry's timeout bounds it.
// It writes the claimed mail's lines to stderr as the engine's wake output and exits with the engine's wake code.
// It exits 0 when no lines were written, including a superseded wait, an unreachable daemon and any refusal.
// Any other end after the lines were written exits with the wake code, a refused or lost confirmation included.
// A write of the lines that fails leaves the mail unread and the ring unanswered.
//
// The daemon creates the creel root and its hub's socket directory, each 0700 and refused unless private to the user.
// It serves only deliver and confirm to a peer that areaengine's inside test puts inside another hub's area.
// It records its hub's shortname, socket path and repository name in the machine record, except inside an area.
// Inside an area every hub's shortname, socket path and repository name come from the host-written records alone.
// Those are an area hub's area-registry entry and any other hub's machine-record entry, the process's own hub included.
// Outside one an area hub's come from its area-registry entry, and no daemon starts an area hub's daemon.
// A client outside an area takes an area hub's shortname and socket path from that entry too.
// `hubs` and every client connect to a socket through creelengine.DialSocket, which follows no link there.
// The daemon spawn itself also refuses an area hub from a process outside its area, so no host process starts one.
// `daemon` refuses a hub path on or under an area hub from outside its area before it reads anything there.
//
// Inside an area the daemon asks the area's supervisor whether Slack is configured and whether the relay runs.
// The area withholds the records that say so.
//
// `hubs` prints `{"hubs":[{shortname, hub_path, repository, daemon_answers, trusted}]}`.
// The list comes from the machine record and the area registry in the hub directory under the per-user state directory.
// It starts no daemon and writes no record.
// A hub with no GitHub repository carries `no_repository` in its place and is never trusted.
// The `creel.trusted_hubs` list is read at each call, so a changed list applies with no daemon restart.
// A corrupt record, an invalid creel.yaml and an unreadable per-user state directory each refuse with a way forward.
//
// GoClient is the one Go-side caller of creel, so no other module builds a creel request by hand.
// NewProgramClient signs as `<shortname>:<PROGRAM>` and claims no strand.
// NewStrandClient claims a strand and no program; the daemon's identity rules still decide who the caller is.
// A strand claim from a process in no strand pane is refused with `creelengine.ErrStrandClaimOutsidePane`.
// WaitInject waits for the outcome of an inject the client queued, a command inject included.
// PendingCommand answers the command inject to a strand that has no outcome yet.
// HubPathOf answers the path of the hub on this machine that recorded a shortname.
// HubTrusts reports whether one hub's `creel.trusted_hubs` lists another's repository, on Linux.
// AwaitsReplyProbe asks whether a strand awaits the reply to a question it asked.
// It signs as the caller's own non-orch strand when run in that strand's pane, and as a program otherwise.
// Ask posts a question that expects a reply.
// Reply answers a message as its holder.
// SettleUnanswered settles unanswered an open question the calling program holds.
// MarkHeld marks posts the calling program holds as still tended, which postpones creel's fallback move of them.
// ReadWait acknowledges the mail only when the handler returns nil.
// A connection lost before or after the handler ran sends the read again,
// so the handler can run a second time for mail it already saw.
//
// The hub delivery implements the engine's delivery seam.
// NewHubDelivery builds it with the reed outside each worktree's reed reaches,
// so a test of another package runs creel's daemon over a hub's real strand listing and a recorded tmux.
// Shuttle's busy and not-confirmed answers map onto the engine's ErrBusy and ErrNotLanded.
// ErrBusy means nothing was typed, so a requeue types the line again.
// Bound: an inject left beside a draft is not retyped; a foreign-text or recordless one is lost rather than typed twice.
// The strand listing reads every strand's liveness from one listing of the hub's tmux server.
// It lists no server when no worktree persists a strand.
// The strand listing skips a worktree that no longer resolves, so its strands get no delivery until it does.
//
// The daemon is also wired with the engine's tenting seam, which reads the hub's shuttle.tenting switch at each call.
// It reads whether a strand's last launch ran inside tenter from its shuttle run record.
// For an orch it reads the run directory its orch state names.
// It places the hub's Slack budget file under the per-user state directory, outside every tent.
// It lists the live panes of the hub's reed server that a strand identity record binds by pane id and pid.
// The daemon places a tented sender by them,
// and a program or EXTERNAL sender it finds in no strand pane while the hub's switch is on or cannot be read.
//
// The daemon also mounts the strand broker, built over each worktree's reed and shuttle read per call.
// The broker places a caller by its kernel credentials and its pane's strand identity record, never by a name it sends.
// A task strand lists the strands of its own slug and starts strands only in its own worktree.
// It ends or relaunches only strands it started.
// An orchestrator lists, ends and relaunches the strands of its own worktree and of every worktree it parents.
// No caller starts a strand in the orchestrator role.
package creelcli
