// Package shortcutcli mounts the operator shortcuts, such as `lym a` and `lym s`, declared in one embedded file.
//
// # The file
//
// shortcuts.yaml maps a shortcut name to one argv, a list of words, or to a list of argvs run in order.
// An argv names lym words only, never a shell string.
// The file is embedded in the binary, so a shortcut is added only by a commit to it;
// no hub, repo or user can add or change one.
// Parsing rejects neither an empty argv nor an unknown command.
//
// # Mount
//
// Mount adds one root command per shortcut under the group GroupID, listed as `Shortcuts:` in `lym --help`.
// A file that does not parse mounts nothing, and the failure is only logged.
// Shortcuts are not modules: they have no `Command()`.
//
// # Words
//
// A shortcut command's words go as follows:
//
//   - A verbosity word (`-v`, `-vv`, `--verbose`, `--verbose=<n>`) goes to the front of every argv.
//   - A word that raises help (`-h`, `--help`, `--json`, `--json=true`, a shorthand run holding `h`)
//     prints the shortcut's own help, as JSON under json, and runs nothing.
//     A false-valued one (`--json=false`, `--help=false`) is dropped, and the argvs run.
//   - Every other word, and everything after `--`, goes to the end of the last argv.
//
// A word a global flag spells with a value its parser refuses, such as `--json=bogus`, is not a global word.
// It goes to the last argv, so the earlier argvs run first, as typing the commands in turn would.
//
// # Dispatch
//
// Each argv runs in order on a fresh root from `newRoot`, in the shortcut's own context,
// with the cwd the outer root was given.
// A non-zero exit code stops the sequence and becomes the shortcut's own,
// and the shortcut prints nothing beyond what the argvs printed.
// Every argv runs through a full root with its own pre-run, refusals and pause holds.
// A shortcut therefore adds no path past any command's guard.
package shortcutcli
