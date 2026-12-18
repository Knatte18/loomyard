// Package strandbroker holds the rules by which a session confined to a tent asks the host to act on strands for it.
// Its rules, Decide and Place, decide from plain facts and do no I/O,
// so every rule is tested as a table row that builds its facts by hand.
// The Handler is the shell that does the I/O:
// it gathers the facts, hands them to Decide and carries out the Action it returns.
//
// # Requests
//
// The request set is closed:
//
//   - start runs one shuttle run, from a typed Spec or from a named GatedKind and its target;
//   - list answers the strands and brokered runs in the caller's scope;
//   - end removes one strand, or, for an orchestrator, every strand of a run it parents;
//   - relaunch starts one strand again, in one of the RelaunchKind values;
//   - git runs one typed stage, commit or reset in the caller's own worktree,
//     one records commit or records pull in the records worktree of the caller's own pair,
//     or one board commit or board pull in the hub's Bolt checkout;
//   - sandbox runs one typed row of the sandbox verb table on a hub of the machine the caller's hub owns as a sandbox.
//
// No request carries a command line, an argv, an environment or a key.
// The only caller text is what a kind states:
// fabric-merge's step, merge-stage's paths, the git request's commit message and pathspecs,
// and the sandbox request's slug, payload, flag values and records path.
// All are checked against facts read on the host.
// A fabric-merge start is admitted only from a merge task's writer,
// and a webster-reset start only from the worktree's Master strand, each by the name of the caller's identity record.
// A Spec holds the fields of a shuttle run a request may set, and also the fields it may not,
// so a request that sets one is seen and refused instead of dropped as an unknown key.
//
// # Placement
//
// The caller is the strand whose pane process tree holds the connecting process, placed by Place.
// Place keeps the identity records of the daemon's own server whose binding names that pane and that pane's live pid.
// A caller is never placed by a name, a worktree or an environment value the caller sends.
// A peer in no pane, a pane no record binds, a program sender and any platform but Linux are refused.
// Placer places a process the same way for a host service a tented session reaches outside the broker.
// It answers the root of the worktree the process's strand belongs to.
//
// # Scope
//
// A task strand lists the strands of its own slug.
// It starts strands only in its own pair's worktree.
// It ends or relaunches only strands whose record names it as starter.
// An orchestrator lists, ends and relaunches the strands of its own worktree and of every worktree it parents.
// It starts strands in its own worktree, and starts a loom driver in a worktree it parents.
// No caller starts a strand in the orchestrator or driver role through a typed spec.
// A request that names a strand, worktree or run outside the scope is refused with the rule it breaks.
//
// A git request acts in the caller's own worktree alone, and every one from the prime is refused.
// A commit moves the own branch forward, and a reset moves it back only to a commit of its own history.
// No reset goes below what origin holds of it or, with no tracking ref, its merge base with its parent branch.
// A records commit moves the own branch's records branch forward, in the records worktree of the caller's own pair.
// It takes the worktree content of its pathspecs alone.
// A records pull fast-forwards that records branch, its index and its worktree to the branch's upstream.
// A board commit and a board pull act in the hub's Bolt checkout, on the branch its HEAD names.
// Every caller placed outside the prime may ask for them.
// Each of these operations is refused while HEAD is off its branch or a git operation is unfinished there.
// A commit whose pathspecs reach a nested repository or gitlink is refused.
//
// A sandbox request is admitted only from a strand of a hub that lists the target.
// The strand is a task strand placed outside the prime, or an orchestrator, numbered or not and in the prime too.
// An orchestrator is admitted for a row the table marks as its own alone.
// internal/sandboxhub's judge decides that from creel.sandbox_hubs, on the placed name.
// An orchestrator on any other row is refused.
// So are every other strand of the prime and a target that is the caller's own hub.
// The judge's refusal of a row, flag, slug or payload becomes the broker's, with its way forward.
//
// # Handler
//
// Handler is the shell that serves creel's broker verbs.
// It gathers the facts from the hub's reed server, identity records, worktrees and run directories.
// It places the caller, polls that the peer still runs, and hands everything to Decide.
// It then carries out the Action.
// For a git request it first runs the caller and request checks, so a refusal there reads nothing of a worktree.
// It then opens the host git of the worktree the request acts in and reads the git facts Decide takes.
// That worktree is the caller's own, or its records worktree for a records commit or pull.
// A board commit or pull opens no host git: it reads its facts of the hub's Bolt checkout, and runs there in process.
// It runs an admitted operation itself and answers git's exit status, stdout and stderr.
// A records commit and a board commit also answer the commit they landed,
// and a board pull answers the skip that left the board where it was.
// It takes no records write lock for a records commit or pull, and no board write lock for a board commit:
// the tented verb that asks may hold that lock across its request.
// A board pull takes the board's push lock and write lock itself, as every Bolt pull does,
// and the tented verb asks for it holding neither.
// Every git request served, refused or run, leaves one Warn line in the daemon's log.
// A sandbox request reads the caller's sandbox list and the target hub's facts only once the caller check passed.
// It runs the admitted row through internal/sandboxhub's runner and waits on its child, which the daemon's stop ends.
// It too leaves one Warn line in the daemon's log.
// A list answers the strands in scope.
// An end stops and removes strands through reed and shuttle.
// A start or relaunch writes a run directory and spawns a detached host runner registered under its owner.
// A run-wide end also ends the run's registered processes and its tmux session.
// The runner's argv names its run directory alone; the caller's name reaches it as an environment value.
//
// # Run directory
//
// A start or relaunch runs in a detached runner the broker spawns.
// The runner reads and writes a run directory of its own.
// RunDir names it under the per-user state directory, where no confined session can write.
// The directory holds these files, of which this package is the sole parser:
//
//   - request.json, the RunRequest the broker writes and the runner reads;
//   - prompt.txt, the prompt text of an ungated start, passed as a file because argv cannot carry it;
//   - strand.json, the RunStrand the runner writes once an ungated run's strand started,
//     so a list carries the strand of each run and no caller matches strands to runs by guesswork;
//   - result.json, the RunResult the runner writes once the run ends, which a caller reads to learn the outcome.
//
// # Client
//
// Client implements shuttle's Broker over a creel client.
// It sends each call as a request of creel's broker verbs and maps the answer of a list onto shuttle's listing:
// a run whose runner is gone with no result reads as ended, and a recorded gate verdict reads as a gate outcome.
// It carries every field of a typed spec, the ones the broker refuses included, so the broker refuses them with its rule.
// Client.Git sends one git operation and answers what git answered.
// Client.Sandbox sends one sandbox row and answers its child's exit status and outputs.
package strandbroker
