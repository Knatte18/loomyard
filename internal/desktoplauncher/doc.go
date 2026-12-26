// Package desktoplauncher writes the desktop launchers that run `lym machine start`:
// one per hub, which starts that hub, and one for every hub, which starts every live hub of this machine.
// It also writes one launcher per registered Claude account, which runs `lym claude login <n>`.
// It alone names where the launchers live and what they hold;
// they sit on the machine's desktop, outside every hub, and no tracked record names them.
//
// Locate finds this machine's desktop directory and the form its launchers take:
//
//   - On Linux, a freedesktop `.desktop` file in the desktop directory `user-dirs.dirs` names, else `$HOME/Desktop`.
//   - Under WSL, a `.cmd` file on the Windows desktop, which runs the verb in this distribution through `wsl.exe`.
//   - On native Windows, a `.cmd` file on the Windows desktop that runs the verb directly.
//
// XDG_DESKTOP_DIR, when set, names the desktop directory on every platform.
// A desktop directory that does not exist, or a platform with no launcher form, is ErrNoDesktop:
// a machine with no desktop gets no launcher.
//
// A dev build writes, rewrites and removes no launcher: Locate gives it ErrDevBuild in place of a desktop.
// A launcher is the whole machine's, so it keeps naming the installed lym while a dev build runs one hub.
// Get the Desktop from Locate, since its methods do not ask which build runs.
//
// A hub's launcher is titled `lym: <full name>`, and the all-hubs launcher `lym: start every hub`.
// When two live hubs share a full name, each one's name is `<full name> (<shortname>)`.
// A `.desktop` launcher shows its title, the `Name=` key, and its file is `lym-hub-<shortname>.desktop`.
// A `.cmd` launcher shows its file name, so a hub's is `lym-hub-<full name>.cmd`, with the title on its `rem` line.
// The all-hubs launcher is `lym-hubs` with the form's extension.
// A launcher belongs to the hub named in the command it runs, whatever its file name.
// Add replaces a live hub's standing launcher that is under an earlier name, and never doubles it.
// An account's launcher is `lym-account-<n>` with the form's extension, titled `lym: Claude account <n>`.
// Account launchers are machine-wide and never count as a hub's launcher.
// Remove removes the all-hubs launcher once no hub's launcher stands.
// Add and Remove hold one lock per desktop, kept in the per-user state directory,
// so concurrent processes never leave a hub launcher standing without the all-hubs one.
package desktoplauncher
