# PATTERN-strand-broker

A tented process never reaches reed's tmux server or a sandbox hub, and never writes the code store's git itself.
It asks creel's daemon, which runs outside every tent, to start, list, end or relaunch strands, to run one git operation,
or to run one row of the sandbox verb table, for the caller its pane's identity record names.
No request carries a key, a command line, an argv or an environment,
or caller text bar what its kind states:
`fabric-merge`'s step and `merge-stage`'s paths, the git request's commit message and pathspecs,
and the sandbox request's typed fields, checked against facts read on the host.
None starts an orchestrator.

## The seam

Rule: A verb that reaches reed chooses its access once, by the tent mark, through `shuttleengines.Access`:
in-process reed outside a tent, and the strand broker's client inside one, which resolves no tmux socket.

- A caller hands the seam `creelcli.BrokerDial(location)`, which builds the client; the seam calls it only inside a tent.
- `shuttleengines` imports neither creel nor the broker, and the broker's client satisfies shuttle's own `Broker` interface.

Held by `TestAccess` in `internal/shuttleengines/access_test.go`.

## The closed request set and its placement

Rule: The broker answers six requests, `start`, `list`, `end`, `relaunch`, `git` and `sandbox`,
for a caller placed by its kernel credentials and its pane's identity record, never by a name it sends.

- A task strand lists the strands of its own slug and starts strands only in its own worktree; it ends or relaunches only strands it started.
- An orchestrator lists, ends and relaunches the strands of its own worktree and of every worktree it parents.
- A `git` request acts only in the caller's own worktree, for a records commit or pull in its own pair's records worktree,
  or for a board commit or pull in the hub's Bolt checkout, and every one from the prime is refused.
- A `sandbox` request is admitted only from a task strand placed outside the prime,
  or from an orchestrator for a row the table marks as one it sends, as its own section states.
- No request carries a key, a command line, an argv or an environment,
  or caller text bar what its kind states:
  `fabric-merge`'s step and `merge-stage`'s paths, the git request's commit message and pathspecs,
  and the sandbox request's typed fields, checked against facts read on the host.
- None starts a strand in the orchestrator role.
- The identity record's `Name` admits a `fabric-merge` only from a merge task's writer,
  and a `webster-reset` only from the worktree's Master strand.
- An `end` acts on the pane its target's identity record binds, and a relaunch replaces the pane that record binds, never one `reed.json` names.

Held by `TestDecide` in `internal/strandbroker/decide_test.go`.

## The git request

Rule: A `git` request carries one typed operation of a closed set;
the daemon runs it on the host and answers with git's exit status, standard output and standard error.
A records commit and a board commit also answer the commit they landed, and a board pull the skip that left the board where it was.

- The operations are a stage, with pathspecs relative to the worktree root and all or update mode;
  a commit, with the message text and the allow-empty switch;
  a reset, with the mode and the target commit id the shim resolved;
  a records commit, with pathspecs relative to the records worktree's root, the message and the allow-empty switch;
  a board commit, with pathspecs relative to the Bolt checkout's root and the message;
  and a records pull and a board pull, with no field.
- The request carries no argv, environment, config, directory or file name.
- Its caller text is the commit message and the pathspecs.
  lym writes the message into a commit object, and hands the pathspecs to `git add` after `--`, run from the worktree root;
  neither reaches a pane, a shell or a config key.
- The gated `fabric-merge` kind carries the step and, for `merge-stage`, the paths, which the host stages as a git request's stage;
  `merge-in` takes no branch from the caller.
- An exchange that passes the keep-warm cap after the daemon accepted it fails naming `git log` and `git status`
  to check whether the operation landed before a retry.
  The shim never falls back to the real git for an operation it forwards.
- The rules the host applies to an operation, and how it runs it, are `PATTERN-tent-git-writes`'s.

Held by `TestDecide` in `internal/strandbroker/decide_test.go` and `TestClient_SpeaksTheBrokerVerbs` in `internal/strandbroker/client_test.go`.

## The sandbox request

Rule: A `sandbox` request carries one row of `internal/sandboxhub`'s closed verb table,
for a hub of the machine that the caller's hub owns as a sandbox.
The daemon judges it on the placed caller's name and runs the row on the host;
it answers the child's exit status, standard output and standard error,
or an error when the daemon stops before the child's end.

- `lym sandbox` sends it from inside a tent to the daemon of the session's own hub.
- Its caller text is the target's shortname, the row's verb path, the slug, the payload, the declared flags' values
  and, for the records row, a path relative to its root.
  It carries no argv, environment, directory or key.
- It is admitted only for a strand of a hub that lists the target in `creel.sandbox_hubs`, judged by
  `internal/sandboxhub`'s judge on the placed name:
  a task strand placed outside the prime, or, for `drift defer`, the one row the table marks as an orchestrator's,
  an orchestrator, numbered or not and in the prime too.
  An orchestrator on any other row, every other strand of the prime, a program sender, a peer in no pane
  and the caller's own hub are refused.
  A request sent to another hub's daemon is refused there by placement, since that daemon's reed holds no pane of the caller.
- The host builds the child's argv as the row's verb path and declared flags, then `--`, then the positionals the row's verb takes.
  No caller text reaches a shell, a pane or a config key.
- The daemon waits on each sandbox child, and a stopping daemon ends its live children and waits on them.
- An exchange that passes the keep-warm cap after the daemon accepted it fails naming the row's read,
  such as `board get` or `tender status`, to check whether the write landed before a retry.
  The child runs on to its end.

Held by `TestDecide` in `internal/strandbroker/decide_test.go`, `TestClient_SpeaksTheBrokerVerbs` in `internal/strandbroker/client_test.go`
and the end-to-end test below.

## The join

Rule: A started or relaunched run is held by a detached host runner, and a tented caller joins it and takes it as finished only on the result the runner records.

- A start or attach joins only a running run with the same output files; a finished run is reached by `lym shuttle join <id>`, which joins by id.
- A join past its keep-warm cap exits naming the run id, which a later call joins.
- A run whose runner is gone with no result recorded is ended; its join fails naming the run and the way forward of starting it again.
- A gated start refuses inside a tent unless its verb owns the whole kind, and then it goes through the broker's gated kind.

Held by `TestRunner_Brokered` in `internal/shuttleengine/brokered_test.go`.

## Creel's client retry

Rule: A tented verb that finds no daemon answering, or one that answers a broker verb as unknown, retries under its keep-warm cap and then fails naming the dobby and the host shell's creel start.

- The cap bounds the retries, and separately each exchange with a daemon that accepted.
- Neither a tent nor the git shim starts a daemon;
  the dobby starts it while `shuttle.tenting` is on or shim, on a kernel that enforces tenter.

Held by `TestDaemon_Lifecycle` in `internal/creelengine/server_test.go`.

## Verbs with no request

Rule: A verb whose reed work no broker request covers refuses inside a tent and names the host shell as the way forward:
reed's `attach`, `window`, `follow` and server verbs, orch's `watch`, `move-account` and `rc-on`, a standalone burler or webster run, and a gated start of a kind no verb owns.

- `lym reed list`, `status` and `remove` and `lym orch status` and `stop` do not refuse: they take the seam.
- A caller whose reed work no broker request covers, and that does not check the tent mark itself,
  builds the in-process reed engine through `shuttleengines.InProcessReed`, which refuses inside a tent, naming the host shell.
  A caller that reaches reed's server by another path,
  or that builds the engine and switches on the tent mark before it uses it, checks the tent mark itself and refuses the same way.

Held by the tmux-tier test below, which drives `lym reed attach` from a tented pane.
`TestInProcessReed` in `internal/shuttleengines/access_test.go` holds the builder's refusal and its message.

## The tent check

Rule: A tent that can reach a tmux socket, reed's socket, or write the broker's guard directories is refused at each launch, revival and code-run confinement.

- The guard directories are creel's hub socket directory, reed's strand identity records and the broker's run directories.
- The same check refuses a tent that can write the code store, as `PATTERN-tent-git-writes`'s start check states.
- A tented process that clears the tent mark reaches for a socket directly and fails on the grant the check refuses.

Held by `TestTentReach` in `internal/shuttleengine/tenterreach_test.go` and `TestConfinement_CheckSockets` in `internal/tenting/sockets_test.go`.

## End to end

The tmux-tier `TestSmokeTentedCallerReachesTheHostOnlyThroughTheBroker` in `internal/creelcli/smoke_broker_test.go` holds the whole split on a real reed server:
a tented caller's start, join, list, end and relaunch go through the broker, another strand's pane and records stay out of its reach, and a tented `post --parent` reads no reed.
A second hub is one the first lists in `creel.sandbox_hubs`.
A tented `lym sandbox` reads and writes its board, defers a run's drift baseline there and reads a task's records.
Those records reads stay inside their roots, and a direct read of that hub from the tent fails.
