// Package machinecli builds the `lym machine` group with its verbs:
// `lym machine name`, `start`, `setup` and `release`.
// With no argument `name` shows this machine's name, where it comes from and the former names the machine file records.
// The machine file's names and its id have separate writers, and each keeps the other's keys;
// this package writes the names.
//
// The module is not standalone-capable.
// It resolves no `--target-dir`, repository root or mode-derived state.
// Every verb carries the operator audience.
// The envelope carries the result of `name` under `machine`.
// That of `start` goes under `start`, that of `setup` under `setup`, and those of the release verbs under `release`.
//
// # Seams
//
// Every outside effect goes through a deps value that the command closes over, never a package-level variable.
// Tests build a deps by hand, so none reads or writes the developer's machine file, hubs or desktop.
//
// # Start
//
// `lym machine start [<shortname>]` brings back what this machine owns, from any directory.
// It reaches every hub the records of hubs list as live, or the one hub they resolve for shortname.
// A dev build refuses before it touches the first hub when one of them is not its sandbox.
// It pulls each hub's board.
// A prime or beam another machine owns is skipped, naming that machine and `lym adopt`.
// One with no recorded owner is skipped too, since starting a prime with none would claim it.
// The hub's owned beams still start.
// The rest start through `lym beam start` in the hub's prime.
// The prime starts with `--all` when this machine owns it, which brings up every owned beam with it.
// Otherwise each owned beam starts by its slug, with the hidden `--no-prime-claim` flag,
// so no child claims a prime that has no recorded owner.
// A worktree whose dobby `lym beam start` reports refused or failed counts as failed.
// The verb never runs `lym s` or `lym adopt`, whose takeover would claim a hub another machine owns.
// It resumes no run.
// In a hub where a worktree came up it opens the hub's workspace file.
// It also opens one terminal window per started worktree running `lym reed attach`.
// A started worktree whose window does not open carries its attach command in the result.
// So does every started worktree when no launcher resolves.
// Under window placement each window it opens is handed to the placement child,
// and `desktop.window_command` runs for a handed-off window that is not moved.
// A failed hand-off is a warning, and the worktree stays started.
// A window that is not to be placed, or is not handed off, runs no window command.
// The windows open after every beam start of the hub has returned,
// so a run's window may open before its orch's, which placement allows for.
// A standing Bolt hold is printed with its machine and subjects.
// For this machine's own hold it also prints the `lym adopt <subjects>` re-run.
// It keeps the desktop launchers.
// A hub's launcher is added while this machine owns anything in the hub.
// It is removed once this machine owns nothing there.
// It shows the hub's repository name without the owner, or its directory name without the hub suffix when it has none.
// The shortname follows the name when another live hub has the same one.
// The launcher of a hub the records of hubs no longer list is removed.
// The all-hubs launcher goes with the last hub's.
// The removal of gone hubs' launchers matches only hub launchers.
// It keeps one `lym-account-<n>` launcher per Claude account the machine-wide registry holds.
// A missing launcher is added, and one whose number the registry lacks is removed.
// The account launchers never depend on which hubs the machine owns.
// A dev build adds, rewrites and removes no launcher, and a warning in the result says so.
// A pull that fails, a window, a workspace or a launcher that does not open or write is a warning.
// A hub that does not read and a worktree that does not start make the verb exit non-zero, and the other hubs go on.
// The verb writes no tracked record.
// Last it starts the peer service, when the peer record says the machine has joined.
// It also starts the farm server in own-user mode, when the peer record has that mode and a farm role.
// A machine that only uses another machine's farm so starts no farm server and runs none of its probes.
// The peer service is `lym farm peer-service` and the server `lym farm serve -own-user`.
// Each starts through its systemd user unit once the unit is loaded, and as a detached process otherwise.
// One that serves already is left alone.
// One that runs outside its unit is reported running.
// Its unit takes over at the next boot, and the farm server's as soon as that process ended.
// A process that does not start is only reported, with its refusal, since the hubs do not need it.
//
// # Setup
//
// `lym machine setup [--language <row>]...` reports what this machine lacks for lym and its live hubs.
// It installs what has a route.
// It runs from any directory.
// A `<row>` is a row of the shipped language table.
// The install runs only while stdin and stdout are a terminal and the operator answers yes to the commands shown.
// No flag skips the question, so a call without a terminal lists the commands and installs nothing.
// The hubs are those the records of hubs list as live.
// Each hub's needs come from the gate config of its prime, loaded from the prime's own config dirs.
// The token check may run `gh auth token` and write the GitHub token cache.
// The first read of the accounts seeds the machine-wide account registry on a machine that has none.
// The token cache, that seed and the installs are the verb's only writes.
// The verb exits non-zero while an item is missing, below its floor or refused, or a live hub's config does not load.
// After an install those states are read from the check that follows it.
//
// # Release
//
// `lym machine release key` creates this machine's release key when it has none and prints its public key.
// `lym machine release trust <machine> <public-key>` pins that key, replacing an earlier pin,
// and `trust --clear` removes the pin; both forget the refused release.
//
// # Show
//
// The show reads the machine file through machinename.ReadFile and never through machinename.Name,
// so a file that does not decode or holds an invalid name is shown with its error and path, not hidden behind a fallback.
// It writes nothing and opens no hub.
//
// # Set
//
// `lym machine name <name>` checks the name and reads every hub's board before it writes anything.
// The hubs are the live hubs of the machine record and the hub of the working directory, each once.
// A name this machine already holds, as its current name, a former name or its hostname rule's name,
// passes the check against the owners the boards record.
// The set builds on the machine file as it stands at its write, so what another writer added after the read is kept.
// The machine file is rewritten only when it differs from what the verb would write.
// The file keeps its machine id and its forgotten names.
// It also keeps the former names, the old name and the hostname rule's name, and drops empty entries.
// The new name comes last.
// A file with no id gets a fresh one, unless another writer adds one before the verb writes: that id stands.
// A file whose id a hub's registry holds under a name that is not one of the file's names is a copy.
// A name counts as the file's when it is the current name, one of its names or one of its forgotten names.
// A copy of another machine's file gets a fresh id.
// A current name or hostname rule's name that a hub's registry reads as another machine's is not this machine's:
// it is kept out of the written names, and a forgotten name is never added back.
// A file that did not decode loses its names, and the result says so.
// Each hub then registers the new identity, with the old name among the machine's former names in the registry.
// The prime and every open beam project recorded under a former name are then taken over under the current name.
// A hub whose registration or write fails or keeps an owner is reported, and the other hubs go on.
// The verb then exits non-zero.
// A hub whose registration fails is not swept.
// The re-run with the same name finishes the registration and the sweep and leaves the machine file as it is.
//
// # Forget
//
// `lym machine name --forget-former <name>` is exclusive with a positional name.
// It drops a name the machine file holds as a former name.
// The name leaves the file's names and joins its forgotten names.
// The forget builds on the machine file as it stands at its write.
// A name set, another name forgotten or an id added after the read is so kept.
// A name that is the machine's current name by then is refused, and nothing is written or registered.
// A file with no id gets one.
// A name the file already forgot passes, so the re-run of a registration that failed finishes it.
// The name then leaves this machine's registry entry on each swept hub.
// In the same write, an adopt hold of this machine under the dropped name takes the present name.
// A hub whose registration fails is reported with the re-run, the other hubs go on, and the verb exits non-zero.
// Before it returns, the verb lists every record it can see that still names the dropped name.
// They are the owners on each hub's local board, the prime as `root` and a beam by slug,
// and each takeover entry and unfinished cancel intent in the batten record of a run whose pair stands on this machine.
// Each carries the `lym adopt` subject that takes it back once the registration has landed.
//
// # Bounds
//
// The forget changes only this machine's file, its own registry entry and its own adopt hold.
// Any other record under the dropped name reads as the other machine's once that machine has registered.
// The listed references are the operator's to take back.
//
// The verb writes the machine file and, on each swept hub, owners recorded under this machine's former names.
// It never takes an owner recorded under any other name.
// An owner another machine pushes after the verb's pull stays for the re-run.
// A hub that is neither in the machine record nor the hub of the working directory is not swept;
// run the verb from that hub's container directory or one of its worktrees.
package machinecli
