// doc.go documents the areaengine package.

// Package areaengine names a hub's closed area and tells whether a process is inside one.
//
// A hub's area is keyed by its hub key, the tmux server name reed derives from the hub's canonical path.
// The hub's area file is `area-<hub key>.yaml` in the user's lym config directory.
// The area is on while that file exists and the hub's switch area.enabled is on.
// The switch is a key of the hub-wide area config module, off in its template.
// The module's other key, area.grants, is the list of what the area reaches outside the hub.
// Its reader from a path, HubConfig, opens the hub's board config with no symbolic link followed,
// so a process outside the area reads nothing else under the hub to tell whether its area is on.
// Every scope of an area is named with the hub key.
// The supervisor's is `lym-area-<hub key>.scope`.
// Each scope made for the area is `lym-area-<hub key>-<kind>-<pid>.scope`, `<kind>` being `pane`, `run` or `attach`.
// A scope belongs to a hub's area only when its whole name has one of those forms,
// so a hub never counts another hub's scope whose key its own key extends.
//
// The inside test reads two files of `/proc` and no supervisor record:
// a process is inside a hub's area when both of these hold:
// its `Seccomp_filters` count is one or more;
// its cgroup is a scope of that hub's area, read with a trailing ` (deleted)` removed.
// lym applies the test to its own pid to learn whether it runs inside an area, and the area's hub key;
// creel applies it to a peer that connects to a hub's daemon.
//
// The package owns the area file's one reader, LoadFile, and its one writer, WriteFile.
// The area file's window_placement sets how the windows of the area's supervisor are placed, same when it is empty.
// It names the area's directories:
// the state directory, the supervisor's socket, the token file and the hub's area directory.
// A hub is an area hub while its area is on or a scope of its area holds a process,
// so a switch turned off, or a file removed, ends an area that runs only once it stops.
// Telling that a hub with no area on is no area hub reads the cgroup file of every process on the machine;
// an AreaJudge makes that reading once for every hub a caller judges in one pass.
//
// The ruleset is a pure function of the hub's geometry and its area file, which the caller gathers.
// The geometry carries the path grants of the grant list, resolved to the paths that exist on the machine.
// Outside the hub it derives write on lym's machine-wide Claude account directory, where a session reserves its account.
// It derives connect on the ssh agent's socket, so git reaches an ssh origin through the agent.
//
// The grant list is a per-name map: lym's template holds the defaults, and a hub's own file adds a grant by name.
// A path grant gives its access on a path that is absolute or opens with `~` or a placeholder.
// The defaults grant read on the user's git configuration, ssh config, known hosts and public keys.
// They also grant read on the machine record and connect on every hub's creel socket.
// On the caller's terminal `/dev/tty` they grant read, write and ioctl.
// They grant write on Claude Code's state home in the hub's area directory, `claude-state`.
// AreaWriteDirs names each write grant's directory in the hub's area directory, which the start creates.
// The other kinds are no path rule.
// A shell rc grant starts an area shell from an rc file of the area's own, ShellRC's content at ShellRCFile.
// A machine id grant has the start write the machine id on the host, so lym inside only reads the record.
// A path_from_exec grant builds the area's PATH with AreaPath, and an env_keep grant keeps LYM_ variables by name.
// LoadConfig refuses a grant the check refuses, naming it.
// The checks that refuse a start, over write grants and over marketplace directories, are pure too.
// ContractOf states a ruleset as a plain contract, pure as well.
// Inside, it lists the paths a process may read, execute and write.
// Outside, it lists the host exits, the sockets the process may connect to, its open network and its scoped signals.
//
// The kernel check judges the kernel's Landlock ABI answer, and refuses a kernel below ABI 9.
// Restrict is the one restriction sequence of the launcher and the attach client, in a fixed order:
// no_new_privs, then the Landlock ruleset, then the static seccomp filter, each over every thread.
// Ahead of all three it closes every descriptor the process inherited above standard error.
// An open descriptor keeps the rights it was opened with after the restriction.
// So nothing opened outside the area crosses into it but standard input, output and error,
// and the launcher's socket to its supervisor.
// The launcher's standard streams are `/dev/null`, and the attach client's are the operator's terminal.
// The filter refuses a foreign ABI and clone3 with ENOSYS, and adds no connect rule.
//
// A session inside an area may narrow below the hub's domain to the folders its role needs.
// NarrowsToPair tells from the session's strand name whether it does.
// A session of a task worktree narrows to its pair.
// A session of the prime keeps the hub's domain.
// Its verbs create, start, land and remove the hub's task worktrees and act across them, so they need it.
// So does a session of a role the caller names hub-wide:
// the orchestrator, the roles that drive a run or repair its drive, and the roles that start a fixer strand.
// SessionRuleset is the pure ruleset of a narrowed session.
// It keeps the area's rules but the hub-wide grant on the hub root and the grant on the area root.
// It grants the pair's worktrees, the Bolt checkout and their repositories' git directories.
// It also grants the area's temp directory, which every session of the area shares, connecting in the farm directory,
// and the lym binary's directory when it lies in the hub.
// The Bolt checkout is granted whole.
// So a narrowed session can rewrite the config, specs, stencils and board that hub-wide sessions read.
// It grants nothing on the hub's tmux socket, which would start a command outside the session's domain.
// A process of a narrowed session carries SessionNarrowedEnv, so a hub-wide service refuses to start from it.
// Narrow nests that ruleset below the area's domain, after it closes the inherited descriptors as Restrict does.
// SessionLaunchLine is the pane line that runs a provider line through the area's session verb, which narrows first.
// HubRulesFromInside asks the supervisor's rules verb for the area's ruleset.
//
// A process outside the area touches a path under three roots only through four functions.
// They are OpenBeneath, OpenRegularBeneath, DialBeneath and ChdirBeneath.
// The roots are the hub root, the area root and an area hub's creel socket directory.
// Each resolves the path from a descriptor on the root with no symbolic link allowed and no escape from the root.
//
// The area's processes and the attach client get environments built from allow lists.
// Neither is built from the host shell's environment.
// The area's keeps only the LYM_ variables the grant list names.
// It may take a PATH built from its execute grants, and it names the area shell's rc file for reed.
// The area's carries SSH_AUTH_SOCK only as the agent socket its ruleset grants.
// It sets LYM_STATE_HOME to the host's lym state base, which lym reads ahead of XDG_STATE_HOME.
// So lym inside finds the host's per-user state whatever state home a provider's launch sets.
// The inside test alone decides whether a process is inside;
// the area directory variable only places the engines' config directories within the area's own grants.
//
// The supervisor's protocol is one JSON object per line over its unix socket: a Request, answered by one Answer.
// Serve answers it and refuses a verb it does not name; what each verb does is the caller's handler.
// A process outside the area reaches the supervisor with Dial.
// Dial sends nothing unless the process listening on the socket is the one the supervisor record names.
// A process inside reaches it with DialInside.
// The supervisor record has one reader, ReadRecord, and one writer, WriteRecord.
// The supervisor and the launcher speak StartRequest and StartAnswer over their socket pair.
//
// A hub's processes outside its area's scopes are found from facts the kernel reports, which no record can forge.
// HostProcesses finds the lym processes working under the hub root.
// LockHolder finds the holder of a file lock.
// HostTmuxServer finds the server listening on a tmux socket.
//
// Supervise runs a hub's supervisor, and ServeLauncher is the body of the one launcher it starts.
// The supervisor is the child subreaper, so it adopts and reaps every orphan of its tree.
// It runs while any process of the tree lives.
// It starts the launcher over a socket pair with the area's environment and sends it the ruleset.
// The launcher restricts itself with Restrict, and then starts every process of the area as its own child,
// so each of them descends from the one restriction.
// The supervisor handles the boot verb: it has the launcher start the tmux server when none answers,
// and a worktree's session when the worktree's canonical parent is the hub root.
// Once a day it refreshes the times of the creel root and the hub's creel directory,
// so a temp cleanup by age never removes them.
//
// A process inside has no user bus, so the supervisor caps memory for it.
// The cap-memory verb moves a process into a new pane or run scope, and only a process CapAdmission admits:
// one that carries a seccomp filter and descends from the supervisor.
// It must also sit in a pane or run scope or, bar the launcher and the tmux server, in the supervisor's scope.
// The kill-scope verb kills only a pane or run scope the supervisor record lists.
// InsideCapper is the client of both verbs, and satisfies proc.AreaCapper.
//
// The operator's attach client runs under the area too, and the attach-scope verb serves it.
// With the action AttachEnter it moves only its caller into an attach scope, and refuses a caller with a seccomp filter.
// It answers the ruleset the client restricts itself with, and the directory of the tmux socket.
// With the action AttachWait the client's parent waits until the client has exited and its scope is ended.
// The supervisor watches each client it moved, so a client's scope ends with it whether or not its parent waits.
// CheckLegacyTIOCSTI judges the kernel setting that keeps a client from typing into the terminal it shares.
//
// The slack-relay verb runs the hub's Slack relay outside the area, as the supervisor's own child.
// A process inside cannot signal it, so it ends only through the verb or with the supervisor's scope.
// The verb also sets the machine's presence and answers the relay's status.
// Every read and write of Slack's records is a function the caller hands Supervise.
//
// The host exits are verbs that take no command line from the area, and any process inside may ask them.
// The window verb takes only the name of a worktree directly under the hub root.
// It opens that worktree from a descriptor on the hub root with no symbolic link followed.
// It builds the window's title from the name, keeping ASCII letters, digits, dot, underscore and hyphen.
// It hands name and title to the window function the caller gives Supervise.
// The hibernate verb calls the hibernate function the caller gives Supervise, and nothing else.
// The deploy verb records a full commit id as the pending deploy in the deploy record of the area state directory.
// Only the operator's deploy from a host shell runs it.
// OpenWindowFromInside, HibernateFromInside and RecordDeployFromInside are the clients inside the area.
// The rules verb answers the area's ruleset to any process inside, and does nothing else.
// The beam-start verb has the launcher start `lym beam start` in a worktree directly under the hub root.
// The start names a slug, every owned beam or neither, and the verb answers its pid at once.
// Its standard output goes to a file BeamStartOutput names, one per start, whose path the answer carries.
// The caller reads that file once the pid has ended.
// It runs only what a pane of the area could run.
// OpenWorktree and ChdirWorktree open such a worktree outside the area the way the window verb does.
//
// Bound: the package starts an area only through Supervise.
// It reads and writes the area file, the supervisor record and the deploy record.
// It also reads `/proc` and the hub's area config.
package areaengine
