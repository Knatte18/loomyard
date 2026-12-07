// doc.go documents the areacli package.

// Package areacli is the `lym area` command tree: the verbs that set up, show, start and stop a hub's closed area,
// and the hidden verbs the area's own processes run.
//
// A hub is an area hub while its area file exists and its area.enabled is on, or a scope of its area holds a process.
// Every verb but init takes its hub from the nearest ancestor of the working directory that is an area hub.
// It reads nothing under it but that switch, opened with no symbolic link followed.
// A switch it cannot read counts as on.
// init also resolves a hub with no area yet from the working directory.
// init, show, start, stop and deploy run from a shell outside every area, and refuse inside one.
// An area reaches neither the supervisor's state nor the user bus.
//
// init writes a hub's area file once, and nothing else; it leaves the switch to `lym config`.
// It refuses an area hub, a hub that already has an area file, and a hub that holds a local plugin marketplace.
//
// show prints the kernel's Landlock ABI, every rule of the hub's ruleset with its rights and source,
// and each recorded hub whose creel socket lies outside the granted creel root.
// It also prints the ruleset's contract, once for the hub's domain and once for a task worktree's narrowed session.
// The session's contract comes from the session ruleset over paths built from the hub's layout.
// show reads nothing in the hub for it.
// Only such a read would tell the session's git directories and the area's run directory.
// show names those two in angle brackets.
// It starts nothing.
//
// start checks the area file and the kernel, and asks a live supervisor to boot.
// It reads the hub's area config, whose grant list it resolves on the machine, with no symbolic link followed.
// With a machine id grant it first writes this machine's id into the machine record on the host.
// lym inside the area then only reads the record.
// With none, it refuses while a scope of the area holds a process or the hub has a process outside the area.
// Else it spawns the supervisor in a scope of its own.
// It writes only the creel directories and the area's token, Slack and cache directories.
// With a shell rc grant it writes the area shell's rc file under the hub's area directory, following no link.
// It also creates lym's machine-wide Claude account directory when absent.
// Besides those it writes only the lock files of the hub records and the area root.
// It also writes only the area registry entry and the area state directory.
//
// stop ends the processes the hub's run records name inside the area, then stops every scope of the area.
// It then ends the hub's lym processes, its creel daemon and its tmux server outside the area.
// It reads the records without following a link, sends the supervisor no verb and leaves the area file.
//
// deploy runs from a host shell, and refuses inside an area.
// It clones `https://github.com/<repository>.git`, the area file's repository.
// The clone is its own, in the area state directory, and it fetches the area file's deploy_branch.
// It takes neither the URL nor the branch from the hub's git config, config or records.
// It refuses a pending commit that is not on the fetched branch.
// It refuses a first deploy until `--since <commit>` names the commit last deployed.
// From the clone it shows the commits and the diff stat from the last deployed commit to the pending one.
// It then asks for confirmation on stdin.
// Only then does it run the area file's deploy command in the clone and record the commit as deployed.
// The command runs with the host's environment, read as path lists, but for every path under the hub root.
// A variable left with no path is dropped.
// `--drop` clears the pending deploy.
// It refuses when the area file lacks repository, deploy or deploy_branch.
//
// supervise and exec are the supervisor and its launcher.
// Each acts only with the pipe or socket pair its starter hands it.
// boot-session brings up one worktree's session and the hub's watchdog, only inside an area.
// It does nothing a pane could not do.
//
// supervise hands the supervisor the command and functions of the hub's Slack relay, which runs outside the area.
// SupervisedRelay tells that relay from any other process that claims to be it.
//
// supervise also hands the supervisor the functions behind its window and hibernate verbs, which run on the host.
// The window function starts Konsole in a process of its own, with `--separate`.
// Konsole runs the host's `lym reed attach` for the worktree directly, with no shell after it.
// The function then starts the hidden place-window child, handing it the area file's window placement mode.
// That mode is read when the supervisor starts, and is same when the area file names none.
// place-window takes its state directory from its working directory and reads nothing under the hub root.
// It places with that mode and registers its run-process record in the area state directory.
// No hub config key applies to it, the window command included.
// The hibernate function runs `systemctl hibernate` and nothing else.
//
// session runs the provider line a pane starts a session with, as its child, and answers its exit code.
// Inside an area, a session the strand name the pane exports marks as a task worktree's narrows first.
// A session whose role keeps the area's domain, such as the orch's or a role that starts strands, does not.
// It gathers the pair, the Bolt checkout, their git directories and the area's temp directory.
// Every session of the area shares that temp directory.
// It asks the supervisor for the area's ruleset.
// The session's processes carry a variable that makes a hub-wide daemon refuse to start from them.
// It then nests the session's domain below the area's before the line runs.
// A step that fails runs no line, so no session starts wider than its role allows.
// Outside an area the line runs as it is, so a session recorded inside an area resumes after the area is turned off.
// A strand launched before its hub's area was on, or by a binary without the verb, is stored without the wrap.
// It resumes with the area's whole domain until it is launched afresh.
//
// git-credential is the git credential helper of an area, and runs only inside one.
// It answers git's get for GitHub over HTTPS with the token in the area's token file, and answers nothing else.
//
// While a hub is an area hub, lym refuses over it from outside its area.
// RootCheck is the check of the working directory ahead of every other step of an invocation.
// GuardPath is the check of a hub derived from a path.
// The area group, the reed attach, help, `lym config area` and `lym beam start` are exempt from the hub refusal.
// A shortcut is exempt when one of its argvs is, and then runs only those argvs.
// The refusal's way forward names the verbs a host shell runs over the hub.
// `lym config area` lets the operator turn the area on or off while the hub is stopped.
// ConfigAreaFromHost is that verb from a host shell over an area hub.
// It rewrites the switch file with no symbolic link followed and runs no git, since agents write the Bolt checkout.
// It writes only the switch beside what the file holds, so the template's later grants still reach the hub.
// It takes a single `--set enabled=true` or `--set enabled=false` and refuses every other form.
//
// BeamStartFromHost is `lym beam start` from a host shell over a hub whose area is on.
// It starts the area as start does, reading nothing under the hub but the area switch.
// It then has the supervisor start the beam start inside the area, in the worktree of the working directory.
// It waits for that process to end, looking at most once a second.
// It then relays the envelope the start left in its output file under the hub, and exits with its result.
// It refuses from inside another area, and over a hub whose area is not on.
// No command is exempt from the refusal of a working directory under an area root.
// The refusals cover lym alone: another host program that runs git over an area hub is not stopped.
// An exempt verb run over an area hub from outside writes its log files in the area state directory.
//
// Attach attaches the operator's terminal to a session of an area hub, reading no hub config or state.
// It refuses a directory in no worktree of the hub, a hub whose area file is gone,
// and a kernel that lets a process type into its terminal.
// It has the supervisor boot the session, then runs the hidden attach-client as its child and waits.
// attach-client enters an attach scope and restricts itself to the area.
// Only then does it become the tmux client, with an environment built from an allow list.
// Attach returns only once that scope holds no process, and ends the scope itself when the supervisor is gone.
//
// RestrictionToMeasure gathers the ruleset of the area of the working directory's hub, for a process measuring its cost.
// A hub with no area file gets the ruleset of the file init would write, and that file is not written.
// It writes only the area root and the lym temp root, and does not restrict the caller.
package areacli
