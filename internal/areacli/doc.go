// doc.go documents the areacli package.

// Package areacli is the `lym area` command tree: the verbs that set up, show, start and stop a hub's closed area,
// and the hidden verbs the area's own processes run.
//
// Every verb but init takes its hub from the nearest ancestor of the working directory that is an area hub.
// It reads nothing under it.
// init also resolves a hub with no area yet from the working directory.
// init, show, start and stop run from a shell outside every area, and refuse inside one.
// An area reaches neither the supervisor's state nor the user bus.
//
// init writes a hub's area file once, and nothing else.
// It refuses an area hub, and a hub that holds a local plugin marketplace.
//
// show prints the kernel's Landlock ABI, every rule of the hub's ruleset with its rights and source,
// and each recorded hub whose creel socket lies outside the granted creel root.
// It starts nothing.
//
// start checks the area file and the kernel, and asks a live supervisor to boot.
// With none, it refuses while a scope of the area holds a process or the hub has a process outside the area.
// Else it spawns the supervisor in a scope of its own.
// It writes only the creel directories and the area's token, Slack and cache directories.
// Besides those it writes only the lock files of the hub records and the area root.
// It also writes only the area registry entry and the area state directory.
//
// stop ends the processes the hub's run records name inside the area, then stops every scope of the area.
// It then ends the hub's lym processes, its creel daemon and its tmux server outside the area.
// It reads the records without following a link, sends the supervisor no verb and leaves the area file.
//
// supervise and exec are the supervisor and its launcher.
// Each acts only with the pipe or socket pair its starter hands it.
// boot-session brings up one worktree's session and the hub's watchdog, only inside an area.
// It does nothing a pane could not do.
//
// supervise hands the supervisor the command and functions of the hub's Slack relay, which runs outside the area.
// SupervisedRelay tells that relay from any other process that claims to be it.
//
// git-credential is the git credential helper of an area, and runs only inside one.
// It answers git's get for GitHub over HTTPS with the token in the area's token file, and answers nothing else.
//
// While a hub is an area hub, lym refuses over it from outside its area.
// RootCheck is the check of the working directory ahead of every other step of an invocation.
// GuardPath is the check of a hub derived from a path.
// The area group, the reed attach and help are exempt from the hub refusal.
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
